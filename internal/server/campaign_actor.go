package server

import (
	"container/list"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	actorMailbox    = 128
	actorQueueBytes = 16 << 20
	actorIdle       = 2 * time.Minute
)

var errUnknownCampaign = errors.New("unknown campaign")

// mu protects registry membership, leases and eviction only. Never wait for
// a mailbox, a disk operation or another owner while holding it.
type campaignHub struct {
	root         *Server
	reader       *sql.DB
	mu           sync.Mutex
	slots        map[string]*campaignSlot
	active       map[*campaignActor]bool
	closing      bool
	leases       sync.WaitGroup
	workers      sync.WaitGroup
	accounts     atomic.Pointer[playerAuthData]
	control      chan controlCall
	controlDone  chan struct{}
	exports      sync.RWMutex
	exportJobs   chan struct{}
	fogStop      atomic.Bool
	fogSnapshots chan fogSnapshotRequest
	snapshotBusy atomic.Bool
	importBusy   atomic.Bool
	fogInstall   sync.Mutex
	fogRevision  atomic.Uint64
}

type campaignSlot struct {
	assets atomic.Pointer[map[string]bool]
	head   atomic.Pointer[Session] // immutable access catalog, no heavy game data
	fog    atomic.Pointer[map[string]fogManifest]
	live   *campaignActor
}

type actorCall struct {
	command *Command
	run     func()
	done    chan any
	size    int64
	queued  time.Time
}

type campaignActor struct {
	decisionAfter     time.Time
	paths             list.List
	timerIDs          []string
	schedulerWakes    uint64
	effectWakes       uint64
	hub               *campaignHub
	id                string
	slot              *campaignSlot
	local             *Server
	inbox             chan actorCall
	queued            atomic.Int64
	ready, halt, done chan struct{}
	loadErr           error
	pins              int
	lastUse           time.Time
	retired           bool
	stopOnce          sync.Once
}

func catalogSession(ss *Session) *Session {
	head := &Session{ID: ss.ID, Name: ss.Name, Cover: ss.Cover, Invite: ss.Invite, Keys: maps.Clone(ss.Keys), Members: make(map[string]*Member, len(ss.Members)), PlayerInvitations: maps.Clone(ss.PlayerInvitations), sceneCount: len(ss.Scenes), publishedSceneCount: ss.visibleSceneCount(false)}
	for id, m := range ss.Members {
		copy := *m
		head.Members[id] = &copy
	}
	return head
}

func (slot *campaignSlot) publishAssets(ss *Session) {
	refs := make(map[string]bool, len(ss.Assets))
	for id := range ss.Assets {
		refs[strings.ToLower(id)] = true
	}
	slot.assets.Store(&refs)
}
func (s *Server) publishAccounts() {
	view := &playerAuthData{CookieKey: s.players.CookieKey, Accounts: make(map[string]*playerAccount, len(s.players.Accounts))}
	for id, account := range s.players.Accounts {
		allowed := account.canCreateCampaigns()
		view.Accounts[id] = &playerAccount{Admin: account.Admin, CanCreateCampaigns: &allowed, Version: account.Version, Members: maps.Clone(account.Members)}
	}
	s.hub.accounts.Store(view)
}

func (a *campaignActor) publishCatalog() {
	ss := a.local.sessions[a.id]
	if ss == nil {
		return
	}
	a.slot.head.Store(catalogSession(ss))
	a.slot.publishAssets(ss)
	fog := a.local.fogManifest()
	if prev := a.slot.fog.Load(); prev != nil && maps.EqualFunc(*prev, fog, func(x, y fogManifest) bool { return x.grid == y.grid && maps.Equal(x.floors, y.floors) }) {
		return
	}
	a.slot.fog.Store(&fog)
	a.hub.fogRevision.Add(1)
}

// Cold campaigns need an actor only if they can actually run unattended.
// A live actor also observes its grace deadlines and pending technical work.
func needsSimulation(ss *Session) bool {
	if ss.sim != nil {
		if ss.sim.pending != nil || !ss.sim.next.IsZero() || ss.hasClockWork() {
			return true
		}
		for _, p := range ss.PendingActions {
			if ss.sceneMode(p.SceneID) != frozenTime {
				return true
			}
		}
		if sc := ss.sim.active[ss.CombatSceneID]; sc != nil && sc.Maneuver != nil {
			return true
		}
		return false
	}
	if ss.Simulation.Activity != "always" {
		return false
	}
	for id, sc := range ss.Scenes {
		if ss.Simulation.Scope != "all" && !sc.Background {
			continue
		}
		if sc.Maneuver != nil {
			return true
		}
		for _, p := range ss.PendingActions {
			if p.SceneID == id {
				return true
			}
		}
		if id == ss.CombatSceneID {
			continue
		}
		if sc.npcPause(ss) == "" {
			if len(sc.NPCOrders) != 0 {
				return true
			}
			if b := sc.NPCBehavior; b != nil {
				for _, a := range b.Actors {
					if a.Enabled && (!a.Manual || a.ResumeAt > 0) {
						return true
					}
				}
			}
		}
		if ss.EffectTimeDisabled {
			continue
		}
		if ss.areaNeedsClock(sc) {
			return true
		}
	}
	if ss.EffectTimeDisabled {
		return false
	}
	battle := ss.combatants()
	for cid := range ss.timedRecipients {
		if battle[cid] || !ss.hasPersonalClock(cid) {
			continue
		}
		for ref := range ss.characterReferences[cid] {
			sc := ss.Scenes[ref.SceneID]
			if sc != nil && sc.ID != ss.CombatSceneID && (ss.Simulation.Scope == "all" || sc.Background) {
				return true
			}
		}
	}
	return false
}

func (s *Server) startCampaigns() error {
	reader, err := sql.Open("sqlite", s.database.readerURI)
	if err != nil {
		return err
	}
	reader.SetMaxOpenConns(3)
	reader.SetMaxIdleConns(1)
	h := &campaignHub{exportJobs: make(chan struct{}, 2), fogSnapshots: make(chan fogSnapshotRequest), root: s, reader: reader, slots: map[string]*campaignSlot{}, active: map[*campaignActor]bool{}, control: make(chan controlCall, 32), controlDone: make(chan struct{})}
	s.mu.Lock()
	s.hub = h
	s.mu.Unlock()
	s.publishAccounts()
	s.database.reader = reader
	s.startWriter()
	for id, ss := range s.sessions {
		if slot := s.cold[id]; slot != nil {
			h.slots[id] = slot
			continue
		}
		slot := h.register(ss)
		s.sessions[id] = slot.head.Load()
	}
	s.cold = nil
	go h.coordinate()
	return nil
}

func newCampaignSlot(ss *Session) *campaignSlot {
	slot := new(campaignSlot)
	slot.head.Store(catalogSession(ss))
	slot.publishAssets(ss)
	fog := (&Server{sessions: map[string]*Session{ss.ID: ss}}).fogManifest()
	slot.fog.Store(&fog)
	return slot
}

// An actor pointer is also the generation token. An old request can never
// resolve a new instance by ID when returning from external work.
func (h *campaignHub) register(ss *Session) *campaignSlot {
	slot := newCampaignSlot(ss)
	awake := needsSimulation(ss)
	if !awake {
		h.root.database.replaceIndex(ss.ID, nil)
	}
	h.mu.Lock()
	h.slots[ss.ID] = slot
	if awake {
		h.launch(ss.ID, slot, ss)
	}
	h.mu.Unlock()
	h.fogRevision.Add(1)
	return slot
}

// Called with h.mu held. The first client publishes the loading actor;
// concurrent clients share its ready signal.
func (h *campaignHub) launch(cid string, slot *campaignSlot, ss *Session) *campaignActor {
	r := h.root
	ctx, cancel := context.WithCancel(r.jobContext)
	a := &campaignActor{hub: h, id: cid, slot: slot, inbox: make(chan actorCall, actorMailbox), ready: make(chan struct{}), halt: make(chan struct{}), done: make(chan struct{}), lastUse: time.Now()}
	a.local = &Server{actor: a, hub: h, diag: r.diag, root: r.root, store: r.store, database: r.database, flushInterval: r.flushInterval,
		sessions: map[string]*Session{}, peers: map[*peer]bool{}, previewPeers: map[string]*peer{}, rotationJobs: map[string]*rotationJob{},
		imageJobs: r.imageJobs, mediaWaiters: r.mediaWaiters, jobContext: ctx, jobCancel: cancel, rollService: NewRollService(nil), npcWake: make(chan struct{}, 1)}
	a.local.players.CookieKey = h.accounts.Load().CookieKey
	h.active[a] = true
	slot.live = a
	h.workers.Add(1)
	go a.loop(ss)
	return a
}

func (h *campaignHub) acquire(cid string) (*campaignActor, error) {
	h.mu.Lock()
	slot := h.slots[cid]
	if h.closing || slot == nil {
		h.mu.Unlock()
		return nil, errUnknownCampaign
	}
	a := slot.live
	if a == nil {
		a = h.launch(cid, slot, nil)
	}
	if a.pins >= 512 {
		h.mu.Unlock()
		return nil, errCampaignBusy
	}
	a.pins++
	h.leases.Add(1)
	h.mu.Unlock()
	<-a.ready
	if a.loadErr != nil {
		a.release()
		return nil, a.loadErr
	}
	return a, nil
}

func (a *campaignActor) release() {
	h := a.hub
	h.mu.Lock()
	a.pins--
	a.lastUse = time.Now()
	if a.pins == 0 && a.retired && !h.closing {
		a.stopOnce.Do(func() { close(a.halt) })
	}
	h.mu.Unlock()
	h.leases.Done()
}

func (a *campaignActor) call(size int64, fn func()) error {
	return a.submit(size, nil, fn)
}

func (a *campaignActor) submit(size int64, command *Command, fn func()) error {
	if size < 0 || size > actorQueueBytes {
		return errCampaignBusy
	}
	if a.queued.Add(size) > actorQueueBytes {
		a.queued.Add(-size)
		return errCampaignBusy
	}
	c := actorCall{command: command, run: fn, done: make(chan any, 1), size: size, queued: time.Now()}
	select {
	case a.inbox <- c:
	default:
		a.queued.Add(-size)
		return errCampaignBusy
	}
	if p := <-c.done; p != nil {
		panic(p)
	}
	return nil
}

// Internal completions and disconnects must drain even under backpressure.
// Their producers already hold a campaign lease or a tracked job.
func (s *Server) owned(fn func()) {
	if s.actor == nil {
		s.mu.Lock()
		defer s.mu.Unlock()
		fn()
		return
	}
	c := actorCall{run: fn, done: make(chan any, 1)}
	s.actor.inbox <- c
	if p := <-c.done; p != nil {
		panic(p)
	}
}

func (a *campaignActor) execute(c actorCall) {
	defer func() { a.queued.Add(-c.size); c.done <- recover() }()
	a.local.mu.Lock()
	defer a.local.mu.Unlock()
	start := time.Now()
	c.run()
	if !c.queued.IsZero() {
		elapsed, wait := time.Since(start), start.Sub(c.queued)
		if elapsed+wait >= 500*time.Millisecond || a.local.diag.Enabled(slog.LevelDebug) {
			level := slog.LevelDebug
			if elapsed+wait >= 500*time.Millisecond {
				level = slog.LevelWarn
			}
			a.local.diagnostic(level, "campaign.command", "campaign", a.id, "queue_us", wait.Microseconds(), "process_us", elapsed.Microseconds())
		}
	}
}

func (a *campaignActor) load(ss *Session) error {
	s := a.local
	if ss == nil {
		loaded, err := s.database.loadCampaign(s.jobContext, a.hub.reader, a.id)
		if err != nil {
			return err
		}
		s.sessions[a.id] = loaded
		changed, err := s.initializeSessions()
		if err != nil {
			return err
		}
		if changed {
			s.dirty = true
			if err := s.saveCampaignLocked(loaded); err != nil {
				return err
			}
		}
	} else {
		s.sessions[a.id] = ss
	}
	s.startSimulation(s.sessions[a.id], time.Now())
	return nil
}

// Convert only live scene clocks to wall time. The actor recomputes this
// bounded minimum after each command, including cancellations and clock changes.
func (ss *Session) nextActionDeadline() time.Time {
	var next time.Time
	include := func(sceneID string, deadline time.Time) {
		sc := ss.Scenes[sceneID]
		if deadline.IsZero() || sc == nil || sc.gameAnchor.IsZero() || ss.sceneMode(sceneID) == frozenTime {
			return
		}
		at := sc.gameAnchor.Add(deadline.Sub(time.UnixMilli(sc.GameMS)))
		if next.IsZero() || at.Before(next) {
			next = at
		}
	}
	for _, root := range ss.PendingActions {
		for p := root; p != nil; p = p.Call.Child {
			include(p.SceneID, p.Deadline)
			if p.Call == nil {
				if p.Check != nil || p.Decision != nil {
					include(p.SceneID, p.answerDeadline())
				}
				break
			}
		}
	}
	if sc := ss.Scenes[ss.CombatSceneID]; sc != nil && sc.Initiative.Window == "turn_end" && (ss.battle == nil || ss.battle.Open == "") {
		include(sc.ID, time.UnixMilli(sc.Initiative.WindowDeadline))
	}
	if h := ss.battle; h != nil && h.Open != "" && ss.PendingActions[h.Open] == nil {
		include(h.Scene, h.Deadline)
		if sc := ss.Scenes[h.Scene]; sc != nil && sc.Maneuver != nil {
			if w := sc.Maneuver.Wait; w != nil && w.Reaction != nil {
				include(h.Scene, w.Reaction.Deadline)
				if p := w.Reaction.Progress; p != nil && w.Reaction.Intrinsic != nil {
					include(h.Scene, activeActionProgress(p).answerDeadline())
				}
			}
		}
	}
	return next
}

func (a *campaignActor) loop(ss *Session) {
	h, s := a.hub, a.local
	defer h.workers.Done()
	defer close(a.done)
	defer s.jobCancel()
	defer func() {
		h.mu.Lock()
		delete(h.active, a)
		if a.slot.live == a {
			a.slot.live = nil
			s.database.replaceIndex(a.id, nil)
		}
		h.mu.Unlock()
	}()
	a.loadErr = a.load(ss)
	close(a.ready)
	if a.loadErr != nil {
		return
	}
	ss = s.sessions[a.id]
	effects := time.NewTimer(time.Hour)
	effects.Stop()
	var effectDue <-chan time.Time
	flush := time.NewTicker(s.flushInterval)
	sweep := time.NewTicker(30 * time.Second)
	npc := time.NewTimer(time.Hour)
	defer effects.Stop()
	defer flush.Stop()
	defer sweep.Stop()
	defer npc.Stop()
	var projectionAt, retryActions time.Time
	var pending *actorCall
	for {
		// Preserve the mailbox head and its original cutoff between scheduler
		// slices. Only elapsed spatial events precede this command. Starting a
		// new route or moving the cutoff here can starve the command forever.
		if pending != nil {
			s.mu.Lock()
			err := s.advanceNPCWork(pending.command.at, false)
			s.mu.Unlock()
			if err == errNPCBacklog {
				runtime.Gosched()
				continue
			}
			pending.command.checkpointErr = err
			a.execute(*pending)
			pending = nil
			continue
		}
		var due <-chan time.Time
		var actionDue time.Time
		s.mu.Lock()
		if !s.stopping {
			s.simulationDeadlines(ss, time.Now())
		}
		if !s.stopping && ss.sim.pending == nil {
			if ss.hasClockWork() || ss.npcRecording != nil {
				if effectDue == nil {
					delay := 250 * time.Millisecond
					if len(a.timerIDs) != 0 {
						delay = 5 * time.Millisecond
					}
					effects.Reset(delay)
					effectDue = effects.C
				}
			} else if effectDue != nil {
				effects.Stop()
				effectDue = nil
			}
			if a.paths.Len() != 0 {
				a.rebuildPaths()
			}
			now := time.Now()
			if !now.Before(projectionAt) {
				s.flushNPCProjections(now)
				projectionAt = now.Add(25 * time.Millisecond)
			}
			next, scheduled := s.nextNPCEvent()
			if a.paths.Len() != 0 {
				next, scheduled = now, true
			}
			if len(s.npcAdminDirty)+len(s.npcPlansDirty)+len(s.npcSightDirty) > 0 && (!scheduled || projectionAt.Before(next)) {
				next, scheduled = projectionAt, true
			}
			if deadline := ss.sim.next; !deadline.IsZero() && (!scheduled || deadline.Before(next)) {
				next, scheduled = deadline, true
			}
			if actionDue = ss.nextActionDeadline(); !actionDue.IsZero() {
				// An unsuccessful save can leave the same request overdue.
				if actionDue.Before(now) && now.Before(retryActions) {
					actionDue = retryActions
				}
				if !scheduled || actionDue.Before(next) {
					next, scheduled = actionDue, true
				}
			}
			if scheduled {
				npc.Reset(max(0, time.Until(next)))
				due = npc.C
			}
		}
		s.mu.Unlock()
		select {
		case c := <-a.inbox:
			if !s.stopping && !ss.sim.next.IsZero() {
				s.mu.Lock()
				s.simulationDeadlines(ss, time.Now())
				s.mu.Unlock()
			}
			if c.command != nil && len(s.npcEvents) != 0 && !s.stopping {
				c.command.at = time.Now()
				pending = &c
			} else {
				a.execute(c)
			}
		case <-s.npcWake:
		case <-due:
			s.mu.Lock()
			a.schedulerWakes++
			if !s.stopping {
				now := time.Now()
				s.simulationDeadlines(ss, now)
				if ss.sim.pending == nil && !actionDue.IsZero() && !now.Before(actionDue) {
					s.expireCombatManeuver(ss, now)
					s.expireSessionActions(ss, now)
					retryActions = time.Time{}
					if overdue := ss.nextActionDeadline(); !overdue.IsZero() && !overdue.After(now) {
						retryActions = now.Add(time.Second)
					}
				}
				if err := s.advanceNPCEvents(now); err == nil {
					// Leave time for the inbox after each optional route search.
					// Start at this wake, so an overdue decision cannot replay a
					// new route through effects that already happened.
					if r := s.npcDecisions.first(); r != nil && !now.Before(a.decisionAfter) && !r.deadline().After(now) && len(a.inbox) == 0 {
						// Spread late starts across wakes instead of releasing an
						// entire crowd as soon as the event queue catches up.
						if now.Sub(r.deadline()) > 50*time.Millisecond {
							a.decisionAfter = now.Add(2 * time.Millisecond)
						}
						s.executeNPCDecision(r, now, now)
					}
				}
			}
			s.mu.Unlock()
		case <-effectDue:
			effectDue = nil
			s.mu.Lock()
			a.effectWakes++
			now := time.Now()
			if !s.stopping {
				s.simulationDeadlines(ss, now)
				if ss.hasClockWork() && s.settleNPCEvents(now) == nil {
					_ = s.processEffectClocks(now, false)
				}
				if ss.npcRecording != nil {
					s.tickNPCRecording(ss, now)
				}
			}
			s.mu.Unlock()
		case <-flush.C:
			s.mu.Lock()
			if !s.stopping {
				_ = s.flushLocked()
			}
			s.mu.Unlock()
		case <-sweep.C:
			s.mu.Lock()
			if !s.stopping {
				s.simulationDeadlines(ss, time.Now())
				if ss.sim.pending == nil {
					s.expirePendingActions(time.Now())
					s.expireMotions(time.Now())
				}
			}
			sleep := a.trySleep(time.Now())
			s.mu.Unlock()
			if sleep {
				return
			}
		case <-a.halt:
			return
		}
	}
}

// Called by the owner at a command boundary. A lease acquired during the
// final flush wins; a failed flush keeps both the actor and its dirty state.
func (a *campaignActor) trySleep(now time.Time) bool {
	h, s := a.hub, a.local
	eligible := func() bool { return !h.closing && !a.retired && a.pins == 0 && now.Sub(a.lastUse) >= actorIdle }
	h.mu.Lock()
	idle := eligible()
	h.mu.Unlock()
	if !idle || s.stopping || len(s.peers) != 0 || len(s.rotationJobs) != 0 || len(s.fog.pending) != 0 || a.paths.Len() != 0 || len(s.npcEvents) != 0 || len(s.npcDecisions) != 0 || needsSimulation(s.sessions[a.id]) {
		return false
	}
	if err := s.flushLocked(); err != nil {
		return false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if !eligible() {
		return false
	}
	a.slot.live = nil
	delete(h.active, a)
	s.database.replaceIndex(a.id, nil)
	return true
}

func (h *campaignHub) actors() []*campaignActor {
	h.mu.Lock()
	defer h.mu.Unlock()
	list := make([]*campaignActor, 0, len(h.active))
	for a := range h.active {
		select {
		case <-a.ready:
			if a.loadErr == nil {
				list = append(list, a)
			}
		default:
		}
	}
	return list
}

func (s *Server) noteLoadError(err error) {
	s.diagnostic(slog.LevelWarn, "campaign.unavailable", "reason", fmt.Sprint(err))
}

// Stop admission before draining leases. Hijacked sockets are not covered by
// http.Server.Shutdown, and jobs still need their owner's inbox to finish.
func (h *campaignHub) shutdown(httpServer *http.Server, fogDone <-chan error) error {
	h.mu.Lock()
	h.closing = true
	close(h.control)
	h.mu.Unlock()
	<-h.controlDone
	h.root.jobCancel()
	h.mu.Lock()
	var active []*campaignActor
	for a := range h.active {
		if !a.retired {
			active = append(active, a)
		}
	}
	h.mu.Unlock()
	for _, a := range active {
		<-a.ready
		if a.loadErr != nil {
			continue
		}
		s := a.local
		s.owned(func() {
			s.stopping = true
			for p := range s.peers {
				p.conn.Close()
			}
		})
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	err := httpServer.Shutdown(ctx)
	if err != nil {
		_ = httpServer.Close()
	}
	h.leases.Wait()
	for _, a := range active {
		if a.loadErr != nil {
			continue
		}
		s := a.local
		s.owned(func() { err = errors.Join(err, s.finishSimulation()) })
	}
	h.fogStop.Store(true)
	err = errors.Join(err, <-fogDone)
	h.mu.Lock()
	for a := range h.active {
		a.stopOnce.Do(func() { close(a.halt) })
	}
	h.mu.Unlock()
	h.workers.Wait()
	s := h.root
	s.mu.Lock()
	s.stopping = true
	if s.pending.global {
		err = errors.Join(err, s.persistLocked(campaignWrite{Global: true}))
	}
	s.mu.Unlock()
	st := s.database
	close(st.writer.queue)
	<-st.writer.stopped
	st.writer = nil
	st.reader = nil
	return errors.Join(err, h.reader.Close(), st.db.Close())
}

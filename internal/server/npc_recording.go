package server

import (
	"bytes"
	"runtime"
	"runtime/pprof"
	"strings"
	"time"

	defs "planar/internal/definition"
	"planar/internal/diagnostics"
)

const npcRecordingLimit = 5 * time.Minute

// CPU profiling is process-wide. The profiler owns this buffer until StopCPUProfile
// returns. Discard overflow instead of serving a truncated gzip stream.
type npcCPUProfile struct {
	data     bytes.Buffer
	overflow bool
}

func (w *npcCPUProfile) Write(data []byte) (int, error) {
	if w.overflow || w.data.Len()+len(data) > 4<<20 {
		w.overflow = true
		return len(data), nil
	}
	return w.data.Write(data)
}

type npcRecordingSnapshot struct {
	Work                                                              npcWork
	Writes                                                            uint64
	Tokens, NPCs, Walking, Routes, Pending, Areas, PausedAreas, Auras int
	WallSegments, Nodes, CachedEdges                                  int
	GraphCompileMS                                                    float64
	Combat, WallEditing                                               bool
}

func (s *Server) npcRecordingSnapshot(ss *Session, sc *Scene) npcRecordingSnapshot {
	v := npcRecordingSnapshot{
		Work: sc.npcWork, Writes: s.writes, Tokens: len(sc.Tokens), Routes: len(sc.npcRoutes),
		Pending: len(sc.npcPending), Areas: len(sc.Areas), Combat: ss.CombatSceneID == sc.ID, WallEditing: sc.wallEditors > 0,
	}
	for _, t := range sc.Tokens {
		if t.CharacterInstanceID != "" && ss.auraNPC(t) {
			v.NPCs++
		}
	}
	for _, r := range sc.npcRoutes {
		if r.index >= 0 && r.step.phase == "move" {
			v.Walking++
		}
	}
	for _, a := range sc.Areas {
		if a.Paused {
			v.PausedAreas++
		}
		if a.Aura != nil {
			v.Auras++
		}
	}
	for id, f := range sc.Floors {
		if f.Obstacles != nil {
			v.WallSegments += len(f.Obstacles.Segments)
		}
		if g := sc.npcNav[id]; g != nil {
			v.Nodes += len(g.nodes)
			v.CachedEdges += g.edges.count
			v.GraphCompileMS += float64(g.compileTime) / float64(time.Millisecond)
		}
	}
	return v
}

// Only the owning campaign actor touches recording state. The profile, process
// CPU and Go memory counters include other campaigns running in this process.
type npcRecording struct {
	traffic                                          *npcTraffic
	owner                                            *peer
	scene                                            *Scene
	start, nextSample                                time.Time
	before                                           npcRecordingSnapshot
	cpu                                              float64
	mem                                              runtime.MemStats
	profile                                          *npcCPUProfile
	profileStatus                                    string
	moved                                            map[string]bool
	loss                                             map[string]map[string]float64
	damaged                                          map[string]map[string]bool
	actionRejections                                 map[string]int
	limited                                          bool
	messages, npcMessages, startBytes, startNPCBytes uint64
}

// Record only fixed categories from the projected ACK. Never put arbitrary
// action text, target names or command payloads in the downloadable report.
func (r *npcRecording) rejectedAction(issue string) {
	switch issue {
	case "Токен исполнителя недоступен", "Выберите токен исполнителя на текущем этаже",
		"Токен цели недоступен", "Точка недоступна", "Цель недоступна, вне дальности или масштаб не задан",
		"Цель или траектория недоступна, вне дальности или масштаб не задан":
	default:
		issue = diagnostics.Reason(issue)
	}
	if r.actionRejections == nil {
		r.actionRejections = make(map[string]int)
	}
	r.actionRejections[issue]++
}

func (r *npcRecording) sent(message any) {
	msg, _ := message.(map[string]any)
	// Match the same set of enqueued frames as peer.wsOut.
	r.messages++
	if msg["type"] == "npcPlans" || msg["type"] == "npcAdmin" {
		r.npcMessages++
	}
}

func (s *Server) startNPCRecording(ss *Session, p *peer, c Command, admin bool) {
	sc := ss.Scenes[p.sceneID]
	var issue string
	switch {
	case !memberIsGM(p.member) || peerUsesPlayerProjection(p) || !previewContextMatches(p, c) || sc == nil || sc.ID != c.SceneID || c.Seq != 0:
		issue = "Откройте сцену как ведущий"
	case ss.npcRecording != nil:
		issue = "В этой кампании уже идёт запись NPC"
	}
	if issue != "" {
		s.send(p, map[string]any{"type": "npcRecording", "error": issue})
		return
	}
	r := &npcRecording{
		owner: p, scene: sc, startBytes: p.wsOut, startNPCBytes: p.npcOut, before: s.npcRecordingSnapshot(ss, sc),
		moved: map[string]bool{}, loss: map[string]map[string]float64{}, damaged: map[string]map[string]bool{},
		profileStatus: "adminRequired",
	}
	if admin {
		profile := &npcCPUProfile{}
		if pprof.StartCPUProfile(profile) == nil {
			r.profile = profile
			r.profileStatus = "recording"
		} else {
			r.profileStatus = "busy"
		}
	}
	if c.NPCTraffic {
		r.traffic = newNPCTraffic(ss, sc, currentFloorForPeer(p, sc))
	}
	runtime.ReadMemStats(&r.mem)
	r.cpu, _ = npcProcessUsage()
	r.start = time.Now()
	r.nextSample = r.start.Add(2 * time.Second)
	ss.npcRecording, p.npcRecording = r, r
	s.send(p, map[string]any{"type": "npcRecording", "phase": "started", "limitSeconds": int(npcRecordingLimit.Seconds()), "profile": r.profileStatus, "startedAt": r.start.UTC()})
}

func (s *Server) tickNPCRecording(ss *Session, now time.Time) {
	r := ss.npcRecording
	if ss.Scenes[r.scene.ID] != r.scene || r.owner.sceneID != r.scene.ID || !memberIsGM(r.owner.member) || peerUsesPlayerProjection(r.owner) {
		s.finishNPCRecording(ss, r.owner, "sceneChange")
	} else if now.Sub(r.start) >= npcRecordingLimit {
		s.finishNPCRecording(ss, r.owner, "limit")
	} else if !now.Before(r.nextSample) {
		r.nextSample = now.Add(2 * time.Second)
		s.send(r.owner, map[string]any{"type": "npcRecording", "phase": "sample", "report": r.report(s, ss, now)})
	}
}

func (s *Server) finishNPCRecording(ss *Session, p *peer, reason string) {
	r := p.npcRecording
	if r == nil || r != ss.npcRecording {
		return
	}
	ss.npcRecording, p.npcRecording = nil, nil
	send := reason != "disconnect" && memberIsGM(p.member) && !p.invalidated
	var report map[string]any
	if send {
		report = r.report(s, ss, time.Now())
		report["stopReason"] = reason
	}
	var data []byte
	if r.profile != nil {
		pprof.StopCPUProfile()
		if r.profile.overflow {
			r.profileStatus = "sizeLimit"
		} else {
			r.profileStatus = "saved"
			data = r.profile.data.Bytes()
		}
	}
	if send {
		report["profile"] = r.profileStatus
		// Coordinates are opt-in, sent once and only to the recording GM.
		if r.traffic != nil && !peerUsesPlayerProjection(p) && p.sceneID == r.scene.ID && ss.Scenes[r.scene.ID] == r.scene {
			r.traffic.finish(ss, r.scene)
			report["traffic"] = r.traffic
		}
		s.send(p, map[string]any{"type": "npcRecording", "phase": "stopped", "report": report, "cpuProfile": data})
	}
}

func (r *npcRecording) report(s *Server, ss *Session, now time.Time) map[string]any {
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)
	cpu, rss := npcProcessUsage()
	end := s.npcRecordingSnapshot(ss, r.scene)
	for _, route := range r.scene.npcRoutes {
		if route.index >= 0 {
			r.movement(route, now)
		}
	}
	a, b := r.before.Work, end.Work
	result := map[string]any{
		"diagnostics": s.npcDiagnostics(ss, r.owner, r.scene, now, &mem, cpu),
		"scenario":    "manual", "startedAt": r.start.UTC(), "endedAt": now.UTC(), "elapsedSeconds": now.Sub(r.start).Seconds(),
		"go": runtime.Version(), "os": runtime.GOOS, "arch": runtime.GOARCH, "gomaxprocs": runtime.GOMAXPROCS(0),
		"before": r.before, "end": end, "npcs": end.NPCs, "wallSegments": end.WallSegments,
		"measuredSearches": b.Searches - a.Searches, "measuredRetries": b.Retries - a.Retries,
		"measuredTrips": b.Trips - a.Trips, "measuredTripLegs": b.TripLegs - a.TripLegs,
		"measuredFarLinks": b.FarLinks - a.FarLinks, "measuredRetainedTurns": b.RetainedTurns - a.RetainedTurns, "measuredBusyLegs": b.BusyLegs - a.BusyLegs,
		"measuredSearchUS": b.SearchUS - a.SearchUS, "measuredCacheHits": b.CacheHits - a.CacheHits, "measuredWidenings": b.Widenings - a.Widenings,
		"measuredBudgetStops": b.BudgetStops - a.BudgetStops, "measuredRegionRejects": b.RegionRejects - a.RegionRejects,
		"measuredZoneResamples": b.ZoneResamples - a.ZoneResamples, "measuredGoalRejects": b.GoalRejects - a.GoalRejects,
		"measuredOffsetPaths": b.OffsetPaths - a.OffsetPaths, "measuredRoundedTurns": b.RoundedTurns - a.RoundedTurns,
		"measuredOffsetChecks":  b.OffsetChecks - a.OffsetChecks,
		"measuredNeighbourHits": b.NeighbourHits - a.NeighbourHits, "measuredShots": b.Shots - a.Shots,
		"measuredPanicQueued": b.PanicQueued - a.PanicQueued, "measuredEscapes": b.Escapes - a.Escapes,
		"measuredPanicTrapped": b.PanicTrapped - a.PanicTrapped,
		"measuredDecisions":    b.Decisions - a.Decisions, "measuredGraphBuilds": b.GraphBuilds - a.GraphBuilds,
		"measuredEdgeChecks": b.EdgeChecks - a.EdgeChecks, "measuredAuraPairs": b.AuraPairs - a.AuraPairs,
		"measuredAuraContacts": b.AuraContacts - a.AuraContacts, "measuredPlanEntries": b.PlanEntries - a.PlanEntries,
		"measuredWrites": end.Writes - r.before.Writes, "measuredMovedNPCs": len(r.moved),
		"npcResourceLoss": r.loss, "trackingLimited": r.limited,
		"actionRejections": r.actionRejections,
		"wsBytes":          r.owner.wsOut - r.startBytes, "wsMessages": r.messages, "wsNpcBytes": r.owner.npcOut - r.startNPCBytes, "wsNpcMessages": r.npcMessages,
		"allocatedBytes": mem.TotalAlloc - r.mem.TotalAlloc, "heapBeforeBytes": r.mem.HeapAlloc, "heapAfterBytes": mem.HeapAlloc,
		"gcCount": mem.NumGC - r.mem.NumGC, "gcPauseNs": mem.PauseTotalNs - r.mem.PauseTotalNs,
	}
	if cpu >= 0 && r.cpu >= 0 {
		result["processCPUSeconds"] = cpu - r.cpu
	}
	if rss > 0 {
		result["processWorkingSetBytes"] = rss
	}
	for _, kind := range []string{"Aura", "Zone", "Action"} {
		result["measured"+kind+"Damage"] = r.loss[kind]["hp"] + r.loss[kind]["aura_hp"]
		result["measured"+kind+"DamagedNPCs"] = len(r.damaged[kind])
	}
	return result
}

// Bound unique IDs even if a GM repeatedly replaces the entire roster.
func (r *npcRecording) count(set map[string]bool, id string) {
	if len(set) >= 8192 && !set[id] {
		r.limited = true
		return
	}
	set[id] = true
}

func (r *npcRecording) movement(route *npcRoute, at time.Time) {
	if route.scene != r.scene || route.step.phase != "move" || !at.After(r.start) {
		return
	}
	if r.traffic != nil && r.traffic.active(route.scene, route.floor) {
		r.traffic.move(route, maxTime(route.step.start, r.start), minTime(route.step.end, at))
	}
	if r.moved[route.tokenID] {
		return
	}
	if auraPoint(route.step.pose(maxTime(route.step.start, r.start))) != auraPoint(route.step.pose(at)) {
		r.count(r.moved, route.tokenID)
	}
}

type npcResourceLoss struct {
	kind, character, resource string
	amount                    float64
}

func (r *npcRecording) addLoss(ss *Session, loss npcResourceLoss) {
	for ref := range ss.characterReferences[loss.character] {
		if ref.SceneID != r.scene.ID {
			continue
		}
		t := r.scene.Tokens[ref.TokenID]
		if t.ID == "" || !ss.auraNPC(t) {
			continue
		}
		if r.loss[loss.kind] == nil {
			r.loss[loss.kind] = map[string]float64{}
			r.damaged[loss.kind] = map[string]bool{}
		}
		values := r.loss[loss.kind]
		if len(values) >= 128 && values[loss.resource] == 0 {
			r.limited = true
			return
		}
		values[loss.resource] += loss.amount
		if loss.resource == "hp" || loss.resource == "aura_hp" {
			r.count(r.damaged[loss.kind], loss.character)
		}
		return
	}
}

func npcLoss(kind string, c ActionChange) (npcResourceLoss, bool) {
	key, stat := strings.CutPrefix(c.Field, "stat.")
	key, current := strings.CutSuffix(key, ".current")
	if !stat || !current || c.Instance.ItemID != "" || c.Instance.CharacterID == "" || c.Before.Type() != c.After.Type() {
		return npcResourceLoss{}, false
	}
	var amount float64
	switch c.Before.Type() {
	case defs.StatTypeInteger:
		amount = float64(c.Before.Integer() - c.After.Integer())
	case defs.StatTypeNumber:
		amount = c.Before.Number() - c.After.Number()
	}
	return npcResourceLoss{kind, c.Instance.CharacterID, key, amount}, amount > 0
}

// Keep the changes on the effect transaction until its successful publication.
func (b *effectClockBatch) recordNPCTick(areaID string, changes []ActionChange) {
	for _, a := range b.ss.npcRecording.scene.Areas {
		if a.ID != areaID {
			continue
		}
		kind := "Zone"
		if a.Aura != nil {
			kind = "Aura"
		}
		b.recordNPCLosses(kind, changes)
		return
	}
}

func (b *effectClockBatch) recordNPCLosses(kind string, changes []ActionChange) {
	for _, c := range changes {
		if loss, ok := npcLoss(kind, c); ok {
			b.npcLosses = append(b.npcLosses, loss)
		}
	}
}

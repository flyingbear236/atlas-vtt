package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"
)

// Access requests are serialized independently from simulation. The coordinator
// sees immutable summaries except while it owns a sorted set of reservations.
type controlCall struct {
	run  func()
	done chan any
}

func (h *campaignHub) coordinate() {
	defer close(h.controlDone)
	h.root.tryCleanCampaignAssets()
	tick := time.NewTicker(30 * time.Second)
	defer tick.Stop()
	for {
		select {
		case c, ok := <-h.control:
			if !ok {
				return
			}
			func() { defer func() { c.done <- recover() }(); c.run() }()
		case <-tick.C:
			h.root.tryCleanCampaignAssets()
			h.root.mu.Lock()
			if h.root.pending.global {
				_ = h.root.persistLocked(campaignWrite{Global: true})
			}
			h.root.mu.Unlock()
		}
	}
}

func (h *campaignHub) controlHTTP(w http.ResponseWriter, r *http.Request, next http.Handler) {
	// Do not wait for a request or a response body while holding reservations.
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 16384))
	if err != nil {
		http.Error(w, "invalid request", 400)
		return
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	var req accountOperation
	if len(body) > 0 && json.Unmarshal(body, &req) != nil {
		http.Error(w, "invalid request", 400)
		return
	}
	if r.Method == http.MethodPost && r.URL.Path == "/api/auth/admin" && req.Operation == "password" {
		w.Header().Set("Cache-Control", "no-store")
		if !allowPlayerRequest(w, r) {
			return
		}
		if !h.accessServer().lobbyAdmin(r) {
			fail(w, 403, "Управление аккаунтами доступно администратору")
			return
		}
		// Derive passwords before reserving campaigns, then check access again
		// in the coordinator before committing.
		hashes := h.root.prepareAccountPasswords(w, r, req)
		if hashes == nil {
			return
		}
		r = r.WithContext(context.WithValue(r.Context(), preparedPasswordsKey{}, hashes))
	}
	out := newResponse(w)
	c := controlCall{done: make(chan any, 1)}
	c.run = func() {
		s := h.root
		ids := map[string]bool{}
		include := func(ac *playerAccount) {
			if ac != nil {
				for id := range ac.Members {
					ids[id] = true
				}
			}
		}
		switch r.URL.Path {
		case "/api/join", "/api/auth/accept":
			ids[req.Session] = true
		case "/api/auth/invitations":
			if req.Operation != "list" {
				ids[r.URL.Query().Get("session")] = true
			}
		case "/api/auth/delete-campaign":
			ids[r.URL.Query().Get("session")] = true
		case "/api/auth/credentials":
			include(s.playerFromCookie(r))
		case "/api/auth/setup":
			include(s.players.Accounts[s.players.byName[strings.ToLower(strings.TrimSpace(req.Name))]])
		case "/api/auth/admin":
			if ac := s.playerFromCookie(r); ac != nil && ac.Admin {
				if req.Operation == "access" {
					ids[req.Session] = true
				}
				if req.Operation == "accessBatch" && len(req.Sessions) <= 64 && len(req.Accounts) <= 128 {
					for _, id := range req.Sessions {
						ids[id] = true
					}
				}
				if req.Operation == "password" && len(req.Accounts) <= maxAdminPasswordBatch {
					for _, id := range req.Accounts {
						include(s.players.Accounts[id])
					}
				}
				if req.Operation == "delete" {
					include(s.players.Accounts[req.Account])
				}
			}
		}
		h.withReservations(ids, out, r, next)
	}
	if !h.runControl(c) {
		http.Error(w, "campaign coordinator unavailable", 503)
		return
	}
	out.deliver(w)
}

// Queue only the final publication of a prepared import, never its body.
func (h *campaignHub) runControl(c controlCall) bool {
	h.mu.Lock()
	if h.closing {
		h.mu.Unlock()
		return false
	}
	select {
	case h.control <- c:
		h.mu.Unlock()
	default:
		h.mu.Unlock()
		return false
	}
	if p := <-c.done; p != nil {
		panic(p)
	}
	return true
}

type reservation struct {
	actor  *campaignActor
	resume chan struct{}
	done   chan any
}

func (h *campaignHub) reserve(id string) (reservation, error) {
	a, err := h.acquire(id)
	if err != nil {
		return reservation{}, err
	}
	ready := make(chan struct{})
	hold := reservation{a, make(chan struct{}), make(chan any, 1)}
	select {
	case a.inbox <- actorCall{run: func() { close(ready); <-hold.resume }, done: hold.done}:
		<-ready
		return hold, nil
	default:
		a.release()
		return reservation{}, errCampaignBusy
	}
}

func (h *campaignHub) withReservations(ids map[string]bool, w http.ResponseWriter, r *http.Request, next http.Handler) {
	s := h.root
	// Only the coordinator inserts or deletes slots.
	for id, slot := range h.slots {
		s.sessions[id] = slot.head.Load()
	}
	ordered := make([]string, 0, len(ids))
	for id := range ids {
		if h.slots[id] != nil {
			ordered = append(ordered, id)
		}
	}
	sort.Strings(ordered)
	held := make([]reservation, 0, len(ordered))
	defer func() {
		clear(s.peers)
		for i := len(held) - 1; i >= 0; i-- {
			hold := held[i]
			a := hold.actor
			if s.sessions[a.id] != nil {
				a.local.refreshSimulation(a.local.sessions[a.id], time.Now())
				a.publishCatalog()
				s.sessions[a.id] = a.slot.head.Load()
			} else {
				// Invalidate this generation before releasing queued requests.
				a.local.stopping = true
				a.local.jobCancel()
				delete(a.local.sessions, a.id)
				h.mu.Lock()
				delete(h.slots, a.id)
				a.retired = true
				h.mu.Unlock()
				h.fogRevision.Add(1)
			}
			close(hold.resume)
			<-hold.done
			a.release()
		}
	}()
	for _, id := range ordered {
		hold, err := h.reserve(id)
		if err != nil {
			http.Error(w, "campaign unavailable", 503)
			return
		}
		held = append(held, hold)
		local := hold.actor.local
		s.sessions[id] = local.sessions[id]
		for p := range local.peers {
			s.peers[p] = true
		}
	}
	if r.Context().Err() != nil {
		return
	}
	before := s.writes
	next.ServeHTTP(w, r)
	if before != s.writes {
		s.publishAccounts()
		for id, ss := range s.sessions {
			if h.slots[id] == nil {
				s.sessions[id] = h.register(ss).head.Load()
			}
		}
	}
}

// All callers hold the global image preparation permit. Published catalogs
// include sleeping campaigns, and removal must respect shared content hashes.
func (h *campaignHub) excludeAssets(assets map[string]bool, except string) {
	h.mu.Lock()
	refs := make([]*map[string]bool, 0, len(h.slots))
	for id, slot := range h.slots {
		if id != except {
			refs = append(refs, slot.assets.Load())
		}
	}
	h.mu.Unlock()
	for _, ref := range refs {
		for id := range assets {
			if (*ref)[strings.ToLower(id)] {
				delete(assets, id)
			}
		}
		if len(assets) == 0 {
			return
		}
	}
}

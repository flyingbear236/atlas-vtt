package server

import (
	"bytes"
	"context"
	"net/http"
	"strings"
)

// Only JSON and other bounded responses use this buffer. Streaming uploads,
// downloads and ZIP creation stay on the request goroutine.
type campaignResponse struct {
	bytes.Buffer
	header http.Header
	status int
	reason string
}

func newResponse(w http.ResponseWriter) *campaignResponse {
	return &campaignResponse{header: w.Header().Clone()}
}
func (b *campaignResponse) Header() http.Header { return b.header }
func (b *campaignResponse) WriteHeader(code int) {
	if b.status == 0 {
		b.status = code
	}
}
func (b *campaignResponse) deliver(w http.ResponseWriter) {
	if d, ok := w.(*diagnosticHTTPWriter); ok {
		d.failureReason = b.reason
	}
	for k, v := range b.header {
		w.Header()[k] = v
	}
	if b.status != 0 {
		w.WriteHeader(b.status)
	}
	if b.Len() != 0 {
		_, _ = w.Write(b.Bytes())
	}
}

func (s *Server) campaignHTTP(w http.ResponseWriter, r *http.Request, fn func(http.ResponseWriter)) {
	out := newResponse(w)
	execute := func() {
		if s.stopping || r.Context().Err() != nil {
			http.Error(out, "campaign unavailable", 503)
			return
		}
		fn(out)
	}
	if s.actor == nil {
		s.owned(execute)
	} else {
		size := r.ContentLength
		if size < 0 {
			size = actorQueueBytes - 1024
		}
		// A streamed multipart upload retains only its prepared metadata.
		if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/") || r.URL.Path == "/api/upload" || r.URL.Path == "/api/definitions/ruleset/media/upload" {
			size = min(size, 1<<20)
		}
		if err := s.actor.call(size+1024, execute); err != nil {
			http.Error(w, "campaign busy", 503)
			return
		}
	}
	out.deliver(w)
}

// A rejected command never reaches the handler's normal rollback paths.
// The uploader still holds the shared image permit here.
func (s *Server) preparedHTTP(w http.ResponseWriter, r *http.Request, assetID string, fn func(http.ResponseWriter)) {
	ran := false
	s.campaignHTTP(w, r, func(out http.ResponseWriter) { ran = true; fn(out) })
	if !ran {
		s.owned(func() { s.discardPreparedAssetLocked(assetID) })
	}
}

// The request lease spans external file work too. A result always returns
// to this exact actor, even if the campaign was deleted in the meantime.
func (s *Server) routeCampaign(handler func(*Server, http.ResponseWriter, *http.Request)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.hub == nil {
			handler(s, w, r)
			return
		}
		cid := r.URL.Query().Get("session")
		access := s.hub.accessServer()
		head := s.hub.accessHead(cid)
		_, member := access.authorizeSession(r, head)
		admin := r.URL.Path == "/api/lobby/appearance" && head != nil && access.lobbyAdmin(r)
		if member == nil && !admin {
			http.Error(w, "campaign unavailable", 403)
			return
		}
		a, err := s.hub.acquire(cid)
		if err == errUnknownCampaign {
			http.Error(w, "campaign unavailable", 403)
			return
		}
		if err != nil {
			s.noteLoadError(err)
			http.Error(w, "campaign unavailable", 503)
			return
		}
		defer a.release()
		if r.Method == http.MethodPost || r.URL.Path == "/api/definitions/package/export" {
			ctx, cancel := context.WithCancel(r.Context())
			stop := context.AfterFunc(a.local.jobContext, cancel)
			defer stop()
			defer cancel()
			r = r.WithContext(ctx)
		}
		handler(a.local, w, r)
	}
}

// Reject invalid credentials before waking an entire campaign. The final
// authority is always the fresh check inside the owner after queueing.
func (h *campaignHub) accessHead(cid string) *Session {
	h.mu.Lock()
	slot := h.slots[cid]
	h.mu.Unlock()
	if slot == nil {
		return nil
	}
	return slot.head.Load()
}

func (h *campaignHub) accessServer() *Server {
	return &Server{players: playerAuth{playerAuthData: *h.accounts.Load()}}
}

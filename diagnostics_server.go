package main

import (
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"
)

func diagnosticCommand(s string) string {
	if len(s) > 64 {
		return "unknown"
	}
	for _, c := range s {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z') {
			return "unknown"
		}
	}
	// Known operation families only; never log unknown client-supplied names.
	if sceneContentCommand(s) || characterCommandType(s) || definitionCommandType(s) {
		return s
	}
	switch s {
	case "sceneCreate", "sceneUpdate", "sceneDelete", "memberUpdate", "move", "final", "combatMove", "visionDirection", "visionDirectionPreview", "properties", "create", "delete", "roll", "actionExecute", "resourceOverlayConfigSet", "sync", "subscribe", "view", "playerPreview", "activeToken", "playerDetails", "characterWatch", "characterUnwatch", "characterHover", "objectHover", "actionTargets", "actionHistoryPage", "characterStatTrace":
		return s
	}
	return "unknown"
}
func (s *Server) diagnostic(level slog.Level, event string, args ...any) {
	s.diag.write(level, event, args...)
}

// A rejection's diagnostic reason is derived only from the error already
// projected for this peer. In particular action errors masked for players
// cannot acquire GM-only details through diagnostics. Never modify a shared
// outbound map: other peers' writer goroutines may already be encoding it.
func diagnosticWire(v any) any {
	switch m := v.(type) {
	case map[string]any:
		kind, _ := m["type"].(string)
		var reason string
		switch kind {
		case "ack", "actionTargets", "characterStatTrace":
			reason, _ = m["error"].(string)
		case "error", "fatal", "storageError", "saveError":
			reason, _ = m["message"].(string)
		case "job":
			if m["status"] != "processing" && m["status"] != "completed" {
				reason, _ = m["message"].(string)
			}
		}
		if reason == "" {
			return v
		}
		copy := make(map[string]any, len(m)+1)
		for k, value := range m {
			copy[k] = value
		}
		copy["diagnosticReason"] = diagnosticReason(reason)
		return copy
	case map[string]string:
		switch m["type"] {
		case "error", "fatal", "storageError", "saveError":
			if m["message"] != "" {
				copy := make(map[string]string, len(m)+1)
				for k, value := range m {
					copy[k] = value
				}
				copy["diagnosticReason"] = diagnosticReason(m["message"])
				return copy
			}
		}
	}
	return v
}
func wireDiagnosticReason(m map[string]any, message string) string {
	if reason, ok := m["diagnosticReason"].(string); ok {
		return reason
	}
	return diagnosticReason(message)
}
func (s *Server) diagnosticOutgoing(p *peer, v any) {
	if s.diag == nil {
		return
	}
	switch m := v.(type) {
	case map[string]any:
		switch m["type"] {
		case "ack":
			issue, _ := m["error"].(string)
			level := slog.LevelDebug
			if issue != "" {
				level = slog.LevelWarn
				if issue == movementBlockedIssue || issue == previewContextChangedIssue {
					level = slog.LevelInfo
				}
			}
			if !s.diag.enabled(level) {
				return
			}
			client, _ := m["client"].(string)
			s.diagnostic(level, "command.ack.queued", "campaign", p.session, "client", diagnosticID(client), "seq", m["seq"], "revision", m["revision"], "rejected", issue != "", "reason", wireDiagnosticReason(m, issue), "replayed", m["replayed"] == true)
		case "saveError":
			if !s.diag.enabled(slog.LevelError) {
				return
			}
			client, _ := m["client"].(string)
			msg, _ := m["message"].(string)
			s.diagnostic(slog.LevelError, "command.save_failed", "campaign", p.session, "client", diagnosticID(client), "seq", m["seq"], "reason", wireDiagnosticReason(m, msg))
		case "campaignSnapshot":
			if s.diag.enabled(slog.LevelDebug) {
				s.diagnostic(slog.LevelDebug, "campaign.snapshot.queued", "campaign", p.session, "revision", m["campaignRevision"], "scenes", diagnosticSceneCount(m["scenes"]))
			}
		case "snapshot":
			if s.diag.enabled(traceLevel) {
				s.diagnostic(traceLevel, "scene.snapshot.queued", "campaign", p.session, "scene", p.sceneID, "revision", m["revision"])
			}
		case "fatal", "storageError", "error", "actionTargets", "characterStatTrace":
			if m["errorCode"] == movementBlockedErrorCode {
				return
			}
			msg, _ := m["error"].(string)
			if msg == "" {
				msg, _ = m["message"].(string)
			}
			if msg == "" {
				return
			}
			level := slog.LevelWarn
			event := "protocol.rejected"
			if m["type"] == "fatal" || m["type"] == "storageError" {
				level = slog.LevelError
				event = "protocol.critical"
			}
			if !s.diag.enabled(level) {
				return
			}
			operation, _ := m["operation"].(string)
			if operation == "" {
				operation, _ = m["type"].(string)
			}
			s.diagnostic(level, event, "campaign", p.session, "scene", p.sceneID, "operation", diagnosticCommand(operation), "reason", wireDiagnosticReason(m, msg))
		case "job":
			msg, _ := m["message"].(string)
			status, _ := m["status"].(string)
			level := slog.LevelInfo
			if status == "failed" || status == "error" || status == "rejected" {
				level = slog.LevelWarn
			}
			if !s.diag.enabled(level) {
				return
			}
			switch status {
			case "processing", "completed", "failed", "rejected", "error":
			default:
				status = "other"
			}
			client, _ := m["client"].(string)
			s.diagnostic(level, "media.rotation_job", "campaign", p.session, "client", diagnosticID(client), "seq", m["seq"], "status", status, "reason", wireDiagnosticReason(m, msg))
		}
	case map[string]string:
		level := slog.LevelWarn
		event := "protocol.rejected"
		switch m["type"] {
		case "fatal", "storageError":
			level = slog.LevelError
			event = "protocol.critical"
		case "error":
		default:
			return
		}
		if !s.diag.enabled(level) {
			return
		}
		reason := m["diagnosticReason"]
		if reason == "" {
			reason = diagnosticReason(m["message"])
		}
		s.diagnostic(level, event, "campaign", p.session, "scene", p.sceneID, "kind", m["type"], "operation", diagnosticCommand(m["operation"]), "reason", reason)
	}
}

func diagnosticSceneCount(value any) int {
	if scenes, ok := value.([]SceneSummary); ok {
		return len(scenes)
	}
	return 0
}

// Non-asset API responses are observed at their first final status. Never
// inspect or buffer a response body; streaming asset reads bypass the wrapper.
type diagnosticHTTPWriter struct {
	http.ResponseWriter
	server        *Server
	request       *http.Request
	started       time.Time
	wrote         bool
	failureReason string
}

func (w *diagnosticHTTPWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
func (w *diagnosticHTTPWriter) observeStatus(code int) {
	if !w.wrote && code >= 200 {
		w.wrote = true
		if code >= 400 {
			reason := diagnosticReason(w.failureReason)
			if reason == "" {
				reason = "http_status_only"
			}
			// ASCII encoding works with proxies and avoids sending raw arbitrary error text.
			w.Header().Set("X-Atlas-Diagnostic-Reason", url.QueryEscape(reason))
			level := slog.LevelWarn
			if code >= 500 {
				level = slog.LevelError
			}
			if w.server.diag.enabled(level) {
				w.log(level, "http.request_failed", code, reason)
			}
		} else if w.request.Method != "GET" && w.request.Method != "HEAD" && w.server.diag.enabled(slog.LevelInfo) {
			w.log(slog.LevelInfo, "http.response", code, "")
		}
	}
}
func (w *diagnosticHTTPWriter) WriteHeader(code int) {
	w.observeStatus(code)
	w.ResponseWriter.WriteHeader(code)
}
func (w *diagnosticHTTPWriter) log(level slog.Level, event string, code int, reason string) {
	route := w.request.Pattern
	if route == "" {
		route = "unmatched"
	}
	w.server.diagnostic(level, event, "route", route, "status", code, "duration_ms", time.Since(w.started).Milliseconds(), "reason", reason)
}
func (w *diagnosticHTTPWriter) Write(b []byte) (int, error) {
	if !w.wrote {
		w.observeStatus(http.StatusOK)
	}
	return w.ResponseWriter.Write(b)
}
func (s *Server) diagnosticHTTP(w http.ResponseWriter, r *http.Request) http.ResponseWriter {
	if !strings.HasPrefix(r.URL.Path, "/api/") || strings.HasPrefix(r.URL.Path, "/api/asset/") {
		return w
	}
	// The safe error reason header is also used by clients when host logging is off.
	return &diagnosticHTTPWriter{ResponseWriter: w, server: s, request: r, started: time.Now()}
}

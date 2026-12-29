package server

import (
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"planar/internal/diagnostics"
	"planar/internal/raster"
)

// Only durable commands enter this observer. In particular no cursor, hover,
// viewport subscription, frame or realtime movement is instrumented here.
type diagnosticOperation struct {
	scene                                                                     string
	seq, sceneRev, campaignRev, registryRev, characterRev, rollRev, actionRev uint64
	priorTransform                                                            raster.Transform
	priorElement                                                              bool
	priorToken                                                                Token
	priorTokenExists                                                          bool
	started                                                                   time.Time
}

func diagnosticDefinitionID(value string) string {
	if len(value) > 80 {
		return ""
	}
	for _, c := range value {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-' || c == '.') {
			return ""
		}
	}
	return value
}

func (s *Server) beginDiagnosticOperation(ss *Session, p *peer, c Command) *diagnosticOperation {
	if ss == nil || p == nil || p.member == nil || c.Seq == 0 || commandPersistence(c.Type) == persistenceRealtime || !s.diag.Enabled(slog.LevelInfo) {
		return nil
	}
	scene := c.SceneID
	if scene == "" {
		scene = p.sceneID
	}
	d := &diagnosticOperation{scene: scene, seq: ss.Receipts[p.member.ID+":"+c.Client].Seq, sceneRev: sceneRevision(ss, scene), campaignRev: ss.CampaignRevision, registryRev: ss.RegistryRevision, characterRev: ss.CharacterRevision, rollRev: ss.RollRevision, actionRev: ss.ActionRevision, started: time.Now()}
	if s.diag.Enabled(slog.LevelDebug) {
		if sc := ss.Scenes[scene]; sc != nil {
			if c.Type == "elementTransform" {
				e, ok := sc.Elements[c.Element.ID]
				d.priorTransform = e.Transform
				d.priorElement = ok
			}
			if c.Type == "final" {
				d.priorToken, d.priorTokenExists = sc.Tokens[c.Token.ID]
			}
		}
	}
	return d
}

func (s *Server) finishDiagnosticOperation(ss *Session, p *peer, c Command, d *diagnosticOperation) {
	if d == nil {
		return
	}
	receipt := ss.Receipts[p.member.ID+":"+c.Client]
	sceneRev := sceneRevision(ss, d.scene)
	changed := sceneRev != d.sceneRev || ss.CampaignRevision != d.campaignRev || ss.RegistryRevision != d.registryRev || ss.CharacterRevision != d.characterRev || ss.RollRevision != d.rollRev || ss.ActionRevision != d.actionRev
	outcome := "unconfirmed"
	level := slog.LevelInfo
	switch {
	case receipt.Seq == c.Seq && receipt.Error != "":
		outcome = "rejected"
		if !isMovementGeometryIssue(receipt.Error) && receipt.Error != previewContextChangedIssue {
			level = slog.LevelWarn
		}
	case d.seq == c.Seq && receipt.Seq == c.Seq:
		outcome = "existing_receipt"
	case receipt.Seq == c.Seq:
		if changed {
			outcome = "success"
		} else {
			outcome = "no_revision_change"
		}
	case c.Type == "elementFixRotation":
		outcome = "deferred_or_unconfirmed"
	}
	// The final position/transform may already have been applied by a preview.
	// A receipt with unchanged revision must not be reported as a failed write.
	persistence := "immediate"
	if commandPersistence(c.Type) == persistenceCoalesced {
		persistence = "coalesced"
	}
	args := []any{"operation", diagnosticCommand(c.Type), "campaign", ss.ID, "scene", diagnostics.ID(d.scene), "client", diagnostics.ID(c.Client), "seq", c.Seq, "outcome", outcome, "persistence", persistence, "revision_before", d.sceneRev, "revision", sceneRev, "campaign_revision", ss.CampaignRevision, "registry_revision", ss.RegistryRevision, "character_revision", ss.CharacterRevision, "action_revision", ss.ActionRevision, "duration_ms", time.Since(d.started).Milliseconds()}
	if outcome == "rejected" {
		args = append(args, "reason", diagnostics.Reason(receipt.Error))
	}
	if c.Action != nil {
		args = append(args, "action", diagnosticDefinitionID(c.Action.ActionID), "actor", diagnostics.ID(c.Action.CharacterID))
	}
	if c.ItemID != "" {
		args = append(args, "item", diagnostics.ID(c.ItemID))
	}
	if c.DefinitionID != "" {
		args = append(args, "definition", diagnosticDefinitionID(c.DefinitionID))
	}
	if c.StatID != "" {
		args = append(args, "stat", diagnosticDefinitionID(c.StatID))
	}
	if c.FloorID != "" {
		args = append(args, "floor", diagnostics.ID(c.FloorID))
	}
	if c.CharacterID != "" {
		args = append(args, "character", diagnostics.ID(c.CharacterID))
	}
	if c.Element.ID != "" {
		args = append(args, "element", diagnostics.ID(c.Element.ID))
	}
	if c.Token.ID != "" {
		args = append(args, "token", diagnostics.ID(c.Token.ID))
	}
	if c.Transition.ID != "" {
		args = append(args, "transition", diagnostics.ID(c.Transition.ID))
	}
	if c.Floor.ID != "" {
		args = append(args, "floor", diagnostics.ID(c.Floor.ID))
	}
	if c.Layer.ID != "" {
		args = append(args, "layer", diagnostics.ID(c.Layer.ID))
	}
	s.diagnostic(level, "operation.completed", args...)
	if !s.diag.Enabled(slog.LevelDebug) {
		return
	}
	sc := ss.Scenes[d.scene]
	if sc == nil {
		return
	}
	switch c.Type {
	case "elementTransform":
		actual, exists := sc.Elements[c.Element.ID]
		s.diagnostic(slog.LevelDebug, "element.transform.result", "client", diagnostics.ID(c.Client), "seq", c.Seq, "element", diagnostics.ID(c.Element.ID), "outcome", outcome, "before_exists", d.priorElement, "before", d.priorTransform, "requested", c.Element.Transform, "actual_exists", exists, "actual", actual.Transform)
	case "final":
		actual, exists := sc.Tokens[c.Token.ID]
		s.diagnostic(slog.LevelDebug, "token.position.result", "client", diagnostics.ID(c.Client), "seq", c.Seq, "token", diagnostics.ID(c.Token.ID), "outcome", outcome, "before_exists", d.priorTokenExists, "before_x", d.priorToken.X, "before_y", d.priorToken.Y, "requested_x", c.Token.X, "requested_y", c.Token.Y, "actual_exists", exists, "actual_x", actual.X, "actual_y", actual.Y, "actual_floor", diagnostics.ID(actual.FloorID))
	case "transitionCreate", "transitionUpdate", "transitionDelete":
		actual, exists := sc.Transitions[c.Transition.ID]
		s.diagnostic(slog.LevelDebug, "transition.result", "client", diagnostics.ID(c.Client), "seq", c.Seq, "transition", diagnostics.ID(c.Transition.ID), "outcome", outcome, "requested_radius_a", c.Transition.EndpointA.Radius, "requested_radius_b", c.Transition.EndpointB.Radius, "actual_exists", exists, "actual_radius_a", actual.EndpointA.Radius, "actual_radius_b", actual.EndpointB.Radius)
	}
}

func diagnosticActionStage(value string) string {
	switch value {
	case "context", "roll", "plan":
		return value
	}
	for _, prefix := range []string{"outcomes", "apply", "message", "effect", "set", "add", "remove"} {
		if value == prefix || strings.HasPrefix(value, prefix+".") {
			return prefix
		}
	}
	return "consequences"
}

func (s *Server) diagnosticActionResult(c Command, result ActionExecutionResult, err error, elapsed time.Duration) {
	level := slog.LevelInfo
	if err != nil {
		level = slog.LevelWarn
	}
	if !s.diag.Enabled(level) {
		return
	}
	args := []any{"client", diagnostics.ID(c.Client), "seq", c.Seq, "scene", diagnostics.ID(c.SceneID), "action", diagnosticDefinitionID(result.ActionID), "actor", diagnostics.ID(result.Actor.CharacterID), "duration_ms", elapsed.Milliseconds(), "skipped", len(result.Skipped), "messages", len(result.Messages)}
	if result.Target != nil {
		args = append(args, "target_character", diagnostics.ID(result.Target.CharacterID), "target_element", diagnostics.ID(result.Target.ElementID))
	}
	if err != nil {
		stage := result.diagnosticStage
		if stage == "" {
			stage = "context"
		}
		if len(result.Errors) > 0 && result.Errors[0].Operation != "context" {
			stage = diagnosticActionStage(result.Errors[0].Operation)
		}
		args = append(args, "stage", stage, "reason", diagnostics.Reason(err.Error()), "error_type", fmt.Sprintf("%T", err))
		s.diagnostic(level, "action.evaluation_failed", args...)
	} else {
		changes := 0
		if result.Plan != nil {
			changes = len(result.Plan.Changes)
		}
		args = append(args, "changes", changes, "has_roll", result.Roll != nil)
		if len(result.Outcomes) > 0 {
			args = append(args, "outcome_count", len(result.Outcomes))
		}
		if tr := result.Trace; tr != nil {
			args = append(args, "steps", len(tr.Steps), "effects", len(tr.Effects), "reads", len(tr.Reads), "trace_truncated", tr.Truncated)
		}
		s.diagnostic(level, "action.evaluated", args...)
	}
	// Reuse existing trace. Do not retain, copy or recompute any private formulas
	// or values. The GM can explicitly export the projected full trace in the UI.
	if !s.diag.Enabled(diagnostics.TraceLevel) || result.Trace == nil {
		return
	}
	for i, step := range result.Trace.Steps {
		if i >= 32 {
			break
		}
		s.diagnostic(diagnostics.TraceLevel, "action.step", "client", diagnostics.ID(c.Client), "seq", c.Seq, "index", i, "kind", diagnosticDefinitionID(step.Kind), "inputs", len(step.Inputs), "checks", len(step.Checks), "dice_groups", len(step.Dice))
	}
	for i, skip := range result.Skipped {
		if i >= 16 {
			break
		}
		s.diagnostic(diagnostics.TraceLevel, "action.operation_skipped", "client", diagnostics.ID(c.Client), "seq", c.Seq, "stage", diagnosticActionStage(skip.Operation), "reason", diagnostics.Reason(skip.Message))
	}
}

func (s *Server) diagnosticActionRejection(c Command, reason string) {
	if !s.diag.Enabled(slog.LevelWarn) {
		return
	}
	action, actor := "", ""
	if c.Action != nil {
		action, actor = diagnosticDefinitionID(c.Action.ActionID), diagnostics.ID(c.Action.CharacterID)
	}
	s.diagnostic(slog.LevelWarn, "action.validation_failed", "client", diagnostics.ID(c.Client), "seq", c.Seq, "scene", diagnostics.ID(c.SceneID), "action", action, "actor", actor, "reason", reason)
}

func (s *Server) diagnosticProjectionFailure(event string, ss *Session, character string, err error) {
	if !s.diag.Enabled(slog.LevelWarn) {
		return
	}
	s.diagnostic(slog.LevelWarn, event, "campaign", ss.ID, "character", diagnostics.ID(character), "reason", diagnostics.Reason(err.Error()), "registry_revision", ss.RegistryRevision)
}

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
	s.diag.Write(level, event, args...)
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
		copy["diagnosticReason"] = diagnostics.Reason(reason)
		return copy
	case map[string]string:
		switch m["type"] {
		case "error", "fatal", "storageError", "saveError":
			if m["message"] != "" {
				copy := make(map[string]string, len(m)+1)
				for k, value := range m {
					copy[k] = value
				}
				copy["diagnosticReason"] = diagnostics.Reason(m["message"])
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
	return diagnostics.Reason(message)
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
				if isMovementGeometryIssue(issue) || issue == previewContextChangedIssue {
					level = slog.LevelInfo
				}
			}
			if !s.diag.Enabled(level) {
				return
			}
			client, _ := m["client"].(string)
			s.diagnostic(level, "command.ack.queued", "campaign", p.session, "client", diagnostics.ID(client), "seq", m["seq"], "revision", m["revision"], "rejected", issue != "", "reason", wireDiagnosticReason(m, issue), "replayed", m["replayed"] == true)
		case "saveError":
			if !s.diag.Enabled(slog.LevelError) {
				return
			}
			client, _ := m["client"].(string)
			msg, _ := m["message"].(string)
			s.diagnostic(slog.LevelError, "command.save_failed", "campaign", p.session, "client", diagnostics.ID(client), "seq", m["seq"], "reason", wireDiagnosticReason(m, msg))
		case "campaignSnapshot":
			if s.diag.Enabled(slog.LevelDebug) {
				s.diagnostic(slog.LevelDebug, "campaign.snapshot.queued", "campaign", p.session, "revision", m["campaignRevision"], "scenes", diagnosticSceneCount(m["scenes"]))
			}
		case "snapshot":
			if s.diag.Enabled(diagnostics.TraceLevel) {
				s.diagnostic(diagnostics.TraceLevel, "scene.snapshot.queued", "campaign", p.session, "scene", p.sceneID, "revision", m["revision"])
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
			if !s.diag.Enabled(level) {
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
			if !s.diag.Enabled(level) {
				return
			}
			switch status {
			case "processing", "completed", "failed", "rejected", "error":
			default:
				status = "other"
			}
			client, _ := m["client"].(string)
			s.diagnostic(level, "media.rotation_job", "campaign", p.session, "client", diagnostics.ID(client), "seq", m["seq"], "status", status, "reason", wireDiagnosticReason(m, msg))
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
		if !s.diag.Enabled(level) {
			return
		}
		reason := m["diagnosticReason"]
		if reason == "" {
			reason = diagnostics.Reason(m["message"])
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
			reason := diagnostics.Reason(w.failureReason)
			if reason == "" {
				reason = "http_status_only"
			}
			// ASCII encoding works with proxies and avoids sending raw arbitrary error text.
			w.Header().Set("X-Atlas-Diagnostic-Reason", url.QueryEscape(reason))
			level := slog.LevelWarn
			if code >= 500 {
				level = slog.LevelError
			}
			if w.server.diag.Enabled(level) {
				w.log(level, "http.request_failed", code, reason)
			}
		} else if w.request.Method != "GET" && w.request.Method != "HEAD" && w.server.diag.Enabled(slog.LevelInfo) {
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

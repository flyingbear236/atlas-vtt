package main

import (
	"fmt"
	"log/slog"
	"strings"
	"time"
)

// Only durable commands enter this observer. In particular no cursor, hover,
// viewport subscription, frame or realtime movement is instrumented here.
type diagnosticOperation struct {
	scene                                                                     string
	seq, sceneRev, campaignRev, registryRev, characterRev, rollRev, actionRev uint64
	priorTransform                                                            Transform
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
	if ss == nil || p == nil || p.member == nil || c.Seq == 0 || commandPersistence(c.Type) == persistenceRealtime || !s.diag.enabled(slog.LevelInfo) {
		return nil
	}
	scene := c.SceneID
	if scene == "" {
		scene = p.sceneID
	}
	d := &diagnosticOperation{scene: scene, seq: ss.Receipts[p.member.ID+":"+c.Client].Seq, sceneRev: sceneRevision(ss, scene), campaignRev: ss.CampaignRevision, registryRev: ss.RegistryRevision, characterRev: ss.CharacterRevision, rollRev: ss.RollRevision, actionRev: ss.ActionRevision, started: time.Now()}
	if s.diag.enabled(slog.LevelDebug) {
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
		if receipt.Error != movementBlockedIssue && receipt.Error != previewContextChangedIssue {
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
	args := []any{"operation", diagnosticCommand(c.Type), "campaign", ss.ID, "scene", diagnosticID(d.scene), "client", diagnosticID(c.Client), "seq", c.Seq, "outcome", outcome, "persistence", persistence, "revision_before", d.sceneRev, "revision", sceneRev, "campaign_revision", ss.CampaignRevision, "registry_revision", ss.RegistryRevision, "character_revision", ss.CharacterRevision, "action_revision", ss.ActionRevision, "duration_ms", time.Since(d.started).Milliseconds()}
	if outcome == "rejected" {
		args = append(args, "reason", diagnosticReason(receipt.Error))
	}
	if c.Action != nil {
		args = append(args, "action", diagnosticDefinitionID(c.Action.ActionID), "actor", diagnosticID(c.Action.CharacterID))
	}
	if c.ItemID != "" {
		args = append(args, "item", diagnosticID(c.ItemID))
	}
	if c.DefinitionID != "" {
		args = append(args, "definition", diagnosticDefinitionID(c.DefinitionID))
	}
	if c.StatID != "" {
		args = append(args, "stat", diagnosticDefinitionID(c.StatID))
	}
	if c.FloorID != "" {
		args = append(args, "floor", diagnosticID(c.FloorID))
	}
	if c.CharacterID != "" {
		args = append(args, "character", diagnosticID(c.CharacterID))
	}
	if c.Element.ID != "" {
		args = append(args, "element", diagnosticID(c.Element.ID))
	}
	if c.Token.ID != "" {
		args = append(args, "token", diagnosticID(c.Token.ID))
	}
	if c.Transition.ID != "" {
		args = append(args, "transition", diagnosticID(c.Transition.ID))
	}
	if c.Floor.ID != "" {
		args = append(args, "floor", diagnosticID(c.Floor.ID))
	}
	if c.Layer.ID != "" {
		args = append(args, "layer", diagnosticID(c.Layer.ID))
	}
	s.diagnostic(level, "operation.completed", args...)
	if !s.diag.enabled(slog.LevelDebug) {
		return
	}
	sc := ss.Scenes[d.scene]
	if sc == nil {
		return
	}
	switch c.Type {
	case "elementTransform":
		actual, exists := sc.Elements[c.Element.ID]
		s.diagnostic(slog.LevelDebug, "element.transform.result", "client", diagnosticID(c.Client), "seq", c.Seq, "element", diagnosticID(c.Element.ID), "outcome", outcome, "before_exists", d.priorElement, "before", d.priorTransform, "requested", c.Element.Transform, "actual_exists", exists, "actual", actual.Transform)
	case "final":
		actual, exists := sc.Tokens[c.Token.ID]
		s.diagnostic(slog.LevelDebug, "token.position.result", "client", diagnosticID(c.Client), "seq", c.Seq, "token", diagnosticID(c.Token.ID), "outcome", outcome, "before_exists", d.priorTokenExists, "before_x", d.priorToken.X, "before_y", d.priorToken.Y, "requested_x", c.Token.X, "requested_y", c.Token.Y, "actual_exists", exists, "actual_x", actual.X, "actual_y", actual.Y, "actual_floor", diagnosticID(actual.FloorID))
	case "transitionCreate", "transitionUpdate", "transitionDelete":
		actual, exists := sc.Transitions[c.Transition.ID]
		s.diagnostic(slog.LevelDebug, "transition.result", "client", diagnosticID(c.Client), "seq", c.Seq, "transition", diagnosticID(c.Transition.ID), "outcome", outcome, "requested_radius_a", c.Transition.EndpointA.Radius, "requested_radius_b", c.Transition.EndpointB.Radius, "actual_exists", exists, "actual_radius_a", actual.EndpointA.Radius, "actual_radius_b", actual.EndpointB.Radius)
	}
}

func diagnosticActionStage(value string) string {
	switch value {
	case "context", "roll", "success", "plan":
		return value
	}
	for _, prefix := range []string{"on.success", "on.fail", "apply", "message", "effect", "set", "add", "remove"} {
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
	if !s.diag.enabled(level) {
		return
	}
	args := []any{"client", diagnosticID(c.Client), "seq", c.Seq, "scene", diagnosticID(c.SceneID), "action", diagnosticDefinitionID(result.ActionID), "actor", diagnosticID(result.Actor.CharacterID), "duration_ms", elapsed.Milliseconds(), "skipped", len(result.Skipped), "messages", len(result.Messages)}
	if result.Target != nil {
		args = append(args, "target_character", diagnosticID(result.Target.CharacterID), "target_element", diagnosticID(result.Target.ElementID))
	}
	if err != nil {
		stage := result.diagnosticStage
		if stage == "" {
			stage = "context"
		}
		if len(result.Errors) > 0 && result.Errors[0].Operation != "context" {
			stage = diagnosticActionStage(result.Errors[0].Operation)
		}
		args = append(args, "stage", stage, "reason", diagnosticReason(err.Error()), "error_type", fmt.Sprintf("%T", err))
		s.diagnostic(level, "action.evaluation_failed", args...)
	} else {
		changes := 0
		if result.Plan != nil {
			changes = len(result.Plan.Changes)
		}
		args = append(args, "changes", changes, "has_roll", result.Roll != nil)
		if result.Success != nil {
			args = append(args, "branch", *result.Success)
		}
		if tr := result.Trace; tr != nil {
			args = append(args, "steps", len(tr.Steps), "effects", len(tr.Effects), "reads", len(tr.Reads), "trace_truncated", tr.Truncated)
		}
		s.diagnostic(level, "action.evaluated", args...)
	}
	// Reuse existing trace. Do not retain, copy or recompute any private formulas
	// or values. The GM can explicitly export the projected full trace in the UI.
	if !s.diag.enabled(traceLevel) || result.Trace == nil {
		return
	}
	for i, step := range result.Trace.Steps {
		if i >= 32 {
			break
		}
		s.diagnostic(traceLevel, "action.step", "client", diagnosticID(c.Client), "seq", c.Seq, "index", i, "kind", diagnosticDefinitionID(step.Kind), "inputs", len(step.Inputs), "checks", len(step.Checks), "dice_groups", len(step.Dice))
	}
	for i, skip := range result.Skipped {
		if i >= 16 {
			break
		}
		s.diagnostic(traceLevel, "action.operation_skipped", "client", diagnosticID(c.Client), "seq", c.Seq, "stage", diagnosticActionStage(skip.Operation), "reason", diagnosticReason(skip.Message))
	}
}

func (s *Server) diagnosticActionRejection(c Command, reason string) {
	if !s.diag.enabled(slog.LevelWarn) {
		return
	}
	action, actor := "", ""
	if c.Action != nil {
		action, actor = diagnosticDefinitionID(c.Action.ActionID), diagnosticID(c.Action.CharacterID)
	}
	s.diagnostic(slog.LevelWarn, "action.validation_failed", "client", diagnosticID(c.Client), "seq", c.Seq, "scene", diagnosticID(c.SceneID), "action", action, "actor", actor, "reason", reason)
}
func (s *Server) diagnosticProjectionFailure(event string, ss *Session, character string, err error) {
	if !s.diag.enabled(slog.LevelWarn) {
		return
	}
	s.diagnostic(slog.LevelWarn, event, "campaign", ss.ID, "character", diagnosticID(character), "reason", diagnosticReason(err.Error()), "registry_revision", ss.RegistryRevision)
}

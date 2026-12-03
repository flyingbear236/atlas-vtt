package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Only identifiers of server-side instances cross the command boundary.
type actionCommandWire struct {
	ActionGeneration uint64                  `json:"actionGeneration,omitempty"`
	Type             string                  `json:"type"`
	Client           string                  `json:"client"`
	Seq              uint64                  `json:"seq"`
	SceneID          string                  `json:"sceneId,omitempty"`
	Action           *ActionExecutionRequest `json:"action"`
}

// Action journal records and receipts are server-only. Project them for the
// subscriber both on live delivery and on replay after permissions change.
type actionJournalEntry struct {
	ActionEvent
	Details        json.RawMessage       `json:"details"`
	Stream         string                `json:"stream"`
	Seq            uint64                `json:"seq"`
	Digest         string                `json:"digest"`
	Target         *ActionInstanceRef    `json:"target,omitempty"`
	SpatialArea    bool                  `json:"spatialArea,omitempty"`
	GMOnly         bool                  `json:"gmOnly,omitempty"`
	MessageAccess  []actionMessageAccess `json:"messageAccess,omitempty"`
	ObjectResponse *ObjectMessage        `json:"objectResponse,omitempty"`
}

type ActionEvent struct {
	UserID        string               `json:"userId"`
	AuthorName    string               `json:"authorName"`
	CharacterName string               `json:"characterName"`
	ActionName    string               `json:"actionName"`
	ExecutionID   string               `json:"executionId"`
	SceneID       string               `json:"sceneId"`
	CharacterID   string               `json:"characterId"`
	ActionID      string               `json:"actionId"`
	Revision      uint64               `json:"actionRevision"`
	Timestamp     time.Time            `json:"timestamp"`
	Roll          *ActionExecutionRoll `json:"roll,omitempty"`
	RollTotalText string               `json:"rollTotalText,omitempty"`
	Success       *bool                `json:"success,omitempty"`
	Messages      []string             `json:"messages,omitempty"`
	ObjectText    string               `json:"objectText,omitempty"`
	Trace         *ActionTrace         `json:"trace,omitempty"`
}

type actionMessageAccess struct {
	Actor  bool `json:"actor,omitempty"`
	Target bool `json:"target,omitempty"`
}

func messageAccess(result ActionExecutionResult) []actionMessageAccess {
	var access []actionMessageAccess
	for _, message := range result.messageTemplates {
		var permission actionMessageAccess
		for _, part := range message.parts {
			if part.ref == nil {
				continue
			}
			switch part.ref.path[0] {
			case "roll": // The action's announced roll.
			case "target", "action":
				permission.Target = true
			case "var":
				permission.Actor = true
				permission.Target = result.Target != nil
			default:
				permission.Actor = true
			}
		}
		access = append(access, permission)
	}
	return access
}

func peerCanReadTrace(p *peer) bool {
	return !p.playerPreview && memberIsGM(p.member)
}

type actionAudience struct {
	session *Session
	peer    *peer
	scene   *Scene
	floors  map[string]float64
}

func audienceForAction(session *Session, p *peer) actionAudience {
	a := actionAudience{session: session, peer: p, scene: session.Scenes[p.sceneID]}
	if a.scene != nil && peerUsesPlayerProjection(p) {
		a.floors = visibleFloorSet(a.scene, currentFloorForPeer(p, a.scene))
	}
	return a
}

func (a actionAudience) seesCharacter(characterID string, control bool) bool {
	if !sceneVisible(a.scene, a.peer.member) || a.peer.playerPreview && !a.scene.Published {
		return false
	}
	for ref := range a.session.characterReferences[characterID] {
		if ref.SceneID != a.scene.ID {
			continue
		}
		t, ok := a.scene.Tokens[ref.TokenID]
		if !ok || t.CharacterInstanceID != characterID || !tokenVisibleToPeer(a.peer, t) {
			continue
		}
		if a.floors != nil {
			if _, ok := a.floors[tokenFloorID(a.scene, t)]; !ok {
				continue
			}
		}
		if !control || !a.peer.playerPreview && memberCanControlToken(a.peer.member, t) {
			return true
		}
	}
	return false
}

func (a actionAudience) project(e *actionJournalEntry) (ActionEvent, bool) {
	if a.scene == nil || e.SceneID != a.scene.ID {
		return ActionEvent{}, false
	}
	out := e.ActionEvent
	if !peerCanReadTrace(a.peer) {
		out.Trace = nil
	}
	if out.Roll != nil {
		out.RollTotalText = strconv.FormatInt(out.Roll.Total, 10)
	}
	if !peerUsesPlayerProjection(a.peer) {
		if e.ObjectResponse != nil && e.UserID == a.peer.member.ID && e.ObjectResponse.Text != "" {
			out.ObjectText = e.ObjectResponse.Text
		}
		return out, true
	}
	if e.GMOnly || !a.seesCharacter(e.CharacterID, false) || e.Target != nil && !a.seesHistoricalTarget(*e.Target) && !(e.Target.ElementID != "" && e.UserID == a.peer.member.ID) {
		return ActionEvent{}, false
	}
	// Rendered ruleset messages are public results of an action visible to
	// this peer. Ownership restricts character details, not the announcement.
	// Keep MessageAccess in stored entries for journal format compatibility.
	if e.ObjectResponse != nil && e.UserID == a.peer.member.ID && e.ObjectResponse.Text != "" {
		out.ObjectText = e.ObjectResponse.Text
	}
	return out, true
}

// The first page and subsequent pages are bounded independently of the
// retained history. Re-check visibility on every request so a player cannot
// recover actions that have since become inaccessible.
const actionHistoryPageSize = 100

func actionHistoryPageForPeer(session *Session, p *peer, beforeRevision uint64) ([]ActionEvent, bool) {
	out := make([]ActionEvent, 0, actionHistoryPageSize)
	a := audienceForAction(session, p)
	hasMore := false
	for i := len(session.ActionHistory) - 1; i >= 0; i-- {
		entry := &session.ActionHistory[i]
		if beforeRevision != 0 && entry.Revision >= beforeRevision {
			continue
		}
		if event, ok := a.project(entry); ok {
			if len(out) == actionHistoryPageSize {
				hasMore = true
				break
			}
			out = append(out, event)
		}
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out, hasMore
}

// Executor replacements are detached, validated drafts. Keep the original
// instance values until the atomic session rename succeeds.
type actionCommit struct {
	entry           actionJournalEntry
	plan            *ActionChangePlan
	previous        map[string]CharacterInstance
	changed         map[string]bool
	previousHistory []actionJournalEntry
	previousAreas   []AreaEffect
}

// Bound both retained history and the last result retained for each command stream.
const maxActionOutputBytes = 32 << 10

type actionDetails struct {
	Operations []ActionOperation      `json:"operations,omitempty"`
	Source     *ActionInstanceRef     `json:"source,omitempty"`
	Target     *ActionInstanceRef     `json:"target,omitempty"`
	Changes    []ActionChange         `json:"changes,omitempty"`
	Variables  map[string]any         `json:"variables,omitempty"`
	Skipped    []ActionExecutionIssue `json:"skipped,omitempty"`
}

func (s *Server) prepareAction(session *Session, p *peer, c Command, stream, digest string) (*actionCommit, error) {
	if c.invalidActionDigest != "" || c.Action == nil || c.SceneID != p.sceneID || p.playerPreview {
		s.diagnosticActionRejection(c, "invalid action command")
		return nil, errors.New("invalid action command")
	}

	req := *c.Action
	a := audienceForAction(session, p)
	if !a.seesCharacter(req.CharacterID, true) || req.Target != nil && !a.seesActionTarget(*req.Target) {
		s.diagnosticActionRejection(c, "actor or target unavailable")
		return nil, errors.New("actor or target unavailable")
	}
	if err := a.validateSpatialRequest(req); err != nil {
		return nil, err
	}
	var started time.Time
	if s.diag.enabled(slog.LevelWarn) {
		started = time.Now()
	}
	result, err := ExecuteRulesetAction(session, p.sceneID, p.member, req, s.rollService.rng)
	if !started.IsZero() {
		s.diagnosticActionResult(c, result, err, time.Since(started))
	}
	if err != nil {
		if !memberIsGM(p.member) {
			if reason := publicBudgetError(err); reason != nil {
				return nil, reason
			}
			if result.Errors != nil && result.Errors[0].Operation == "spatial" {
				return nil, errors.New("Цель недоступна, вне дальности или масштаб не задан")
			}
			return nil, errors.New("action unavailable or calculation failed")
		}
		return nil, err
	}
	if plan := result.Plan; plan != nil {
		if plan.SessionID != session.ID || plan.SceneID != a.scene.ID || plan.SceneRevision != a.scene.Revision || plan.CampaignRevision != session.CampaignRevision || plan.RegistryRevision != session.RegistryRevision || plan.CharacterRevision != session.CharacterRevision {
			s.diagnosticActionRejection(c, "stale action plan")
			return nil, errors.New("stale action plan")
		}
		for _, op := range plan.Operations {
			ok := a.seesCharacter(op.Instance.CharacterID, true)
			if op.Kind == "areaGrant" || op.Kind == "areaApply" {
				ok = true
				if tick := session.Ruleset.Registry.mechanics.effects[op.EffectID].periodic; tick != nil && !memberIsGM(p.member) {
					ok = areaPlayerWriteAllowed(session, tick)
				}
			}
			if op.Kind == "grant" {
				if result.Target != nil && op.Instance == *result.Target {
					ok = a.seesCharacter(op.Instance.CharacterID, false)
				}
				if tick := session.Ruleset.Registry.mechanics.effects[op.EffectID].periodic; tick != nil {
					ok = ok && canApplyActionChange(a, &op.Instance, ActionChange{Instance: op.Instance, Field: rulesetPath(tick.path[1:])})
				}
			}
			if !ok {
				return nil, errors.New("action operation denied")
			}
		}
		for _, area := range slices.Concat(plan.areas, plan.areaBursts) {
			if tick := session.Ruleset.Registry.mechanics.effects[area.EffectID].periodic; tick != nil && !memberIsGM(p.member) && !areaPlayerWriteAllowed(session, tick) {
				return nil, errors.New("area operation denied")
			}
		}
		for i, change := range plan.Changes {
			if plan.areaWrites[i] {
				continue
			} // authorized via areaApply above
			if !canApplyActionChange(a, result.Target, change) {
				s.diagnosticActionRejection(c, "action write denied")
				return nil, errors.New("action write denied")
			}
		}
	}
	details := actionDetails{Source: result.Source, Target: result.Target, Variables: result.Variables, Skipped: result.Skipped}
	if result.Plan != nil {
		details.Operations = result.Plan.Operations
		details.Changes = result.Plan.Changes
		if result.Trace != nil {
			result.Trace.Changes = append([]ActionChange(nil), result.Plan.Changes...)
		}
	}
	if result.Trace != nil {
		result.Trace.Variables = result.Variables
	}
	// Keep the exact JSON scalars (including int64 variables) across restart,
	// without retaining the executor's character drafts in memory.
	encoded, err := json.Marshal(details)
	if err != nil {
		return nil, err
	}
	size := len(encoded)
	for _, message := range result.Messages {
		size += len(message)
	}
	if size > maxActionOutputBytes {
		s.diagnosticActionRejection(c, "action output exceeds journal limit")
		return nil, errors.New("action output exceeds journal limit")
	}
	// Diagnostic data never makes an otherwise-valid action fail to execute.
	// Bound per-entry memory and persisted history independently of game output.
	if result.Trace != nil {
		for {
			raw, err := json.Marshal(result.Trace)
			if err != nil {
				return nil, err
			}
			if len(raw) <= 16<<10 {
				break
			}
			result.Trace.Truncated = true
			switch {
			case len(result.Trace.Variables) > 0:
				result.Trace.Variables = nil
			case len(result.Trace.Reads) > 0:
				result.Trace.Reads = result.Trace.Reads[:len(result.Trace.Reads)/2]
			case len(result.Trace.Changes) > 0:
				result.Trace.Changes = result.Trace.Changes[:len(result.Trace.Changes)-1]
			case len(result.Trace.Skipped) > 0:
				result.Trace.Skipped = result.Trace.Skipped[:len(result.Trace.Skipped)-1]
			case len(result.Trace.Effects) > 0:
				result.Trace.Effects = result.Trace.Effects[:len(result.Trace.Effects)-1]
			case len(result.Trace.Steps) > 0:
				// Preserve a prefix of actual execution and the public result.
				result.Trace.Steps = result.Trace.Steps[:len(result.Trace.Steps)*3/4]
			default:
				result.Trace = nil
			}
			if result.Trace == nil {
				break
			}
		}
	}
	entry := actionJournalEntry{ActionEvent: ActionEvent{
		ExecutionID: id(), SceneID: p.sceneID, CharacterID: req.CharacterID, ActionID: req.ActionID, Timestamp: s.rollService.now().UTC(),
		UserID: p.member.ID, AuthorName: p.member.Name, CharacterName: session.CharacterInstances[req.CharacterID].Name, ActionName: session.Ruleset.Registry.Actions[req.ActionID].Name,
		Revision: session.ActionRevision + 1, Roll: result.Roll, Success: result.Success, Messages: result.Messages, Trace: result.Trace,
	}, Details: encoded, Stream: stream, Seq: c.Seq, Digest: digest, Target: result.Target, MessageAccess: messageAccess(result)}
	entry.SpatialArea = session.Ruleset.actionPlans[req.ActionID].selector == "select(point)"
	player := &Member{}
	entry.GMOnly = !a.scene.Published || !actionCharacterVisible(session, a.scene, player, req.CharacterID) || result.Target != nil && result.Target.ElementID == "" && !actionCharacterVisible(session, a.scene, player, result.Target.CharacterID)
	if result.Target != nil && result.Target.ElementID != "" {
		e := a.scene.Elements[result.Target.ElementID]
		response := objectReaction(e, req.ActionID, result.Success)
		entry.ObjectResponse = &response
	}
	return &actionCommit{entry: entry, plan: result.Plan}, nil
}

func canApplyActionChange(a actionAudience, target *ActionInstanceRef, change ActionChange) bool {
	if memberIsGM(a.peer.member) {
		return true
	}
	path, err := parseRulesetPath(change.Field)
	if err != nil {
		return false
	}
	if change.Instance.ItemID == "" && len(path) >= 3 && path[0] == "stat" {
		stat := a.session.Ruleset.Registry.Stats[rulesetPath(path[1:len(path)-1])]
		if stat.IsResource() {
			// Direct changes of resource initial values require GM privileges.
			if path[len(path)-1] == "base" {
				return false
			}
			if path[len(path)-1] == "current" && target != nil && change.Instance == *target {
				return a.seesCharacter(target.CharacterID, false)
			}
		}
	}
	return a.seesCharacter(change.Instance.CharacterID, true)
}

func (m *actionCommit) apply(session *Session) {
	if m.plan != nil {
		if len(m.plan.areas) > 0 {
			session.areaModifiersDirty = true
			scene := session.Scenes[m.plan.SceneID]
			m.previousAreas = scene.Areas
			scene.Areas = append(slices.Clone(scene.Areas), m.plan.areas...)
			for i := range scene.Areas {
				if scene.Areas[i].anchor.IsZero() {
					scene.Areas[i].anchor = time.Now()
				}
			}
		}
		m.previous = make(map[string]CharacterInstance, len(m.plan.replacements))
		m.changed = make(map[string]bool, len(m.plan.replacements))
		for id, draft := range m.plan.replacements {
			m.previous[id] = session.CharacterInstances[id]
			session.CharacterInstances[id] = draft
			session.trackTimedCharacter(id, time.Now())
			m.changed[id] = false
		}
		session.CharacterRevision++
	}
	if m.entry.Roll != nil {
		session.RollRevision++
	}
	m.previousHistory = session.ActionHistory
	if len(session.ActionHistory) == MaxRollHistory {
		session.ActionHistory = slices.Clone(session.ActionHistory[1:])
	}
	session.ActionHistory = append(session.ActionHistory, m.entry)
	session.ActionRevision++

}

func (m *actionCommit) rollback(session *Session) {
	for id, original := range m.previous {
		session.CharacterInstances[id] = original
		session.trackTimedCharacter(id, time.Now())
	}
	if m.plan != nil {
		if len(m.plan.areas) > 0 {
			session.Scenes[m.plan.SceneID].Areas = m.previousAreas
		}
		session.CharacterRevision--
	}
	session.ActionHistory = m.previousHistory
	session.ActionRevision--

}

func (s *Server) publishAction(session *Session, m *actionCommit) {
	if m.plan != nil && len(m.plan.areas) > 0 {
		s.publishAreaState(session, session.Scenes[m.plan.SceneID])
	}
	var presentationPeers []*peer
	for p := range s.peers {
		if p.session != session.ID || p.sceneID != m.entry.SceneID {
			continue
		}
		event, ok := audienceForAction(session, p).project(&m.entry)
		if !ok {
			continue
		}
		presentationPeers = append(presentationPeers, p)
		if m.plan != nil && len(m.plan.areaBursts) > 0 {
			scene := session.Scenes[m.plan.SceneID]
			if scene != nil {
				for _, a := range m.plan.areaBursts {
					if peerUsesPlayerProjection(p) && (!a.Visible || a.FloorID != currentFloorForPeer(p, scene)) {
						continue
					}
					if peerUsesPlayerProjection(p) && p.region != nil {
						r := a.radiusWorld(scene)
						if a.Center.X+r < p.region.Left || a.Center.X-r > p.region.Right || a.Center.Y+r < p.region.Top || a.Center.Y-r > p.region.Bottom {
							continue
						}
					}
					s.send(p, map[string]any{"type": "areaBurst", "sceneId": scene.ID, "executionId": event.ExecutionID, "floorId": a.FloorID, "center": a.Center, "radiusMeters": a.RadiusMeters, "color": a.Color, "visible": a.Visible, "hasRoll": event.Roll != nil, "hasMessage": len(event.Messages) > 0})
				}
			}
		}
		messages := event.Messages
		// Detailed journal delivery is opt-in for players.
		// Roll and message broadcasts remain as small as before.
		trace := event.Trace
		event.Messages = nil
		event.ObjectText = "" // private reaction is delivered in the initiator receipt
		event.Trace = nil
		if event.Roll != nil {
			s.send(p, map[string]any{"type": "actionRoll", "executionId": event.ExecutionID, "rollRevision": session.RollRevision, "event": event})
		}
		for i, text := range messages {
			s.send(p, map[string]any{"type": "actionMessage", "executionId": event.ExecutionID, "sceneId": event.SceneID, "actionRevision": event.Revision, "index": i, "message": text, "event": event})
		}
		if trace != nil && peerCanReadTrace(p) {
			event.Trace = trace
			s.send(p, map[string]any{"type": "actionTrace", "event": event})
		}
	}
	if len(m.changed) > 0 {
		if registry, err := rollRegistry(session); err == nil {
			changes := map[string][]actionImpact{}
			for cid, before := range m.previous {
				if v := effectiveStatImpacts(before, session.CharacterInstances[cid], registry); len(v) > 0 {
					changes[cid] = v
				}
			}
			target := ""
			if m.entry.Target != nil {
				target = m.entry.Target.CharacterID
			}
			if target != "" {
				custom := &ActionChangePlan{}
				for _, change := range m.plan.Changes {
					if !strings.HasPrefix(change.Field, "stat.") {
						custom.Changes = append(custom.Changes, change)
					}
				}
				changes[target] = append(changes[target], actionImpacts(custom, m.entry.Target, registry.Stats)...)
			}
			s.publishEffectiveImpacts(session, changes, m.entry.ExecutionID, m.entry.CharacterID, target, &m.entry)
		}
		renamed := map[string]bool{}
		for _, change := range m.plan.Changes {
			if change.Instance.ItemID == "" && change.Field == "name" {
				renamed[change.Instance.CharacterID] = false
			}
		}
		s.publishCharacterTokens(session, renamed)
		s.publishCharacterDisplayChanged(session, m.changed, m.entry.ExecutionID)
		s.refreshCharacterWatches(session, m.changed, false, m.entry.ExecutionID)
	}
	// Let clients present a confirmed roll only after its visual projections
	// have arrived. This marker carries no additional private action data.
	for _, p := range presentationPeers {
		s.send(p, map[string]any{"type": "actionPresentationReady", "sceneId": m.entry.SceneID, "executionId": m.entry.ExecutionID})
	}
}

func validateActionJournal(session *Session) error {
	if len(session.ActionHistory) > MaxRollHistory {
		return errors.New("invalid action journal size")
	}
	for stream, minimum := range session.ActionStreams {
		if minimum > session.ActionGeneration || session.Receipts[stream].Seq == 0 {
			return errors.New("missing action stream receipt")
		}
	}
	validate := func(e *actionJournalEntry) error {
		if e.ExecutionID == "" || e.UserID == "" || e.CharacterID == "" || e.ActionID == "" || e.SceneID == "" || e.Timestamp.IsZero() ||
			e.Revision == 0 || e.Revision > session.ActionRevision || !strings.HasPrefix(e.Stream, e.UserID+":") || e.Seq == 0 || len(e.Digest) != 64 ||
			len(e.Messages) != len(e.MessageAccess) || len(e.Details) == 0 {
			return fmt.Errorf("invalid action journal entry %q", e.ExecutionID)
		}
		size := len(e.Details)
		for _, message := range e.Messages {
			size += len(message)
		}
		if size > maxActionOutputBytes {
			return errors.New("oversized action journal entry")
		}
		if e.Roll != nil {
			dice := 0
			for _, group := range e.Roll.Dice {
				if group.Count != len(group.Results) || group.Count < 1 || group.Count > MaxDicePerRoll-dice || group.Sides < 1 || group.Sides > maxExpressionSides {
					return errors.New("invalid action dice group")
				}
				dice += group.Count
				for _, v := range group.Results {
					if v < 1 || v > group.Sides {
						return errors.New("invalid action die result")
					}
				}
			}
		}
		return nil
	}
	if uint64(len(session.ActionHistory)) != min(uint64(MaxRollHistory), session.ActionRevision) {
		return errors.New("action history and revision disagree")
	}
	ids := make(map[string]bool, len(session.ActionHistory))
	for i := range session.ActionHistory {
		e := &session.ActionHistory[i]
		if ids[e.ExecutionID] || e.Revision != session.ActionRevision-uint64(len(session.ActionHistory)-1-i) {
			return errors.New("action journal out of sequence or duplicate execution")
		}
		ids[e.ExecutionID] = true
		if err := validate(e); err != nil {
			return err
		}
	}
	for stream, receipt := range session.Receipts {
		if e := receipt.Action; e != nil {
			_, known := session.ActionStreams[stream]
			if !known || receipt.Error != "" || receipt.RollEvent != nil || e.Stream != stream || e.Seq != receipt.Seq || e.Digest != receipt.Digest {
				return errors.New("inconsistent action receipt")
			}
			if err := validate(e); err != nil {
				return err
			}
		}
	}
	return nil
}

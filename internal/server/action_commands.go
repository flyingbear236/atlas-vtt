package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"time"

	"planar/internal/board"
	defs "planar/internal/definition"
	"planar/internal/maptools"
	"planar/internal/rulesource"
)

// Only identifiers of server-side instances cross the command boundary.
type actionCommandWire struct {
	BattleContext    string                  `json:"battleContext,omitempty"`
	ActionGeneration uint64                  `json:"actionGeneration,omitempty"`
	PreviewRevision  uint64                  `json:"previewRevision,omitempty"`
	Type             string                  `json:"type"`
	Client           string                  `json:"client"`
	Seq              uint64                  `json:"seq"`
	SceneID          string                  `json:"sceneId,omitempty"`
	Action           *ActionExecutionRequest `json:"action,omitempty"`
	ActionStep       *actionStepRequest      `json:"actionStep,omitempty"`
}

// Action journal records and receipts are server-only. Project them for the
// subscriber both on live delivery and on replay after permissions change.
type actionJournalEntry struct {
	LinkedTarget *replyTarget           `json:"linkedTarget,omitempty"`
	Movement     *confirmedRuleMovement `json:"movement,omitempty"`
	HelpOwner    string                 `json:"helpOwner,omitempty"`
	OffMap       bool                   `json:"offMap,omitempty"`
	ActionEvent
	CheckActorToken  string                `json:"checkActorToken,omitempty"`
	CheckTargetToken string                `json:"checkTargetToken,omitempty"`
	Details          json.RawMessage       `json:"details"`
	Stream           string                `json:"stream"`
	Seq              uint64                `json:"seq"`
	Digest           string                `json:"digest"`
	Target           *ActionInstanceRef    `json:"target,omitempty"`
	SpatialArea      bool                  `json:"spatialArea,omitempty"`
	GMOnly           bool                  `json:"gmOnly,omitempty"`
	MessageAccess    []actionMessageAccess `json:"messageAccess,omitempty"`
	ObjectResponse   *ObjectMessage        `json:"objectResponse,omitempty"`
	Checkpoint       bool                  `json:"checkpoint,omitempty"`
}

type ActionEvent struct {
	SourceID      string               `json:"sourceId,omitempty"`
	Portraits     map[string]string    `json:"portraits,omitempty"`
	UserID        string               `json:"userId"`
	AuthorName    string               `json:"authorName"`
	CharacterName string               `json:"characterName"`
	ActionName    string               `json:"actionName"`
	ExecutionID   string               `json:"executionId"`
	SceneID       string               `json:"sceneId"`
	CharacterID   string               `json:"characterId"`
	ActionID      string               `json:"actionId"`
	ModeID        string               `json:"modeId,omitempty"`
	ModeName      string               `json:"modeName,omitempty"`
	WorkflowID    string               `json:"workflowId,omitempty"`
	WorkflowState string               `json:"workflowState,omitempty"`
	WorkflowNote  string               `json:"workflowNote,omitempty"`
	ChildID       string               `json:"childId,omitempty"`
	CallStep      string               `json:"callStep,omitempty"`
	Iteration     int                  `json:"iteration,omitempty"`
	NamedRolls    []actionNamedRoll    `json:"namedRolls,omitempty"`
	Outcomes      []ActionOutcome      `json:"outcomes,omitempty"`
	Revision      uint64               `json:"actionRevision"`
	Timestamp     time.Time            `json:"timestamp"`
	Roll          *ActionExecutionRoll `json:"roll,omitempty"`
	RollTotalText string               `json:"rollTotalText,omitempty"`
	Messages      []string             `json:"messages,omitempty"`
	ObjectText    string               `json:"objectText,omitempty"`
	Trace         *ActionTrace         `json:"trace,omitempty"`
}

func (e ActionEvent) hasAnnouncement() bool {
	return len(e.Messages) > 0 || len(e.Outcomes) > 0 || slices.ContainsFunc(e.NamedRolls, func(r actionNamedRoll) bool { return r.Check != nil })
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
			case "var", "param", "result":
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
	areaTarget                areaMember // server-selected, scoped to one call and its exact token
	movementReply             *reactionFrame
	offMapActor, offMapTarget string
	session                   *Session
	peer                      *peer
	scene                     *Scene
	floors                    map[string]float64
	vision                    *peerVision
	at                        time.Time
	eventTargetTokenID        string
}

func audienceForAction(session *Session, p *peer) actionAudience {
	return audienceForActionAt(session, p, time.Now())
}

func audienceForActionAt(session *Session, p *peer, at time.Time) actionAudience {
	if at.IsZero() {
		at = time.Now()
	}
	a := actionAudience{session: session, peer: p, scene: session.Scenes[p.sceneID], at: at}
	if a.scene != nil && peerUsesPlayerProjection(p) {
		floor := currentFloorForPeer(p, a.scene)
		a.floors = visibleFloorSet(a.scene, floor)
		a.vision = visionForPeerAt(session, a.scene, p, floor, at)
	}
	return a
}

func (a actionAudience) seesActionToken(t Token, keepOwned bool) bool {
	return a.eventTargetTokenID != "" && t.ID == a.eventTargetTokenID || a.vision.seesToken(a.scene, t, keepOwned)
}

func (a actionAudience) seesCharacter(characterID string, control bool) bool {
	if a.offMapActor != "" && (characterID == a.offMapActor || characterID == a.offMapTarget) {
		if control {
			return controlsUnplacedActionCharacter(a.session, a.peer.member, characterID)
		}
		return controlsUnplacedActionCharacter(a.session, a.peer.member, a.offMapActor) ||
			controlsUnplacedActionCharacter(a.session, a.peer.member, a.offMapTarget)
	}
	if !sceneVisible(a.scene, a.peer.member) || a.peer.playerPreview && !a.scene.Published {
		return false
	}
	for _, id := range a.session.sceneTokensForCharacter(characterID, a.scene.ID, make([]string, 0, 1)) {
		t := a.scene.tokenAt(id, a.at)
		if t.ID == "" || t.CharacterInstanceID != characterID || !tokenVisibleToPeer(a.peer, t) {
			continue
		}
		if a.floors != nil {
			if _, ok := a.floors[tokenFloorID(a.scene, t)]; !ok {
				continue
			}
		}
		if !a.seesActionToken(t, control && visionOwnToken(a.peer, t)) {
			continue
		}
		if !control || peerCanControlToken(a.peer, t) {
			return true
		}
	}
	return false
}

func (e ActionEvent) hasPool() bool {
	if e.Roll != nil && e.Roll.Info != nil && e.Roll.Info.Pool != nil {
		return true
	}
	for _, roll := range e.NamedRolls {
		if roll.Check != nil {
			for _, side := range roll.Check.Sides {
				if side.Info != nil && side.Info.Pool != nil {
					return true
				}
			}
		}
	}
	return false
}

func (a actionAudience) project(e *actionJournalEntry) (ActionEvent, bool) {
	if a.scene == nil || e.SceneID != a.scene.ID {
		return ActionEvent{}, false
	}
	out := e.ActionEvent
	if e.HelpOwner != "" && !peerCanReadTrace(a.peer) {
		out.UserID, out.AuthorName = e.HelpOwner, ""
		if owner := a.session.Members[e.HelpOwner]; owner != nil {
			out.AuthorName = owner.Name
		}
	}
	out.NamedRolls = a.projectedRolls(out.NamedRolls, e.CharacterID, e.Target)
	if !peerCanReadTrace(a.peer) && out.UserID != a.peer.member.ID {
		out.SourceID = ""
	}
	if e.CheckActorToken != "" || e.CheckTargetToken != "" {
		out.Portraits = make(map[string]string, 2)
		if t := a.scene.Tokens[e.CheckActorToken]; t.ID != "" && t.CharacterInstanceID == e.CharacterID && a.seesTargetToken(t) {
			out.Portraits["actor"] = t.ID
		}
		if t := a.scene.Tokens[e.CheckTargetToken]; t.ID != "" && e.Target != nil && t.CharacterInstanceID == e.Target.CharacterID && a.seesTargetToken(t) {
			out.Portraits["target"] = t.ID
		}
	}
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
	if e.SpatialArea && e.ChildID != "" {
		if e.CheckTargetToken != "" && out.Portraits["target"] == "" {
			return ActionEvent{}, false
		}
		out.Iteration = 0
	}
	if e.OffMap && e.Target != nil {
		a.offMapActor, a.offMapTarget = e.CharacterID, e.Target.CharacterID
		if a.scene.Published && a.seesCharacter(e.CharacterID, false) && unplacedActionCharacter(a.session, e.CharacterID) && unplacedActionCharacter(a.session, e.Target.CharacterID) {
			return out, true
		}
		return ActionEvent{}, false
	}
	// A second, visible token for the same character does not authorize
	// the faces, group sizes or outcomes of a hidden participant.
	if (e.CheckActorToken != "" && out.Portraits["actor"] == "" || e.CheckTargetToken != "" && out.Portraits["target"] == "") && (out.Roll != nil && e.WorkflowID == "" || out.hasPool()) {
		return ActionEvent{}, false
	}
	if e.GMOnly || !a.seesCharacter(e.CharacterID, false) || e.Target != nil && !a.seesHistoricalTarget(*e.Target) && !(e.Target.ElementID != "" && e.UserID == a.peer.member.ID) {
		return ActionEvent{}, false
	}
	if e.LinkedTarget != nil && !a.seesLinkedTarget(*e.LinkedTarget) {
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

func (a actionAudience) presentationID(entry *actionJournalEntry) string {
	if entry != nil && (entry.Roll != nil || entry.hasAnnouncement()) {
		if event, ok := a.project(entry); ok {
			return event.ExecutionID
		}
	}
	return ""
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
	previousObject                                                                                 *SceneElement
	turnClock                                                                                      *effectClockBatch
	turnRevision, turnCharacterRevision                                                            uint64
	initiativeToken                                                                                string
	movement                                                                                       *ruleMovementCommit
	turnAction                                                                                     *maptools.TurnAction
	turnScene                                                                                      *Scene
	previousInitiative                                                                             maptools.InitiativeState
	attack                                                                                         *batchAttack
	npcThreats                                                                                     npcEffectThreats
	shot                                                                                           *npcShot
	reactionNotices                                                                                []reactionNotice
	deferred                                                                                       *combatManeuver
	deferredScene                                                                                  *Scene
	previousManeuver                                                                               *combatManeuver
	deferredBatch                                                                                  *effectClockBatch
	deferredSceneRevision, deferredCharacterRevision, deferredActionRevision, deferredRollRevision uint64
	preparationScene                                                                               *Scene
	previousPreparations                                                                           []preparedAction
	entry                                                                                          actionJournalEntry
	plan                                                                                           *ActionChangePlan
	previous                                                                                       map[string]CharacterInstance
	changed                                                                                        map[string]bool
	previousHistory                                                                                []actionJournalEntry
	previousAreas                                                                                  []AreaEffect
	previousDoorFloors                                                                             map[string]board.Floor
	previousDoorSceneRevision                                                                      uint64
	progress                                                                                       *actionProgress
	previousProgress                                                                               *actionProgress
	earlier                                                                                        []*actionCommit
	previousAreaDirty                                                                              bool
	areaClock                                                                                      *effectClockBatch
	publishAreas                                                                                   map[string]bool
	afterRoll                                                                                      *actionJournalEntry
	exchange                                                                                       *actionJournalEntry
	exchangeAttack                                                                                 bool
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
	if c.invalidActionDigest != "" || (c.Action == nil) == (c.ActionStep == nil) || c.SceneID != p.sceneID {
		s.diagnosticActionRejection(c, "invalid action command")
		return nil, errors.New("invalid action command")
	}
	if !previewContextMatches(p, c) {
		return nil, errors.New(previewContextChangedIssue)
	}
	if scene := session.Scenes[c.SceneID]; scene != nil && scene.Maneuver != nil {
		return nil, errors.New(waitingManeuverIssue)
	}
	if c.ActionStep != nil {
		return s.prepareActionStep(session, p, c, stream, digest)
	}

	req := *c.Action
	plan := session.Ruleset.actionPlans[req.ActionID]
	a := audienceForActionAt(session, p, c.at)
	req.at = a.at
	if p.playerPreview && req.ActorTokenID == "" {
		req.ActorTokenID = p.activeTokenID
	}
	if err := a.validateActionActorTarget(req); err != nil {
		s.diagnosticActionRejection(c, "actor or target unavailable")
		return nil, err
	}
	if err := a.validateSpatialRequest(req); err != nil {
		return nil, err
	}

	var turnAction *maptools.TurnAction
	if plan.turnAt != "" {
		if !session.validTurnOption(a.scene, req, plan.turnAt) || !peerCanControlToken(p, a.scene.Tokens[req.ActorTokenID]) || peerUsesPlayerProjection(p) && a.scene.Tokens[req.ActorTokenID].Hidden {
			return nil, errTurnActionUnavailable
		}
		if req.AreaID != "" && peerUsesPlayerProjection(p) {
			if area, ok := findAura(a.scene, req.AreaID); !ok || !area.Visible {
				return nil, errTurnActionUnavailable
			}
		}
	} else if req.TurnID != "" || req.TurnVersion != 0 || a.scene != nil && a.scene.Initiative.Window == "turn_end" && plan.turnPrompt == "" {
		return nil, errTurnActionUnavailable
	}
	if plan.turnPrompt == "reminder" && !peerCanReadTrace(p) {
		return nil, errActionGMOnly
	}
	if plan.turnPrompt == "initiative" {
		if !req.cycleRoll {
			return nil, errTurnActionUnavailable
		}
	} else if plan.turnPrompt != "" && session.CombatSceneID == a.scene.ID {
		offer := maptools.TurnAction{CharacterID: req.CharacterID, ActionID: req.ActionID, SourceID: req.SourceID}
		actor := a.scene.Tokens[a.scene.Initiative.Active]
		if actor.CharacterInstanceID != req.CharacterID || req.ActorTokenID != "" && req.ActorTokenID != actor.ID ||
			!slices.Contains(a.scene.Initiative.TurnActions, offer) {
			return nil, errTurnActionUnavailable
		}
		req.ActorTokenID = actor.ID
		turnAction = &offer
	}
	if plan.reaction != nil && plan.reaction.Only {
		return nil, errReactionOnly
	}
	mayPause := plan.hasChoice || plan.hasStagedRoll && (session.CombatSettings.ActionRollMode == "manual" || session.Ruleset.hasCheckReactions() && session.CombatSceneID == p.sceneID)
	if mayPause && len(session.PendingActions) >= maxPendingActions {
		return nil, errActionProgressLimit
	}
	for _, current := range session.PendingActions {
		if (mayPause || current.Compound != nil) && current.blocksAction(p.member.ID, c.SceneID, req.CharacterID, plan.areaCall != nil) {
			return nil, errActionProgressLimit
		}
	}
	if m := deferForDefense(session, a, req); m != nil {
		return &actionCommit{deferred: m, deferredScene: a.scene}, nil
	}
	if plan.compound || len(session.Ruleset.recipientChecks) > 0 && session.CombatSceneID == p.sceneID && req.TargetTokenID != "" && plan.hasStagedRoll && slices.ContainsFunc(plan.steps, supportsRecipient) {
		return s.prepareCompoundAction(a, c, req, nil, stream, digest)
	}
	var started time.Time
	if s.diag.Enabled(slog.LevelWarn) {
		started = time.Now()
	}
	result, err := ExecuteRulesetAction(session, p.sceneID, p.member, req, s.rollService.rng)
	if !started.IsZero() {
		s.diagnosticActionResult(c, result, err, time.Since(started))
	}
	if err != nil {
		if peerUsesPlayerProjection(p) {
			if errors.Is(err, errPlacementUnavailable) {
				return nil, errPlacementUnavailable
			}
			if reason := publicBudgetError(err); reason != nil {
				return nil, reason
			}
			if errors.Is(err, errActionTargetNeeded) {
				return nil, errActionTargetNeeded
			}
			if errors.Is(err, errActionTargetRejected) {
				return nil, errActionTargetRejected
			}
			if errors.Is(err, errActionOutOfRange) {
				return nil, errActionOutOfRange
			}
			for _, reason := range []error{errLinkCapacity, errLinkRelease, errLinkPassenger, errLinkRoute} {
				if errors.Is(err, reason) {
					return nil, reason
				}
			}
			if plan.movement != nil && plan.movement.kind == "walk" {
				for _, reason := range []error{errLinkToward, errLinkAway, errLinkRange, errLinkScale} {
					if errors.Is(err, reason) {
						return nil, reason
					}
				}
			}
			if result.diagnosticStage == "movement" || len(result.Errors) > 0 && result.Errors[0].Operation == "movement" {
				return nil, errRuleMovement
			}
			if result.diagnosticStage == "source_binding" {
				return nil, errors.New("Действие или источник недоступны")
			}
			if result.diagnosticStage == "spatial" || len(result.Errors) > 0 && result.Errors[0].Operation == "spatial" {
				return nil, errors.New("Цель или траектория недоступна, вне дальности или масштаб не задан")
			}
			return nil, errors.New("action unavailable or calculation failed")
		}
		return nil, err
	}
	if req.cycleRoll && (result.Roll == nil || !maptools.RegionNumber(float64(result.Roll.Total))) {
		return nil, errors.New("Результат инициативы вне допустимых пределов")
	}
	commit, err := s.actionCommitFromResult(session, a, c, req, result, stream, digest)
	if commit != nil && req.cycleRoll {
		commit.initiativeToken, commit.turnScene = req.ActorTokenID, a.scene
	}
	if commit != nil && turnAction != nil {
		commit.turnAction, commit.turnScene = turnAction, a.scene
	}
	return commit, err
}

func (a actionAudience) controlsActionActor(req ActionExecutionRequest) bool {
	if actionOffMap(a.session, a.scene, a.session.Ruleset.actionPlans[req.ActionID], req) {
		return !a.peer.playerPreview && controlsUnplacedActionCharacter(a.session, a.peer.member, req.CharacterID)
	}
	return (!a.peer.playerPreview || req.ActorTokenID == "" || req.ActorTokenID == a.peer.activeTokenID) &&
		a.seesCharacter(req.CharacterID, true)
}

func (a actionAudience) validateActionActorTarget(req ActionExecutionRequest) error {
	plan := a.session.Ruleset.actionPlans[req.ActionID]
	offMap := actionOffMap(a.session, a.scene, plan, req)
	if !a.controlsActionActor(req) || !offMap && req.Target != nil && !(a.includesAreaTarget(req.Target) && req.TargetTokenID == a.areaTarget.Token) && !a.seesActionTarget(*req.Target) {
		return errors.New("actor or target unavailable")
	}
	if offMap {
		a.offMapActor, a.offMapTarget = req.CharacterID, req.Target.CharacterID
	}
	if req.Target == nil && a.requiresGMWithoutTarget(&plan) {
		return errActionGMOnly
	}
	if req.Target != nil && !a.allowsTargetWrites(plan.targetAccess, req.Target) {
		return errActionTargetRejected
	}
	return nil
}

// Omitting an optional target skips only operations that depend on it.
func (a actionAudience) requiresGMWithoutTarget(plan *compiledAction) bool {
	if plan.targetAccess != targetGM || !peerUsesPlayerProjection(a.peer) {
		return false
	}
	if len(plan.steps) == 0 && plan.targetWhen == nil && !plan.spatialIn(a.scene) &&
		(plan.selector == "select(character)" || plan.selector == "select(object)") {
		return plan.atomicAccess(&a.session.Ruleset, true) == targetGM
	}
	return true
}

func (a actionAudience) allowsTargetWrites(required targetWriteAccess, target *ActionInstanceRef) bool {
	if required == targetVisible || !peerUsesPlayerProjection(a.peer) {
		return true
	}
	return required.permits(a.session, target, a.seesCharacter(target.CharacterID, true))
}

// The target's visibility is checked by the caller. Ownership and NPC
// status can change while waiting, even if the actor stays in control.
func (required targetWriteAccess) permits(ss *Session, target *ActionInstanceRef, owned bool) bool {
	return required != targetGM && (owned || required == targetNPCOrOwned && ss.npcActionTarget(target))
}

func (s *Server) actionCommitFromResult(session *Session, a actionAudience, c Command, req ActionExecutionRequest, result ActionExecutionResult, stream, digest string) (*actionCommit, error) {
	p := a.peer
	offMap := actionOffMap(session, a.scene, session.Ruleset.actionPlans[req.ActionID], req)
	if offMap {
		a.offMapActor, a.offMapTarget = req.CharacterID, req.Target.CharacterID
	}
	var npcThreats npcEffectThreats
	if plan := result.Plan; plan != nil {
		if plan.SessionID != session.ID || plan.SceneID != a.scene.ID || plan.SceneRevision != a.scene.Revision || plan.CampaignRevision != session.CampaignRevision || plan.RegistryRevision != session.RegistryRevision || plan.CharacterRevision != session.CharacterRevision {
			s.diagnosticActionRejection(c, "stale action plan")
			return nil, errors.New("stale action plan")
		}
		for ref := range plan.doors {
			if result.Target == nil || *result.Target != ref || !a.seesDoor(ref, true) {
				return nil, errors.New("Дверь недоступна")
			}
		}
		for _, op := range plan.Operations {
			ok := a.seesCharacter(op.Instance.CharacterID, true)
			if op.Kind == "areaGrant" || op.Kind == "areaApply" {
				ok = true
				if tick := session.Ruleset.Registry.mechanics.effects[op.EffectID].periodic; tick != nil && peerUsesPlayerProjection(p) {
					ok = session.Ruleset.areaPlayerWriteAllowed(tick)
				}
			}
			if op.Kind == "grant" {
				if result.Target != nil && op.Instance == *result.Target {
					ok = a.includesAreaTarget(result.Target) || a.seesCharacter(op.Instance.CharacterID, false)
				}
				if tick := session.Ruleset.Registry.mechanics.effects[op.EffectID].periodic; tick != nil {
					ok = ok && canApplyActionChange(a, &op.Instance, ActionChange{Instance: op.Instance, Field: rulesource.Path(tick.path[1:])})
				}
			}
			if !ok {
				return nil, errors.New("action operation denied")
			}
			npcThreats.operation(session, a.scene, req, plan, op, c.at)
		}
		for _, area := range slices.Concat(plan.areas, plan.areaBursts) {
			// A point call has a visual burst only. Its effects are checked
			// as ordinary child writes against the selected token.
			if area.EffectID == "" && session.Ruleset.actionPlans[req.ActionID].areaCall != nil {
				continue
			}
			if area.Aura != nil && area.Aura.Action != "" {
				if err := session.Ruleset.validateAuraAction(area.Aura.Action); err != nil {
					return nil, err
				}
				continue
			}
			if tick := session.Ruleset.Registry.mechanics.effects[area.EffectID].periodic; tick != nil && peerUsesPlayerProjection(p) && !session.Ruleset.areaPlayerWriteAllowed(tick) {
				return nil, errors.New("area operation denied")
			}
		}
		permissions := session.Ruleset.actionPlans[req.ActionID]
		npcStats := permissions.npcTargetStats
		visibleTarget := len(permissions.targetStats) != 0 && result.Target != nil &&
			(offMap && a.seesCharacter(result.Target.CharacterID, false) || !offMap && a.seesActionTarget(*result.Target))
		npcTarget := len(npcStats) != 0 && peerUsesPlayerProjection(p) && a.canWriteNPCTarget(result.Target)
		for i, change := range plan.Changes {
			// A check response can authorize its own payment. The other
			// writes still have the permissions of the action initiator.
			if change.Instance.ElementID != "" {
				if result.Target == nil || *result.Target != change.Instance || !a.seesActionTarget(change.Instance) {
					return nil, errActionTargetRejected
				}
				if _, ok := a.scene.Elements[change.Instance.ElementID].Interaction.Reactions[req.ActionID]; !ok {
					return nil, errActionTargetRejected
				}
				continue
			}
			if plan.areaWrites[i] || plan.rollDecisionWrites[i] {
				continue
			}
			if plan.transitionWrites[i] {
				if result.Target != nil && change.Instance == *result.Target && (a.includesAreaTarget(result.Target) || offMap && a.seesCharacter(result.Target.CharacterID, false) || !offMap && a.seesActionTarget(*result.Target)) {
					continue
				}
				if linked := plan.linkedTarget; linked != nil && change.Instance.CharacterID == linked.Character && a.seesLinkedTarget(*linked) {
					continue
				}
				return nil, errActionTargetRejected
			}
			if (npcTarget && npcStats[change.Field] || visibleTarget && permissions.targetStats[change.Field]) && change.Instance == *result.Target {
				continue
			}
			target := result.Target
			if linked := plan.linkedTarget; linked != nil && change.Instance.CharacterID == linked.Character {
				if !a.seesLinkedTarget(*linked) {
					return nil, errActionTargetRejected
				}
				target = &ActionInstanceRef{CharacterID: linked.Character}
			}
			if !canApplyActionChange(a, target, change) {
				s.diagnosticActionRejection(c, "action write denied")
				if result.Target != nil && change.Instance == *result.Target {
					return nil, errActionTargetRejected
				}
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
	size := len(encoded) + actionOutcomeSize(result.Outcomes)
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
	name := result.actionName
	if name == "" {
		name = session.Ruleset.Registry.Actions[req.ActionID].Name
	}
	if result.progress != nil {
		name = result.progress.ActionName
	}
	entry := actionJournalEntry{OffMap: offMap, ActionEvent: ActionEvent{
		SourceID:    req.SourceID,
		ExecutionID: id(), SceneID: p.sceneID, CharacterID: req.CharacterID, ActionID: req.ActionID, Timestamp: s.rollService.now().UTC(),
		ModeID: result.ModeID, ModeName: result.ModeName,
		UserID: p.member.ID, AuthorName: p.member.Name, CharacterName: session.CharacterInstances[req.CharacterID].Name, ActionName: name,
		Revision: session.ActionRevision + 1, Roll: result.Roll, Messages: result.Messages, Outcomes: result.Outcomes, Trace: result.Trace,
	}, Details: encoded, Stream: stream, Seq: c.Seq, Digest: digest, Target: result.Target, MessageAccess: messageAccess(result)}
	if req.cycleRoll || entry.Roll != nil && entry.Roll.Info != nil && entry.Roll.Info.Pool != nil {
		entry.CheckActorToken, entry.CheckTargetToken = req.ActorTokenID, req.TargetTokenID
	}
	if progress := result.progress; progress != nil {
		if progress.PaymentCommit == "" && len(progress.Payment) != 0 {
			progress.PaymentCommit = entry.ExecutionID
		}
		entry.WorkflowID, entry.WorkflowState, entry.WorkflowNote = progress.ID, progress.Status, progress.Reason
		from := 0
		if previous := session.PendingActions[progress.ID]; previous != nil {
			from = len(previous.Rolls)
		}
		entry.NamedRolls = progress.Rolls[from:]
		if slices.ContainsFunc(entry.NamedRolls, func(r actionNamedRoll) bool { return r.Check != nil }) {
			entry.CheckActorToken, entry.CheckTargetToken = req.ActorTokenID, req.TargetTokenID
		}
	}
	entry.SpatialArea = session.Ruleset.actionPlans[req.ActionID].selector == "select(point)"
	player := &Member{}
	entry.GMOnly = !a.scene.Published || req.cycleRoll && a.scene.Tokens[req.ActorTokenID].Hidden || !actionCharacterVisible(session, a.scene, player, req.CharacterID) || result.Target != nil && result.Target.ElementID == "" && result.Target.DoorID == "" && !actionCharacterVisible(session, a.scene, player, result.Target.CharacterID)
	commit := &actionCommit{entry: entry, plan: result.Plan, progress: result.progress, npcThreats: npcThreats}
	if result.Plan != nil {
		commit.entry.LinkedTarget = result.Plan.linkedTarget
	}
	if result.Plan != nil && result.Plan.movement != nil {
		var sight *maneuverSight
		if result.Plan.movement.cause.Kind != "place" && result.Plan.movement.cause.AreaID == "" {
			sight = s.newManeuverSight(session, a.scene, result.Plan.movement.path.From)
		}
		commit.movement = &ruleMovementCommit{server: s, sight: sight, clock: &effectClockBatch{ss: session, clockTime: c.at, sight: sight}}
	}
	if result.progress == nil || entry.WorkflowState == "completed" && !result.progress.LossCommitted {
		outcomes := result.Outcomes
		if result.progress != nil {
			outcomes = result.progress.Outcomes
		}
		if result.Target != nil && result.Target.ElementID != "" {
			response := objectReaction(a.scene.Elements[result.Target.ElementID], req.ActionID, outcomes)
			commit.entry.ObjectResponse = &response
		}
		commit.shot = npcShotForAction(session, a.scene, req, c.at)
		// A wrapper with its own roll or outcome can resolve a separate attack.
		if p := result.progress; p == nil || !p.DelegatedShot || len(p.Rolls) != 0 || len(outcomes) != 0 {
			commit.attack = s.captureAttack(session, a.scene, req, result.projectileAim, outcomes, a.at)
		}
	}
	return commit, nil
}

// Authored NPC writes are restricted to the visible selected character.
func (a actionAudience) canWriteNPCTarget(target *ActionInstanceRef) bool {
	return a.session.npcActionTarget(target) && a.seesCharacter(target.CharacterID, false)
}

func (ss *Session) npcActionTarget(target *ActionInstanceRef) bool {
	if target == nil || target.CharacterID == "" || target.ItemID != "" {
		return false
	}
	for ref := range ss.characterReferences[target.CharacterID] {
		if scene := ss.Scenes[ref.SceneID]; scene != nil && ss.effectiveTokenKind(scene.Tokens[ref.TokenID]) == "character" {
			return false
		}
	}
	return true
}

func canApplyActionChange(a actionAudience, target *ActionInstanceRef, change ActionChange) bool {
	if !peerUsesPlayerProjection(a.peer) {
		return true
	}
	path, err := rulesource.ParsePath(change.Field)
	if err != nil {
		return false
	}
	if change.Instance.ItemID == "" && len(path) >= 3 && path[0] == "stat" {
		stat := a.session.Ruleset.Registry.Stats[rulesource.Path(path[1:len(path)-1])]
		if stat.IsResource() {
			// Direct changes of resource initial values require GM privileges.
			if path[len(path)-1] == "base" {
				return false
			}
			if path[len(path)-1] == "current" && target != nil && change.Instance == *target {
				return a.includesAreaTarget(target) || a.seesCharacter(target.CharacterID, false)
			}
		}
	}
	return a.seesCharacter(change.Instance.CharacterID, true)
}

func (progress *actionProgress) armDecision() {
	active := activeActionProgress(progress)
	var deadline time.Time
	if check := active.Check; check != nil && check.Generation == 0 {
		check.Generation = progress.Version
		deadline = check.Deadline
	}
	if active.Decision != nil {
		deadline = active.Decision.Deadline
	}
	if !deadline.IsZero() {
		// A new request may open near the end of its parent's lifetime.
		// Leave room for the timeout to finish before the frame expires.
		for frame := progress; frame != nil; frame = frame.Call.Child {
			if limit := deadline.Add(time.Minute); frame.Deadline.Before(limit) {
				frame.Deadline = limit
			}
			if frame.Call == nil {
				break
			}
		}
	}
}

func (m *actionCommit) apply(session *Session) {
	if m.initiativeToken != "" {
		m.previousInitiative = m.turnScene.Initiative
		entries := slices.Clone(m.previousInitiative.Entries)
		acceptCycleScore(m.turnScene, entries, m.initiativeToken, float64(m.entry.Roll.Total))
		sortInitiative(entries)
		m.turnScene.Initiative.Entries = entries
	} else if m.turnAction != nil {
		m.previousInitiative = m.turnScene.Initiative
		m.turnScene.Initiative.TurnActions = slices.DeleteFunc(slices.Clone(m.previousInitiative.TurnActions), func(offer maptools.TurnAction) bool {
			return offer == *m.turnAction
		})
	}
	if m.deferred != nil {
		m.previousManeuver = m.deferredScene.Maneuver
		m.deferredScene.Maneuver = m.deferred
		return
	}
	if m.progress != nil {
		m.progress.armDecision()
		m.previousProgress = session.PendingActions[m.progress.ID]
		if m.progress.Status == "waiting" {
			if session.PendingActions == nil {
				session.PendingActions = map[string]*actionProgress{}
			}
			session.PendingActions[m.progress.ID] = m.progress
		} else {
			delete(session.PendingActions, m.progress.ID)
		}
	}
	if m.plan != nil {
		if next := m.plan.object; next != nil {
			sc := session.Scenes[m.plan.SceneID]
			old := sc.Elements[next.ID]
			m.previousObject = &old
			sc.Elements[next.ID] = *next
			sc.Revision++
			sc.applyElementRuntimeChange(old, true, *next, true)
		}
		if len(m.plan.doors) > 0 {
			m.applyDoors(session)
		}
		if len(m.plan.areas) > 0 {
			if len(m.plan.doors) == 0 {
				m.previousAreaDirty = session.areaModifiersDirty
			}
			session.areaModifiersDirty = true
			scene := session.Scenes[m.plan.SceneID]
			m.previousAreas = scene.Areas
			scene.nextAreaClock = time.Time{}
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
		if scene := session.Scenes[session.CombatSceneID]; scene != nil && len(scene.Initiative.TurnActions) != 0 &&
			hasCharacterChange(m.changed, scene.Tokens[scene.Initiative.Active].CharacterInstanceID) {
			before := scene.Initiative
			session.pruneTurnActions(scene)
			if m.turnScene == nil && len(before.TurnActions) != len(scene.Initiative.TurnActions) {
				m.turnScene, m.previousInitiative = scene, before
			}
		}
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
	if scene := session.Scenes[m.entry.SceneID]; scene != nil && len(scene.Preparations) > 0 && !m.entry.Checkpoint {
		m.preparationScene = scene
		m.previousPreparations = scene.Preparations
		m.reactionNotices = append(m.reactionNotices, prunePreparations(session, scene)...)
	}

}

// A direct action interrupted by an automatic defense uses the same
// batch transaction as movement reactions, including save rollback.
func (m *actionCommit) resolveAutomaticDefense(session *Session, s *Server) error {
	if m.deferred == nil || m.deferred.Wait == nil || m.deferred.Wait.Reaction == nil || !m.deferred.Wait.Reaction.Auto {
		return nil
	}
	scene := m.deferredScene
	m.previousPreparations = scene.Preparations
	m.previousHistory = session.ActionHistory
	m.deferredSceneRevision = scene.Revision
	m.deferredCharacterRevision = session.CharacterRevision
	m.deferredActionRevision = session.ActionRevision
	m.deferredRollRevision = session.RollRevision
	if scene.Initiative.Window != "" {
		m.turnScene, m.previousInitiative = scene, scene.Initiative
	}
	b := &effectClockBatch{ss: session, maneuver: m.deferred, clockTime: time.Now()}
	m.deferredBatch = b
	if _, err := b.autoPrepared(scene, s, scene.Tokens[m.deferred.Path.From.ID]); err != nil {
		return err
	}
	if b.maneuver != nil && b.maneuver.EndTurnAfterChecks && b.maneuver.Wait == nil {
		if err := b.endPreparedTurn(scene); err != nil {
			return err
		}
	}
	b.commitManeuverChecks()
	if len(b.changed) > 0 {
		session.CharacterRevision++
	}
	b.reactionNotices = append(b.reactionNotices, prunePreparations(session, scene)...)
	if b.maneuver == nil || b.maneuver.Wait == nil && !b.maneuver.Choice {
		scene.Maneuver = nil
	} else {
		scene.Maneuver = b.maneuver
	}
	scene.Revision++
	return nil
}

func (m *actionCommit) reconcileAreas(session *Session) error {
	if m.plan != nil && m.plan.placement != nil {
		if err := m.placeParticipants(session); err != nil {
			return err
		}
	}
	if m.movement != nil {
		if err := m.applyMovement(session); err != nil {
			// Geometry and contacts can include data hidden from the initiator.
			return errRuleMovement
		}
	}
	for id, old := range m.previous {
		if lostGroup(old, session.CharacterInstances[id]) {
			m.areaClock = &effectClockBatch{ss: session, clockTime: time.Now()}
			if err := m.areaClock.removeOrphanCenters(); err != nil {
				return err
			}
			break
		}
	}
	if m.plan == nil || len(m.plan.areas) == 0 && len(m.plan.doors) == 0 && m.areaClock == nil {
		return nil
	}
	now := time.Now()
	if m.areaClock == nil {
		m.areaClock = &effectClockBatch{ss: session, clockTime: now}
	}
	if err := m.areaClock.reconcileAreaModifiers(m.areaClock.areaMembershipChanged); err != nil {
		return err
	}
	session.areaModifiersDirty = false
	for id := range m.areaClock.changed {
		session.trackTimedCharacter(id, now)
	}
	return nil
}

func (m *actionCommit) rollback(session *Session) {
	if m.plan != nil && m.plan.placement != nil && m.plan.placement.rollback != nil {
		m.plan.placement.rollback()
	}
	if old := m.previousObject; old != nil {
		sc := session.Scenes[m.plan.SceneID]
		sc.Elements[old.ID] = *old
		sc.Revision--
		sc.runtime = nil
	}
	if m.turnClock != nil {
		m.turnClock.rollback()
		session.CharacterRevision = m.turnCharacterRevision
		m.turnScene.Maneuver = nil
		session.ActionRevision = m.turnRevision
	}
	if m.movement != nil {
		m.movement.rollback(session)
	}
	if m.turnScene != nil {
		m.turnScene.Initiative = m.previousInitiative
	}
	if m.deferred != nil {
		m.deferredScene.Maneuver = m.previousManeuver
		if m.deferredBatch != nil {
			m.deferredBatch.rollback()
			m.deferredScene.Preparations = m.previousPreparations
			m.deferredScene.Revision = m.deferredSceneRevision
			session.CharacterRevision = m.deferredCharacterRevision
			session.ActionRevision = m.deferredActionRevision
			session.RollRevision = m.deferredRollRevision
			session.ActionHistory = m.previousHistory
			session.combatBlockCache = nil
		}
		return
	}
	if m.preparationScene != nil {
		m.preparationScene.Preparations = m.previousPreparations
	}
	if m.progress != nil {
		if m.previousProgress == nil {
			delete(session.PendingActions, m.progress.ID)
		} else {
			session.PendingActions[m.progress.ID] = m.previousProgress
		}
	}
	if m.areaClock != nil {
		m.areaClock.rollback()
	}
	for id, original := range m.previous {
		session.CharacterInstances[id] = original
		session.trackTimedCharacter(id, time.Now())
	}
	if m.areaClock != nil {
		for id := range m.areaClock.changed {
			session.trackTimedCharacter(id, time.Now())
		}
	}
	if m.plan != nil {
		if len(m.plan.doors) > 0 {
			m.rollbackDoors(session)
		}
		if len(m.plan.areas) > 0 {
			session.Scenes[m.plan.SceneID].Areas = m.previousAreas
			session.areaModifiersDirty = m.previousAreaDirty
		}
		session.CharacterRevision--
	}
	session.ActionHistory = m.previousHistory
	session.ActionRevision--
	for i := len(m.earlier) - 1; i >= 0; i-- {
		m.earlier[i].rollback(session)
	}
}

func (s *Server) publishAction(session *Session, m *actionCommit) {
	if old := m.previousObject; old != nil {
		scene := session.Scenes[m.entry.SceneID]
		s.publishElement(session, scene.ID, *old, true, scene.Elements[old.ID], true, false)
	}
	if m.plan != nil && m.plan.placement != nil {
		for p := range s.peers {
			if p.session == session.ID && p.sceneID == m.entry.SceneID {
				p.previewChoicesSent = false
			}
		}
		m.plan.placement.clock.publish(s, time.Now())
		s.publishEditorSnapshot(session, m.entry.SceneID, true)
		s.publishBestiaryChanged(session)
	}
	if m.turnClock != nil {
		m.turnClock.publish(s, time.Now())
	}
	publishReactionNotices(s, session, m.reactionNotices)
	if m.deferred != nil {
		s.publishMapState(session, m.deferredScene)
		if m.deferredBatch != nil {
			m.deferredBatch.publish(s, time.Now())
		}
		return
	}
	if m.preparationScene != nil && len(m.previousPreparations) != len(m.preparationScene.Preparations) {
		s.publishMapState(session, m.preparationScene)
	}
	if rec := session.npcRecording; rec != nil && m.plan != nil && m.plan.SceneID == rec.scene.ID {
		for i, change := range m.plan.Changes {
			kind := "Action"
			if m.plan.areaWrites[i] {
				kind = "Zone"
			}
			if loss, ok := npcLoss(kind, change); ok {
				rec.addLoss(session, loss)
			}
		}
	}
	if m.plan != nil && len(m.plan.doors) > 0 {
		scene := session.Scenes[m.plan.SceneID]
		floors := map[string]bool{}
		for ref := range m.plan.doors {
			floors[ref.FloorID] = true
		}
		for floor := range floors {
			s.publishObstacleFloor(session, scene, floor)
		}
		s.publishVisionChanges(session, scene)
		s.publishAreaState(session, scene)
	}

	if m.plan != nil && len(m.plan.areas) > 0 {
		s.publishAreaState(session, session.Scenes[m.plan.SceneID], &m.entry)
	}
	for sceneID := range m.publishAreas {
		if scene := session.Scenes[sceneID]; scene != nil {
			s.publishAreaState(session, scene)
		}
	}
	var presentationPeers []*peer
	for p := range s.peers {
		if p.session != session.ID || p.sceneID != m.entry.SceneID {
			continue
		}
		audience := audienceForAction(session, p)
		event, ok := audience.project(&m.entry)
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
						r := a.extentWorld(scene)
						if a.Center.X+r < p.region.Left || a.Center.X-r > p.region.Right || a.Center.Y+r < p.region.Top || a.Center.Y-r > p.region.Bottom {
							continue
						}
					}
					if !areaInVision(scene, a, audience.vision, session.Ruleset.obstaclePlan) {
						continue
					}
					s.send(p, map[string]any{"type": "areaBurst", "sceneId": scene.ID, "executionId": event.ExecutionID, "floorId": a.FloorID, "center": a.Center, "radiusMeters": a.RadiusMeters, "shape": a.Shape, "angleDeg": a.AngleDeg, "widthMeters": a.WidthM, "heading": a.Heading, "color": a.Color, "visible": a.Visible, "contour": a.geometry(scene, session.Ruleset.obstaclePlan).contour, "hasRoll": event.Roll != nil, "hasMessage": event.hasAnnouncement()})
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
		afterRoll := audience.presentationID(m.afterRoll)
		var counterpart ActionEvent
		var showExchange bool
		if m.exchange != nil {
			counterpart, showExchange = audience.project(m.exchange)
		}
		if showExchange {
			if m.exchangeAttack {
				attack := event
				attack.Messages = messages
				counterpart.Trace, counterpart.ObjectText = nil, ""
				s.send(p, map[string]any{"type": "actionExchange", "sceneId": attack.SceneID, "events": [2]ActionEvent{attack, counterpart}, "afterRollId": afterRoll})
			}
		} else {
			if event.Roll != nil {
				message := map[string]any{"type": "actionRoll", "executionId": event.ExecutionID, "rollRevision": session.RollRevision, "event": event}
				if afterRoll != "" {
					message["afterRollId"] = afterRoll
				}
				s.send(p, message)
			}
			if (event.WorkflowID != "" || len(event.Outcomes) > 0) && event.Roll == nil && len(messages) == 0 {
				s.send(p, map[string]any{"type": "actionStageEvent", "event": event, "afterRollId": afterRoll})
			}
			for i, text := range messages {
				s.send(p, map[string]any{"type": "actionMessage", "executionId": event.ExecutionID, "sceneId": event.SceneID, "actionRevision": event.Revision, "index": i, "message": text, "event": event, "afterRollId": afterRoll})
			}
		}
		if trace != nil && peerCanReadTrace(p) {
			event.Trace = trace
			s.send(p, map[string]any{"type": "actionTrace", "event": event})
		}
	}
	var changes map[string][]actionImpact
	target := ""
	if len(m.changed) > 0 {
		if registry, err := rollRegistry(session); err == nil {
			changes = map[string][]actionImpact{}
			for cid, before := range m.previous {
				if v := effectiveStatImpacts(before, session.CharacterInstances[cid], registry); len(v) > 0 {
					changes[cid] = v
				}
			}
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
				if extra := actionImpacts(custom, m.entry.Target, registry.Stats); len(extra) > 0 {
					changes[target] = append(changes[target], extra...)
				}
			}
		}
	}
	if len(changes) > 0 || m.attack != nil {
		s.publishEffectiveImpacts(session, changes, m.entry.ExecutionID, m.entry.CharacterID, target, &m.entry, &batchImpactProjection{attack: m.attack})
	}
	if len(m.changed) > 0 {
		var linked map[string]bool
		for cid, before := range m.previous {
			linked = session.followerSourceChanges(before, session.CharacterInstances[cid], linked)
			if m.plan.grantedLink && session.movementLinkActive(cid) {
				if linked == nil {
					linked = map[string]bool{}
				}
				linked[cid] = false
			}
		}
		if session.sim != nil && len(linked) > 0 {
			s.refreshNPCsAfterClock(&effectClockBatch{ss: session, changed: linked}, time.Now())
		}
		displays := m.changed
		if len(linked) != 0 {
			for cid, deleted := range m.changed {
				linked[cid] = deleted
			}
			displays = linked
		}
		renamed := map[string]bool{}
		for _, change := range m.plan.Changes {
			if change.Instance.ItemID == "" && (change.Field == "name" || strings.HasPrefix(change.Field, "appearance.")) {
				renamed[change.Instance.CharacterID] = false
			}
		}
		s.publishCharacterTokens(session, renamed)
		if len(renamed) > 0 {
			s.publishBestiaryChanged(session)
		}
		s.publishCharacterDisplayChanged(session, displays, m.entry.ExecutionID)
		s.refreshCharacterWatches(session, m.changed, false, m.entry.ExecutionID)
	}
	if sc := session.Scenes[session.CombatSceneID]; sc != nil && (m.turnScene != nil || sc.Initiative.Rolling && len(m.changed) != 0 || (sc.Initiative.Window != "" || len(sc.Initiative.TurnActions) != 0) && hasCharacterChange(m.changed, sc.Tokens[sc.Initiative.Active].CharacterInstanceID)) {
		s.publishMapState(session, sc)
	}
	if m.progress != nil {
		s.publishActionProgress(session, m.progress, &m.entry, m.previousProgress)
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
		serverStop := e.WorkflowID != "" && (e.WorkflowState == "interrupted" || e.Checkpoint) && e.Stream == "" && e.Seq == 0 && e.Digest == ""
		if e.ExecutionID == "" || e.UserID == "" || e.CharacterID == "" || e.ActionID == "" || e.SceneID == "" || e.Timestamp.IsZero() ||
			e.Revision == 0 || e.Revision > session.ActionRevision || !serverStop && (!strings.HasPrefix(e.Stream, e.UserID+":") || e.Seq == 0 || len(e.Digest) != 64) ||
			len(e.Messages) != len(e.MessageAccess) || len(e.Details) == 0 {
			return fmt.Errorf("invalid action journal entry %q", e.ExecutionID)
		}
		if !validActionOutcomes(e.Outcomes) {
			return errors.New("invalid action outcomes")
		}
		size := len(e.Details) + actionOutcomeSize(e.Outcomes)
		for _, message := range e.Messages {
			size += len(message)
		}
		if size > maxActionOutputBytes {
			return errors.New("oversized action journal entry")
		}
		if e.Roll != nil {
			dice := 0
			for _, group := range e.Roll.Dice {
				if group.Count != len(group.Results) || group.Count < 1 || group.Count > defs.MaxDicePerRoll-dice || group.Sides < 1 || group.Sides > defs.MaxExpressionSides {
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
	return validatePendingActions(session)
}

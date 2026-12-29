package server

import (
	"errors"
	"fmt"
	"math"
	"math/big"
	"slices"
	"time"

	geom "planar/internal/geometry"
	"planar/internal/maptools"
	"planar/internal/rulesource"
)

var errRuleMovement = errors.New("Перемещение недоступно. Проверьте цель, расстояние и место назначения")

type actionMovementRule struct {
	kind, payer string
	distance    float64
	area        string
}

func (r *actionMovementRule) selectsDestination() bool {
	return r != nil && (r.kind == "place" || r.kind == "walk")
}

func parseActionMovement(raw any, body map[string]any, selector string) (*actionMovementRule, error) {
	fields, ok := raw.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("movement must be a table")
	}
	for key := range fields {
		if key != "kind" && key != "distance_m" && key != "payer" && key != "area" {
			return nil, fmt.Errorf("unknown movement field %q", key)
		}
	}
	for _, key := range []string{"steps", "call_only", "reaction", "area", "outcomes", "turn_prompt", "threat"} {
		if _, exists := body[key]; exists {
			return nil, fmt.Errorf("movement cannot be combined with %s", key)
		}
	}
	kind, _ := fields["kind"].(string)
	payer, _ := fields["payer"].(string)
	if fields["payer"] == nil {
		payer = "none"
	}
	if payer != "none" && payer != "actor" && payer != "target" {
		return nil, fmt.Errorf("payer must be none, actor or target")
	}
	switch {
	case selector == "select(character)" && (kind == "push" || kind == "pull" || kind == "place"):
	case selector == "select(point)" && payer != "target" && (kind == "place" || kind == "walk"):
	default:
		return nil, fmt.Errorf("push and pull require select(character); walk requires select(point); place accepts either selector")
	}
	var meters float64
	switch value := fields["distance_m"].(type) {
	case int64:
		meters = float64(value)
	case float64:
		meters = value
	}
	if fields["distance_m"] == nil && kind == "walk" && body["range"] != nil {
		meters = math.Inf(1) // The existing range plan limits this destination.
	} else if !geom.ValidNumber(meters) || meters <= 0 {
		return nil, fmt.Errorf("distance_m must be positive, or use range for walk")
	}
	rule := &actionMovementRule{kind: kind, distance: meters, payer: payer}
	if fields["area"] != nil {
		ref, _ := fields["area"].(string)
		parts, err := rulesource.ParsePath(ref)
		if selector != "select(point)" || err != nil || len(parts) < 2 || parts[0] != "action" || payer != "none" || body["range"] != nil {
			return nil, fmt.Errorf("movement.area requires action.ID, select(point), distance_m, no range or payer")
		}
		rule.area = rulesource.Path(parts[1:])
	}
	return rule, nil
}

// Rule and ordinary combat movement share auraPath, which stores the origin
// and the validated end of the segment. Fraction is advanced only on commit.
// The rule holds the independent identities needed to resume a paid prefix.
type actionMovementCause struct {
	AreaID                                         string `json:",omitempty"`
	AreaRevision                                   uint64 `json:",omitempty"`
	Kind, Action, Source, ActorToken, Actor, Payer string
	Mode                                           string `json:",omitempty"`
	Requested                                      geom.ScenePoint
}

type confirmedRuleMovement struct {
	Cause        actionMovementCause
	Token, Floor string
	From, To     geom.ScenePoint
	Scale        float64
	Paid         int64
}

type actionMovement struct {
	cause    actionMovementCause
	path     auraPath
	resource string
}

type ruleMovementCommit struct {
	server          *Server
	direct          bool
	scene           *Scene
	clock           *effectClockBatch
	before, after   Token
	revision, epoch uint64
	actionRevision  uint64
	rollRevision    uint64
	combatScene     string
	initiative      maptools.InitiativeState
	maneuver        *combatManeuver
	sight           *maneuverSight
	undoNPC         func()
	npcBefore       npcActor
	orderBefore     npcOrder
	orderExisted    bool
}

func (r *actionExecution) planActionMovement(sceneID string, member *Member, req ActionExecutionRequest, plan compiledAction) (*actionMovement, error) {
	scene := r.session.Scenes[sceneID]
	rule := plan.movement
	scale := scene.MapTools.Calibration.MetersPerUnit
	actor := scene.tokenAt(req.ActorTokenID, req.at)
	if actor.ID == "" || actor.CharacterInstanceID != req.CharacterID || !memberCanControlToken(member, actor) ||
		!geom.ValidNumber(scale) || scale <= 0 || scene.wallEditors > 0 {
		return nil, errRuleMovement
	}
	old := actor
	if rule.area != "" {
		a, ok := findAura(scene, req.AreaID)
		if !ok || !a.canMoveCenter(r.session, scene, actor, rule, req.AreaRevision) ||
			!memberIsGM(member) && !a.Visible {
			return nil, errRuleMovement
		}
		old, _ = a.auraSource(scene)
	}
	if plan.selector == "select(character)" {
		if req.Target == nil || r.result.Target == nil {
			return nil, errActionTargetNeeded
		}
		old = scene.tokenAt(req.TargetTokenID, req.at)
		if old.ID == "" || old.CharacterInstanceID != req.Target.CharacterID || old.FloorID != actor.FloorID ||
			old.Opacity <= 0 || old.Hidden && !memberIsGM(member) {
			return nil, errRuleMovement
		}
	}
	from := auraPoint(old)
	var requested geom.ScenePoint
	limits := r.session.movementLimits(old, rule.kind)
	if rule.selectsDestination() {
		if req.Point == nil || req.Point.FloorID != actor.FloorID || !maptools.ValidMapPoint(req.Point.ScenePoint) {
			return nil, errRuleMovement
		}
		requested = req.Point.ScenePoint
		if math.Hypot(from.X-requested.X, from.Y-requested.Y)*scale > rule.distance+1e-9 ||
			rule.kind == "place" && !scene.placementAllowed(old.FloorID, requested, limits) {
			return nil, errRuleMovement
		}
	} else {
		origin := auraPoint(actor)
		dx, dy := from.X-origin.X, from.Y-origin.Y
		gap := math.Hypot(dx, dy)
		if gap == 0 || req.Point != nil {
			return nil, errRuleMovement
		}
		distance := rule.distance / scale
		if rule.kind == "pull" {
			distance = -min(distance, max(0, gap-(actor.Size+old.Size)/2))
		}
		requested = geom.ScenePoint{X: from.X + dx/gap*distance, Y: from.Y + dy/gap*distance}
		if !maptools.ValidMapPoint(requested) {
			return nil, errRuleMovement
		}
	}
	to := requested
	if rule.kind != "place" {
		to = scene.ruleMovementPrefix(old.FloorID, from, to, limits)
	}
	if rule.area == "" {
		if err := r.session.checkMovementLinks(scene, old, to, rule.kind, req.at); err != nil {
			return nil, err
		}
	}
	areaID := ""
	if rule.area != "" {
		areaID = req.AreaID
	}
	followers, err := r.session.linkedPaths(scene, old, to, req.at, rule.kind == "place", areaID)
	if err != nil {
		return nil, err
	}
	if math.Hypot(from.X-to.X, from.Y-to.Y)*scale < 0.001 || areaID == "" && !scene.movementDestinationFreeAt(old, to, req.at, followers...) {
		return nil, errRuleMovement
	}
	move := &actionMovement{
		cause: actionMovementCause{Kind: rule.kind, Mode: req.ModeID, Action: req.ActionID, Source: req.SourceID, ActorToken: actor.ID, Actor: actor.CharacterInstanceID, Requested: requested},
		path:  auraPath{From: old, To: old},
	}
	move.path.To.X, move.path.To.Y = to.X, to.Y
	if areaID != "" {
		move.cause.AreaID, move.cause.AreaRevision = areaID, req.AreaRevision
	}
	switch rule.payer {
	case "actor":
		move.cause.Payer = actor.CharacterInstanceID
	case "target":
		move.cause.Payer = old.CharacterInstanceID
	}
	if move.cause.Payer != "" {
		move.resource = movementResourceID(r.registry.Stats)
		if move.resource == "" {
			return nil, errRuleMovement
		}
	}
	return move, nil
}

// A walk may spend a reaction instead of movement. Recheck the selected
// mode after an interruption without charging the action a second time.
func (m *combatManeuver) canContinueWalk(ss *Session, scene *Scene, author *Member, actor Token) bool {
	c := m.Cause
	if c.Kind != "walk" || c.Mode == "" {
		return true
	}
	plan := ss.Ruleset.actionPlans[c.Action]
	mode, err := plan.mode(c.Mode)
	if err != nil {
		return false
	}
	req := ActionExecutionRequest{ActorTokenID: actor.ID, CharacterID: c.Actor, SourceID: c.Source, ActionID: c.Action, ModeID: c.Mode, Point: &ActionMapPoint{FloorID: actor.FloorID, ScenePoint: c.Requested}}
	if plan.turnAt != "" && (m.Turn != scene.Initiative.TurnID || actor.ID != scene.Initiative.Active) {
		return false
	}
	run := actionExecution{paidMovement: true}
	if run.prepare(ss, scene.ID, author, req, nil) != nil {
		return false
	}
	return mode.check(&ExpressionFrame{Bindings: run.frame.Bindings}) == nil
}

func (scene *Scene) ruleMovementPrefix(floor string, from, to geom.ScenePoint, limits tokenMovementLimits) geom.ScenePoint {
	if scene.movementAllowed(floor, from, to, limits) {
		return to
	}
	lo, hi := 0.0, 1.0
	last := from
	for range 24 {
		mid := (lo + hi) / 2
		point := ruleMovementPoint(from, to, mid)
		switch scene.movementIssue(floor, from, point, limits) {
		case "":
			last = point
			lo = mid
		case movementPlacementIssue:
			// A passable edge is not a destination, but it does not
			// bound the traversable prefix of the remaining route.
			lo = mid
		default:
			hi = mid
		}
	}
	return last
}

func ruleMovementPoint(from, to geom.ScenePoint, fraction float64) geom.ScenePoint {
	return geom.ScenePoint{X: from.X + (to.X-from.X)*fraction, Y: from.Y + (to.Y-from.Y)*fraction}
}

func (scene *Scene) movementDestinationFreeAt(old Token, to geom.ScenePoint, at time.Time, followers ...auraPath) bool {
	r := old.Size / 2
	box := SceneRegion{Left: to.X - r, Right: to.X + r, Top: to.Y - r, Bottom: to.Y + r}
	for _, token := range scene.ensureRuntime().queryAt(box, at) {
		if token.ID != old.ID && token.FloorID == old.FloorID &&
			math.Hypot(token.X-to.X, token.Y-to.Y) < r+token.Size/2-1e-8 &&
			!slices.ContainsFunc(followers, func(path auraPath) bool { return path.From.ID == token.ID }) {
			return false
		}
	}
	return true
}

func (m *combatManeuver) movementPayer(from Token) string {
	if m.Cause != nil {
		return m.Cause.Payer
	}
	return from.CharacterInstanceID
}

func (m *combatManeuver) movementReason() string {
	if m.Cause != nil {
		return m.Cause.Kind
	}
	return ""
}

func (b *effectClockBatch) ruleMovementPrice(scene *Scene, path auraPath, payer, resource string) (*big.Rat, int64, error) {
	if payer == "" {
		return new(big.Rat), 0, nil
	}
	reg, err := b.areaRegistry()
	if err != nil {
		return nil, 0, err
	}
	left, _, err := movementBudget(b.ss.CharacterInstances[payer], reg, resource)
	if err != nil {
		return nil, 0, err
	}
	distance, ok := movementDistanceMM(scene.MapTools.Calibration, auraPoint(path.From), auraPoint(path.To))
	if !ok {
		return nil, 0, errRuleMovement
	}
	return new(big.Rat).SetFloat64(max(0, distance-1e-9)), left, nil
}

func (m *actionCommit) applyMovement(ss *Session) error {
	move := m.plan.movement
	scene := ss.Scenes[m.plan.SceneID]
	stage := m.movement
	stage.direct = move.cause.Kind == "place"
	now := stage.clock.clockTime
	stage.scene, stage.before, stage.revision = scene, scene.Tokens[move.path.From.ID], scene.Revision
	stage.epoch, stage.initiative, stage.maneuver, stage.combatScene = scene.RealtimeMoveEpoch, scene.Initiative, scene.Maneuver, ss.CombatSceneID
	stage.actionRevision, stage.rollRevision = ss.ActionRevision, ss.RollRevision
	b := stage.clock
	b.maneuver = &combatManeuver{
		ID: m.entry.ExecutionID, Author: m.entry.UserID, Turn: scene.Initiative.TurnID, RegistryRevision: ss.RegistryRevision,
		GeometryRevision: scene.Floors[move.path.From.FloorID].GeometryRevision, Scale: scene.MapTools.Calibration.MetersPerUnit,
		Path: move.path, Cause: &move.cause, Resource: move.resource, RawCost: "0",
	}
	next := move.path.To
	if move.cause.Kind == "place" {
		if move.cause.AreaID == "" {
			if err := ss.checkMovementLinks(scene, move.path.From, auraPoint(next), move.cause.Kind, now); err != nil {
				return err
			}
		}
		followers, err := ss.linkedPaths(scene, move.path.From, auraPoint(next), now, true, move.cause.AreaID)
		if err != nil {
			return err
		}
		fraction, err := b.payManeuver(scene, move.path.From, 1)
		if err != nil || fraction < 1 {
			return errRuleMovement
		}
		if move.cause.AreaID != "" {
			b.sweeping = true
			defer func() { b.sweeping = false }()
			if err := b.stageCenter(scene, next); err != nil {
				return err
			}
		}
		if err := b.stageFollowers(scene, followers, true); err != nil {
			return err
		}
		if move.cause.AreaID != "" {
			events, err := b.centerEvents(scene, move.path, true)
			if err != nil {
				return err
			}
			if _, err = b.applyManeuverBoundary(scene, next, events); err != nil {
				return err
			}
		} else if len(scene.Areas) != 0 {
			if err := b.reconcileRulePlacement(scene, next); err != nil {
				return err
			}
		}
	} else {
		var err error
		next, err = b.advanceManeuver(scene, move.path.From, nil, nil)
		if err == nil && b.maneuver.Wait != nil && b.maneuver.Wait.Reaction != nil {
			if m.preparationScene == nil {
				m.preparationScene, m.previousPreparations = scene, scene.Preparations
			}
			next, err = b.autoPrepared(scene, stage.server, next)
		}
		if err != nil {
			return err
		}
		if auraPoint(next) == auraPoint(move.path.From) && b.maneuver.Wait == nil && !b.maneuver.Choice && !b.maneuver.Stopped {
			return errRuleMovement
		}
	}
	if move.cause.AreaID == "" {
		if err := b.reconcileMovementLinks(scene, move.path.From, next, move.cause.Kind); err != nil {
			return err
		}
	}
	paid := b.maneuver.Paid
	if b.realtimeCheck != nil {
		initiative, err := b.beginCombatAtAura(scene, next)
		if err != nil {
			return err
		}
		scene.Initiative = initiative
		scene.RealtimeMoveEpoch = scene.Revision + 1
	}
	if b.maneuver.Wait != nil || b.maneuver.Choice {
		scene.Maneuver = b.maneuver
	}
	m.entry.Movement = &confirmedRuleMovement{
		Cause: move.cause, Token: next.ID, Floor: next.FloorID, From: auraPoint(move.path.From), To: auraPoint(next),
		Scale: scene.MapTools.Calibration.MetersPerUnit, Paid: paid,
	}
	// Peer projections use the existing, visibility-checked token updates.
	ss.ActionHistory[len(ss.ActionHistory)-1] = m.entry
	b.commitManeuverChecks()
	scene.Revision++
	// Discard queued drags from the old pose, including same-floor changes.
	if next.ID != "" {
		next.TransitionRevision = scene.Revision
		scene.Tokens[next.ID] = next
		scene.applyTokenRuntimeChange(stage.before, true, next, true)
	}
	b.followers.stampRevision()
	stage.after = next
	if next.ID != "" && stage.combatScene != scene.ID && scene.NPCBehavior != nil {
		stage.npcBefore = scene.npcActor(next.ID)
		stage.orderBefore, stage.orderExisted = scene.NPCOrders[next.ID]
		stage.undoNPC = scene.stageNPCManual(next.ID, now, true)
	}
	if len(scene.Preparations) > 0 {
		if m.preparationScene == nil {
			m.preparationScene, m.previousPreparations = scene, scene.Preparations
		}
		m.reactionNotices = append(m.reactionNotices, prunePreparations(ss, scene)...)
	}
	for cid := range b.changed {
		ss.trackTimedCharacter(cid, now)
	}
	return nil
}

func (b *effectClockBatch) reconcileRulePlacement(scene *Scene, next Token) error {
	b.sweeping = true
	defer func() { b.sweeping = false }()
	return b.withTokenPose(scene, next, true, func(Token) error {
		events := b.ss.auraEvents(scene, nil, "placement")
		events = slices.DeleteFunc(events, func(e auraEvent) bool {
			return e.Source.ID != next.ID && e.Target.CharacterInstanceID != next.CharacterInstanceID
		})
		if _, err := b.applyManeuverBoundary(scene, next, events); err != nil {
			return err
		}
		return b.reconcileAreaModifiers(true)
	})
}

func (m *ruleMovementCommit) rollback(ss *Session) {
	scene := m.scene
	if scene == nil {
		return
	}
	m.clock.rollback()
	if m.undoNPC != nil {
		m.undoNPC()
	}
	scene.Revision, scene.RealtimeMoveEpoch, scene.Initiative, scene.Maneuver = m.revision, m.epoch, m.initiative, m.maneuver
	ss.CombatSceneID, ss.ActionRevision, ss.RollRevision = m.combatScene, m.actionRevision, m.rollRevision
	if m.after.ID != "" {
		scene.Tokens[m.before.ID] = m.before
		scene.applyTokenRuntimeChange(m.after, true, m.before, true)
	}
	for cid := range m.clock.changed {
		ss.trackTimedCharacter(cid, m.clock.clockTime)
	}
}

func (m *ruleMovementCommit) publish(s *Server, ss *Session) {
	// Direct placement has no moving observation pass or walk animation.
	if m.undoNPC != nil {
		s.manualNPC(ss, m.scene, m.after.ID, m.clock.clockTime)
	}
	m.sight.commitMemory(m.scene)
	s.commitFog(m.sight)
	registry, _ := m.clock.areaRegistry()
	if m.after.ID != "" {
		s.publishObservedAt(ss, registry, m.scene.ID, "upsert", m.before, true, m.after, m.sight, m.clock.clockTime, !m.direct)
	}
	m.clock.followers.publish(s, ss, registry, m.clock.clockTime)
	m.clock.publish(s, m.clock.clockTime)
	if m.scene.Maneuver != nil || m.combatScene != ss.CombatSceneID {
		s.publishMapState(ss, m.scene)
	}
}

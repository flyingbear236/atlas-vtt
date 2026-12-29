package server

import (
	"cmp"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	defs "planar/internal/definition"
	"planar/internal/dice"
	geom "planar/internal/geometry"
)

const maxPreparedActions = 128

var errReactionOnly = fmt.Errorf("Действие доступно только как подготовленная реакция")

// A preparation is an explicit opt-in to a ruleset action, not an action
// execution. Ordinary action costs are checked and debited at execution.
// A separate, non-refundable preparation price may be declared.
type reactionRule struct {
	Policies         []string
	Policy           string
	Timeout          time.Duration
	Interrupt        string
	Help             *helpRule
	Trigger          string
	Radius, Angle    float64
	MinRadius        float64
	Visibility, Auto bool
	Reserve, Only    bool
	EndTurn          bool
	TargetWhen       string
	TargetFilter     *Expression
	Targets          string
	Priority, Uses   int64
	PrepareCosts     [][]actionCostEntry
}

func (r *reactionRule) spatialTrigger() bool {
	return r.Trigger == "appearance" || r.Trigger == "enter" || r.Trigger == "exit" || r.Trigger == "before_exit"
}

func parseReaction(raw any, stats map[string]defs.StatDefinition) (*reactionRule, error) {
	if raw == nil {
		return nil, nil
	}
	f, ok := raw.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("reaction requires a table")
	}
	r := &reactionRule{Angle: 360, Visibility: true, Targets: "opposite", Uses: 1}
	for key, value := range f {
		valid := true
		switch key {
		case "policies", "policy", "timeout", "interrupt", "effect", "kind", "tag", "bonus", "sides", "modifier", "strategy", "early", "self", "when":
			continue // Cross-field constraints are checked after parsing the trigger.
		case "trigger":
			r.Trigger, valid = value.(string)
		case "radius", "angle", "min_radius":
			var n float64
			switch v := value.(type) {
			case int64:
				n = float64(v)
			case float64:
				n = v
			default:
				valid = false
			}
			valid = valid && geom.ValidNumber(n)
			if key == "radius" {
				r.Radius = n
			} else if key == "min_radius" {
				r.MinRadius = n
			} else {
				r.Angle = n
			}
		case "visibility":
			r.Visibility, valid = value.(bool)
		case "auto":
			r.Auto, valid = value.(bool)
		case "end_turn":
			r.EndTurn, valid = value.(bool)
		case "reserve_cost":
			r.Reserve, valid = value.(bool)
		case "targets":
			r.Targets, valid = value.(string)
		case "only":
			r.Only, valid = value.(bool)
		case "target_when":
			r.TargetWhen, valid = value.(string)
			valid = valid && strings.TrimSpace(r.TargetWhen) != ""
		case "priority":
			r.Priority, valid = value.(int64)
		case "uses":
			r.Uses, valid = value.(int64)
		case "prepare_cost":
			costs, err := parseActionCosts(value, stats)
			if err != nil {
				return nil, err
			}
			r.PrepareCosts = costs
		default:
			valid = false
		}
		if !valid {
			return nil, fmt.Errorf("invalid reaction.%s", key)
		}
	}
	if err := r.parsePolicies(f); err != nil {
		return nil, err
	}
	if r.Help != nil {
		return r, nil
	}
	if r.Trigger == "before_exit" {
		for _, k := range []string{"prepare_cost", "uses", "reserve_cost", "end_turn", "min_radius", "angle", "auto"} {
			if f[k] != nil {
				return nil, fmt.Errorf("reaction.%s: before_exit is not a preparation", k)
			}
		}
	}
	if _, exists := f["min_radius"]; !exists {
		r.MinRadius = r.Radius
	} else if r.Trigger == "defend" || r.MinRadius <= 0 || r.MinRadius > r.Radius {
		return nil, fmt.Errorf("invalid reaction.min_radius")
	}
	if r.EndTurn && !r.spatialTrigger() {
		return nil, fmt.Errorf("reaction.end_turn requires a spatial preparation")
	}
	if !r.spatialTrigger() && r.Trigger != "defend" || r.Radius < 0 || r.Radius > maxVisionWorldRadius || r.Trigger != "defend" && r.Radius <= 0 || r.Angle <= 0 || r.Angle > 360 || r.Uses < 1 || r.Uses > 16 || r.Priority < -10000 || r.Priority > 10000 || r.Targets != "opposite" && r.Targets != "all" && r.Targets != "players" && r.Targets != "npc" || r.Trigger == "appearance" && !r.Visibility || r.Reserve && r.Uses != 1 {
		return nil, fmt.Errorf("invalid reaction parameters")
	}
	if !r.spatialTrigger() {
		r.Radius, r.MinRadius = 0, 0
	}
	return r, nil
}

// A restricted character-action frame uses the same executor, permissions,
// costs and roll steps. A reply can include a fixed impact calculation.
// Choices and map writes cannot be run inside an interrupted frame.
func reactionFrameSupported(a compiledAction) bool {
	// Only fixed impact calculations are allowed in check replies.
	// validateActionCallGraph checks the actual callee after compilation.
	reply := a.reaction != nil && a.reaction.Help != nil && a.reaction.Help.Effect == "reply"
	for _, step := range a.steps {
		if step.check != nil {
			return false
		}
	}
	if a.movement != nil || a.callOnly || a.compound && !reply || a.hasChoice || a.selector != "self" && a.selector != "select(character)" && a.selector != "" {
		return false
	}
	for _, step := range a.steps {
		if step.kind == "choice" || step.call != nil && !reply {
			return false
		}
	}
	for _, b := range a.consequenceBlocks() {
		if b.area != nil || b.door != "" {
			return false
		}
	}
	return true
}

type preparedAction struct {
	ID, Owner, Floor, Turn string
	Registry               uint64
	OwnerIDs               []string
	Reserved               map[string]int64
	Request                ActionExecutionRequest
	X, Y, Heading          float64
	Radius                 float64
	Remaining              int64
}

type preparationCommand struct {
	Request  ActionExecutionRequest `json:"request"`
	CancelID string                 `json:"cancelId,omitempty"`
	TurnID   string                 `json:"turnId,omitempty"`
	// Zero uses the authored radius; resizing requires an authored minimum.
	Radius float64 `json:"radius,omitempty"`
}

type preparationView struct {
	ID        string            `json:"id"`
	TokenID   string            `json:"tokenId"`
	ActionID  string            `json:"actionId"`
	SourceID  string            `json:"sourceId,omitempty"`
	Name      string            `json:"name"`
	Trigger   string            `json:"trigger"`
	Radius    float64           `json:"radius"`
	Angle     float64           `json:"angle"`
	Remaining int64             `json:"remaining"`
	X         float64           `json:"x"`
	Y         float64           `json:"y"`
	Heading   float64           `json:"heading"`
	Floor     string            `json:"floorId"`
	CanCancel bool              `json:"canCancel"`
	Reserved  map[string]int64  `json:"reserved,omitempty"`
	StatNames map[string]string `json:"statNames,omitempty"`
}

func (p preparedAction) leftPosition(t Token) bool {
	return t.ID != "" && (t.FloorID != p.Floor || t.X != p.X || t.Y != p.Y)
}

func preparationOwner(ss *Session, scene *Scene, p preparedAction) (*Member, Token, *reactionRule, bool) {
	t := scene.Tokens[p.Request.ActorTokenID]
	m := ss.Members[p.Owner]
	a := ss.Ruleset.actionPlans[p.Request.ActionID]
	if ss.CombatSceneID != scene.ID || p.Registry != ss.RegistryRevision || p.Remaining <= 0 || m == nil || m.Revoked || t.ID == "" || t.CharacterInstanceID != p.Request.CharacterID || !memberCanControlToken(m, t) || !slices.Equal(p.OwnerIDs, t.OwnerIDs) || !initiativeContains(scene, t.ID) || a.reaction == nil || a.reaction.Trigger != "before_exit" && scene.Initiative.Active == t.ID && scene.Initiative.TurnID != p.Turn {
		return nil, t, nil, false
	}
	if a.reaction.spatialTrigger() && p.leftPosition(t) || ss.tokenCombatError(scene, t) != nil {
		return nil, t, nil, false
	}
	if p.Request.SourceID != "" || a.reaction.Trigger == "before_exit" {
		reg, err := ss.movementRegistry()
		if err != nil || !grantedReaction(ss.CharacterInstances[t.CharacterInstanceID], reg, ActionSource{ActionID: p.Request.ActionID, SourceID: p.Request.SourceID}) {
			return nil, t, nil, false
		}
	}
	return m, t, a.reaction, true
}

// Logical holds exclude ordinary spending without debiting the character.
// A hold disappears when the preparation expires or is cancelled. Actual
// action costs are recalculated and debited by the normal executor.
func reservedReactionCosts(ss *Session, scene *Scene, cid, except string) map[string]int64 {
	if scene == nil || ss.CombatSceneID != scene.ID {
		return nil
	}
	var held map[string]int64
	if ss.Ruleset.hasCheckReactions() {
		reserveHelp := func(root *actionProgress) {
			if root.SceneID != scene.ID {
				return
			}
			active := activeActionProgress(root)
			if active.Help == nil {
				return
			}
			for _, option := range active.Help.Options {
				if !option.Joined || option.Character != cid || option.ID == except || active.Help.Waiting && len(option.Targets) == 0 {
					continue
				}
				rule := ss.Ruleset.actionPlans[option.ActionID].reaction
				t := scene.Tokens[option.Token]
				if rule == nil || rule.Help == nil || active.Definition != ss.RegistryRevision || !option.matches(t) {
					continue
				}
				reg, err := rollRegistry(ss)
				if err != nil || !grantedReaction(ss.CharacterInstances[cid], reg, option.ActionSource) {
					continue
				}
				if held == nil {
					held = map[string]int64{}
				}
				price := rule.Help.Price
				held[price.resource] = min(defs.MaxSafeInteger, held[price.resource]+price.amount)
			}
		}
		for _, root := range ss.PendingActions {
			reserveHelp(root)
		}
		if m := scene.Maneuver; m != nil && m.Wait != nil && m.Wait.Reaction != nil && m.Wait.Reaction.Progress != nil {
			reserveHelp(m.Wait.Reaction.Progress)
		}
	}
	for _, p := range scene.Preparations {
		if p.ID == except || p.Request.CharacterID != cid || len(p.Reserved) == 0 {
			continue
		}
		if _, _, _, ok := preparationOwner(ss, scene, p); !ok {
			continue
		}
		if held == nil {
			held = map[string]int64{}
		}
		for k, v := range p.Reserved {
			held[k] = min(defs.MaxSafeInteger, held[k]+v)
		}
	}
	return held
}

func projectPreparations(ss *Session, scene *Scene, p *peer) []preparationView {
	var out []preparationView
	for _, prep := range scene.Preparations {
		owner, t, r, ok := preparationOwner(ss, scene, prep)
		if !ok || !(memberIsGM(p.member) && !p.playerPreview || owner.ID == p.member.ID && peerCanControlToken(p, t)) {
			continue
		}
		var names map[string]string
		if len(prep.Reserved) > 0 {
			names = make(map[string]string, len(prep.Reserved))
			for stat := range prep.Reserved {
				names[stat] = ss.Ruleset.Registry.Stats[stat].Name
			}
		}
		out = append(out, preparationView{prep.ID, t.ID, prep.Request.ActionID, prep.Request.SourceID, ss.Ruleset.Registry.Actions[prep.Request.ActionID].Name, r.Trigger, prep.Radius, r.Angle, prep.Remaining, prep.X, prep.Y, prep.Heading, prep.Floor, scene.Maneuver == nil, prep.Reserved, names})
	}
	return out
}

type reactionNotice struct {
	Owner, Scene, Message string
	After                 *actionJournalEntry
}

func publishReactionNotices(s *Server, ss *Session, notices []reactionNotice) {
	for _, n := range notices {
		for p := range s.peers {
			if p.session == ss.ID && p.sceneID == n.Scene && (p.member.ID == n.Owner || memberIsGM(p.member) && !p.playerPreview) {
				message := map[string]any{"type": "reactionNotice", "sceneId": n.Scene, "message": n.Message}
				if n.After != nil {
					if after := audienceForAction(ss, p).presentationID(n.After); after != "" {
						message["afterRollId"] = after
					}
				}
				s.send(p, message)
			}
		}
	}
}
func (b *effectClockBatch) reactionNotice(scene *Scene, owner, message string) {
	b.reactionNotices = append(b.reactionNotices, reactionNotice{Owner: owner, Scene: scene.ID, Message: message})
}
func prunePreparations(ss *Session, scene *Scene) []reactionNotice {
	if len(scene.Preparations) == 0 {
		return nil
	}
	var notices []reactionNotice
	next := make([]preparedAction, 0, len(scene.Preparations))
	for _, p := range scene.Preparations {
		_, t, _, ok := preparationOwner(ss, scene, p)
		if ok {
			next = append(next, p)
			continue
		}
		reason := "условия подготовки изменились"
		if ss.CombatSceneID != scene.ID {
			reason = "бой завершён"
		} else if scene.Initiative.Active == p.Request.ActorTokenID && scene.Initiative.TurnID != p.Turn {
			reason = "наступил следующий ход"
		} else if r := ss.Ruleset.actionPlans[p.Request.ActionID].reaction; r != nil && r.spatialTrigger() && p.leftPosition(t) {
			reason = "персонаж покинул позицию"
		}
		name := ss.Ruleset.Registry.Actions[p.Request.ActionID].Name
		notices = append(notices, reactionNotice{Owner: p.Owner, Scene: scene.ID, Message: "Подготовка «" + name + "» снята: " + reason})
	}
	if len(next) != len(scene.Preparations) {
		scene.Preparations = next
	}
	return notices
}

func (b *effectClockBatch) prepareReaction(scene *Scene, peer *peer, c Command) error {
	if c.Seq == 0 || c.Preparation == nil || peer.playerPreview || b.ss.CombatSceneID != scene.ID || scene.Maneuver != nil || peer.sceneID != scene.ID || !previewContextMatches(peer, c) {
		return fmt.Errorf("Подготовка сейчас недоступна")
	}
	p := c.Preparation
	b.reactionNotices = append(b.reactionNotices, prunePreparations(b.ss, scene)...)
	if p.CancelID != "" {
		for i, v := range scene.Preparations {
			if v.ID == p.CancelID && (memberIsGM(peer.member) && !peer.playerPreview || v.Owner == peer.member.ID && peerCanControlToken(peer, scene.Tokens[v.Request.ActorTokenID])) {
				scene.Preparations = slices.Delete(slices.Clone(scene.Preparations), i, i+1)
				b.reactionNotice(scene, v.Owner, "Подготовка отменена, резерв освобождён")
				return nil
			}
		}
		return fmt.Errorf("Подготовка недоступна")
	}
	if p.TurnID != scene.Initiative.TurnID {
		return fmt.Errorf("Ход изменился, подготовьте действие заново")
	}
	req := p.Request
	t := scene.Tokens[req.ActorTokenID]
	a := b.ss.Ruleset.actionPlans[req.ActionID]
	r := a.reaction
	if r == nil || r.Help != nil || r.Trigger == "before_exit" || t.ID == "" || t.ID != scene.Initiative.Active || req.CharacterID != t.CharacterInstanceID || req.Target != nil || req.TargetTokenID != "" || req.Point != nil || !peerCanControlToken(peer, t) || b.ss.tokenCombatError(scene, t) != nil || !reactionFrameSupported(a) {
		return fmt.Errorf("Подготовка доступна только в свой ход для разрешённого действия")
	}
	if len(scene.Preparations) >= maxPreparedActions || slices.ContainsFunc(scene.Preparations, func(v preparedAction) bool { return v.Request.CharacterID == t.CharacterInstanceID }) {
		return fmt.Errorf("У персонажа уже есть подготовка или достигнут лимит")
	}
	radius, err := r.selectedRadius(p.Radius)
	if err != nil {
		return err
	}
	var run actionExecution
	run.callContext = &actionCallContext{reactionParams: &reactionParameters{Radius: radius, MaxRadius: r.Radius, MinRadius: r.MinRadius, Angle: r.Angle}}
	if err := run.prepare(b.ss, scene.ID, peer.member, req, nil); err != nil {
		return err
	}
	// Unreserved execution may be funded by a later refill.
	if err := run.chargeActionCosts(a, req.ModeID); err != nil && (r.Reserve || !errors.Is(err, errBudgetInsufficient)) {
		return err
	}
	if r.spatialTrigger() && scene.MapTools.Calibration.MetersPerUnit <= 0 {
		return fmt.Errorf("Масштаб сцены не задан")
	}
	var reserved map[string]int64
	if r.Reserve {
		reserved = map[string]int64{}
		for _, change := range run.result.Payment {
			stat := strings.TrimSuffix(strings.TrimPrefix(change.Field, "stat."), ".current")
			if change.Before.Type() != defs.StatTypeInteger || change.After.Type() != defs.StatTypeInteger {
				return fmt.Errorf("Резервирование поддерживает целочисленные ресурсы")
			}
			current := min(change.Before.Integer(), run.actorState.Resources[stat].Initial.Integer())
			if n := current - change.After.Integer(); n > 0 {
				reserved[stat] = n
			}
		}
	}
	var payment actionPayment
	if len(r.PrepareCosts) > 0 {
		price := compiledAction{costScope: "always"}
		var err error
		payment, err = price.selectPayment(r.PrepareCosts, run.registry, run.actorState, run.frame, true, false, reserved)
		if err != nil {
			return err
		}
	}
	// Verify the combined price before touching any saved state.
	for stat, held := range reserved {
		resource := run.actorState.Resources[stat]
		available := min(resource.Current.Integer(), resource.Initial.Integer())
		for _, d := range payment.debits {
			if d.stat == stat {
				available = d.after.Integer()
			}
		}
		if available < held {
			return errBudgetInsufficient
		}
	}
	if len(payment.debits) > 0 {
		draft := b.ss.CharacterInstances[t.CharacterInstanceID]
		for _, d := range payment.debits {
			draft = WithResourceCurrent(draft, d.stat, d.after)
		}
		b.stage(draft)
		b.markMechanical(draft.ID)
		delete(b.ss.combatBlockCache, draft.ID)
	}

	scene.Preparations = append(slices.Clone(scene.Preparations), preparedAction{ID: id(), Owner: peer.member.ID, Floor: t.FloorID, Turn: scene.Initiative.TurnID, Registry: b.ss.RegistryRevision, OwnerIDs: slices.Clone(t.OwnerIDs), Reserved: reserved, Request: req, X: t.X, Y: t.Y, Heading: t.LookAngle, Radius: radius, Remaining: r.Uses})
	if r.EndTurn {
		return b.endPreparedTurn(scene)
	}
	return nil
}

func preparedByID(scene *Scene, id string) (preparedAction, bool) {
	for _, p := range scene.Preparations {
		if p.ID == id {
			return p, true
		}
	}
	return preparedAction{}, false
}
func consumePreparation(scene *Scene, id string) {
	for i, p := range scene.Preparations {
		if p.ID == id {
			next := slices.Clone(scene.Preparations)
			next[i].Remaining--
			if next[i].Remaining <= 0 {
				next = slices.Delete(next, i, i+1)
			}
			scene.Preparations = next
			return
		}
	}
}

func reactionTarget(ss *Session, scene *Scene, owner, target Token, r *reactionRule) bool {
	if owner.ID == target.ID || owner.CharacterInstanceID == target.CharacterInstanceID || target.ID == "" || target.CharacterInstanceID == "" || target.FloorID != owner.FloorID || target.Hidden || target.Opacity <= 0 || !initiativeContains(scene, target.ID) {
		return false
	}
	return r.Targets == "all" || r.Targets == "opposite" && ss.auraNPC(owner) != ss.auraNPC(target) || r.Targets == "npc" && ss.auraNPC(target) || r.Targets == "players" && !ss.auraNPC(target)
}

// A short-lived filter context is shared by candidates of one path query.
// A new context is used at the boundary and on acceptance, so preceding
// effects and changes of allegiance/health cannot leave stale decisions.
type reactionFilterContext struct {
	ss       *Session
	registry *EffectiveRegistry
	stats    map[string]map[string]any
	failed   bool
}

func (c *reactionFilterContext) statValues(cid string) map[string]any {
	if c.failed {
		return nil
	}
	if c.registry == nil {
		registry, err := rollRegistry(c.ss)
		if err != nil {
			c.failed = true
			return nil
		}
		c.registry = &registry
		c.stats = map[string]map[string]any{}
	}
	if v, ok := c.stats[cid]; ok {
		return v
	}
	// Cache failed projections too, but only within this candidate scan.
	c.stats[cid] = nil
	instance, ok := c.ss.CharacterInstances[cid]
	if !ok {
		return nil
	}
	preset := c.registry.Presets[instance.PresetID]
	state, err := projectCharacterStats(instance, &preset, *c.registry, nil, nil, false)
	if err != nil {
		return nil
	}
	if state.StatValues == nil {
		state.StatValues = map[string]any{}
	}
	c.stats[cid] = state.StatValues
	return state.StatValues
}

func (c *reactionFilterContext) matches(owner, target Token, r *reactionRule) bool {
	if r.TargetFilter == nil {
		return r.TargetWhen == ""
	}
	value, ok := c.evaluate(owner, target, r.TargetFilter)
	return ok && value.flag
}

func (c *reactionFilterContext) evaluate(owner, target Token, program *Expression) (exprValue, bool) {
	actorStats, targetStats := c.statValues(owner.CharacterInstanceID), c.statValues(target.CharacterInstanceID)
	if actorStats == nil || targetStats == nil {
		return exprValue{}, false
	}
	bindings := make(map[string]any, len(actorStats)+len(targetStats))
	if scene := c.ss.Scenes[c.ss.CombatSceneID]; scene != nil {
		bindings["combat.turn"] = scene.Initiative.TurnID
	}
	for address, value := range actorStats {
		bindings[address] = value
	}
	for address, value := range targetStats {
		bindings["target."+address] = value
	}
	for _, dep := range program.Dependencies {
		root, key, found := strings.Cut(dep, ".appearance.")
		game := !found
		if game {
			root, key, found = strings.Cut(dep, ".tags.")
		}
		if !found {
			continue
		}
		characterID := owner.CharacterInstanceID
		if root == "target" {
			characterID = target.CharacterInstanceID
		}
		if game {
			bindings[dep] = c.ss.CharacterInstances[characterID].Generation.tag(key)
			continue
		}
		if record := c.ss.CharacterInstances[characterID].Appearance; record != nil {
			bindings[dep] = record.Tag(key)
		}
	}
	frame := ExpressionFrame{Bindings: bindings}
	value, err := frame.Evaluate(program)
	return value, err == nil
}

func reactionTargetMatches(ss *Session, owner, target Token, r *reactionRule) bool {
	context := reactionFilterContext{ss: ss}
	return context.matches(owner, target, r)
}

// A spatial preparation is armed only by a subsequent foreign turn.
// A defensive response may also answer a genuine enemy reaction on the
// owner's turn, never the creation of the preparation itself.
func preparationArmed(scene *Scene, p preparedAction, r *reactionRule) bool {
	return r.Trigger == "before_exit" || r.Trigger == "defend" || scene.Initiative.TurnID != p.Turn && scene.Initiative.Active != p.Request.ActorTokenID
}

func inPreparedZone(scene *Scene, p preparedAction, r *reactionRule, t Token) bool {
	scale := scene.MapTools.Calibration.MetersPerUnit
	if scale <= 0 {
		return false
	}
	dx, dy := t.X-p.X, t.Y-p.Y
	if math.Hypot(dx, dy)*scale > p.Radius+1e-8 {
		return false
	}
	return dx == 0 && dy == 0 || r.Angle >= 360 || math.Abs(math.Remainder(math.Atan2(dy, dx)*180/math.Pi-p.Heading, 360)) <= r.Angle/2+1e-9
}

func angularPathCut(cuts []float64, p auraPath, x, y, angle float64) []float64 {
	a := angle * math.Pi / 180
	dx, dy := math.Cos(a), math.Sin(a)
	return auraRoots(cuts, 0, (p.To.X-p.From.X)*dy-(p.To.Y-p.From.Y)*dx, (p.From.X-x)*dy-(p.From.Y-y)*dx)
}
func radialPathCuts(cuts []float64, p auraPath, x, y, radius, heading, angle float64) []float64 {
	dx, dy := p.To.X-p.From.X, p.To.Y-p.From.Y
	ax, ay := p.From.X-x, p.From.Y-y
	cuts = auraRoots(cuts, dx*dx+dy*dy, 2*(ax*dx+ay*dy), ax*ax+ay*ay-radius*radius)
	if angle < 360 {
		cuts = angularPathCut(cuts, p, x, y, heading-angle/2)
		cuts = angularPathCut(cuts, p, x, y, heading+angle/2)
	}
	return cuts
}
func ignoresPreparedHeading(ss *Session, scene *Scene) bool {
	if ss.CombatSceneID != scene.ID {
		return false
	}
	rule := rulesetTurnCost(ss)
	return rule == nil || !rule.Enabled || rule.Percent == 0
}

func reactionSightPass(ss *Session, scene *Scene, owner Token) sightPass {
	return buildSightPass(ss, scene, auraPath{owner, owner}, scene.ObstacleSettings.FieldOfView && ignoresPreparedHeading(ss, scene))
}

func reactionSees(ss *Session, scene *Scene, owner, target Token) bool {
	return reactionSightPass(ss, scene, owner).sees(owner, target)
}

// Return the first false-to-true interval. The event pose must itself pass
// the predicate, including strict obstacle-edge semantics.
func firstPathEntry(cuts []float64, predicate func(float64) bool) (float64, bool) {
	slices.Sort(cuts)
	previous := predicate(0)
	for i := 1; i < len(cuts); i++ {
		lo, hi := cuts[i-1], cuts[i]
		if hi <= lo {
			continue
		}
		mid := (lo + hi) / 2
		inside := predicate(mid)
		if inside && !previous {
			return visibleBoundary(lo, mid, predicate), true
		}
		previous = inside
	}
	if !previous && predicate(1) {
		return 1, true
	}
	return 0, false
}

type preparedEvent struct {
	ID        string
	Fraction  float64
	Before    bool
	Intrinsic *preparedAction
}

func (b *effectClockBatch) reactionEvents(scene *Scene, path auraPath) []preparedEvent {
	if b.ss.CombatSceneID != scene.ID || path.From.X == path.To.X && path.From.Y == path.To.Y {
		return nil
	}
	events := b.exitEvents(scene, path)
	if len(scene.Preparations) == 0 {
		sortReactionEvents(b.ss, scene, events)
		return events
	}
	ignoreHeading := scene.ObstacleSettings.FieldOfView && ignoresPreparedHeading(b.ss, scene)
	for _, p := range scene.Preparations {
		if b.maneuver != nil && slices.Contains(b.maneuver.ReactionSeen, p.ID) {
			continue
		}
		_, owner, r, ok := preparationOwner(b.ss, scene, p)
		if !ok || !r.spatialTrigger() || !preparationArmed(scene, p, r) || !reactionTarget(b.ss, scene, owner, path.From, r) {
			continue
		}
		scale := scene.MapTools.Calibration.MetersPerUnit
		if scale <= 0 {
			continue
		}
		radius := p.Radius / scale
		// Reject the majority of preparations before doing lens or wall queries.
		dx, dy := path.To.X-path.From.X, path.To.Y-path.From.Y
		q := 0.0
		if length := dx*dx + dy*dy; length > 0 {
			q = max(0, min(1, ((p.X-path.From.X)*dx+(p.Y-path.From.Y)*dy)/length))
		}
		near := path.at(q)
		if math.Hypot(near.X-p.X, near.Y-p.Y) > radius+1e-8 {
			continue
		}
		cuts := radialPathCuts([]float64{0, 1}, path, p.X, p.Y, radius, p.Heading, r.Angle)
		zone := func(f float64) bool { return inPreparedZone(scene, p, r, path.at(f)) }
		predicate := zone
		var pass sightPass
		if r.Visibility {
			pass = buildSightPass(b.ss, scene, auraPath{owner, owner}, ignoreHeading)
		}
		if r.Trigger == "appearance" {
			cuts = append(cuts, pass.cuts(path, nil)...)
			predicate = func(f float64) bool { return zone(f) && pass.sees(owner, path.at(f)) }
		}
		var f float64
		if r.Trigger == "exit" {
			f, ok = firstPathExit(cuts, zone)
		} else {
			f, ok = firstPathEntry(cuts, predicate)
		}
		if ok && (!r.Visibility || r.Trigger == "appearance" || pass.sees(owner, path.at(f))) {
			events = append(events, preparedEvent{ID: p.ID, Fraction: f, Before: r.Trigger == "exit"})
		}
	}
	sortReactionEvents(b.ss, scene, events)
	return events
}

func sortReactionEvents(ss *Session, scene *Scene, events []preparedEvent) {
	// Build an initiative index only if contacts actually tie.
	var ranks map[string]int
	slices.SortFunc(events, func(a, b preparedEvent) int {
		if d := cmp.Compare(a.Fraction, b.Fraction); d != 0 {
			return d
		}
		if a.Before != b.Before {
			if a.Before {
				return -1
			}
			return 1
		}
		x, y := a.source(scene), b.source(scene)
		rx, ry := ss.Ruleset.actionPlans[x.Request.ActionID].reaction, ss.Ruleset.actionPlans[y.Request.ActionID].reaction
		if rx != nil && ry != nil {
			if d := cmp.Compare(ry.Priority, rx.Priority); d != 0 {
				return d
			}
		}
		if ranks == nil {
			ranks = make(map[string]int, len(scene.Initiative.Entries))
			for i, e := range scene.Initiative.Entries {
				ranks[e.TokenID] = i
			}
		}
		if d := cmp.Compare(ranks[x.Request.ActorTokenID], ranks[y.Request.ActorTokenID]); d != 0 {
			return d
		}
		return cmp.Compare(a.ID, b.ID)
	})
}

// A suspended frame is server-owned; the client only receives an offer or a
// roll button with the maneuver version. One defensive frame may nest inside
// the original or prepared attack; defensive frames never trigger another.
// Values are authoritative and frozen at the offer, including across nested answers.
type reactionParameters struct {
	Radius, MaxRadius, MinRadius, Angle, Distance float64
	Active                                        bool
}

func (r *reactionRule) selectedRadius(request float64) (float64, error) {
	if request == 0 {
		return r.Radius, nil
	}
	if r.Trigger == "defend" || !geom.ValidNumber(request) || request < r.MinRadius || request > r.Radius || request <= 0 {
		return 0, fmt.Errorf("Недопустимый радиус подготовки")
	}
	return request, nil
}
func bindReactionParameters(bindings map[string]any, r *reactionRule, p *reactionParameters) {
	if r == nil {
		delete(bindings, "reaction")
		return
	}
	if p == nil {
		p = &reactionParameters{Radius: r.Radius, MaxRadius: r.Radius, MinRadius: r.MinRadius, Angle: r.Angle}
	}
	bindings["reaction"] = map[string]any{"radius": p.Radius, "max_radius": p.MaxRadius, "min_radius": p.MinRadius, "angle": p.Angle, "distance": p.Distance, "active": p.Active}
}

type reactionFrame struct {
	Intrinsic     *preparedAction `json:",omitempty"`
	SourceObject  string          `json:",omitempty"`
	Deadline      time.Time
	Parameters    reactionParameters
	PreparationID string
	Owner         string
	Request       ActionExecutionRequest
	Progress      *actionProgress
	Reaction      bool
	Auto          bool
	TargetToken   string
}

// A server-selected event target can bypass the view's directional filter.
// For a spatial reaction, check distance and occlusion before granting it.
func (f reactionFrame) eventTargetTokenID(ss *Session, scene *Scene, r *reactionRule) string {
	if !f.Reaction || r == nil || f.TargetToken == "" || f.Request.TargetTokenID != f.TargetToken {
		return ""
	}
	if !r.spatialTrigger() || scene.ObstacleSettings.FieldOfView && ignoresPreparedHeading(ss, scene) &&
		reactionSees(ss, scene, scene.Tokens[f.Request.ActorTokenID], scene.Tokens[f.TargetToken]) {
		return f.TargetToken
	}
	return ""
}

func reactionRequest(ss *Session, p preparedAction, target Token) ActionExecutionRequest {
	req := p.Request
	if ss.Ruleset.actionPlans[req.ActionID].selector == "select(character)" {
		req.Target = &ActionInstanceRef{CharacterID: target.CharacterInstanceID}
		req.TargetTokenID = target.ID
	}
	return req
}

func reactionPeer(ss *Session, scene *Scene, f reactionFrame) *peer {
	t := scene.Tokens[f.Request.ActorTokenID]
	return &peer{member: ss.Members[f.Owner], sceneID: scene.ID, session: ss.ID, floorID: t.FloorID, activeTokenID: t.ID, visionMode: visionSelected}
}
func reactionPreflight(ss *Session, scene *Scene, f reactionFrame) error {
	_, err := reactionPrice(ss, scene, f)
	return err
}
func reactionPrice(ss *Session, scene *Scene, f reactionFrame) ([]actionModeCost, error) {
	p := reactionPeer(ss, scene, f)
	req := f.Request
	plan := ss.Ruleset.actionPlans[req.ActionID]
	if p.member == nil || p.member.Revoked || !sceneVisible(scene, p.member) || f.Intrinsic == nil && !reactionFrameSupported(plan) {
		return nil, fmt.Errorf("Действие недоступно")
	}
	a := audienceForAction(ss, p)
	a.eventTargetTokenID = f.eventTargetTokenID(ss, scene, plan.reaction)
	if err := a.validateActionActorTarget(req); err != nil {
		return nil, err
	}
	if err := a.validateSpatialRequest(req); err != nil {
		return nil, err
	}
	if scene.Tokens[req.ActorTokenID].ID == "" || !memberCanControlToken(p.member, scene.Tokens[req.ActorTokenID]) {
		return nil, fmt.Errorf("Исполнитель недоступен")
	}
	var run actionExecution
	run.callContext = &actionCallContext{reaction: f.Reaction, reservation: f.PreparationID, reactionParams: &f.Parameters, eventTargetTokenID: a.eventTargetTokenID}
	if !f.Reaction {
		run.callContext.reactionParams = nil
	}
	if err := run.prepare(ss, scene.ID, p.member, req, nil); err != nil {
		return nil, err
	}
	if plan.reaction != nil && plan.reaction.Only && !f.Reaction {
		return nil, errReactionOnly
	}
	if err := run.checkSpatial(plan, req); err != nil {
		return nil, err
	}
	if err := run.checkTargetAdmission(plan); err != nil {
		return nil, err
	}
	if f.Progress != nil {
		return nil, run.checkActionCombat()
	}
	if err := run.chargeActionCosts(plan, req.ModeID); err != nil {
		return nil, err
	}
	var costs []actionModeCost
	for _, c := range run.result.Payment {
		amount := ""
		switch c.Before.Type() {
		case defs.StatTypeInteger:
			amount = strconv.FormatInt(c.Before.Integer()-c.After.Integer(), 10)
		case defs.StatTypeNumber:
			amount = strconv.FormatFloat(c.Before.Number()-c.After.Number(), 'g', -1, 64)
		}
		if amount != "" {
			costs = append(costs, actionModeCost{StatID: strings.TrimSuffix(strings.TrimPrefix(c.Field, "stat."), ".current"), Amount: amount})
		}
	}
	return costs, nil
}

func reactionCandidate(scene *Scene, ss *Session, p preparedAction, target Token) *reactionFrame {
	intrinsic := ss.Ruleset.actionPlans[p.Request.ActionID].reaction
	if _, ok := preparedByID(scene, p.ID); !ok && (intrinsic == nil || intrinsic.Trigger != "before_exit") {
		return nil
	}
	owner, t, r, ok := preparationOwner(ss, scene, p)
	if !ok || !preparationArmed(scene, p, r) || !reactionTarget(ss, scene, t, target, r) || !reactionTargetMatches(ss, t, target, r) || r.spatialTrigger() && r.Visibility && !reactionSees(ss, scene, t, target) {
		return nil
	}
	reg, err := rollRegistry(ss)
	if err != nil {
		return nil
	}
	policy, _ := r.policy(ss, t, ActionSource{ActionID: p.Request.ActionID, SourceID: p.Request.SourceID}, reg)
	if policy == "manual" || policy == "ask" && automaticSide(scene, checkSide{TokenID: t.ID}) {
		return nil
	}
	f := reactionFrame{PreparationID: p.ID, Owner: owner.ID, Request: reactionRequest(ss, p, target), Reaction: true, Auto: policy == "auto", TargetToken: target.ID}
	if r.Trigger == "before_exit" {
		f.PreparationID = ""
		f.Intrinsic = &p
		f.SourceObject = preferenceContext(ss, t, ActionSource{ActionID: p.Request.ActionID, SourceID: p.Request.SourceID}, reg).Object
	}
	f.Parameters = reactionParameters{Radius: p.Radius, MaxRadius: r.Radius, MinRadius: r.MinRadius, Angle: r.Angle, Distance: math.Hypot(target.X-t.X, target.Y-t.Y) * scene.MapTools.Calibration.MetersPerUnit, Active: true}
	if reactionPreflight(ss, scene, f) != nil {
		return nil
	}
	return &f
}

func (m *combatManeuver) offerReaction(scene *Scene, ss *Session, p preparedAction, target Token) bool {
	f := reactionCandidate(scene, ss, p, target)
	if f == nil {
		return false
	}
	r := ss.Ruleset.actionPlans[p.Request.ActionID].reaction
	t := scene.Tokens[p.Request.ActorTokenID]
	m.Version++
	m.Wait = &maneuverWait{Reaction: f, Responder: f.Owner, Action: f.Request.ActionID, Event: auraEvent{Source: target, Target: t, Reason: r.Trigger}}
	if !f.Auto {
		m.Wait.Reaction.Deadline = ss.gameNow(scene.ID, time.Now()).Add(r.Timeout)
	}
	return true
}

func (b *effectClockBatch) offerBoundaryReactions(scene *Scene, at Token) bool {
	m := b.maneuver
	if len(m.ReactionBoundary) == 0 || at.ID == "" {
		return false
	}
	// The current prefix is not yet committed to the scene map. Use the same
	// pose for all rule checks, and restore it before the outer transaction.
	old := scene.Tokens[at.ID]
	scene.Tokens[at.ID] = at
	defer func() { scene.Tokens[at.ID] = old }()
	for len(m.ReactionBoundary) > 0 {
		key := m.ReactionBoundary[0]
		m.ReactionBoundary = m.ReactionBoundary[1:]
		if slices.Contains(m.ReactionSeen, key) {
			continue
		}
		m.ReactionSeen = append(m.ReactionSeen, key)
		p, ok := preparedByID(scene, key)
		if !ok {
			continue
		}
		_, _, r, ok := preparationOwner(b.ss, scene, p)
		if !ok || !inPreparedZone(scene, p, r, at) {
			continue
		}
		if m.offerReaction(scene, b.ss, p, at) {
			return true
		}
	}
	return false
}

func defensivePreparation(ss *Session, scene *Scene, f reactionFrame) (preparedAction, bool) {
	req := f.Request
	if req.Target == nil || req.Target.CharacterID == "" || req.TargetTokenID == "" {
		return preparedAction{}, false
	}
	actor := scene.Tokens[req.ActorTokenID]
	target := scene.Tokens[req.TargetTokenID]
	for _, p := range scene.Preparations {
		_, t, r, ok := preparationOwner(ss, scene, p)
		if ok && (r.Interrupt == "" || slices.Contains(ss.Ruleset.Registry.Actions[req.ActionID].Tags, r.Interrupt)) && preparationArmed(scene, p, r) && r.Trigger == "defend" && t.ID == target.ID && reactionTarget(ss, scene, t, actor, r) && reactionTargetMatches(ss, t, actor, r) {
			return p, true
		}
	}
	return preparedAction{}, false
}

func (b *effectClockBatch) runReactionFrame(scene *Scene, s *Server, f reactionFrame, roll bool, rng dice.DiceRNG) (*actionProgress, error) {
	// answerPrepared has just checked the live target, price and source.
	p := reactionPeer(b.ss, scene, f)
	ctx := &actionCallContext{reaction: f.Reaction, reservation: f.PreparationID, manual: !f.Auto && (f.Reaction && !b.ss.auraNPC(scene.Tokens[f.Request.ActorTokenID]) || b.ss.CombatSettings.ActionRollMode == "manual"), limits: &actionCompoundState{}}
	ctx.eventTargetTokenID = f.eventTargetTokenID(b.ss, scene, b.ss.Ruleset.actionPlans[f.Request.ActionID].reaction)
	if f.Reaction {
		ctx.reactionParams = &f.Parameters
	}
	var input *actionStepRequest
	if f.Progress != nil && roll {
		input = &actionStepRequest{ExecutionID: f.Progress.ID, Version: f.Progress.Version, StepID: f.Progress.StepID}
	}
	result, err := executeActionFrame(b.ss, scene.ID, p.member, f.Request, rng, f.Progress, input, ctx)
	if err != nil {
		return nil, err
	}
	if result.progress != nil && result.progress.Status != "waiting" && result.progress.Status != "completed" {
		return nil, fmt.Errorf("Недопустимая фаза реакции")
	}
	audience := audienceForAction(b.ss, p)
	audience.eventTargetTokenID = ctx.eventTargetTokenID
	commit, err := s.actionCommitFromResult(b.ss, audience, Command{}, f.Request, result, "", "")
	if err != nil {
		return nil, err
	}
	if result.Plan != nil && (len(result.Plan.areas) > 0 || len(result.Plan.areaBursts) > 0 || len(result.Plan.doors) > 0) {
		return nil, fmt.Errorf("Реакция не поддерживает изменение карты")
	}
	var impacted []string
	if result.Plan != nil {
		for _, c := range result.Plan.replacements {
			b.stage(c)
			b.markMechanical(c.ID)
			impacted = append(impacted, c.ID)
			delete(b.ss.combatBlockCache, c.ID)
		}
	}
	entry := commit.entry
	entry.Checkpoint = true
	entry.WorkflowID = b.maneuver.ID
	if result.progress != nil {
		entry.WorkflowState = result.progress.Status
		entry.NamedRolls = nil
	}
	if entry.Roll != nil || entry.hasAnnouncement() || result.progress == nil || result.progress.Status != "waiting" {
		b.checks = append(b.checks, entry)
	}
	var fraction *float64
	if f.Auto && b.maneuver.Phase == "" {
		v := b.maneuver.Fraction
		fraction = &v
	}
	target := ""
	if result.Target != nil {
		target = result.Target.CharacterID
	}
	b.captureActionImpact(batchImpactEvent{id: entry.ExecutionID, actor: result.Actor.CharacterID, target: target, fraction: fraction, attack: commit.attack}, impacted)
	if result.progress != nil && result.progress.Status == "waiting" {
		return result.progress, nil
	}
	if !f.Reaction && b.maneuver.Phase == "action" && scene.Initiative.Active == f.Request.ActorTokenID && scene.Initiative.Window != "" {
		b.ss.consumeTurnOption(&scene.Initiative, f.Request.ActionID)
		b.maneuver.EndTurnAfterChecks = scene.Initiative.Window == "turn_end"
	}
	return nil, nil
}

func (m *combatManeuver) waitFrame(scene *Scene, f reactionFrame) {
	t := scene.Tokens[f.Request.ActorTokenID]
	m.Version++
	m.Wait = &maneuverWait{Reaction: &f, Responder: f.Owner, Action: f.Request.ActionID, Event: auraEvent{Source: scene.Tokens[f.TargetToken], Target: t, Reason: "execute"}}
}

func (m *combatManeuver) reactionFrameValid(ss *Session, scene *Scene, f reactionFrame) bool {
	if m.RegistryRevision != ss.RegistryRevision || m.Turn != scene.Initiative.TurnID || ss.CombatSceneID != scene.ID {
		return false
	}
	if f.Intrinsic != nil {
		return m.validExit(ss, scene, f)
	}
	if f.Progress != nil {
		if compoundContextInvalid(ss, f.Progress, time.Now()) != "" {
			return false
		}
		if f.PreparationID != "" {
			owner, target := scene.Tokens[f.Request.ActorTokenID], scene.Tokens[f.TargetToken]
			r := ss.Ruleset.actionPlans[f.Request.ActionID].reaction
			if r == nil || !reactionTarget(ss, scene, owner, target, r) || !reactionTargetMatches(ss, owner, target, r) {
				return false
			}
			if r.spatialTrigger() && (!sameManeuverPoint(target, m.Path.at(m.Fraction)) || r.Visibility && !reactionSees(ss, scene, owner, target)) {
				return false
			}
		}
		return true
	}
	if f.PreparationID == "" {
		return true
	}
	prep, ok := preparedByID(scene, f.PreparationID)
	if !ok {
		return false
	}
	_, owner, r, ready := preparationOwner(ss, scene, prep)
	target := scene.Tokens[f.TargetToken]
	return ready && preparationArmed(scene, prep, r) && reactionTarget(ss, scene, owner, target, r) && reactionTargetMatches(ss, owner, target, r) &&
		(!r.spatialTrigger() || inPreparedZone(scene, prep, r, target) && (!r.Visibility || reactionSees(ss, scene, owner, target)))
}

func (b *effectClockBatch) answerPrepared(scene *Scene, s *Server, p *peer, c Command, from Token, rng dice.DiceRNG) (Token, error) {
	m := b.maneuver
	w := m.Wait
	f := *w.Reaction
	answer := c.ManeuverAnswer
	gm := memberIsGM(p.member) && !p.playerPreview
	t := scene.Tokens[f.Request.ActorTokenID]
	nested := f.Intrinsic != nil && f.Progress != nil
	if nested != (answer.Input != nil) || nested && (answer.Cancel || answer.Choice != "") {
		return from, errActionStepStale
	}
	if !nested && (!gm && (p.member.ID != f.Owner || !peerCanControlToken(p, t)) || gm && p.member.ID != f.Owner && answer.Choice == "accept") {
		return from, fmt.Errorf("Реакция назначена другому участнику")
	}
	if f.Progress != nil || w.Event.Reason == "execute" {
		if answer.Choice != "" || answer.Cancel && !gm {
			return from, fmt.Errorf("Ожидается бросок")
		}
	} else if answer.Choice != "accept" && answer.Choice != "decline" && !answer.Cancel {
		return from, fmt.Errorf("Выберите реакцию или отказ")
	}
	m.Wait = nil
	firstCheck := len(b.checks)
	if answer.Choice == "decline" || answer.Cancel {
		b.reactionNotice(scene, f.Owner, "Реакция отклонена")
	}
	if answer.Choice != "decline" && !answer.Cancel {
		valid := m.reactionFrameValid(b.ss, scene, f)
		if valid && reactionPreflight(b.ss, scene, f) == nil {
			if f.Progress == nil && w.Event.Reason != "execute" {
				// Defensive response is offered before the action rolls or pays.
				if prep, ok := defensivePreparation(b.ss, scene, f); ok && m.Suspended == nil && prep.ID != f.PreparationID {
					if m.offerReaction(scene, b.ss, prep, scene.Tokens[f.Request.ActorTokenID]) {
						m.Suspended = &f
						return from, nil
					}
				}
			}
			progress, err := b.runMovementReply(scene, s, f, p, c, rng)
			if err != nil {
				return from, err
			}
			if f.PreparationID != "" && f.Progress == nil {
				consumePreparation(scene, f.PreparationID)
			}
			if progress != nil {
				f.Progress = progress
				f.Deadline = time.Time{}
				m.waitFrame(scene, f)
				return from, nil
			}
			if rule := b.ss.Ruleset.actionPlans[f.Request.ActionID].reaction; rule != nil && rule.Interrupt != "" && m.Suspended != nil {
				m.Suspended = nil
				if len(b.checks) > firstCheck {
					entry := &b.checks[len(b.checks)-1]
					entry.Messages = append(entry.Messages, "Действие прервано до применения.")
					entry.MessageAccess = append(entry.MessageAccess, actionMessageAccess{})
				}
			}
		} else {
			b.reactionNotice(scene, f.Owner, "Реакция закрыта: цель, видимость, состояние или стоимость изменились")
		}
	}
	if m.Suspended != nil {
		root := *m.Suspended
		m.Suspended = nil
		// Recheck the attack after the defensive result; invalidated attacks do not pay.
		if m.reactionFrameValid(b.ss, scene, root) && reactionPreflight(b.ss, scene, root) == nil {
			attackCheck := len(b.checks)
			progress, err := b.runMovementReply(scene, s, root, p, c, rng)
			if err != nil {
				return from, err
			}
			if root.PreparationID != "" {
				consumePreparation(scene, root.PreparationID)
			}
			if progress != nil {
				root.Progress = progress
				root.Deadline = time.Time{}
				m.waitFrame(scene, root)
				return from, nil
			}
			// Only reciprocal shots resolved in this transaction share playback.
			if attackCheck == firstCheck+1 && len(b.checks) == attackCheck+1 &&
				f.Request.ActorTokenID == root.Request.TargetTokenID && f.Request.TargetTokenID == root.Request.ActorTokenID &&
				b.ss.Ruleset.actionPlans[f.Request.ActionID].spatialPolicy.category == "projectile" &&
				b.ss.Ruleset.actionPlans[root.Request.ActionID].spatialPolicy.category == "projectile" {
				if b.shotExchanges == nil {
					b.shotExchanges = map[int]int{}
				}
				b.shotExchanges[firstCheck], b.shotExchanges[attackCheck] = attackCheck, firstCheck
			}
		} else {
			notice := reactionNotice{Owner: root.Owner, Scene: scene.ID, Message: "Действие закрыто: условия изменились после защитного ответа"}
			if len(b.checks) > firstCheck {
				notice.After = &b.checks[len(b.checks)-1]
			}
			b.reactionNotices = append(b.reactionNotices, notice)
		}
	}
	if m.Phase == "action" {
		return from, b.validateAuraMove()
	}
	if blocked, err := b.blockedDuringMove(from); blocked || err != nil {
		m.Stopped = blocked
		return from, err
	}
	if !m.canResume(b.ss, scene, from) {
		m.Stopped = true
		return from, nil
	}
	return b.advanceManeuver(scene, from, nil, nil)
}

// Automatic responses use the same validated frame and movement prefix as
// manual responses, with the permissions of the preparation's owner.
func (b *effectClockBatch) autoPrepared(scene *Scene, s *Server, at Token) (Token, error) {
	if b.maneuver == nil {
		return at, nil
	}
	old := scene.Tokens[at.ID]
	defer func() {
		if old.ID != "" {
			scene.Tokens[old.ID] = old
		}
	}()
	for n := 0; n < maxManeuverBoundaries; n++ {
		m := b.maneuver
		if m.Wait == nil || m.Wait.Reaction == nil || !m.Wait.Reaction.Auto || m.Wait.Reaction.Progress != nil && m.Wait.Reaction.Intrinsic != nil {
			return at, nil
		}
		f := *m.Wait.Reaction
		owner := b.ss.Members[f.Owner]
		if owner == nil || owner.Revoked || !memberCanControlToken(owner, scene.Tokens[f.Request.ActorTokenID]) {
			return at, nil
		}
		scene.Tokens[at.ID] = at
		choice := "accept"
		if f.Progress != nil {
			choice = ""
		}
		next, err := b.answerPrepared(scene, s, reactionPeer(b.ss, scene, f), Command{ManeuverAnswer: &maneuverAnswer{Choice: choice}}, at, s.rollService.rng)
		if err != nil {
			return at, err
		}
		at = next
	}
	// An offer beyond the batch limit can still be answered manually.
	return at, nil
}

// A normal declared action can be interrupted before any result is applied.
func deferForDefense(ss *Session, a actionAudience, req ActionExecutionRequest) *combatManeuver {
	scene := a.scene
	if a.peer.playerPreview || scene == nil || ss.CombatSceneID != scene.ID || len(scene.Preparations) == 0 || !reactionFrameSupported(ss.Ruleset.actionPlans[req.ActionID]) || req.Target == nil || req.Target.CharacterID == "" {
		return nil
	}
	if req.ActorTokenID == "" {
		t := scene.Tokens[scene.Initiative.Active]
		if t.CharacterInstanceID != req.CharacterID || !peerCanControlToken(a.peer, t) {
			return nil
		}
		req.ActorTokenID = t.ID
	}
	if req.TargetTokenID == "" {
		for ref := range ss.characterReferences[req.Target.CharacterID] {
			if ref.SceneID != scene.ID {
				continue
			}
			t := scene.Tokens[ref.TokenID]
			if t.FloorID != scene.Tokens[req.ActorTokenID].FloorID || !a.seesTargetToken(t) {
				continue
			}
			if req.TargetTokenID != "" {
				return nil
			}
			req.TargetTokenID = t.ID
		}
	}
	if req.TargetTokenID == "" {
		return nil
	}
	f := reactionFrame{Owner: a.peer.member.ID, Request: req, TargetToken: req.TargetTokenID}
	p, ok := defensivePreparation(ss, scene, f)
	if !ok || reactionPreflight(ss, scene, f) != nil {
		return nil
	}
	t := scene.Tokens[req.ActorTokenID]
	m := &combatManeuver{ID: id(), Author: f.Owner, Turn: scene.Initiative.TurnID, RegistryRevision: ss.RegistryRevision, Path: auraPath{t, t}, RawCost: "0", Phase: "action", Suspended: &f}
	if !m.offerReaction(scene, ss, p, t) {
		return nil
	}
	return m
}

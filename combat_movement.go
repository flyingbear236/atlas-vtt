package main

import (
	"fmt"
	"math"
	"math/big"
	"slices"
)

// Movement is opt-in through the ruleset. Campaign policy defaults to own-turn,
// multiple straight segments; a GM may explicitly bypass it administratively.
type MovementPolicy struct {
	Disabled         bool `json:"disabled,omitempty"`
	AllowOutsideTurn bool `json:"allowOutsideTurn,omitempty"`
	SingleSegment    bool `json:"singleSegment,omitempty"`
}

type CombatMove struct {
	Turn             string     `json:"turn"`
	Resource         string     `json:"resource"`
	From             ScenePoint `json:"from"`
	GeometryRevision uint64     `json:"geometryRevision"`
	Scale            float64    `json:"scale"`
	FromAngle        *float64   `json:"fromAngle,omitempty"`
	ExpectedCost     *int64     `json:"expectedCost,omitempty"`
	RegistryRevision *uint64    `json:"registryRevision,omitempty"`
}

func movementResourceID(stats map[string]StatDefinition) string {
	for id, def := range stats {
		if def.Movement {
			return id
		}
	}
	return ""
}

func movementLimited(ss *Session, scene *Scene) bool {
	return scene != nil && ss.CombatSceneID == scene.ID && !ss.MovementPolicy.Disabled && movementResourceID(ss.Ruleset.Registry.Stats) != ""
}

// Turn price is a percentage of the effective full movement reserve per 5 degrees.
// The field is a regular numeric stat field, so effects and item modifiers can
// modify it without introducing a second resource or a special effect system.
type TurnCostRule struct {
	Resource string  `json:"resource"`
	Percent  float64 `json:"percent"`
	Enabled  bool    `json:"enabled"`
}

func turnCostPercent(raw any) (float64, bool) {
	v, err := exprScalar(raw)
	if err != nil || v.typ != exprNumber || v.num == nil {
		return 0, false
	}
	n, _ := v.num.Float64()
	return n, !math.IsNaN(n) && !math.IsInf(n, 0) && n >= 0
}

func rulesetTurnCost(ss *Session) *TurnCostRule {
	stat := movementResourceID(ss.Ruleset.Registry.Stats)
	def := ss.Ruleset.Registry.Stats[stat]
	if def.V04 == nil {
		return nil
	}
	raw, exists := def.V04.values["turn_cost_percent"]
	if !exists {
		return nil
	}
	percent, ok := turnCostPercent(raw)
	if !ok {
		return nil
	}
	return &TurnCostRule{Resource: stat, Percent: percent, Enabled: def.V04.values["turn_cost_enabled"] != false}
}
func paidTurns(ss *Session, scene *Scene) bool {
	if scene == nil || ss.CombatSceneID != scene.ID {
		return false
	}
	rule := rulesetTurnCost(ss)
	return rule != nil && rule.Enabled
}
func movementBudgetRequired(ss *Session, scene *Scene) bool {
	return movementLimited(ss, scene) || paidTurns(ss, scene)
}
func combatMovementTurn(scene *Scene) string {
	if scene.Initiative.MovementTurn != "" {
		return scene.Initiative.MovementTurn
	}
	return scene.Initiative.TurnID
}
func validLookAngle(a *float64) bool         { return a != nil && validNumber(*a) && *a >= 0 && *a < 360 }
func headingChange(from, to float64) float64 { return math.Abs(math.Mod(to-from+540, 360) - 180) }
func turnCost(maximum int64, from, to, percent float64) (int64, bool) {
	degrees := headingChange(from, to)
	if degrees == 0 || percent == 0 {
		return 0, true
	}
	raw := float64(maximum) * percent * degrees / 500
	if math.IsNaN(raw) || math.IsInf(raw, 0) || raw < 0 || raw > float64(MaxSafeInteger) {
		return 0, false
	}
	return max(int64(1), int64(math.Ceil(raw-1e-9))), true
}

// No rounding down: repeated sub-millimetre movements cannot become free.
func movementCost(cal MapCalibration, from, to ScenePoint) (int64, bool) {
	d, ok := cal.distanceMeters(from, to)
	if !ok || d < 0 || d*1000 > float64(1<<53-1) {
		return 0, false
	}
	if from == to {
		return 0, true
	}
	// Account for floating-point noise at exact millimetre boundaries.
	return max(int64(1), int64(math.Ceil(d*1000-1e-9))), true
}

func movementBudget(c CharacterInstance, registry EffectiveRegistry, stat string) (int64, int64, error) {
	preset := registry.Presets[c.PresetID]
	effective, err := resourceState(c, &preset, registry)
	if err != nil {
		return 0, 0, err
	}
	return movementBudgetFromState(effective, stat)
}

func movementBudgetFromState(effective EffectiveCharacter, stat string) (int64, int64, error) {
	r, ok := effective.Resources[stat]
	if !ok || r.Current.Type() != StatTypeInteger || r.Initial.Type() != StatTypeInteger {
		return 0, 0, fmt.Errorf("ресурс перемещения недоступен")
	}
	maximum := max(int64(0), r.Initial.Integer())
	return max(int64(0), min(r.Current.Integer(), maximum)), maximum, nil
}

// Turn entry is part of the existing initiative transaction. A character with
// multiple initiative tokens gets a single refill per round, as with effects.
func (b *effectClockBatch) beginMovementTurn(scene *Scene, old InitiativeState, next *InitiativeState, operation string) error {
	ss := b.ss
	if movementResourceID(ss.Ruleset.Registry.Stats) == "" {
		next.MovementTurn = ""
		next.MovementReady = nil
		next.MovementUsed = nil
		next.MovementRound = nil
		return nil
	}
	if operation == "start" || operation == "end" {
		next.MovementReady = nil
		next.MovementUsed = nil
		next.MovementRound = nil
	}
	if operation == "start" || operation == "next" || operation == "end" || old.Active != next.Active || old.Round != next.Round {
		next.MovementTurn = id()
	}
	if ss.CombatSceneID != scene.ID {
		return nil
	}
	if old.Round != next.Round {
		next.MovementRound = nil
	}
	// Prune entries to keep persisted state bounded even during roster edits.
	participants := map[string]bool{}
	for _, e := range next.Entries {
		participants[scene.Tokens[e.TokenID].CharacterInstanceID] = true
	}
	prune := func(v []string) []string {
		return slices.DeleteFunc(slices.Clone(v), func(cid string) bool { return !participants[cid] })
	}
	next.MovementReady = prune(next.MovementReady)
	next.MovementUsed = prune(next.MovementUsed)
	next.MovementRound = prune(next.MovementRound)
	if !movementBudgetRequired(ss, scene) || next.Active == "" || (operation != "start" && operation != "next" && old.Active == next.Active && old.Round == next.Round) {
		return nil
	}
	cid := scene.Tokens[next.Active].CharacterInstanceID
	if cid == "" || slices.Contains(next.MovementRound, cid) {
		return nil
	}
	c := ss.CharacterInstances[cid]
	if c.ID == "" {
		return fmt.Errorf("персонаж инициативы не найден")
	}
	if b.registry.Stats == nil {
		r, err := rollRegistry(ss)
		if err != nil {
			return err
		}
		b.registry = r
	}
	stat := movementResourceID(b.registry.Stats)
	_, maximum, err := movementBudget(c, b.registry, stat)
	if err != nil {
		return err
	}
	next.MovementRound = append(next.MovementRound, cid)
	if !slices.Contains(next.MovementReady, cid) {
		next.MovementReady = append(next.MovementReady, cid)
	}
	next.MovementUsed = slices.DeleteFunc(next.MovementUsed, func(v string) bool { return v == cid })
	if ss.refillPhase(stat, b.registry.Stats[stat]) == "turn_start" {
		b.stage(WithResourceCurrent(c, stat, IntegerStatValue(maximum)))
	}
	if b.mechanical == nil {
		b.mechanical = map[string]bool{}
	}
	b.mechanical[cid] = false
	return nil
}

// Validates before any mutation. The caller commits both state changes and the
// reliable receipt together; no intermediate movement is sent or persisted.
func validateCombatMove(ss *Session, scene *Scene, p *peer, c Command, old Token) (CharacterInstance, error) {
	bad := func(msg string) (CharacterInstance, error) { return CharacterInstance{}, fmt.Errorf("%s", msg) }
	m := c.CombatMove
	if c.Seq == 0 || m == nil || ss.CombatSceneID != scene.ID || p.sceneID != scene.ID {
		return bad("Боевое перемещение недоступно")
	}
	if old.ID == "" || !memberCanControlToken(p.member, old) || peerUsesPlayerProjection(p) && old.Hidden {
		return bad("Нет права перемещать этот токен")
	}
	v := scene.Initiative
	limited, paid := movementLimited(ss, scene), paidTurns(ss, scene)
	stat := movementResourceID(ss.Ruleset.Registry.Stats)
	if m.Turn == "" || m.Turn != combatMovementTurn(scene) || m.Resource != stat || c.Token.FloorID != old.FloorID || m.From != (ScenePoint{X: old.X, Y: old.Y}) || old.FloorID != currentFloorForPeer(p, scene) || m.RegistryRevision != nil && *m.RegistryRevision != ss.RegistryRevision {
		return bad("Позиция, ход или рулсет изменились. Повторите манёвр")
	}
	if err := ss.tokenCombatError(scene, old); err != nil {
		return CharacterInstance{}, err
	}
	cid := old.CharacterInstanceID
	if !initiativeContains(scene, old.ID) || !ss.MovementPolicy.AllowOutsideTurn && v.Active != old.ID || (limited || paid) && !slices.Contains(v.MovementReady, cid) {
		return bad("Сейчас нельзя управлять этим токеном")
	}
	floor, ok := scene.Floors[old.FloorID]
	if !ok || m.GeometryRevision != floor.GeometryRevision || m.Scale != scene.MapTools.Calibration.MetersPerUnit {
		return bad("Масштаб или геометрия изменились. Повторите манёвр")
	}
	to := ScenePoint{X: c.Token.X, Y: c.Token.Y}
	if !validNumber(to.X) || !validNumber(to.Y) {
		return bad("Некорректные координаты")
	}
	moved := to != m.From
	turned := false
	if c.LookAngle != nil {
		if !validLookAngle(c.LookAngle) || !validLookAngle(m.FromAngle) || (paid && *m.FromAngle != old.LookAngle) || !scene.ObstacleSettings.FieldOfView || resolveVisionLens(ss, cid).angle >= 360 {
			return bad("Направление взгляда изменилось или недоступно. Повторите манёвр")
		}
		turned = headingChange(old.LookAngle, *c.LookAngle) > 0
	}
	if !moved && !turned {
		return bad("Укажите перемещение или поворот")
	}
	if moved && limited && ss.MovementPolicy.SingleSegment && slices.Contains(v.MovementUsed, cid) {
		return bad("Перемещение за этот ход уже использовано")
	}
	limits := tokenMovementLimits{presets: ss.Ruleset.obstaclePlan, ignoreObstacles: !peerUsesPlayerProjection(p) && c.IgnoreObstacles}
	if moved && !scene.movementAllowed(old.FloorID, m.From, to, limits) {
		return bad(movementBlockedIssue)
	}
	if !limited && !paid {
		return CharacterInstance{}, nil
	}
	registry, err := rollRegistry(ss)
	if err != nil {
		return CharacterInstance{}, err
	}
	instance := ss.CharacterInstances[cid]
	var cost, remaining, maximum int64
	var effective EffectiveCharacter
	def := registry.Stats[stat]
	if paid && turned || limited && def.V04 != nil && def.V04.values["cost_multiplier"] != nil {
		effective, err = characterStatsForRegistry(instance, registry)
		if err != nil {
			return CharacterInstance{}, err
		}
		remaining, maximum, err = movementBudgetFromState(effective, stat)
	} else {
		remaining, maximum, err = movementBudget(instance, registry, stat)
	}
	if err != nil {
		return CharacterInstance{}, err
	}
	if limited && moved {
		cost, ok = movementCost(scene.MapTools.Calibration, m.From, to)
		if !ok {
			return bad("Масштаб сцены не задан")
		}
		if def.V04 != nil && def.V04.values["cost_multiplier"] != nil {
			multiplier, err := budgetMultiplier(effective, stat)
			if err != nil {
				return CharacterInstance{}, err
			}
			amount := new(big.Rat).Mul(big.NewRat(cost, 1), multiplier)
			q, rem := new(big.Int), new(big.Int)
			q.QuoRem(amount.Num(), amount.Denom(), rem)
			if rem.Sign() > 0 {
				q.Add(q, big.NewInt(1))
			}
			if !q.IsInt64() || q.Int64() > MaxSafeInteger {
				return bad("Стоимость перемещения слишком велика")
			}
			cost = q.Int64()
		}
	}
	if paid && turned {
		percent, ok := turnCostPercent(effective.StatValues["stat."+stat+".turn_cost_percent"])
		if !ok {
			return bad("Недопустимая стоимость поворота")
		}
		rotation, ok := turnCost(maximum, old.LookAngle, *c.LookAngle, percent)
		if !ok || rotation > MaxSafeInteger-cost {
			return bad("Стоимость поворота слишком велика")
		}
		cost += rotation
	}
	if m.ExpectedCost != nil && *m.ExpectedCost != cost {
		return bad("Стоимость манёвра изменилась. Повторите манёвр")
	}
	if cost > remaining {
		return bad("Недостаточно ресурса перемещения")
	}
	if cost == 0 {
		return CharacterInstance{}, nil
	}
	return WithResourceCurrent(instance, stat, IntegerStatValue(remaining-cost)), nil
}

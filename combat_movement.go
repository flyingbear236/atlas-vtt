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
	return ss.CombatSceneID == scene.ID && !ss.MovementPolicy.Disabled && movementResourceID(ss.Ruleset.Registry.Stats) != ""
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
	if !movementLimited(ss, scene) || next.Active == "" || (operation != "start" && operation != "next" && old.Active == next.Active && old.Round == next.Round) {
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
	if c.Seq == 0 || m == nil || !movementLimited(ss, scene) || p.sceneID != scene.ID {
		return bad("Боевое перемещение недоступно")
	}
	if old.ID == "" || !memberCanControlToken(p.member, old) || (peerUsesPlayerProjection(p) && old.Hidden) {
		return bad("Нет права перемещать этот токен")
	}
	v := scene.Initiative
	if m.Turn == "" || m.Turn != v.MovementTurn || m.Resource != movementResourceID(ss.Ruleset.Registry.Stats) || c.Token.FloorID != old.FloorID || m.From != (ScenePoint{X: old.X, Y: old.Y}) || old.FloorID != currentFloorForPeer(p, scene) {
		return bad("Позиция или ход изменились. Повторите перемещение")
	}
	cid := old.CharacterInstanceID
	if err := ss.tokenCombatError(scene, old); err != nil {
		return CharacterInstance{}, err
	}
	if !initiativeContains(scene, old.ID) || !slices.Contains(v.MovementReady, cid) || (!ss.MovementPolicy.AllowOutsideTurn && v.Active != old.ID) {
		return bad("Сейчас нельзя перемещать этот токен")
	}
	if ss.MovementPolicy.SingleSegment && slices.Contains(v.MovementUsed, cid) {
		return bad("Перемещение за этот ход уже использовано")
	}
	floor, ok := scene.Floors[old.FloorID]
	if !ok || m.GeometryRevision != floor.GeometryRevision || m.Scale != scene.MapTools.Calibration.MetersPerUnit {
		return bad("Масштаб или геометрия изменились. Повторите перемещение")
	}
	to := ScenePoint{X: c.Token.X, Y: c.Token.Y}
	cost, ok := movementCost(scene.MapTools.Calibration, m.From, to)
	if !ok || !validNumber(to.X) || !validNumber(to.Y) {
		return bad("Масштаб не задан или координаты недопустимы")
	}
	if cost == 0 {
		return bad("Укажите ненулевое перемещение")
	}
	limits := tokenMovementLimits{presets: ss.Ruleset.obstaclePlan, ignoreObstacles: !peerUsesPlayerProjection(p) && c.IgnoreObstacles}
	if !scene.movementAllowed(old.FloorID, m.From, to, limits) {
		return bad(movementBlockedIssue)
	}
	registry, err := rollRegistry(ss)
	if err != nil {
		return CharacterInstance{}, err
	}
	stat := movementResourceID(registry.Stats)
	instance := ss.CharacterInstances[cid]
	var remaining int64
	if def := registry.Stats[stat]; def.V04 != nil && def.V04.values["cost_multiplier"] != nil {
		state, err := characterStatsForRegistry(instance, registry)
		if err != nil {
			return CharacterInstance{}, err
		}
		remaining, _, err = movementBudgetFromState(state, stat)
		if err != nil {
			return CharacterInstance{}, err
		}
		multiplier, err := budgetMultiplier(state, stat)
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
	} else {
		remaining, _, err = movementBudget(instance, registry, stat)
		if err != nil {
			return CharacterInstance{}, err
		}
	}
	if cost > remaining {
		return bad("Недостаточно ресурса перемещения")
	}
	return WithResourceCurrent(instance, stat, IntegerStatValue(remaining-cost)), nil
}

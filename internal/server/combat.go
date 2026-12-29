package server

import (
	"errors"
	"fmt"
	"math"
	"math/big"
	"slices"

	defs "planar/internal/definition"
	geom "planar/internal/geometry"
	"planar/internal/maptools"
	"planar/internal/rulesource"
)

const maxCostOptions = 16

const maxCostResources = 16

func validCostScope(scope string) bool {
	return scope == "always" || scope == "combat" || scope == "outside_combat"
}

// budget controls the HUD; the legacy default scope is retained for existing
// budget/movement definitions. Any numeric resource may be used in a cost.
func resourceCostScope(d defs.StatDefinition) string {
	if d.CostScope != "" {
		return d.CostScope
	}
	if d.Budget || d.Movement {
		return "combat"
	}
	return "always"
}

func costApplies(scope string, inCombat bool) bool {
	return scope == "always" || scope == "combat" && inCombat || scope == "outside_combat" && !inCombat
}

func (a compiledAction) entryApplies(stat defs.StatDefinition, inCombat bool) bool {
	scope := a.costScope
	if scope == "" {
		scope = resourceCostScope(stat)
	}
	return costApplies(scope, inCombat)
}

var (
	errBudgetWrongTurn           = errors.New("платное действие доступно только в свой ход")
	errCombatTokenState          = errors.New("персонаж не может действовать: состояние токена")
	errBudgetNotInCombat         = errors.New("персонаж не участвует в бою")
	errBudgetInsufficient        = errors.New("недостаточно ресурсов для действия")
	errBudgetResourceUnavailable = errors.New("ресурс действия недоступен")
)

// Only these public business rejections may be forwarded to players. Other
// calculation failures can contain private ruleset data.
var publicBudgetErrors = [...]error{
	errBudgetWrongTurn, errBudgetNotInCombat, errCombatTokenState, errBudgetInsufficient, errBudgetResourceUnavailable,
	errActionModeRequired, errActionModeUnknown, errActionModeInapplicable, errActionModeCost,
}

func publicBudgetError(err error) error {
	var failure *unmetRequirement
	if errors.As(err, &failure) {
		return failure
	}
	for _, reason := range publicBudgetErrors {
		if errors.Is(err, reason) {
			return reason
		}
	}
	return nil
}

type actionCostEntry struct {
	stat    string
	raw     any
	program *Expression
}

// A table is an AND; an array of tables is an ordered OR. Each alternative
// must be affordable as a whole. Nothing is written during selection.
func parseActionCosts(raw any, stats map[string]defs.StatDefinition) ([][]actionCostEntry, error) {
	var tables []any
	switch v := raw.(type) {
	case map[string]any:
		tables = []any{v}
	case []any:
		tables = v
	case []map[string]any:
		for _, table := range v {
			tables = append(tables, table)
		}
	default:
		return nil, fmt.Errorf("cost must be a table or array of tables")
	}
	if len(tables) == 0 || len(tables) > maxCostOptions {
		return nil, fmt.Errorf("cost requires 1–16 alternatives")
	}
	options := make([][]actionCostEntry, 0, len(tables))
	for _, rawTable := range tables {
		table, ok := rawTable.(map[string]any)
		if !ok || len(table) == 0 || len(table) > maxCostResources {
			return nil, fmt.Errorf("cost alternative requires 1–16 resources")
		}
		entries := make([]actionCostEntry, 0, len(table))
		for _, stat := range defs.SortedIDs(table) {
			if stats != nil {
				d := stats[stat]
				if !d.IsResource() || (d.Type != "" && d.Type != defs.StatTypeInteger && d.Type != defs.StatTypeNumber) {
					return nil, fmt.Errorf("cost references non-numeric resource %q", stat)
				}
			}
			value := table[stat]
			if formula, ok := value.(string); ok {
				if formula == "" {
					return nil, fmt.Errorf("empty cost formula")
				}
			} else {
				switch value.(type) {
				case int64, float64:
				default:
					return nil, fmt.Errorf("cost.%s must be numeric or a formula", stat)
				}
				v, err := exprScalar(value)
				if err != nil || v.num.Sign() < 0 {
					return nil, fmt.Errorf("cost.%s must be finite and nonnegative", stat)
				}
			}
			entries = append(entries, actionCostEntry{stat: stat, raw: value})
		}
		options = append(options, entries)
	}
	return options, nil
}

func costProgramKey(i int, stat string) string {
	return rulesource.Path([]string{"cost", fmt.Sprint(i), stat})
}

func budgetRefill(d defs.StatDefinition) string {
	if d.Refill != "" {
		return d.Refill
	}
	if d.Movement {
		return "turn_start"
	}
	if d.Budget {
		return "turn_end"
	}
	return "never"
}

func budgetMultiplier(state EffectiveCharacter, stat string) (*big.Rat, error) {
	raw, ok := state.StatValues["stat."+stat+".cost_multiplier"]
	if !ok {
		return big.NewRat(1, 1), nil
	}
	v, err := exprScalar(raw)
	if err != nil || v.typ != exprNumber || v.num.Sign() < 0 {
		return nil, fmt.Errorf("stat.%s.cost_multiplier must be nonnegative", stat)
	}
	return v.num, nil
}

// Use decimal rational arithmetic before converting a number resource back to
// its persisted representation. Integer resources round upward, never down.
func budgetDebit(resource EffectiveResource, cost *big.Rat) (defs.StatValue, bool, error) {
	return debitBudgetAmount(resource, roundedBudgetCost(resource.Current, cost))
}

func roundedBudgetCost(current defs.StatValue, cost *big.Rat) *big.Rat {
	if current.Type() != defs.StatTypeInteger || cost.IsInt() {
		return cost
	}
	q := new(big.Int).Quo(cost.Num(), cost.Denom())
	return new(big.Rat).SetInt(q.Add(q, big.NewInt(1)))
}

func debitBudgetAmount(resource EffectiveResource, amount *big.Rat) (defs.StatValue, bool, error) {
	before := resource.Current
	if amount.Sign() == 0 {
		return before, true, nil
	}
	current, err := exprScalar(before)
	if err != nil || current.typ != exprNumber {
		return defs.StatValue{}, false, fmt.Errorf("invalid budget current")
	}
	maximum, err := exprScalar(resource.Initial)
	if err != nil || maximum.typ != exprNumber {
		return defs.StatValue{}, false, fmt.Errorf("invalid budget maximum")
	}
	available := current.num
	if available.Cmp(maximum.num) > 0 {
		available = maximum.num
	}
	if available.Cmp(amount) < 0 {
		return before, false, nil
	}
	left := new(big.Rat).Sub(available, amount)
	var after defs.StatValue
	if before.Type() == defs.StatTypeInteger {
		if !left.IsInt() || !left.Num().IsInt64() {
			return defs.StatValue{}, false, fmt.Errorf("integer budget overflow")
		}
		after, err = tomlStatValue(left.Num().Int64(), before.Type())
	} else {
		after, err = tomlStatValue(left, before.Type())
	}
	if err != nil {
		return defs.StatValue{}, false, err
	}
	if after == before {
		return defs.StatValue{}, false, fmt.Errorf("cost is below resource precision")
	}
	return after, true, nil
}

type actionCostDebit struct {
	stat          string
	before, after defs.StatValue
}

type actionPayment struct {
	debits    []actionCostDebit
	costs     []actionModeCost
	costKnown bool
}

func (entry actionCostEntry) amount(state EffectiveCharacter, frame *ExpressionFrame) (*big.Rat, error) {
	var v exprValue
	var err error
	if entry.program != nil {
		v, err = frame.Evaluate(entry.program)
	} else {
		v, err = exprScalar(entry.raw)
	}
	if err != nil {
		return nil, err
	}
	if v.typ != exprNumber || v.num.Sign() < 0 {
		return nil, fmt.Errorf("cost.%s must be nonnegative", entry.stat)
	}
	mult, err := budgetMultiplier(state, entry.stat)
	if err != nil {
		return nil, err
	}
	cost, err := checkedRat(new(big.Rat).Mul(v.num, mult))
	return cost.num, err
}

func (entry actionCostEntry) debit(state EffectiveCharacter, frame *ExpressionFrame) (actionCostDebit, *big.Rat, bool, error) {
	resource, ok := state.Resources[entry.stat]
	if !ok {
		return actionCostDebit{}, nil, false, fmt.Errorf("%w: %s", errBudgetResourceUnavailable, entry.stat)
	}
	amount, err := entry.amount(state, frame)
	if err != nil {
		return actionCostDebit{}, nil, false, err
	}
	amount = roundedBudgetCost(resource.Current, amount)
	after, ok, err := debitBudgetAmount(resource, amount)
	return actionCostDebit{entry.stat, resource.Current, after}, amount, ok, err
}

func (a compiledAction) selectPayment(costs [][]actionCostEntry, registry EffectiveRegistry, state EffectiveCharacter, frame *ExpressionFrame, inCombat, preview bool, reservations ...map[string]int64) (actionPayment, error) {
	var firstFailed []actionCostEntry
	for _, option := range costs {
		payment := actionPayment{costKnown: true}
		affordable, active := true, false
		for _, entry := range option {
			stat := registry.Stats[entry.stat]
			if !a.entryApplies(stat, inCombat) {
				continue
			}
			active = true
			debit, amount, ok, err := entry.debit(state, frame)
			if err != nil {
				return actionPayment{}, err
			}
			if ok && len(reservations) > 0 {
				if held := reservations[0][entry.stat]; held > 0 && (debit.after.Type() != defs.StatTypeInteger || debit.after.Integer() < held) {
					ok = false
				}
			}
			if !ok {
				affordable = false
				break
			}
			if preview && amount.Sign() > 0 {
				payment.costs = append(payment.costs, actionModeCost{StatID: entry.stat, Amount: amount.RatString()})
			} else if !preview && debit.after != debit.before {
				payment.debits = append(payment.debits, debit)
			}
		}
		// Inactive alternatives cannot bypass an active price.
		if !active {
			continue
		}
		if affordable {
			return payment, nil
		}
		if firstFailed == nil {
			firstFailed = option
		}
	}
	if firstFailed != nil {
		var payment actionPayment
		if preview {
			payment = a.previewUnaffordablePayment(firstFailed, registry, state, frame.Bindings, inCombat)
		}
		return payment, errBudgetInsufficient
	}
	return actionPayment{costKnown: true}, nil
}

// Quote the first active alternative for display when none can be paid.
// The extra reads use their own frame so they cannot affect selection.
func (a compiledAction) previewUnaffordablePayment(option []actionCostEntry, registry EffectiveRegistry, state EffectiveCharacter, bindings map[string]any, inCombat bool) actionPayment {
	frame := ExpressionFrame{Bindings: bindings}
	payment := actionPayment{costKnown: true}
	for _, entry := range option {
		if !a.entryApplies(registry.Stats[entry.stat], inCombat) {
			continue
		}
		amount, err := entry.amount(state, &frame)
		resource, ok := state.Resources[entry.stat]
		if err != nil || !ok {
			return actionPayment{}
		}
		if amount.Sign() > 0 {
			payment.costs = append(payment.costs, actionModeCost{StatID: entry.stat, Amount: roundedBudgetCost(resource.Current, amount).RatString()})
		}
	}
	return payment
}

func (r *actionExecution) checkActionCombat() error {
	if r.callContext != nil && r.callContext.forcedCheck {
		return nil
	}
	if r.session.CombatSceneID != "" && r.session.CombatSceneID == r.plan.SceneID {
		if !r.combatParticipant {
			return errBudgetNotInCombat
		}
		state := r.actorState
		if r.ordinaryActorState != nil {
			state = *r.ordinaryActorState
		}
		if status := combatStatusFor(r.session.tokenStateRules(r.registry), state); status != nil && status.Block {
			return errCombatTokenState
		}
	}
	return nil
}

func (r *actionExecution) chargeActionCosts(action compiledAction, modeID string) error {
	if err := r.checkActionCombat(); err != nil {
		return err
	}
	inCombat := r.session.CombatSceneID == r.plan.SceneID
	cid := r.refs["actor"].CharacterID
	if rule := action.reaction; rule != nil && rule.Help != nil && rule.Help.Effect == "reply" {
		// The offer and its reservation both use the fixed check price.
		// Ordinary action multipliers and scopes must not change it on click.
		if r.callContext == nil || !r.callContext.reaction {
			return errReactionOnly
		}
		start := len(r.plan.Changes)
		_, ok, err := r.helpPrice(helpOption{Character: cid, ID: r.callContext.reservation}, rule, true)
		if err != nil {
			return err
		}
		if !ok {
			return errBudgetInsufficient
		}
		r.recordActionPayment(start)
		return nil
	}
	costs, frame := action.costs, r.frame
	if len(action.modes) != 0 || modeID != "" {
		mode, err := action.mode(modeID)
		if err != nil {
			return err
		}
		modeFrame := ExpressionFrame{Bindings: frame.Bindings, observeRead: frame.observeRead, observeStep: frame.observeStep}
		if err := mode.check(&modeFrame); err != nil {
			if _, ok := err.(*unmetRequirement); ok || err == errActionModeInapplicable {
				return err
			}
			return fmt.Errorf("%w: %w", errActionModeInapplicable, err)
		}
		r.result.ModeID, r.result.ModeName = mode.id, mode.name
		r.appendTraceStep(ActionTraceStep{Kind: "check", Name: "mode", Result: mode.name})
		costs = mode.costs
		frame = &ExpressionFrame{Bindings: frame.Bindings, observeRead: frame.observeRead, observeStep: frame.observeStep}
	} else if overrides, ok := r.session.CombatSettings.Costs[r.result.ActionID]; ok && !action.callOnly {
		costs = nil
		if len(overrides) > 0 {
			var entries []actionCostEntry
			for _, stat := range defs.SortedIDs(overrides) {
				entries = append(entries, actionCostEntry{stat: stat, raw: overrides[stat]})
			}
			costs = [][]actionCostEntry{entries}
		}
	}
	paymentState := r.actorState
	if r.ordinaryActorState != nil {
		paymentState.Resources = r.ordinaryActorState.Resources
	}
	except := ""
	if r.callContext != nil {
		except = r.callContext.reservation
	}
	held := reservedReactionCosts(r.session, r.session.Scenes[r.plan.SceneID], cid, except)
	payment, err := action.selectPayment(costs, r.registry, paymentState, frame, inCombat, false, held)
	if err != nil {
		if modeID != "" && publicBudgetError(err) == nil {
			return fmt.Errorf("%w: %w", errActionModeCost, err)
		}
		return err
	}
	if len(payment.debits) == 0 {
		return nil
	}
	if inCombat && !r.combatOwnTurn && !action.offTurn && (r.callContext == nil || !r.callContext.reaction) {
		return errBudgetWrongTurn
	}
	draft := r.draft(cid)
	if draft.ResourceCurrent == nil {
		draft.ResourceCurrent = map[string]defs.StatValue{}
	}
	start := len(r.plan.Changes)
	for _, d := range payment.debits {
		draft.ResourceCurrent[d.stat] = d.after
		field := "stat." + d.stat + ".current"
		r.plan.Changes = append(r.plan.Changes, ActionChange{Instance: r.refs["actor"], Field: field, Before: d.before, After: d.after})
	}
	r.recordActionPayment(start)
	r.plan.replacements[cid] = draft
	return nil
}

func (r *actionExecution) recordActionPayment(start int) {
	r.result.Payment = r.plan.Changes[start:len(r.plan.Changes):len(r.plan.Changes)]
	for _, change := range r.result.Payment {
		r.appendTraceStep(ActionTraceStep{Kind: "change", Name: "cost: " + change.Field, Before: traceScalar(change.Before.Interface()), Result: traceScalar(change.After.Interface())})
	}
}

// Refills use effective (possibly derived or modified) maxima. The caller
// invokes this once per character per turn, after the corresponding phase.
func (b *effectClockBatch) refillBudgets(cid, phase string) error {
	if cid == "" {
		return nil
	}
	var ids []string
	for _, definitions := range []map[string]defs.StatDefinition{b.ss.Ruleset.Registry.Stats, b.ss.CampaignDefinitions.Stats} {
		for id, d := range definitions {
			if d.IsResource() && (!d.Movement || d.Budget || !b.ss.MovementPolicy.Disabled) && b.ss.refillPhase(id, d) == phase && !(d.Movement && phase == "turn_start" && !b.ss.MovementPolicy.Disabled) {
				ids = append(ids, id)
			}
		}
	}
	if len(ids) == 0 {
		return nil
	}
	slices.Sort(ids)
	return b.refillResources(cid, ids, false)
}

func (b *effectClockBatch) refillResources(cid string, ids []string, naturalMaximum bool) error {
	c := b.ss.CharacterInstances[cid]
	if c.ID == "" {
		return fmt.Errorf("персонаж инициативы не найден")
	}
	var state EffectiveCharacter
	if !naturalMaximum {
		if b.registry.Stats == nil {
			registry, err := rollRegistry(b.ss)
			if err != nil {
				return err
			}
			b.registry = registry
		}
		preset := b.registry.Presets[c.PresetID]
		var err error
		state, err = resourceState(c, &preset, b.registry)
		if err != nil {
			return err
		}
	}
	draft := cloneCharacterInstance(c)
	changed := false
	if draft.ResourceCurrent == nil {
		draft.ResourceCurrent = map[string]defs.StatValue{}
	}
	for _, id := range ids {
		if naturalMaximum {
			if _, overridden := draft.ResourceCurrent[id]; overridden {
				delete(draft.ResourceCurrent, id)
				changed = true
			}
			continue
		}
		r, ok := state.Resources[id]
		if !ok {
			// Legacy campaign resources are optional per character. Only
			// ruleset-defined resources are guaranteed to be present.
			if b.registry.Stats[id].V04 == nil {
				continue
			}
			return fmt.Errorf("ресурс %s недоступен", id)
		}
		value := r.Initial
		switch value.Type() {
		case defs.StatTypeInteger:
			value = defs.IntegerStatValue(max(0, value.Integer()))
		case defs.StatTypeNumber:
			value = defs.NumberStatValue(math.Max(0, value.Number()))
		default:
			return fmt.Errorf("некорректный ресурс %s", id)
		}
		if r.Current != value || draft.ResourceCurrent[id] != value {
			draft.ResourceCurrent[id] = value
			changed = true
		}
	}
	if changed {
		b.stage(draft)
		if b.mechanical == nil {
			b.mechanical = map[string]bool{}
		}
		b.mechanical[cid] = false
	}
	return nil
}

type CombatMove struct {
	Turn             string          `json:"turn"`
	Resource         string          `json:"resource"`
	From             geom.ScenePoint `json:"from"`
	GeometryRevision uint64          `json:"geometryRevision"`
	Scale            float64         `json:"scale"`
	FromAngle        *float64        `json:"fromAngle,omitempty"`
	ExpectedCost     *int64          `json:"expectedCost,omitempty"`
	RegistryRevision *uint64         `json:"registryRevision,omitempty"`
}

func movementResourceID(stats map[string]defs.StatDefinition) string {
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
	raw, exists := def.V04.Values()["turn_cost_percent"]
	if !exists {
		return nil
	}
	percent, ok := turnCostPercent(raw)
	if !ok {
		return nil
	}
	return &TurnCostRule{Resource: stat, Percent: percent, Enabled: def.V04.Values()["turn_cost_enabled"] != false}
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

func validLookAngle(a *float64) bool { return a != nil && geom.ValidNumber(*a) && *a >= 0 && *a < 360 }

func headingChange(from, to float64) float64 { return math.Abs(math.Mod(to-from+540, 360) - 180) }

func turnCost(maximum int64, from, to, percent float64) (int64, bool) {
	degrees := headingChange(from, to)
	if degrees == 0 || percent == 0 {
		return 0, true
	}
	raw := float64(maximum) * percent * degrees / 500
	if math.IsNaN(raw) || math.IsInf(raw, 0) || raw < 0 || raw > float64(defs.MaxSafeInteger) {
		return 0, false
	}
	return max(int64(1), int64(math.Ceil(raw-1e-9))), true
}

// No rounding down: repeated sub-millimetre movements cannot become free.
func movementCost(cal maptools.MapCalibration, from, to geom.ScenePoint) (int64, bool) {
	distance, ok := movementDistanceMM(cal, from, to)
	if !ok {
		return 0, false
	}
	if from == to {
		return 0, true
	}
	// Account for floating-point noise at exact millimetre boundaries.
	return max(int64(1), int64(math.Ceil(distance-1e-9))), true
}

func movementDistanceMM(cal maptools.MapCalibration, from, to geom.ScenePoint) (float64, bool) {
	d, ok := cal.DistanceMeters(from, to)
	if !ok || d < 0 || d*1000 > float64(1<<53-1) {
		return 0, false
	}
	return d * 1000, true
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
	if !ok || r.Current.Type() != defs.StatTypeInteger || r.Initial.Type() != defs.StatTypeInteger {
		return 0, 0, fmt.Errorf("ресурс перемещения недоступен")
	}
	maximum := max(int64(0), r.Initial.Integer())
	return max(int64(0), min(r.Current.Integer(), maximum)), maximum, nil
}

// Turn entry is part of the existing initiative transaction. A character with
// multiple initiative tokens gets a single refill per round, as with effects.
func (b *effectClockBatch) beginMovementTurn(scene *Scene, old maptools.InitiativeState, next *maptools.InitiativeState, operation string) error {
	ss := b.ss
	if next.Rolling || movementResourceID(ss.Ruleset.Registry.Stats) == "" {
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
		b.stage(WithResourceCurrent(c, stat, defs.IntegerStatValue(maximum)))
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
	return planCombatMove(ss, scene, p, c, old, nil)
}

type movementPreviewModel struct {
	Multiplier  string   `json:"multiplier"`
	TurnPercent *float64 `json:"turnPercent,omitempty"`
	Remaining   int64    `json:"remaining"`
	Maximum     int64    `json:"maximum"`
}

type movementPreviewResult struct {
	Exit           *exitPreview `json:"exit,omitempty"`
	validateIntent bool
	Cost           int64                 `json:"cost"`
	AreaEntries    []string              `json:"areaEntries"`
	Model          *movementPreviewModel `json:"model,omitempty"`
}

func planCombatMove(ss *Session, scene *Scene, p *peer, c Command, old Token, preview *movementPreviewResult, crossings ...*[]crossingHit) (CharacterInstance, error) {
	bad := func(msg string) (CharacterInstance, error) { return CharacterInstance{}, fmt.Errorf("%s", msg) }
	m := c.CombatMove
	if c.Seq == 0 && preview == nil || m == nil || ss.CombatSceneID != scene.ID || p.sceneID != scene.ID {
		return bad("Боевое перемещение недоступно")
	}
	if old.ID == "" || !memberCanControlToken(p.member, old) || peerUsesPlayerProjection(p) && old.Hidden {
		return bad("Нет права перемещать этот токен")
	}
	v := scene.Initiative
	limited, paid := movementLimited(ss, scene), paidTurns(ss, scene)
	stat := movementResourceID(ss.Ruleset.Registry.Stats)
	if m.Turn == "" || m.Turn != combatMovementTurn(scene) || m.Resource != stat || c.Token.FloorID != old.FloorID || m.From != (geom.ScenePoint{X: old.X, Y: old.Y}) || old.FloorID != currentFloorForPeer(p, scene) || m.RegistryRevision != nil && *m.RegistryRevision != ss.RegistryRevision {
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
	to := geom.ScenePoint{X: c.Token.X, Y: c.Token.Y}
	if !geom.ValidNumber(to.X) || !geom.ValidNumber(to.Y) {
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
	if moved {
		if err := ss.checkMovementLinks(scene, old, to, "", c.at); err != nil {
			return CharacterInstance{}, err
		}
		if _, err := ss.followerPaths(scene, old, to, limits, c.at, false); err != nil {
			return CharacterInstance{}, err
		}
	}
	// Confirm ambiguous area entries independently of deduplication of grants.
	var entered func(AreaEffect)
	if preview != nil {
		preview.AreaEntries = []string{}
		player := peerUsesPlayerProjection(p)
		var view *peerVision
		entered = func(a AreaEffect) {
			if player && a.PublicPreview && view == nil && scene.ObstacleSettings.FieldOfView {
				view = visionForPeer(ss, scene, p, old.FloorID)
			}
			if !player || a.PublicPreview && areaVisibleToPlayer(ss, scene, a, old.FloorID, p.region, view) {
				preview.AreaEntries = append(preview.AreaEntries, a.ID)
			}
		}
	}
	hits, err := movementCrossings(ss, scene, old.FloorID, m.From, to, limits.ignoreObstacles, entered)
	if err != nil {
		return CharacterInstance{}, err
	}
	if len(crossings) > 0 {
		*crossings[0] = hits
	}
	if !limited && !paid {
		if preview != nil {
			if !peerUsesPlayerProjection(p) || !slices.ContainsFunc(hits, func(h crossingHit) bool { return !h.Public }) {
				preview.Model = &movementPreviewModel{Multiplier: "1"}
			}
			return CharacterInstance{}, nil
		}
		if len(hits) == 0 {
			return CharacterInstance{}, nil
		}
	}
	registry, err := rollRegistry(ss)
	if err != nil {
		return CharacterInstance{}, err
	}
	instance := ss.CharacterInstances[cid]
	if !limited && !paid {
		return applyCrossingGrants(ss, registry, instance, hits)
	}
	var cost, remaining, maximum int64
	var effective EffectiveCharacter
	if paid && (turned || preview != nil) || limited && registry.statPlan != nil {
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
	held := reservedReactionCosts(ss, scene, cid, "")[stat]
	available := max(0, remaining-held)
	multiplierText := "1"
	var spans []terrainSpan
	if limited && moved {
		cost, ok = movementCost(scene.MapTools.Calibration, m.From, to)
		if !ok {
			return bad("Масштаб сцены не задан")
		}
		local := localCrossingGrants(hits)
		if len(scene.Areas) != 0 {
			spans, err = ss.terrainSpans(scene, maneuverPath(old, c), registry, stat, local)
			if err != nil {
				return CharacterInstance{}, err
			}
		}
		if len(local) > 0 && len(spans) == 0 {
			preset := registry.Presets[instance.PresetID]
			effective, err = projectSpatialCharacterStats(instance, &preset, registry, local, nil)
			if err != nil {
				return CharacterInstance{}, err
			}
		}
		if registry.statPlan != nil {
			multiplier, err := budgetMultiplier(effective, stat)
			if err != nil {
				return CharacterInstance{}, err
			}
			if len(spans) > 0 {
				multiplier = terrainMultiplier(spans)
			}
			if preview != nil {
				multiplierText = multiplier.RatString()
			}
			amount := new(big.Rat).Mul(big.NewRat(cost, 1), multiplier)
			if len(spans) > 0 {
				amount = terrainAmount(amount)
			}
			q, rem := new(big.Int), new(big.Int)
			q.QuoRem(amount.Num(), amount.Denom(), rem)
			if rem.Sign() > 0 {
				q.Add(q, big.NewInt(1))
			}
			if !q.IsInt64() || q.Int64() > defs.MaxSafeInteger {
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
		if !ok || rotation > defs.MaxSafeInteger-cost {
			return bad("Стоимость поворота слишком велика")
		}
		cost += rotation
	}
	if preview != nil {
		preview.Cost = cost
		model := &movementPreviewModel{Multiplier: multiplierText, Remaining: available, Maximum: maximum}
		if paid {
			if percent, valid := turnCostPercent(effective.StatValues["stat."+stat+".turn_cost_percent"]); valid {
				model.TurnPercent = &percent
			} else {
				model = nil
			}
		}
		if !peerUsesPlayerProjection(p) || !slices.ContainsFunc(hits, func(h crossingHit) bool { return !h.Public }) {
			if len(spans) == 0 {
				preview.Model = model
			}
		}
	}
	if m.ExpectedCost != nil && *m.ExpectedCost != cost {
		return bad("Стоимость манёвра изменилась. Повторите манёвр")
	}
	if cost > available && (preview == nil || !preview.validateIntent) {
		return bad("Недостаточно ресурса перемещения")
	}
	if preview != nil {
		return CharacterInstance{}, nil
	}
	if cost == 0 && !slices.ContainsFunc(hits, func(h crossingHit) bool { return h.Rule.Duration != nil }) {
		return CharacterInstance{}, nil
	}
	if cost != 0 {
		instance = WithResourceCurrent(instance, stat, defs.IntegerStatValue(remaining-cost))
	}
	return applyCrossingGrants(ss, registry, instance, hits)
}

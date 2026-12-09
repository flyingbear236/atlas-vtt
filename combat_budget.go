package main

import (
	"errors"
	"fmt"
	"math"
	"math/big"
	"slices"
)

const maxCostOptions = 16
const maxCostResources = 16

func validCostScope(scope string) bool {
	return scope == "always" || scope == "combat" || scope == "outside_combat"
}

// budget controls the HUD; the legacy default scope is retained for existing
// budget/movement definitions. Any numeric resource may be used in a cost.
func resourceCostScope(d StatDefinition) string {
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

func (a compiledAction) entryApplies(stat StatDefinition, inCombat bool) bool {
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
func parseActionCosts(raw any, stats map[string]StatDefinition) ([][]actionCostEntry, error) {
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
		for _, stat := range sortedDefinitionIDs(table) {
			if stats != nil {
				d := stats[stat]
				if !d.IsResource() || (d.Type != "" && d.Type != StatTypeInteger && d.Type != StatTypeNumber) {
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
	return rulesetPath([]string{"cost", fmt.Sprint(i), stat})
}
func budgetRefill(d StatDefinition) string {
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
func budgetDebit(resource EffectiveResource, cost *big.Rat) (StatValue, bool, error) {
	return debitBudgetAmount(resource, roundedBudgetCost(resource.Current, cost))
}

func roundedBudgetCost(current StatValue, cost *big.Rat) *big.Rat {
	if current.Type() != StatTypeInteger || cost.IsInt() {
		return cost
	}
	q := new(big.Int).Quo(cost.Num(), cost.Denom())
	return new(big.Rat).SetInt(q.Add(q, big.NewInt(1)))
}

func debitBudgetAmount(resource EffectiveResource, amount *big.Rat) (StatValue, bool, error) {
	before := resource.Current
	if amount.Sign() == 0 {
		return before, true, nil
	}
	current, err := exprScalar(before)
	if err != nil || current.typ != exprNumber {
		return StatValue{}, false, fmt.Errorf("invalid budget current")
	}
	maximum, err := exprScalar(resource.Initial)
	if err != nil || maximum.typ != exprNumber {
		return StatValue{}, false, fmt.Errorf("invalid budget maximum")
	}
	available := current.num
	if available.Cmp(maximum.num) > 0 {
		available = maximum.num
	}
	if available.Cmp(amount) < 0 {
		return before, false, nil
	}
	left := new(big.Rat).Sub(available, amount)
	var after StatValue
	if before.Type() == StatTypeInteger {
		if !left.IsInt() || !left.Num().IsInt64() {
			return StatValue{}, false, fmt.Errorf("integer budget overflow")
		}
		after, err = tomlStatValue(left.Num().Int64(), before.Type())
	} else {
		after, err = tomlStatValue(left, before.Type())
	}
	if err != nil {
		return StatValue{}, false, err
	}
	if after == before {
		return StatValue{}, false, fmt.Errorf("cost is below resource precision")
	}
	return after, true, nil
}

type actionCostDebit struct {
	stat          string
	before, after StatValue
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

func (a compiledAction) selectPayment(costs [][]actionCostEntry, registry EffectiveRegistry, state EffectiveCharacter, frame *ExpressionFrame, inCombat, preview bool) (actionPayment, error) {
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
	costs, frame := action.costs, r.frame
	if len(action.modes) != 0 || modeID != "" {
		mode, err := action.mode(modeID)
		if err != nil {
			return err
		}
		modeFrame := ExpressionFrame{Bindings: frame.Bindings, observeRead: frame.observeRead, observeStep: frame.observeStep}
		applicable, err := mode.applicable(&modeFrame)
		if err != nil {
			return fmt.Errorf("%w: %w", errActionModeInapplicable, err)
		}
		if !applicable {
			return errActionModeInapplicable
		}
		r.result.ModeID, r.result.ModeName = mode.id, mode.name
		r.appendTraceStep(ActionTraceStep{Kind: "check", Name: "mode", Result: mode.name})
		costs = mode.costs
		frame = &ExpressionFrame{Bindings: frame.Bindings, observeRead: frame.observeRead, observeStep: frame.observeStep}
	} else if overrides, ok := r.session.CombatSettings.Costs[r.result.ActionID]; ok && !action.callOnly {
		costs = nil
		if len(overrides) > 0 {
			var entries []actionCostEntry
			for _, stat := range sortedDefinitionIDs(overrides) {
				entries = append(entries, actionCostEntry{stat: stat, raw: overrides[stat]})
			}
			costs = [][]actionCostEntry{entries}
		}
	}
	paymentState := r.actorState
	if r.ordinaryActorState != nil {
		paymentState.Resources = r.ordinaryActorState.Resources
	}
	payment, err := action.selectPayment(costs, r.registry, paymentState, frame, inCombat, false)
	if err != nil {
		if modeID != "" && publicBudgetError(err) == nil {
			return fmt.Errorf("%w: %w", errActionModeCost, err)
		}
		return err
	}
	if len(payment.debits) == 0 {
		return nil
	}
	if inCombat && !r.combatOwnTurn {
		return errBudgetWrongTurn
	}
	draft := r.draft(cid)
	if draft.ResourceCurrent == nil {
		draft.ResourceCurrent = map[string]StatValue{}
	}
	start := len(r.plan.Changes)
	for _, d := range payment.debits {
		draft.ResourceCurrent[d.stat] = d.after
		field := "stat." + d.stat + ".current"
		r.plan.Changes = append(r.plan.Changes, ActionChange{Instance: r.refs["actor"], Field: field, Before: d.before, After: d.after})
		r.appendTraceStep(ActionTraceStep{Kind: "change", Name: "cost: " + field, Before: traceScalar(d.before.Interface()), Result: traceScalar(d.after.Interface())})
	}
	r.result.Payment = r.plan.Changes[start:len(r.plan.Changes):len(r.plan.Changes)]
	r.plan.replacements[cid] = draft
	return nil
}

// Refills use effective (possibly derived or modified) maxima. The caller
// invokes this once per character per turn, after the corresponding phase.
func (b *effectClockBatch) refillBudgets(cid, phase string) error {
	if cid == "" {
		return nil
	}
	var ids []string
	for _, definitions := range []map[string]StatDefinition{b.ss.Ruleset.Registry.Stats, b.ss.CampaignDefinitions.Stats} {
		for id, d := range definitions {
			if d.IsResource() && (!d.Movement || d.Budget || !b.ss.MovementPolicy.Disabled) && b.ss.refillPhase(id, d) == phase && !(d.Movement && phase == "turn_start" && !b.ss.MovementPolicy.Disabled) {
				ids = append(ids, id)
			}
		}
	}
	if len(ids) == 0 {
		return nil
	}
	if b.registry.Stats == nil {
		r, err := rollRegistry(b.ss)
		if err != nil {
			return err
		}
		b.registry = r
	}
	c := b.ss.CharacterInstances[cid]
	if c.ID == "" {
		return fmt.Errorf("персонаж инициативы не найден")
	}
	preset := b.registry.Presets[c.PresetID]
	state, err := resourceState(c, &preset, b.registry)
	if err != nil {
		return err
	}
	draft := cloneCharacterInstance(c)
	changed := false
	if draft.ResourceCurrent == nil {
		draft.ResourceCurrent = map[string]StatValue{}
	}
	slices.Sort(ids)
	for _, id := range ids {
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
		case StatTypeInteger:
			value = IntegerStatValue(max(0, value.Integer()))
		case StatTypeNumber:
			value = NumberStatValue(math.Max(0, value.Number()))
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

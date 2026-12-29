package server

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	defs "planar/internal/definition"
	"planar/internal/rulesource"
)

// Access-only lists don't certify distance. Never send the predicate itself.
func (a compiledAction) admissionPreview(actor CharacterInstance) (list, checksRange bool) {
	list = a.needsAdmissionList(actor)
	return list, list && a.targetWhen != nil && a.rangeLimit != nil
}

// ActionPreview describes the known parts of a roll without throwing dice or
// applying its consequences. Previews are projected from the same actor state
// as the character sheet, so changing equipment requires no dependency index.
type ActionPreview struct {
	TargetAdmission bool                  `json:"targetAdmission,omitempty"`
	ChecksRange     bool                  `json:"targetRangeChecked,omitempty"`
	ActionID        string                `json:"actionId"`
	SourceID        string                `json:"sourceId,omitempty"`
	Formula         string                `json:"formula,omitempty"`
	Parts           []ActionPreviewPart   `json:"parts,omitempty"`
	Notes           []string              `json:"notes,omitempty"`
	Named           []ActionPreview       `json:"named,omitempty"`
	Label           string                `json:"label,omitempty"`
	Modes           []actionModePreview   `json:"modes,omitempty"`
	ItemSpends      []itemSpendView       `json:"itemSpends,omitempty"`
	Staged          bool                  `json:"staged,omitempty"`
	Phases          []actionPhasePreview  `json:"phases,omitempty"`
	ReactionQuotes  []reactionRadiusQuote `json:"reactionQuotes,omitempty"`
	work            int
}

type actionPhasePreview struct {
	ID          string              `json:"id"`
	Name        string              `json:"name"`
	Kind        string              `json:"kind"`
	Description string              `json:"description,omitempty"`
	Formula     string              `json:"formula,omitempty"`
	Conditional bool                `json:"conditional,omitempty"`
	Parts       []ActionPreviewPart `json:"parts,omitempty"`
	Notes       []string            `json:"notes,omitempty"`
}

func appendActionPhases(phases []actionPhasePreview, ruleset RulesetSnapshot, actionID string, registry EffectiveRegistry, bindings map[string]any, prefix string, conditional bool) []actionPhasePreview {
	action := ruleset.actionPlans[actionID]
	var localBindings map[string]any
	for i, step := range action.steps {
		if len(phases) >= maxActionSteps {
			break
		}
		if !step.conditional && len(step.locals) != 0 {
			if localBindings == nil {
				localBindings = maps.Clone(bindings)
				bindings = localBindings
			}
			for _, local := range step.locals {
				frame := ExpressionFrame{Bindings: bindings}
				if value, err := frame.Evaluate(local.program); err == nil && value.typ == local.typ {
					localBindings[rulesource.Path([]string{"local", local.name})] = value.scalar()
				}
			}
		}
		phase := actionPhasePreview{ID: prefix + step.id, Name: step.name, Kind: step.kind, Description: step.description, Conditional: conditional || step.conditional}
		switch step.kind {
		case "target":
			if prefix != "" {
				continue
			}
			if phase.Name == "" {
				phase.Name = "Выбрать цель"
			}
		case "roll":
			if step.check != nil && step.check.role == "target" {
				phases = append(phases, phase)
				continue
			}
			if step.check != nil && step.check.pools[0] != nil {
				phase.Parts = step.check.pools[0].preview(bindings)
				phases = append(phases, phase)
				continue
			}
			frame := ExpressionFrame{Bindings: bindings}
			roll := step.program
			formula := roll
			// A separate calculation may add modifiers to the raw die. Preview
			// its expression with a symbolic reference to the same roll.
			if step.next == i+1 && step.next < len(action.steps) {
				next := action.steps[step.next]
				address := rulesource.Path([]string{"result", step.id})
				if next.kind == "calculate" && slices.Contains(next.program.Dependencies, address) {
					frame.Locals = map[string]*Expression{address: roll}
					formula = next.program
				}
			}
			var preview ActionPreview
			appendPreviewExpression(&preview, formula.root, &frame, registry, 1)
			if formula != roll && !previewContainsDicePart(preview.Parts) {
				preview = ActionPreview{}
				appendPreviewExpression(&preview, roll.root, &frame, registry, 1)
				preview.Notes = appendPreviewNote(preview.Notes, "Итог рассчитывается при выполнении")
			}
			phase.Formula = roll.traceFormula
			phase.Parts, phase.Notes = preview.Parts, preview.Notes
		case "call":
			if !step.call.asks() {
				candidate := step.call.candidates[0]
				childBindings := bindings
				if localBindings != nil || step.call.source == "none" || step.call.target == "none" || len(action.params) > 0 || len(candidate.args) > 0 {
					childBindings = maps.Clone(bindings)
					if step.call.source == "none" {
						delete(childBindings, "source")
					}
					if step.call.target == "none" {
						for key := range childBindings {
							if key == "target" || strings.HasPrefix(key, "target.") {
								delete(childBindings, key)
							}
						}
					}
				}
				if len(action.params) > 0 || len(candidate.args) > 0 {
					// Evaluate only known values. A future target, roll or choice
					// stays unknown. Never reuse a same-named parent argument.
					frame := ExpressionFrame{Bindings: childBindings}
					known := make(map[string]any, len(candidate.args))
					for _, arg := range candidate.args {
						frame.steps = 0
						if v, err := frame.Evaluate(arg.program); err == nil {
							if field, err := freezeActionStepValue(v); err == nil {
								known[rulesource.Path([]string{"param", arg.name})], _ = field.binding()
							}
						}
					}
					for key := range action.params {
						delete(childBindings, rulesource.Path([]string{"param", key}))
					}
					maps.Copy(childBindings, known)
				}
				if localBindings != nil {
					maps.DeleteFunc(childBindings, func(key string, _ any) bool { return strings.HasPrefix(key, "local.") })
				}
				from := len(phases)
				phases = appendActionPhases(phases, ruleset, candidate.actionID, registry, childBindings, phase.ID+"\x00", phase.Conditional)
				if len(phases) != from || step.call.commit == "one" {
					continue
				}
			}
		case "choice":
		default:
			continue
		}
		phases = append(phases, phase)
	}
	return phases
}

func previewContainsDicePart(parts []ActionPreviewPart) bool {
	for _, part := range parts {
		if part.Value == "" {
			return true
		}
	}
	return false
}

type actionModePreview struct {
	Requirement          string           `json:"requirement,omitempty"`
	RequirementUsesStats bool             `json:"requirementUsesStats,omitempty"`
	ID                   string           `json:"id"`
	Name                 string           `json:"name"`
	Applicable           *bool            `json:"applicable,omitempty"`
	Reason               string           `json:"reason,omitempty"`
	Combat               *actionModeQuote `json:"combat,omitempty"`
	OutsideCombat        *actionModeQuote `json:"outsideCombat,omitempty"`
	ReserveAvailable     *bool            `json:"reserveAvailable,omitempty"`
}

type actionModeQuote struct {
	Costs     []actionModeCost `json:"costs,omitempty"`
	CostKnown bool             `json:"costKnown"`
	Available *bool            `json:"available,omitempty"`
	Reason    string           `json:"reason,omitempty"`
}

type actionModeCost struct {
	StatID string `json:"statId"`
	Amount string `json:"amount"`
}

// A failed requirement still belongs in the list of applicable modes.
// A spatial effect may change actor stats, but never the item's own fields.
func (m compiledActionMode) preview(bindings map[string]any) actionModePreview {
	view := actionModePreview{ID: m.id, Name: m.name}
	frame := ExpressionFrame{Bindings: bindings, RNG: previewNoDiceRNG{}}
	err := m.check(&frame)
	applicable := true
	switch e := err.(type) {
	case nil:
	case *unmetRequirement:
		view.Requirement = e.message
		view.RequirementUsesStats = e.dependsOnStats
	default:
		if err != errActionModeInapplicable {
			view.Reason = "Условие проверяется при выполнении"
			return view
		}
		applicable = false
		view.Reason = err.Error()
	}
	view.Applicable = &applicable
	return view
}

func actionModePreviews(action compiledAction, bindings map[string]any, state EffectiveCharacter, registry EffectiveRegistry) []actionModePreview {
	if len(action.modes) == 0 {
		return nil
	}
	quote := func(mode compiledActionMode, inCombat bool) *actionModeQuote {
		frame := ExpressionFrame{Bindings: bindings}
		costs := mode.costs
		if action.placement != nil {
			costs = action.placement.cost
		}
		payment, err := action.selectPayment(costs, registry, state, &frame, inCombat, true)
		view := &actionModeQuote{Costs: payment.costs, CostKnown: payment.costKnown}
		if err == nil {
			available := true
			view.Available = &available
		} else if reason := publicBudgetError(err); reason != nil {
			available := false
			view.Available = &available
			view.Reason = reason.Error()
		} else {
			view.Reason = "Стоимость определяется при выполнении"
		}
		return view
	}
	modes := make([]actionModePreview, 0, len(action.modes))
	for _, mode := range action.modes {
		view := mode.preview(bindings)
		if view.Applicable != nil && *view.Applicable && view.Requirement == "" {
			view.Combat = quote(mode, true)
			view.OutsideCombat = quote(mode, false)
		}
		modes = append(modes, view)
	}
	return modes
}

type ActionPreviewPart struct {
	Label string `json:"label"`
	Value string `json:"value,omitempty"`
	Sign  string `json:"sign,omitempty"`
}

// Bounded authoritative formula previews for selectable preparation radii. The
// client selects exactly one of these radii, never interpolates a formula.
type reactionRadiusQuote struct {
	Radius           float64             `json:"radius"`
	Preparation      actionModeQuote     `json:"preparation"`
	Execution        *actionModeQuote    `json:"execution,omitempty"`
	ReserveAvailable *bool               `json:"reserveAvailable,omitempty"`
	Modes            []actionModePreview `json:"modes,omitempty"`
	Result           ActionPreview       `json:"result"`
}

func previewReactionPayment(action compiledAction, costs [][]actionCostEntry, bindings map[string]any, state EffectiveCharacter, registry EffectiveRegistry) actionModeQuote {
	frame := ExpressionFrame{Bindings: bindings, RNG: previewNoDiceRNG{}}
	payment, err := action.selectPayment(costs, registry, state, &frame, true, true)
	view := actionModeQuote{Costs: payment.costs, CostKnown: payment.costKnown}
	if err == nil {
		available := true
		view.Available = &available
	} else if reason := publicBudgetError(err); reason != nil {
		available := false
		view.Available = &available
		view.Reason = reason.Error()
	} else {
		view.Reason = "Стоимость определяется при выполнении"
	}
	return view
}

func reactionRadiusPreviews(ruleset RulesetSnapshot, actionID string, action compiledAction, bindings map[string]any, state EffectiveCharacter, registry EffectiveRegistry, item InventoryItem) []reactionRadiusQuote {
	r := action.reaction
	if r == nil || r.Help != nil || r.Trigger == "before_exit" {
		return nil
	}
	intervals := 0
	if r.spatialTrigger() && r.MinRadius < r.Radius {
		intervals = 8
	}
	quotes := make([]reactionRadiusQuote, 0, intervals+1)
	local := maps.Clone(bindings)
	for i := 0; i <= intervals; i++ {
		radius := r.Radius
		if i < intervals {
			radius = r.MinRadius + (r.Radius-r.MinRadius)*float64(i)/float64(intervals)
		}
		params := reactionParameters{Radius: radius, MinRadius: r.MinRadius, MaxRadius: r.Radius, Angle: r.Angle}
		bindReactionParameters(local, r, &params)
		q := reactionRadiusQuote{Radius: radius, Preparation: previewReactionPayment(compiledAction{costScope: "always"}, r.PrepareCosts, local, state, registry)}
		// A reservation is evaluated at preparation time; the execution
		// price is evaluated with the reaction context, independently of it.
		if r.Reserve && len(action.modes) == 0 {
			reserved := previewReactionPayment(action, action.costs, local, state, registry)
			q.ReserveAvailable = reserved.Available
		}
		for _, mode := range action.modes {
			view := mode.preview(local)
			if view.Applicable != nil && *view.Applicable && view.Requirement == "" && r.Reserve {
				reserved := previewReactionPayment(action, mode.costs, local, state, registry)
				view.ReserveAvailable = reserved.Available
			}
			q.Modes = append(q.Modes, view)
		}
		params.Active = true
		bindReactionParameters(local, r, &params)
		// The actual trigger distance is unknown. A formula reading it must
		// remain partial, rather than evaluating a fictional zero distance.
		delete(local["reaction"].(map[string]any), "distance")
		if len(action.modes) == 0 {
			price := previewReactionPayment(action, action.costs, local, state, registry)
			q.Execution = &price
		} else {
			for i, mode := range action.modes {
				view := &q.Modes[i]
				if view.Requirement == "" && (view.Applicable == nil || *view.Applicable) {
					price := previewReactionPayment(action, mode.costs, local, state, registry)
					view.Combat = &price
				}
			}
		}
		frame := ruleset.actionFrameWithEffects(actionID, local, previewNoDiceRNG{}, nil)
		if item.ID != "" {
			q.Result.ItemSpends = itemSpendPreviews(action, frame, registry, item)
		}
		rollEffects := state.activeEffects.forTarget("action." + actionID + ".roll")
		if action.pool != nil {
			q.Result.Parts = action.pool.preview(frame.Bindings)
		} else if roll := ruleset.expressions["action."+actionID+".roll"]; roll != nil {
			appendPreviewExpression(&q.Result, roll.root, frame, registry, 1)
			appendPreviewEffects(&q.Result, rollEffects, frame, registry)
		}
		if len(action.steps) > 0 {
			q.Result.Phases = appendActionPhases(nil, ruleset, actionID, registry, local, "", false)
		}
		if ruleset.sheetPlan != nil {
			entry := ruleset.sheetPlan.entries["action:"+actionID]
			for _, label := range defs.SortedIDs(entry.Preview) {
				ref := entry.Preview[label]
				program := ruleset.expressions["action."+actionID+"."+ref]
				if program == nil {
					continue
				}
				named := ActionPreview{Label: label}
				appendPreviewExpression(&named, program.root, frame, registry, 1)
				if ref == "roll" {
					appendPreviewEffects(&named, rollEffects, frame, registry)
				} else if len(rollEffects) > 0 {
					named.Notes = appendPreviewNote(named.Notes, "Модификаторы броска учитываются при выполнении")
				}
				q.Result.Named = append(q.Result.Named, named)
			}
		}
		quotes = append(quotes, q)
	}
	return quotes
}

func actionPreviewsForSheet(ruleset RulesetSnapshot, instance CharacterInstance, state EffectiveCharacter, registry EffectiveRegistry) []ActionPreview {
	if len(state.ActionSources) == 0 || len(ruleset.actionPlans) == 0 {
		return nil
	}
	previews := make([]ActionPreview, 0, len(state.ActionSources))
	base := make(map[string]any, len(state.StatValues)+1)
	instance = effectiveCharacterConfig(instance, registry)
	base["actor"] = characterInstanceBindings(instance)
	for address, value := range state.StatValues {
		base[address] = value
	}
	sources := make(map[string]map[string]any, len(instance.Inventory))
	items := make(map[string]InventoryItem, len(instance.Inventory))
	for _, item := range instance.Inventory {
		if item.Equipped {
			sources[item.ID] = registry.itemBindings(item)
			items[item.ID] = item
		}
	}
	self := maps.Clone(base)
	self["target"] = base["actor"]
	for address, value := range state.StatValues {
		self["target."+address] = value
	}
	for _, choice := range state.ActionSources {
		action, ok := ruleset.actionPlans[choice.ActionID]
		if !ok {
			continue
		}
		preview := ActionPreview{ActionID: choice.ActionID, SourceID: choice.SourceID, Staged: len(action.steps) != 0}
		preview.TargetAdmission, preview.ChecksRange = action.admissionPreview(instance)
		bindings := base
		if action.selector == "self" {
			bindings = self
		}
		delete(bindings, "source")
		if action.selector != "self" {
			delete(bindings, "target")
		}
		if choice.SourceID != "" {
			source, ok := sources[choice.SourceID]
			if !ok {
				continue
			}
			bindings["source"] = source
		}
		bindReactionParameters(bindings, action.reaction, nil)
		preview.Modes = actionModePreviews(action, bindings, state, registry)
		// A self/source selector is already determined by the actor. A selected
		// target is deliberately unknown until the player chooses one.
		switch action.selector {
		case "self":
			// Prebuilt above.
		case "source":
			bindings["target"] = bindings["source"]
		}
		if preview.Staged {
			preview.Phases = appendActionPhases(nil, ruleset, choice.ActionID, registry, bindings, "", false)
		}
		roll := ruleset.expressions["action."+choice.ActionID+".roll"]

		preview.Formula, _ = registry.Actions[choice.ActionID].V04.Values()["roll"].(string)
		frame := ruleset.actionFrameWithEffects(choice.ActionID, bindings, nil, nil)
		if item, ok := items[choice.SourceID]; ok {
			preview.ItemSpends = itemSpendPreviews(action, frame, registry, item)
		}
		// Never evaluate the roll program: doing so would draw random dice.
		rollEffects := state.activeEffects.forTarget("action." + choice.ActionID + ".roll")
		if action.pool != nil {
			preview.Parts = action.pool.preview(frame.Bindings)
			preview.Formula = ""
		} else if roll != nil {
			appendPreviewExpression(&preview, roll.root, frame, registry, 1)
			appendPreviewEffects(&preview, rollEffects, frame, registry)
		}
		if ruleset.sheetPlan != nil {
			entry := ruleset.sheetPlan.entries["action:"+choice.ActionID]
			for _, label := range defs.SortedIDs(entry.Preview) {
				ref := entry.Preview[label]
				p := ruleset.expressions["action."+choice.ActionID+"."+ref]
				if p == nil {
					continue
				}
				named := ActionPreview{Label: label}
				appendPreviewExpression(&named, p.root, frame, registry, 1)
				if ref == "roll" {
					appendPreviewEffects(&named, rollEffects, frame, registry)
				} else if len(rollEffects) > 0 {
					named.Notes = appendPreviewNote(named.Notes, "Модификаторы броска учитываются при выполнении")
				}
				preview.Named = append(preview.Named, named)
			}
		}
		preview.ReactionQuotes = reactionRadiusPreviews(ruleset, choice.ActionID, action, bindings, state, registry, items[choice.SourceID])
		if preview.Staged || preview.TargetAdmission || roll != nil || len(preview.Named) > 0 || len(preview.Modes) > 0 || len(preview.ItemSpends) > 0 || len(preview.ReactionQuotes) > 0 {
			previews = append(previews, preview)
		}
	}
	return previews
}

func previewNeedsRollValue(n *exprNode) bool {
	if n == nil {
		return false
	}
	if n.op == "read" && (n.address == "target" || n.address == "roll") {
		return true
	}
	if previewNeedsRollValue(n.left) || previewNeedsRollValue(n.right) {
		return true
	}
	for _, arg := range n.args {
		if previewNeedsRollValue(arg) {
			return true
		}
	}
	return false
}

func previewContainsDice(n *exprNode) bool {
	if n == nil {
		return false
	}
	if n.op == "throw" || n.op == "dice" || previewContainsDice(n.left) || previewContainsDice(n.right) {
		return true
	}
	for _, arg := range n.args {
		if previewContainsDice(arg) {
			return true
		}
	}
	return false
}

func previewLabel(address string, registry EffectiveRegistry) string {
	path, err := rulesource.ParsePath(address)
	if err == nil {
		if len(path) > 2 && path[0] == "actor" && path[1] == "stat" {
			path = path[1:]
		}
		if len(path) > 1 && path[0] == "stat" {
			for end := len(path); end > 1; end-- {
				id := rulesource.Path(path[1:end])
				if definition, ok := registry.Stats[id]; ok {
					name := definition.Name
					if name == "" {
						name = id
					}
					if end == len(path) {
						return name
					}
					return name + " · " + rulesource.Path(path[end:])
				}
			}
		}
	}
	return address
}

func previewNumber(value exprValue) (string, bool) {
	if value.typ != exprNumber || value.num == nil {
		return "", false
	}
	if value.num.IsInt() {
		return value.num.Num().String(), true
	}
	return value.num.RatString(), true
}

// A reference may resolve to a local variable containing dice. The guard
// prevents accidental random draws even through those indirect dependencies.
type previewNoDiceRNG struct{}

func (previewNoDiceRNG) Intn(int) (int, error) {
	return 0, fmt.Errorf("rolls are unavailable in previews")
}

func previewEvalNode(frame *ExpressionFrame, node *exprNode) (exprValue, error) {
	if previewContainsDice(node) {
		return exprValue{}, fmt.Errorf("random expression")
	}
	copy := &ExpressionFrame{Bindings: frame.Bindings, Locals: frame.Locals, RNG: previewNoDiceRNG{}}
	return copy.eval(node)
}

// Extract a common single selected die from alternative roll modes only.
func previewAlternativeDie(n *exprNode) (int, bool) {
	if n == nil {
		return 0, false
	}
	switch n.op {
	case "throw":
		d := n.literal.(exprDice)
		return d.sides, d.count == 1
	case "min", "max":
		if len(n.args) != 2 {
			return 0, false
		}
		a, ok := previewAlternativeDie(n.args[0])
		b, other := previewAlternativeDie(n.args[1])
		return a, ok && other && a == b
	case "if":
		if len(n.args) != 3 {
			return 0, false
		}
		a, ok := previewAlternativeDie(n.args[1])
		b, other := previewAlternativeDie(n.args[2])
		return a, ok && other && a == b
	}
	return 0, false
}

func appendPreviewExpression(preview *ActionPreview, node *exprNode, frame *ExpressionFrame, registry EffectiveRegistry, sign int) {
	if node == nil {
		return
	}
	preview.work++
	if preview.work > 256 {
		preview.Notes = appendPreviewNote(preview.Notes, "Достигнут предел предварительного просмотра")
		return
	}
	if len(preview.Parts) >= 48 {
		preview.Notes = appendPreviewNote(preview.Notes, "Слишком много слагаемых для предварительного просмотра")
		return
	}
	if node.op == "keep_die" {
		d := node.args[0].literal.(exprDice)
		p := ActionPreviewPart{Label: fmt.Sprintf("1d%d", d.sides), Sign: "+"}
		if sign < 0 {
			p.Sign = "-"
		}
		mode, err := previewEvalNode(frame, node.args[1])
		if err != nil || mode.typ != exprNumber {
			preview.Notes = appendPreviewNote(preview.Notes, "Выбор кости зависит от условий броска")
		} else if mode.num.Sign() > 0 {
			p.Label = fmt.Sprintf("2d%dkh1", d.sides)
		} else if mode.num.Sign() < 0 {
			p.Label = fmt.Sprintf("2d%dkl1", d.sides)
		}
		preview.Parts = append(preview.Parts, p)
		return
	}
	if node.op == "if" {
		v, err := previewEvalNode(frame, node.args[0])
		if err == nil && v.typ == exprBool {
			branch := node.args[2]
			if v.flag {
				branch = node.args[1]
			}
			appendPreviewExpression(preview, branch, frame, registry, sign)
			return
		}
		if sides, ok := previewAlternativeDie(node); ok {
			part := ActionPreviewPart{Label: fmt.Sprintf("1d%d", sides), Sign: "+"}
			if sign < 0 {
				part.Sign = "-"
			}
			preview.Parts = append(preview.Parts, part)
			preview.Notes = appendPreviewNote(preview.Notes, "Режим броска зависит от контекста и выбранной цели")
			return
		}
	}
	if (node.op == "min" || node.op == "max") && len(node.args) == 2 && node.args[0].op == "throw" && node.args[1].op == "throw" {
		a, b := node.args[0].literal.(exprDice), node.args[1].literal.(exprDice)
		if a.count == 1 && b.count == 1 && a.sides == b.sides {
			mode := "kh1"
			if node.op == "min" {
				mode = "kl1"
			}
			p := ActionPreviewPart{Label: fmt.Sprintf("2d%d%s", a.sides, mode), Sign: "+"}
			if sign < 0 {
				p.Sign = "-"
			}
			preview.Parts = append(preview.Parts, p)
			return
		}
	}
	if node.op == "+" || node.op == "-" {
		appendPreviewExpression(preview, node.left, frame, registry, sign)
		if node.op == "+" {
			appendPreviewExpression(preview, node.right, frame, registry, sign)
		} else {
			appendPreviewExpression(preview, node.right, frame, registry, -sign)
		}
		return
	}
	if node.op == "unary-" || node.op == "unary+" {
		if node.op == "unary-" {
			sign = -sign
		}
		appendPreviewExpression(preview, node.left, frame, registry, sign)
		return
	}
	part := ActionPreviewPart{Sign: "+"}
	if sign < 0 {
		part.Sign = "-"
	}
	switch node.op {
	case "throw":
		d := node.literal.(exprDice)
		part.Label = fmt.Sprintf("%dd%d", d.count, d.sides)
	case "dice":
		value, err := previewEvalNode(frame, node.args[0])
		if err != nil || value.typ != exprText {
			preview.Notes = appendPreviewNote(preview.Notes, "Кубики зависят от контекста действия")
			return
		}
		if _, err := parseExprDice(value.text); err != nil {
			preview.Notes = appendPreviewNote(preview.Notes, "Кубики зависят от контекста действия")
			return
		}
		part.Label = value.text
	case "read", "literal":
		part.Label = "Число"
		if node.op == "read" {
			part.Label = previewLabel(node.address, registry)
		}
		v, err := previewEvalNode(frame, node)
		if err != nil && node.op == "read" && frame.Locals[node.address] != nil {
			appendPreviewExpression(preview, frame.Locals[node.address].root, frame, registry, sign)
			return
		}
		if err != nil {
			if strings.HasPrefix(node.address, "target.") || strings.HasPrefix(node.address, "action.target.") {
				part.Value = "?"
				preview.Notes = appendPreviewNote(preview.Notes, "Есть значения, зависящие от выбранной цели")
			} else {
				preview.Notes = appendPreviewNote(preview.Notes, "Часть значений вычисляется при выполнении")
				return
			}
		} else if number, ok := previewNumber(v); ok {
			part.Value = number
		} else {
			preview.Notes = appendPreviewNote(preview.Notes, "Часть значений вычисляется при выполнении")
			return
		}
	default:
		v, err := previewEvalNode(frame, node)
		if err == nil {
			if number, ok := previewNumber(v); ok {
				part.Label = "Число"
				part.Value = number
				break
			}
		}
		preview.Notes = appendPreviewNote(preview.Notes, "Сложная часть формулы рассчитывается при выполнении")
		return
	}
	if len(preview.Parts) >= 48 {
		preview.Notes = appendPreviewNote(preview.Notes, "Слишком много слагаемых для предварительного просмотра")
		return
	}
	preview.Parts = append(preview.Parts, part)
}

func appendPreviewNote(notes []string, note string) []string {
	for _, current := range notes {
		if current == note {
			return notes
		}
	}
	return append(notes, note)
}

// Only effects of the form "target + expression" or "target - expression"
// can be shown as independent additive terms. Other effects stay in the real
// executor and are explicitly marked as requiring a full calculation.
func appendPreviewEffects(preview *ActionPreview, entries []*activeDefinition, frame *ExpressionFrame, registry EffectiveRegistry) {
	ctx := actionEffectContext(frame.Bindings)
	for _, effect := range entries {
		if effect.needsSource && !ctx.hasSource {
			continue
		}
		if effect.needsTarget && !ctx.hasTarget {
			preview.Notes = appendPreviewNote(preview.Notes, "Есть эффекты, зависящие от выбранной цели")
			continue
		}
		count := len(effect.sources)
		if effect.sourceScope {
			count = len(effect.grantsForItem(ctx.sourceID))
			if count == 0 {
				continue
			}
		}
		if effect.when != nil {
			if previewNeedsRollValue(effect.when.root) {
				preview.Notes = appendPreviewNote(preview.Notes, "Условие эффекта зависит от результата броска")
				continue
			}
			v, err := previewEvalNode(frame, effect.when.root)
			if err != nil {
				preview.Notes = appendPreviewNote(preview.Notes, "Есть условные эффекты, определяемые при выполнении")
				continue
			}
			if !v.flag {
				continue
			}
		}
		if effect.unique {
			count = 1
		}
		if effect.formula == nil || effect.formula.root == nil {
			continue
		}
		root := effect.formula.root
		sign := 1
		var addition *exprNode
		switch {
		case root.op == "+" && root.left != nil && root.left.op == "read" && root.left.address == "target":
			addition = root.right
		case root.op == "+" && root.right != nil && root.right.op == "read" && root.right.address == "target":
			addition = root.left
		case root.op == "-" && root.left != nil && root.left.op == "read" && root.left.address == "target":
			addition, sign = root.right, -1
		}
		if addition == nil || previewContainsDice(addition) || previewNeedsRollValue(addition) {
			preview.Notes = appendPreviewNote(preview.Notes, "Есть сложные эффекты, учитываемые при броске")
			continue
		}
		if len(preview.Parts)+count > 48 {
			preview.Notes = appendPreviewNote(preview.Notes, "Повторяющиеся эффекты показаны частично")
			count = max(0, 48-len(preview.Parts))
		}
		for i := 0; i < count; i++ {
			before := len(preview.Parts)
			appendPreviewExpression(preview, addition, frame, registry, sign)
			if len(preview.Parts) > before && addition.op == "literal" {
				name := "Эффект: " + effect.id
				if definition := registry.Effects[effect.id]; definition != nil {
					if label, ok := definition.Values()["name"].(string); ok && label != "" {
						name = label
					}
				}
				preview.Parts[len(preview.Parts)-1].Label = name
			}
		}
	}
}

package server

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	defs "planar/internal/definition"
	"planar/internal/rulesource"
)

type compiledAction struct {
	placement                   *actionStepEdge
	objectFields                []string
	anchor                      string
	objectAnchor                bool
	areaCall                    *actionCall
	aimsArea                    bool
	hasAura                     bool
	controlledArea              bool
	movementLink                bool
	consumesItem                bool
	dropsItem                   bool
	linkRelease                 bool
	impacts                     []impactCall
	effectParents               map[string]bool
	movement                    *actionMovementRule
	pool                        *rollPoolRule
	turnPrompt                  string
	turnAt                      string
	offTurn                     bool
	params, returns             map[string]exprType
	reaction                    *reactionRule
	callOnly                    bool
	compound                    bool
	unsafeMovementReply         bool
	inheritsSource              bool
	hasLocals                   bool
	hasChoice                   bool
	hasStagedRoll               bool
	costs                       [][]actionCostEntry
	modes                       []compiledActionMode
	steps                       []actionStep
	costScope                   string
	selector                    string
	npcTargetStats, targetStats map[string]bool
	targetAccess                targetWriteAccess
	rangeLimit                  *distancePlan
	targetWhen                  *Expression
	targetNeighbor              *actionNeighbor
	effectReads                 map[string]actionEffectRead
	admissionEffects            []string
	rollInfo                    *actionRollInfo
	spatialPolicy               actionSpatialPolicy
	threat                      bool
	outcomes                    []actionOutcomeCase
	direct                      actionConsequences
}

type actionConsequences struct {
	removeEffect string
	removeLink   bool
	removeAny    bool
	consume      bool
	drop         bool
	door         string
	area         *areaPlan
	grant        *effectGrantPlan
	message      *actionMessage
	apply        []*actionApply
}

// Ordered from least to most restrictive. This is a lower bound for
// admission only. A selected branch still has to authorize every write.
type targetWriteAccess uint8

const (
	targetVisible targetWriteAccess = iota
	targetNPCOrOwned
	targetOwned
	targetGM
)

func (a *compiledAction) requiredAccess(block actionConsequences, s *RulesetSnapshot, missingTarget bool) targetWriteAccess {
	access := func(write *actionApply, direct bool) targetWriteAccess {
		if objectWritePath(write.path, a.selector) {
			return targetVisible
		}
		path := write.path[1:]
		if len(path) >= 3 && path[0] == "stat" && s.Registry.Stats[rulesource.Path(path[1:len(path)-1])].IsResource() {
			if path[len(path)-1] == "base" {
				return targetGM
			}
			return targetVisible
		}
		if write.path[0] == "actor" || a.selector != "select(character)" {
			return targetVisible
		}
		// The action's allowlist only authorizes its own direct writes.
		// A grant is checked independently by canApplyActionChange.
		if direct {
			field := rulesource.Path(path)
			if a.targetStats[field] {
				return targetVisible
			}
			if a.npcTargetStats[field] {
				return targetNPCOrOwned
			}
		}
		return targetOwned
	}
	var required targetWriteAccess
	for _, write := range block.apply {
		if missingTarget && write.needsTarget() {
			continue
		}
		required = max(required, access(write, true))
	}
	if g := block.grant; g != nil {
		if tick := s.Registry.mechanics.effects[g.effectID].periodic; tick != nil {
			required = max(required, access(tick, false))
		}
	}
	if area := block.area; area != nil && area.effectID != "" {
		if tick := s.Registry.mechanics.effects[area.effectID].periodic; tick != nil && !s.areaPlayerWriteAllowed(tick) {
			return targetGM
		}
	}
	return required
}

func (b actionConsequences) hasOperations() bool {
	return b.door != "" || b.consume || b.area != nil || b.grant != nil || b.removeEffect != "" || b.message != nil || len(b.apply) != 0
}

const maxActionApplies = 16

// A single table is shorthand for one write. Arrays preserve declaration order.
func actionApplyTables(raw any) ([]map[string]any, error) {
	var tables []map[string]any
	switch v := raw.(type) {
	case map[string]any:
		tables = []map[string]any{v}
	case []any:
		if len(v) == 0 || len(v) > maxActionApplies {
			return nil, fmt.Errorf("apply requires 1–16 writes")
		}
		for _, item := range v {
			table, ok := item.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("apply entries must be tables")
			}
			tables = append(tables, table)
		}
	case []map[string]any:
		tables = v
	default:
		return nil, fmt.Errorf("apply must be a table or array of tables")
	}
	if len(tables) == 0 || len(tables) > maxActionApplies {
		return nil, fmt.Errorf("apply requires 1–16 writes")
	}
	return tables, nil
}

func actionApplyKey(raw any, i int) string {
	if _, ok := raw.(map[string]any); ok {
		return "apply"
	}
	return fmt.Sprintf("apply.%d", i)
}

type effectGrantPlan struct {
	deadline                   *effectDeadlinePlan
	clock                      *effectDeadlinePlan
	effectID, group, parent    string
	duration, when             *Expression
	actorSource, whileEquipped bool
}

func grantDurationExpression(raw any) (string, error) {
	switch v := raw.(type) {
	case int64:
		return fmt.Sprint(v), nil
	case string:
		if strings.TrimSpace(v) != "" {
			return v, nil
		}
	}
	return "", fmt.Errorf("grant.duration requires an expression in seconds")
}

type actionApply struct {
	path          []string
	formula, when *Expression
}

func (a *actionApply) needsTarget() bool {
	return a.path[0] == "target" || a.formula.UsesOptionalTarget || a.when != nil && a.when.UsesOptionalTarget
}

type actionMessage struct {
	parts      []messagePart
	usesTarget bool
}

type messagePart struct {
	text string
	ref  *exprNode
}

func (c *expressionCompiler) compileActionPlans(definitions map[string]ActionDefinition, stats map[string]defs.StatDefinition, effects map[string]*defs.RulesetFields) (map[string]compiledAction, error) {
	plans := map[string]compiledAction{}
	for _, id := range defs.SortedIDs(definitions) {
		def := definitions[id]
		if def.V04 == nil || !rulesetExecutable(def.V04.Values()) {
			continue
		}
		body := def.V04.Values()
		owner := "action." + id
		plan := compiledAction{}
		plan.turnPrompt, _ = body["turn_prompt"].(string)
		plan.turnAt, _ = body["at"].(string)
		if body["turn_order"] != nil {
			plan.turnPrompt = "initiative"
		}
		plan.offTurn, _ = body["off_turn"].(bool)
		reaction, err := parseReaction(body["reaction"], nil)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", owner, err)
		}
		plan.reaction = reaction
		if reaction != nil {
			reaction.TargetFilter = c.programs[owner+".reaction.target_when"]
			if h := reaction.Help; h != nil {
				h.Program = c.programs[owner+".reaction.modifier"]
				if h.Program != nil && h.Program.UsesRandom || reaction.TargetFilter != nil && reaction.TargetFilter.UsesRandom {
					return nil, fmt.Errorf("%s.reaction: deterministic filter and modifier required", owner)
				}
				forbidden := []string{"steps", "apply", "modes", "roll", "message", "grant", "remove_effect", "area", "door", "consume", "outcomes", "target_when", "call_only", "range", "var"}
				if h.Effect == "reply" {
					// The click authorizes exactly one independent, atomic action.
					forbidden = []string{"modes", "call_only", "cost_scope"}
				}
				for _, key := range forbidden {
					if body[key] != nil {
						return nil, fmt.Errorf("%s.reaction: check intervention cannot execute %s", owner, key)
					}
				}
			}
			for i, option := range reaction.PrepareCosts {
				for j := range option {
					entry := &option[j]
					entry.program = c.programs[owner+".reaction.prepare_"+costProgramKey(i, entry.stat)]
				}
			}
		}
		plan.callOnly, _ = body["call_only"].(bool)
		plan.params, plan.returns, err = actionSignature(body)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", owner, err)
		}
		plan.selector, _ = body["target"].(string)
		if raw, ok := body["movement"]; ok {
			plan.movement, err = parseActionMovement(raw, body, plan.selector)
			if err != nil {
				return nil, fmt.Errorf("%s.movement: %w", owner, err)
			}
		}
		plan.targetWhen = c.programs[owner+".target_when"]
		plan.effectReads = c.effectReads[owner]
		plan.admissionEffects = admissionEffects(plan.targetWhen, plan.effectReads, effects)
		if when := c.programs[owner+".target_neighbor.when"]; when != nil {
			meters, _, err := parseActionNeighbor(body["target_neighbor"], plan.selector)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", owner, err)
			}
			plan.targetNeighbor = &actionNeighbor{meters: meters, when: when}
		}
		for _, fields := range []struct {
			key string
			dst *map[string]bool
		}{{"npc_target_stats", &plan.npcTargetStats}, {"target_stats", &plan.targetStats}} {
			raw, exists := body[fields.key]
			if !exists {
				continue
			}
			if plan.selector != "select(character)" {
				return nil, fmt.Errorf("%s.%s: requires select(character)", owner, fields.key)
			}
			refs, err := rulesource.Strings(raw, fields.key, false)
			if err != nil || len(refs) == 0 || len(refs) > maxActionApplies {
				return nil, fmt.Errorf("%s.%s: expected 1–%d stat references", owner, fields.key, maxActionApplies)
			}
			allowed := make(map[string]bool, len(refs))
			for _, ref := range refs {
				stat, err := callReference(ref, "stat")
				if err != nil || stats[stat].V04 == nil || stats[stat].IsResource() {
					return nil, fmt.Errorf("%s.%s: %s must be a non-resource stat", owner, fields.key, ref)
				}
				allowed["stat."+stat+".base"] = true
			}
			*fields.dst = allowed
		}
		plan.spatialPolicy = readActionSpatial(body)
		// Explicit false silences even a projectile. Keep the old defaults
		// for existing actions and resolve tags only when compiling.
		if enabled, explicit := body["threat"].(bool); explicit {
			plan.threat = enabled
		} else {
			plan.threat = plan.spatialPolicy.category == "projectile" || slices.Contains(def.Tags, "action.shoot")
		}
		plan.costScope, _ = body["cost_scope"].(string)
		if raw, ok := body["cost"]; ok {
			options, err := parseActionCosts(raw, nil)
			if err != nil {
				return nil, err
			}
			for i, option := range options {
				for j := range option {
					entry := &option[j]
					if typ := c.stats.types[entry.stat]; typ != defs.StatTypeInteger && typ != defs.StatTypeNumber {
						return nil, fmt.Errorf("%s.cost: %s is not a numeric resource", owner, entry.stat)
					}
					entry.program = c.programs[owner+"."+costProgramKey(i, entry.stat)]
					if entry.program != nil {
						if entry.program.UsesRandom || entry.program.UsesOptionalTarget {
							return nil, fmt.Errorf("%s.cost: cost must not depend on dice or target", owner)
						}
						for _, dep := range entry.program.Dependencies {
							if dep == "roll" || strings.HasPrefix(dep, "var.") {
								return nil, fmt.Errorf("%s.cost: cost cannot read roll or action variables", owner)
							}
						}
					}
				}
			}
			plan.costs = options
		}
		if reaction != nil && reaction.Help != nil {
			if len(plan.costs) != 1 || len(plan.costs[0]) != 1 {
				return nil, fmt.Errorf("%s.cost: check intervention needs one resource", owner)
			}
			entry := plan.costs[0][0]
			amount, ok := entry.raw.(int64)
			if !ok || amount <= 0 || !stats[entry.stat].IsResource() {
				return nil, fmt.Errorf("%s.cost: expected positive integer resource price", owner)
			}
			reaction.Help.Price = rerollRule{role: "helper", resource: entry.stat, amount: amount}
		}
		if raw, ok := body["modes"]; ok {
			modes, err := parseActionModes(raw, nil)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", owner, err)
			}
			for _, spec := range modes {
				prefix := owner + "." + actionModePath(spec.id) + "."
				mode := compiledActionMode{id: spec.id, name: spec.name, when: c.programs[prefix+"when"], costs: spec.costs}
				mode.needsSource = requiresModeSource(mode.when)
				mode.requirements = spec.requirements
				for i := range mode.requirements {
					req := &mode.requirements[i]
					req.program = c.programs[prefix+requirementKey(i)]
					if req.program == nil {
						return nil, fmt.Errorf("%s%s: missing requirement", prefix, requirementKey(i))
					}
					mode.needsSource = mode.needsSource || requiresModeSource(req.program)
					for _, dep := range req.program.Dependencies {
						if strings.HasPrefix(dep, "stat.") || strings.HasPrefix(dep, "actor.stat.") {
							req.failure.dependsOnStats = true
						}
					}
				}
				for i, option := range mode.costs {
					for j := range option {
						entry := &option[j]
						entry.program = c.programs[prefix+costProgramKey(i, entry.stat)]
						mode.needsSource = mode.needsSource || requiresModeSource(entry.program)
					}
				}
				plan.modes = append(plan.modes, mode)
			}
		}
		if fields, ok := body["range"].(map[string]any); ok {
			p, err := compileDistance(fields, c.programs[owner+".range.formula"])
			if err != nil {
				return nil, err
			}
			plan.rangeLimit = p
		}
		atomicRoll := c.programs[owner+".roll"]
		plan.pool = c.sites[owner+".roll"].pool
		if plan.pool != nil {
			if err := c.compilePool(plan.pool, c.sites[owner+".roll"], "actor", stats); err != nil {
				return nil, fmt.Errorf("%s.pool.%w", owner, err)
			}
		}
		plan.rollInfo, err = parseActionRollInfo(body["roll_info"], atomicRoll)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", owner, err)
		}
		if plan.rollInfo != nil && plan.rollInfo.pairs != nil {
			if plan.pool != nil {
				return nil, fmt.Errorf("%s.roll_info.face: incompatible with pool", owner)
			}
			for _, dep := range atomicRoll.Dependencies {
				if local := c.programs[owner+"."+dep]; strings.HasPrefix(dep, "var.") && local != nil && local.UsesRandom {
					return nil, fmt.Errorf("%s.roll_info.face: %s contains another roll", owner, dep)
				}
			}
		}
		site := expressionSite{kind: "action", owner: owner, selector: plan.selector}
		if _, ok := body["steps"]; ok {
			steps, err := parseActionSteps(body, definitions)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", owner, err)
			}
			for i, def := range steps {
				step := def.actionStep
				step.linkCallPrograms(c.programs, owner+"."+actionStepPrefix(i))
				prefix := actionStepPrefix(i)
				step.locals, err = orderedStepLocals(step.locals, c.programs, owner+"."+prefix)
				if err != nil {
					return nil, err
				}
				for _, local := range step.locals {
					step.liveTargetNeighbor = step.liveTargetNeighbor || usesTargetNeighbor(local.program)
					for _, dep := range local.program.Dependencies {
						if _, ok := c.effectReads[owner][dep]; ok && step.kind == "roll" && !slices.Contains(step.liveEffectReads, dep) {
							step.liveEffectReads = append(step.liveEffectReads, dep)
						}
					}
				}
				step.program = c.programs[owner+"."+prefix+"formula"]
				if step.call != nil && step.call.area != nil {
					if plan.areaCall != nil || plan.reaction != nil || plan.callOnly || plan.selector != "self" && plan.selector != "select(point)" {
						return nil, fmt.Errorf("%s: one area call requires self or select(point) on a direct action", owner)
					}
					sel := step.call.area
					sel.radius.formula = c.programs[owner+"."+prefix+"area.radius.formula"]
					sel.limit = step.program
					for _, expr := range []*Expression{sel.limit, sel.radius.formula} {
						if !deterministicSpatial(expr) || slices.ContainsFunc(expr.Dependencies, func(d string) bool {
							return strings.HasPrefix(d, "local.") || strings.HasPrefix(d, "result.") || strings.HasPrefix(d, "target.")
						}) {
							return nil, fmt.Errorf("%s: area radius and count must be known before payment", owner)
						}
					}
					plan.areaCall = step.call
				}
				for j := range step.edges {
					edge := &step.edges[j]
					edge.when = c.programs[owner+"."+choiceConditionKey(prefix, j)]
					for _, option := range edge.cost {
						for _, entry := range option {
							if !stats[entry.stat].IsResource() {
								return nil, fmt.Errorf("%s%soptions.%d.cost: %s is not a resource", owner+".", prefix, j, entry.stat)
							}
						}
					}
				}
				step.rollInfo, err = parseActionRollInfo(def.fields["roll_info"], step.program)
				if err != nil {
					return nil, fmt.Errorf("%s.step %s: %w", owner, step.id, err)
				}
				if rule := step.check; rule != nil {
					if rule.bonus != nil {
						stat := rule.bonus.cost.resource
						definition := stats[stat]
						if definition.V04 == nil || c.stats.types[stat] != defs.StatTypeInteger ||
							!definition.IsResource() && definition.Default == nil {
							return nil, fmt.Errorf("%s.%scheck.bonus.stat: %s must have a writable integer value", owner, prefix, stat)
						}
					}
					rule.other = c.programs[owner+"."+prefix+"check."+rule.compare]
					if rule.compare == "versus" && step.rollInfo != nil {
						rule.opponentInfo, err = parseActionRollInfo(def.fields["roll_info"], rule.other)
						if err != nil {
							return nil, fmt.Errorf("%s.step %s opponent: %w", owner, step.id, err)
						}
					}
					for n, pool := range rule.pools {
						if pool == nil {
							continue
						}
						field, key, role := "pool", "formula", rule.role
						if n == 1 {
							field, key, role = "check.opponent_pool", "check.versus", "target"
						}
						if step.rollInfo != nil && step.rollInfo.pairs != nil {
							return nil, fmt.Errorf("%s.%sroll_info.face: incompatible with pool", owner, prefix)
						}
						if err := c.compilePool(pool, c.sites[owner+"."+prefix+key], role, stats); err != nil {
							return nil, fmt.Errorf("%s.%s%s.%w", owner, prefix, field, err)
						}
					}
					if err := rule.validate(step.program, step.rollInfo); err != nil {
						return nil, fmt.Errorf("%s.%scheck: %w", owner, prefix, err)
					}
				}
				plan.compound = plan.compound || step.call != nil
				plan.hasLocals = plan.hasLocals || len(step.locals) != 0
				if len(def.outcomeSpecs) != 0 {
					results := maps.Clone(def.available)
					results[step.id] = exprText
					context := expressionSite{kind: "workflow", owner: owner, selector: plan.selector, results: results}
					for j, spec := range def.outcomeSpecs {
						outcome := spec.compiled
						key := owner + "." + prefix + spec.path(j)
						outcome.when = c.programs[key+"when"]
						if spec.message != "" {
							message, err := c.compileActionMessage(context, spec.message)
							if err != nil {
								return nil, fmt.Errorf("%smessage: %w", key, err)
							}
							outcome.message = message
						}
						step.outcomes = append(step.outcomes, outcome)
					}
				}
				if step.kind == "roll" && (step.program == nil || !step.program.UsesRandom) {
					return nil, fmt.Errorf("%s.%sformula: roll requires dice; use calculate for a deterministic result", owner, prefix)
				}
				if step.kind == "apply" {
					context := expressionSite{kind: "workflow", owner: owner, selector: plan.selector, results: def.available}
					step.consequences, err = c.compileActionConsequences(context, prefix, def.fields)
					if err != nil {
						return nil, err
					}
					if grant := step.consequences.grant; grant != nil && grant.parent != "" {
						if plan.effectParents == nil {
							plan.effectParents = map[string]bool{}
						}
						plan.effectParents[grant.parentKey()] = true
					}
				}
				plan.steps = append(plan.steps, step)
			}
			if len(plan.returns) > 0 {
				if len(plan.costs) != 0 || len(plan.modes) != 0 || plan.reaction != nil {
					return nil, fmt.Errorf("%s.returns: remove costs, modes and reactions from a computational action", owner)
				}
				for i, s := range plan.steps {
					if s.kind == "apply" || s.kind == "call" || s.check.paidRetry() {
						return nil, fmt.Errorf("%s.steps.%d: one forbids writes, calls and paid decisions", owner, i)
					}
				}
			}
			if plan.reaction != nil && plan.reaction.Trigger != "before_exit" && !reactionFrameSupported(plan) {
				return nil, fmt.Errorf("%s: unsupported reaction action", owner)
			}
			plan.markMovementLink(effects)
			plans[id] = plan
			continue
		}
		plan.direct, err = c.compileActionConsequences(site, "", body)
		if err != nil {
			return nil, err
		}
		specs, tables, err := parseAtomicOutcomes(body["outcomes"])
		if err != nil {
			return nil, err
		}
		for i, spec := range specs {
			b := spec.compiled
			prefix := atomicOutcomePath(i)
			b.when = c.programs[owner+"."+prefix+"when"]
			b.consequences, err = c.compileActionConsequences(site, prefix, tables[i])
			if err != nil {
				return nil, err
			}
			plan.outcomes = append(plan.outcomes, b)
		}
		var centeredArea bool
		if plan.areaCall != nil {
			plan.aimsArea = plan.areaCall.area.aims()
			centeredArea = !plan.aimsArea
		}
		eachItemConsequence(plan, func(block actionConsequences, _ bool) {
			if block.area != nil {
				plan.aimsArea = plan.aimsArea || block.area.aims()
				centeredArea = centeredArea || !block.area.aims()
				plan.hasAura = plan.hasAura || block.area.aura != nil
			}
		})
		if plan.aimsArea && (plan.selector != "select(point)" || plan.movement != nil || centeredArea) {
			return nil, fmt.Errorf("%s: конус и линия требуют выбора направления отдельным действием", owner)
		}
		if plan.reaction != nil && !reactionFrameSupported(plan) {
			return nil, fmt.Errorf("%s: unsupported reaction action", owner)
		}
		plan.markMovementLink(effects)
		plans[id] = plan
	}
	return plans, nil
}

func isFollowerEffect(effect *defs.RulesetFields) bool {
	if effect == nil {
		return false
	}
	link, _ := effect.Values()["movement_link"].(map[string]any)
	return link["follow"] == true
}

func (a *compiledAction) markMovementLink(effects map[string]*defs.RulesetFields) {
	eachItemConsequence(*a, func(block actionConsequences, _ bool) {
		a.consumesItem = a.consumesItem || block.consume
		a.dropsItem = a.dropsItem || block.drop
		if a.selector == "select(object)" {
			for _, write := range block.apply {
				if len(write.path) == 3 && write.path[0] == "target" && write.path[1] == "object" && !slices.Contains(a.objectFields, write.path[2]) {
					a.objectFields = append(a.objectFields, write.path[2])
				}
			}
		}
		a.linkRelease = a.linkRelease || block.removeLink || a.selector == "select(character)" && isFollowerEffect(effects[block.removeEffect])
		if block.grant != nil && effects[block.grant.effectID] != nil {
			if link, ok := effects[block.grant.effectID].Values()["movement_link"].(map[string]any); ok {
				a.movementLink = true
				if key, ok := link["anchor"].(string); ok {
					a.anchor = key
				}
			}
		}
	})
}

func (c *expressionCompiler) compileActionConsequences(site expressionSite, prefix string, fields map[string]any) (actionConsequences, error) {
	var out actionConsequences
	key := site.owner + "." + prefix
	out.drop = fields["consume"] == "drop"
	out.consume = fields["consume"] == "source" || out.drop
	out.door, _ = fields["door"].(string)
	if area, ok := fields["area"].(map[string]any); ok {
		var err error
		out.area, err = compileArea(area, c.programs, key+"area.")
		if err != nil {
			return out, err
		}
	}
	if g, ok := fields["grant"].(map[string]any); ok {
		out.grant = compileEffectGrant(g, c.programs[key+"grant.duration"], c.programs[key+"grant.when"])
	}
	if raw, ok := fields["remove_effect"]; ok {
		ref, linked, err := removeEffectFields(raw)
		if err != nil {
			return out, err
		}
		out.removeEffect, out.removeLink = effectReferenceID(ref), linked
		if table, ok := raw.(map[string]any); ok {
			out.removeAny = table["from_any"] == true
		}
	}
	if raw, ok := fields["message"].(string); ok {
		var err error
		out.message, err = c.compileActionMessage(site, raw)
		if err != nil {
			return out, fmt.Errorf("%smessage: %w", key, err)
		}
	}
	if raw, ok := fields["apply"]; ok {
		tables, err := actionApplyTables(raw)
		if err != nil {
			return out, err
		}
		for i, fields := range tables {
			path, _ := rulesource.ParsePath(fields["path"].(string))
			prefix := key + actionApplyKey(raw, i)
			when := c.programs[prefix+".when"]
			if when != nil && when.UsesRandom {
				return out, fmt.Errorf("%s.when must be deterministic", prefix)
			}
			out.apply = append(out.apply, &actionApply{path: path, formula: c.programs[prefix+".formula"], when: when})
		}
	}
	return out, nil
}

func (c *expressionCompiler) compileActionMessage(site expressionSite, text string) (*actionMessage, error) {
	message := &actionMessage{}
	for {
		start := strings.IndexByte(text, '{')
		if start < 0 {
			message.parts = append(message.parts, messagePart{text: text})
			return message, nil
		}
		if len(message.parts)/2 >= defs.MaxExpressionSteps {
			return nil, fmt.Errorf("message reference limit exceeded")
		}
		message.parts = append(message.parts, messagePart{text: text[:start]})
		text = text[start+1:]
		end := messageReferenceEnd(text)
		if end < 0 {
			return nil, fmt.Errorf("unterminated message reference")
		}
		path, err := rulesource.ParsePath(strings.TrimSpace(text[:end]))
		if err != nil || len(path) == 0 {
			return nil, fmt.Errorf("invalid message reference %q", text[:end])
		}
		typ, err := c.resolve(site, path, exprDynamic)
		if err != nil {
			return nil, err
		}
		address := rulesource.Path(path)
		ref := &exprNode{op: "read", path: path, address: address, valueType: typ}
		message.parts = append(message.parts, messagePart{ref: ref})
		if path[0] == "target" {
			message.usesTarget = true
		}
		if local := c.programs[site.owner+"."+address]; (path[0] == "roll" || path[0] == "var") && local != nil {
			message.usesTarget = message.usesTarget || local.UsesOptionalTarget
		}
		text = text[end+1:]
	}
}

// Quoted path segments can contain a literal closing brace.
func messageReferenceEnd(text string) int {
	var quote byte
	for i := 0; i < len(text); i++ {
		b := text[i]
		if quote != 0 {
			if b == '\\' && quote == '"' {
				i++
				continue
			}
			if b == quote {
				quote = 0
			}
		} else {
			switch b {
			case '}':
				return i
			case '\'', '"':
				quote = b
			}
		}
	}
	return -1
}

func (m actionMessage) render(frame *ExpressionFrame, limit int) (string, error) {
	var out strings.Builder
	for _, part := range m.parts {
		text := part.text
		if part.ref != nil {
			v, err := frame.eval(part.ref)
			if err != nil {
				return "", err
			}
			if v.typ == exprNumber {
				text = v.num.RatString()
			} else {
				text = fmt.Sprint(v.scalar())
			}
		}
		if len(text) > limit-out.Len() {
			return "", fmt.Errorf("expanded message exceeds size limit")
		}
		out.WriteString(text)
	}
	return out.String(), nil
}

const maxActionModes = 16

var (
	errActionModeRequired     = errors.New("выберите способ выполнения действия")
	errActionModeUnknown      = errors.New("неизвестный способ выполнения действия")
	errActionModeInapplicable = errors.New("выбранный способ выполнения недоступен")
	errActionModeCost         = errors.New("не удалось рассчитать стоимость выбранного способа")
)

// Only the literal, author-provided message is public. Do not send the
// expression, its bindings, or evaluation errors as a requirement failure.
type unmetRequirement struct {
	message        string
	dependsOnStats bool
}

func (e *unmetRequirement) Error() string { return e.message }

type modeRequirement struct {
	when    string
	program *Expression
	failure unmetRequirement
}

func requirementKey(i int) string { return fmt.Sprintf("requirements.%d.when", i) }

func parseModeRequirements(raw any) ([]modeRequirement, error) {
	const limit = 16
	var rows []any
	switch v := raw.(type) {
	case []any:
		rows = v
	case []map[string]any:
		if len(v) > limit {
			return nil, fmt.Errorf("requirements must contain 1–%d entries", limit)
		}
		for _, entry := range v {
			rows = append(rows, entry)
		}
	}
	if len(rows) < 1 || len(rows) > limit {
		return nil, fmt.Errorf("requirements must contain 1–%d entries", limit)
	}
	result := make([]modeRequirement, len(rows))
	for i, raw := range rows {
		row, ok := raw.(map[string]any)
		if !ok || len(row) != 2 {
			return nil, fmt.Errorf("requirements.%d must contain only when and message", i)
		}
		when, err := rulesource.String(row, "when", true)
		if err != nil {
			return nil, fmt.Errorf("requirements.%d: %w", i, err)
		}
		message, err := rulesource.String(row, "message", true)
		if err != nil {
			return nil, fmt.Errorf("requirements.%d: %w", i, err)
		}
		if err := defs.ValidateText("message", message, defs.MaxDefinitionNameRunes, false); err != nil {
			return nil, fmt.Errorf("requirements.%d: %w", i, err)
		}
		result[i] = modeRequirement{when: when, failure: unmetRequirement{message: message}}
	}
	return result, nil
}

type actionModeSpec struct {
	requirements   []modeRequirement
	id, name, when string
	costs          [][]actionCostEntry
}

type compiledActionMode struct {
	requirements []modeRequirement
	id, name     string
	when         *Expression
	costs        [][]actionCostEntry
	needsSource  bool
}

func parseActionModes(raw any, stats map[string]defs.StatDefinition) ([]actionModeSpec, error) {
	table, ok := raw.(map[string]any)
	if !ok || len(table) == 0 || len(table) > maxActionModes {
		return nil, fmt.Errorf("modes must be a table with 1–%d ways to execute the action", maxActionModes)
	}
	modes := make([]actionModeSpec, 0, len(table))
	for _, id := range defs.SortedIDs(table) {
		path := actionModePath(id)
		if err := defs.ValidateID(id); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		fields, ok := table[id].(map[string]any)
		if !ok {
			return nil, fmt.Errorf("%s must be a table", path)
		}
		for _, field := range defs.SortedIDs(fields) {
			if field != "name" && field != "when" && field != "cost" && field != "requirements" {
				return nil, fmt.Errorf("%s: unknown field %q", path, field)
			}
		}
		name, _ := fields["name"].(string)
		if err := defs.ValidateText("name", name, defs.MaxDefinitionNameRunes, false); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		if err := rulesetExpression(fields, "when"); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		when, _ := fields["when"].(string)
		mode := actionModeSpec{id: id, name: name, when: when}
		if requirements, ok := fields["requirements"]; ok {
			var err error
			mode.requirements, err = parseModeRequirements(requirements)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", path, err)
			}
		}
		// An explicit empty table is the spelling for a free mode.
		if cost, ok := fields["cost"].(map[string]any); !ok || len(cost) != 0 {
			var err error
			mode.costs, err = parseActionCosts(fields["cost"], stats)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", path, err)
			}
		}
		modes = append(modes, mode)
	}
	return modes, nil
}

func actionModePath(id string) string {
	return rulesource.Path([]string{"modes", id})
}

func requiresModeSource(program *Expression) bool {
	if program != nil {
		for _, dep := range program.Dependencies {
			if strings.HasPrefix(dep, "source.") {
				return true
			}
		}
	}
	return false
}

// A false when excludes this mode. A failed requirement keeps the mode
// visible with the first unmet condition. Both precede choosing any payment.
func (m compiledActionMode) check(frame *ExpressionFrame) error {
	if m.needsSource && frame.Bindings["source"] == nil {
		return errActionModeInapplicable
	}
	if m.when != nil {
		value, err := frame.Evaluate(m.when)
		if err != nil {
			return err
		}
		if !value.flag {
			return errActionModeInapplicable
		}
	}
	for i := range m.requirements {
		req := &m.requirements[i]
		value, err := frame.Evaluate(req.program)
		if err != nil {
			return err
		}
		if !value.flag {
			return &req.failure
		}
	}
	return nil
}

func (a compiledAction) mode(id string) (compiledActionMode, error) {
	if id == "" && len(a.modes) != 0 {
		return compiledActionMode{}, errActionModeRequired
	}
	for _, mode := range a.modes {
		if mode.id == id {
			return mode, nil
		}
	}
	return compiledActionMode{}, errActionModeUnknown
}

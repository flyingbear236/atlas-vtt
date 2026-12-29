package server

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"planar/internal/appearance"
	"planar/internal/board"
	defs "planar/internal/definition"
	"planar/internal/dice"
	"planar/internal/rulesource"
)

type expressionSite struct {
	pool               *rollPoolRule
	callField          bool
	beforeTarget       bool
	argument           bool
	noSource           bool
	kind, owner, field string
	selector           string
	source             string
	expected           exprType
	targets            []string
	writePath          string
	results            map[string]exprType
	workflowRoll       bool
	periodicImpact     bool
	rollLocal          bool
}

type expressionCompiler struct {
	conditionCosts  map[string]conditionCost
	params          map[string]map[string]exprType
	stats           statPlan
	sites           map[string]expressionSite
	scalars         map[string]exprType
	aliases         map[string]string
	instanceTypes   map[string]map[string]exprType
	programs        map[string]*Expression
	visiting        map[string]bool
	level           int
	reactionActions map[string]bool
	visualActions   map[string]bool
	effectReads     map[string]map[string]actionEffectRead
	effects         map[string]*defs.RulesetFields
}

func (c *expressionCompiler) addFields(kind, owner string, path []string, raw any) {
	key := rulesource.Path(path)
	address := owner + "." + key
	site := expressionSite{kind: kind, owner: owner, field: key, expected: exprDynamic}
	switch v := raw.(type) {
	case map[string]any:
		if formula, ok := v["formula"].(string); kind == "stat" && ok && len(v) == 1 {
			c.recordField(kind, key, exprDynamic)
			site.source = formula
			c.sites[address] = site
			return
		}
		for child, item := range v {
			c.addFields(kind, owner, append(path, child), item)
		}
		if kind == "stat" && len(v) == 0 {
			c.stats.constants[address] = struct{}{}
		}
		return
	case []any:
		for i, item := range v {
			c.addFields(kind, owner, append(path, strconv.Itoa(i)), item)
		}
		if kind == "stat" && len(v) == 0 {
			c.stats.constants[address] = [0]any{}
		}
		return
	case bool, string, int64, float64:
		c.scalars[address] = literalType(v)
		c.recordField(kind, key, literalType(v))
	}
	if kind == "stat" && key != "default" {
		c.stats.constants[address] = statFieldLiteral(raw)
	}
}

func (c *expressionCompiler) recordField(kind, key string, typ exprType) {
	fields := c.instanceTypes[kind]
	if fields == nil {
		return
	}
	if old, ok := fields[key]; ok && old != typ {
		typ = exprDynamic
	}
	fields[key] = typ
}

func (s *RulesetSnapshot) compileExpressions() error {
	s.initiative = nil
	s.expressions = nil
	s.sheetPlan = nil
	s.actionPlans = nil
	s.Registry.mechanics = nil
	s.Registry.statPlan = nil
	if !s.usesV04() {
		return nil
	}
	const maxConditions = 256
	if len(s.Conditions) > maxConditions {
		return fmt.Errorf("ruleset exceeds %d target conditions", maxConditions)
	}
	c := expressionCompiler{
		conditionCosts: make(map[string]conditionCost, len(s.Conditions)),
		params:         map[string]map[string]exprType{},
		visualActions:  map[string]bool{},
		stats:          statPlan{constants: map[string]any{}, types: map[string]defs.StatType{}},
		sites:          map[string]expressionSite{}, scalars: map[string]exprType{}, aliases: map[string]string{},
		instanceTypes: map[string]map[string]exprType{"object": {}, "character": {}},
		programs:      map[string]*Expression{}, visiting: map[string]bool{},
		effectReads: map[string]map[string]actionEffectRead{}, effects: s.Registry.Effects,
	}
	for kind, entities := range s.v04Document(nil) {
		if kind == "sheet" {
			continue
		}
		for id, fields := range entities {
			owner := kind + "." + id
			if kind == "condition" {
				formula, err := rulesource.String(fields.Values(), "formula", true)
				if err != nil || len(fields.Values()) != 1 {
					return fmt.Errorf("%s: expected only a nonempty formula string", owner)
				}
				c.sites[owner] = expressionSite{kind: "targetAdmission", owner: owner, field: "formula", source: formula, selector: "select(character)", expected: exprBool}
				continue
			}
			for key, raw := range fields.Values() {
				if !slices.Contains(rulesource.ReservedFields[kind], key) || kind == "stat" && key == "default" {
					fieldKind := kind
					if kind == "preset" {
						fieldKind = "character"
					}
					c.addFields(fieldKind, owner, []string{key}, raw)
				}
			}
			selector, _ := fields.Values()["target"].(string)
			add := func(field string, raw any, want exprType, targets ...string) {
				if source, ok := raw.(string); ok {
					c.sites[owner+"."+field] = expressionSite{kind: kind, owner: owner, field: field, source: source, expected: want, targets: targets, selector: selector}
				}
			}
			switch kind {
			case "stat":
				c.aliases[owner] = owner + ".default"
				c.aliases[owner+".base"] = owner + ".default"
				stat := s.Registry.Stats[id]
				if stat.Type != "" {
					c.stats.types[id] = stat.Type
				}
				if stat.Default != nil {
					c.stats.steps = append(c.stats.steps, statStep{id: id, owner: owner, field: "default"})
				}
				if stat.IsResource() {
					c.aliases[owner+".current"] = owner + ".default"
				}
				if site, ok := c.sites[owner+".default"]; ok {
					switch stat.Type {
					case defs.StatTypeInteger, defs.StatTypeNumber:
						site.expected = exprNumber
					case defs.StatTypeString:
						site.expected = exprText
					case defs.StatTypeBoolean:
						site.expected = exprBool
					}
					c.sites[owner+".default"] = site
				}
			case "effect":
				if fields.Values()["kind"] == "periodic" {
					a := fields.Values()["apply"].(map[string]any)
					path, _ := rulesource.ParsePath(a["path"].(string))
					c.sites[owner+".apply.formula"] = expressionSite{kind: "periodic", owner: owner, field: "apply.formula", source: a["formula"].(string), writePath: rulesource.Path(path), selector: "self", expected: exprDynamic, periodicImpact: fields.Values()["impact"] != nil}
					break
				}
				targets, _ := rulesource.Strings(fields.Values()["target"], "target", true)
				for i, ref := range targets {
					parts, _ := rulesource.ParsePath(ref)
					targets[i] = rulesource.Path(parts)
				}
				add("formula", fields.Values()["formula"], exprDynamic, targets...)
				add("when", fields.Values()["when"], exprBool)
			case "action":
				if raw, ok := fields.Values()["turn_order"]; ok {
					if s.initiative != nil {
						return fmt.Errorf("%s: only one initiative rule is allowed", owner)
					}
					rule, ok := raw.(map[string]any)
					if !ok || len(rule) != 2 {
						return fmt.Errorf("%s.turn_order: expected round and eligible", owner)
					}
					s.initiative = &initiativeRule{actionID: id}
					for field, want := range map[string]exprType{"round": exprNumber, "eligible": exprBool} {
						formula, err := rulesource.String(rule, field, true)
						if err != nil {
							return fmt.Errorf("%s.turn_order: %w", owner, err)
						}
						c.sites[owner+".turn_order."+field] = expressionSite{kind: "initiative", owner: owner, field: field, source: formula, expected: want}
					}
				}
				if raw, exists := fields.Values()["target_neighbor"]; exists {
					_, when, err := parseActionNeighbor(raw, selector)
					if err != nil {
						return fmt.Errorf("%s: %w", owner, err)
					}
					c.sites[owner+".target_neighbor.when"] = expressionSite{kind: "neighborFilter", owner: owner, field: "target_neighbor.when", source: when, selector: selector, expected: exprBool}
				}
				if raw, exists := fields.Values()["target_when"]; exists {
					formula, ok := raw.(string)
					if !ok || formula == "" || selector != "select(character)" && selector != "select(object)" {
						return fmt.Errorf("%s.target_when: expected a formula with select(character) or select(object)", owner)
					}
					c.sites[owner+".target_when"] = expressionSite{kind: "targetAdmission", owner: owner, field: "target_when", source: formula, selector: selector, expected: exprBool}
				}
				if raw, ok := fields.Values()["reaction"]; ok {
					reaction, err := parseReaction(raw, s.Registry.Stats)
					if err != nil {
						return fmt.Errorf("%s: %w", owner, err)
					}
					if c.reactionActions == nil {
						c.reactionActions = map[string]bool{}
					}
					c.reactionActions[owner] = true
					for i, option := range reaction.PrepareCosts {
						for _, entry := range option {
							if formula, ok := entry.raw.(string); ok {
								field := "reaction.prepare_" + costProgramKey(i, entry.stat)
								c.sites[owner+"."+field] = expressionSite{kind: "reactionPrice", owner: owner, field: field, source: formula, expected: exprNumber}
							}
						}
					}
					if h := reaction.Help; h != nil && h.Modifier != "" {
						c.sites[owner+".reaction.modifier"] = expressionSite{kind: "reactionFilter", owner: owner, field: "reaction.modifier", source: h.Modifier, expected: exprNumber, selector: "select(character)"}
					}
					if reaction.TargetWhen != "" {
						c.sites[owner+".reaction.target_when"] = expressionSite{kind: "reactionFilter", owner: owner, field: "reaction.target_when", source: reaction.TargetWhen, expected: exprBool, selector: "select(character)"}
					}
				}
				if raw, ok := fields.Values()["modes"]; ok {
					modes, err := parseActionModes(raw, s.Registry.Stats)
					if err != nil {
						return fmt.Errorf("%s: %w", owner, err)
					}
					addMode := func(field, formula string, want exprType) {
						c.sites[owner+"."+field] = expressionSite{kind: "actionMode", owner: owner, field: field, source: formula, expected: want}
					}
					for _, mode := range modes {
						prefix := actionModePath(mode.id) + "."
						if mode.when != "" {
							addMode(prefix+"when", mode.when, exprBool)
						}
						for i, requirement := range mode.requirements {
							addMode(prefix+requirementKey(i), requirement.when, exprBool)
						}
						for i, option := range mode.costs {
							for _, entry := range option {
								if formula, ok := entry.raw.(string); ok {
									addMode(prefix+costProgramKey(i, entry.stat), formula, exprNumber)
								}
							}
						}
					}
				}
				if raw, ok := fields.Values()["cost"]; ok {
					options, err := parseActionCosts(raw, s.Registry.Stats)
					if err != nil {
						return fmt.Errorf("%s.cost: %w", owner, err)
					}
					for i, option := range options {
						for _, entry := range option {
							if formula, ok := entry.raw.(string); ok {
								add(costProgramKey(i, entry.stat), formula, exprNumber)
							}
						}
					}
				}
				if dist, ok := fields.Values()["range"].(map[string]any); ok {
					add("range.formula", dist["formula"], exprNumber)
				}
				if _, ok := fields.Values()["steps"]; ok {
					params, _, err := actionSignature(fields.Values())
					if err != nil {
						return fmt.Errorf("%s: %w", owner, err)
					}
					if len(params) > 0 || fields.Values()["returns"] != nil {
						c.params[owner] = params
					}
					steps, err := parseActionSteps(fields.Values(), s.Registry.Actions)
					if err != nil {
						return fmt.Errorf("%s: %w", owner, err)
					}
					for i, step := range steps {
						prefix := actionStepPrefix(i)
						site := expressionSite{kind: "workflow", owner: owner, selector: selector, results: step.available}
						for _, local := range step.locals {
							loc := site
							loc.callField, loc.beforeTarget = true, step.kind == "target"
							loc.rollLocal = step.kind == "roll"
							loc.field, loc.source, loc.expected = prefix+"locals."+local.name, local.source, local.typ
							c.sites[owner+"."+loc.field] = loc
						}
						c.addCallSites(site, prefix, step.actionStep, s.Registry.Actions)
						if step.input != "" {
							site.field, site.source, site.expected = prefix+"formula", step.fields["formula"].(string), step.input
							site.workflowRoll = step.kind == "roll"
							if step.check != nil {
								site.pool = step.check.pools[0]
							}
							c.sites[owner+"."+site.field] = site
							if rule := step.check; rule != nil {
								if rr := rule.retry; rr != nil && rr.resource != "" && !s.Registry.Stats[rr.resource].IsResource() {
									return fmt.Errorf("%s.%scheck.reroll.resource: expected a resource", owner, prefix)
								}
								if rule.compare != "" {
									site.pool = rule.pools[1]
									site.field, site.source, site.workflowRoll = prefix+"check."+rule.compare, rule.expression, rule.compare == "versus"
									c.sites[owner+"."+site.field] = site
								}
							}
						}
						switch step.kind {
						case "choice":
							for j, edge := range step.edges {
								if edge.condition != "" {
									condition := site
									condition.field, condition.source, condition.expected = choiceConditionKey(prefix, j), edge.condition, exprBool
									c.sites[owner+"."+condition.field] = condition
								}
							}
						case "branch":
							for j, spec := range step.outcomeSpecs {
								if spec.condition != "" {
									site.field, site.source, site.expected = prefix+spec.path(j)+"when", spec.condition, exprBool
									c.sites[owner+"."+site.field] = site
								}
							}
						case "call":
							if step.call.area != nil {
								radius := site
								radius.field, radius.source, radius.expected = prefix+"area.radius.formula", step.call.area.formula, exprNumber
								c.sites[owner+"."+radius.field] = radius
							}
							source, _ := step.fields["count"].(string)
							if source == "" {
								source = "1"
							}
							site.field, site.source, site.expected = prefix+"formula", source, exprNumber
							c.sites[owner+"."+site.field] = site
						case "finish":
							if source, ok := step.fields["output"].(string); ok {
								site.field, site.source, site.expected = prefix+"formula", source, exprNumber
								c.sites[owner+"."+site.field] = site
							}
						}
						if step.kind == "apply" {
							if err := c.addActionConsequenceSites(site, prefix, step.fields); err != nil {
								return err
							}
						}
					}
				}
				add("roll", fields.Values()["roll"], exprNumber)
				if raw, exists := fields.Values()["pool"]; exists {
					site, ok := c.sites[owner+".roll"]
					if !ok {
						return fmt.Errorf("%s.pool: requires roll", owner)
					}
					pool, err := parseRollPool(raw, "", false)
					if err != nil {
						return fmt.Errorf("%s.pool: %w", owner, err)
					}
					site.pool = pool
					c.sites[owner+".roll"] = site
				}
				vars, _ := fields.Values()["var"].(map[string]any)
				for name, raw := range vars {
					add(rulesource.Path([]string{"var", name}), raw, exprDynamic)
				}
				site := expressionSite{kind: "action", owner: owner, selector: selector}
				if err := c.addActionConsequenceSites(site, "", fields.Values()); err != nil {
					return err
				}
				specs, tables, err := parseAtomicOutcomes(fields.Values()["outcomes"])
				if err != nil {
					return fmt.Errorf("%s: %w", owner, err)
				}
				c.visualActions[owner] = onlyVisualConsequences(fields.Values())
				for i, spec := range specs {
					c.visualActions[owner] = c.visualActions[owner] && onlyVisualConsequences(tables[i])
					prefix := atomicOutcomePath(i)
					if spec.condition != "" {
						add(prefix+"when", spec.condition, exprBool)
					}
					if err := c.addActionConsequenceSites(site, prefix, tables[i]); err != nil {
						return err
					}
				}

			}
		}
	}
	// Standard brushes use the same local effect program as authored rules.
	// Supply a neutral movement multiplier if the ruleset omitted that field.
	if stat := movementResourceID(s.Registry.Stats); stat != "" {
		target := "stat." + stat + ".cost_multiplier"
		if _, ok := c.sites[target]; !ok {
			if _, ok := c.scalars[target]; !ok {
				c.scalars[target] = exprNumber
				c.stats.constants[target] = int64(1)
			}
		}
		if s.Registry.Effects[board.StandardLedgeEffectID] == nil {
			owner := "effect." + board.StandardLedgeEffectID
			c.sites[owner+".formula"] = expressionSite{kind: "effect", owner: owner, field: "formula", source: "target * 2", expected: exprNumber, targets: []string{target}}
		}
	}
	slices.SortFunc(c.stats.steps, func(a, b statStep) int { return strings.Compare(a.id, b.id) })
	for _, key := range defs.SortedIDs(c.sites) {
		if _, err := c.compile(key); err != nil {
			return err
		}
	}
	for _, id := range defs.SortedIDs(s.Registry.Stats) {
		stat := s.Registry.Stats[id]
		if typ := c.stats.types[id]; typ != "" {
			stat.Type = typ
		}
		rules, err := rulesetTokenStates(id, stat)
		if err != nil {
			return err
		}
		c.stats.tokenStates = append(c.stats.tokenStates, rules...)
		if len(c.stats.tokenStates) > maxTokenStateRules {
			return fmt.Errorf("ruleset exceeds %d token state rules", maxTokenStateRules)
		}
		if (stat.Budget || stat.Refill != "" || stat.CostScope != "") && c.stats.types[id] != defs.StatTypeInteger && c.stats.types[id] != defs.StatTypeNumber {
			return fmt.Errorf("stat.%s: budget, refill and cost_scope require a numeric resource", id)
		}
		if stat.Movement && c.stats.types[id] != defs.StatTypeInteger && stat.Type != defs.StatTypeInteger {
			return fmt.Errorf("stat.%s: movement requires an integer resource", id)
		}
	}
	if err := s.compileSheetPlan(&c); err != nil {
		return err
	}
	actions, err := c.compileActionPlans(s.Registry.Actions, s.Registry.Stats, s.Registry.Effects)
	if err != nil {
		return err
	}
	if rule := s.initiative; rule != nil {
		prefix := "action." + rule.actionID + ".turn_order."
		rule.round, rule.eligible = c.programs[prefix+"round"], c.programs[prefix+"eligible"]
	} else {
		for id, stat := range s.Registry.Stats {
			if stat.Refill == "cycle_start" {
				return fmt.Errorf("stat.%s: cycle_start requires an initiative rule", id)
			}
		}
	}
	// Admission needs the same periodic write paths as the final commit.
	s.actionPlans = actions
	s.expressions = c.programs
	if err := s.compileMechanics(); err != nil {
		return err
	}
	if err := s.validateActionCallGraph(); err != nil {
		return err
	}
	grants, err := compileInheritedSources(actions, s.Registry.Objects)
	if err != nil {
		return err
	}
	if err := c.checkCallSources(actions, s.Registry.Objects, grants); err != nil {
		return err
	}
	s.helpRadius = nil
	s.recipientChecks = nil
	var reduceKinds map[string]bool
	s.exitRadius = 0
	s.hasTurnPrompts = false
	for id, a := range actions {
		s.hasTurnPrompts = s.hasTurnPrompts || a.turnAt != "" || a.turnPrompt != "" && a.turnPrompt != "initiative"
		if r := a.reaction; r != nil && r.Trigger == "before_exit" {
			s.exitRadius = max(s.exitRadius, r.Radius)
		}
		if r := a.reaction; r != nil && r.Help != nil {
			if r.Targets == "recipient" {
				if s.recipientChecks == nil {
					s.recipientChecks = map[string]*reactionRule{}
				}
				s.recipientChecks[id] = r
				if r.Help.Effect == "reduce" {
					if reduceKinds == nil {
						reduceKinds = make(map[string]bool)
					}
					reduceKinds[r.Help.Kind] = true
				}
				continue
			}
			if s.helpRadius == nil {
				s.helpRadius = map[string]float64{}
			}
			s.helpRadius[r.Help.Kind] = max(s.helpRadius[r.Help.Kind], r.Radius)
		}
	}
	if len(reduceKinds) != 0 {
		for _, a := range actions {
			// A numeric roll without a subsequent resource write is not
			// a pre-write response point (for example a pure dice helper).
			writes := false
			for i := len(a.steps) - 1; i >= 0; i-- {
				step := &a.steps[i]
				if step.call != nil && step.call.commit == "one" {
					child := actions[step.call.candidates[0].actionID]
					if rule := child.impactRule(); rule != nil && rule.transition != "" {
						writes = true
					}
				}
				for _, w := range step.consequences.apply {
					if len(w.path) >= 4 && w.path[0] == "target" && w.path[1] == "stat" && w.path[len(w.path)-1] == "current" {
						writes = true
					}
				}
				step.reducible = writes && step.kind == "roll" && step.check == nil && step.rollInfo != nil && reduceKinds[step.rollInfo.kind]
			}
		}
	}
	for _, id := range defs.SortedIDs(s.SceneObjects) {
		if _, err := s.decodeSceneObjectPreset(id, s.SceneObjects[id]); err != nil {
			return fmt.Errorf("scene_object.%s: %w", id, err)
		}
	}
	if err := s.validateAuraCalls(); err != nil {
		return err
	}
	if len(c.stats.steps) != 0 {
		plan := c.stats
		plan.index(s.Registry.Stats)
		s.Registry.statPlan = &plan
		for _, id := range defs.SortedIDs(s.Characters) {
			if table, ok := s.Characters[id].Values()["stat"].(map[string]any); ok {
				if err := s.validateV04CharacterStats(nil, table); err != nil {
					return fmt.Errorf("character.%s: %w", id, err)
				}
			}
		}
	}
	for _, preset := range s.Registry.Presets {
		if err := validateStatFieldOverrides(preset.StatFieldOverrides, s.Registry.statPlan); err != nil {
			return fmt.Errorf("preset.%s: %w", preset.ID, err)
		}
	}
	return nil
}

func (c *expressionCompiler) addActionConsequenceSites(site expressionSite, prefix string, body map[string]any) error {
	add := func(field string, raw any, want exprType, path string, targets []string) {
		if formula, ok := raw.(string); ok {
			entry := site
			entry.field, entry.source, entry.expected = prefix+field, formula, want
			entry.writePath, entry.targets = path, targets
			c.sites[site.owner+"."+entry.field] = entry
		}
	}
	if area, ok := body["area"].(map[string]any); ok {
		add("area.radius.formula", area["radius"].(map[string]any)["formula"], exprNumber, "", nil)
		if area["mode"] == "instant" {
			if g, ok := area["grant"].(map[string]any); ok {
				expr, _ := grantDurationExpression(g["duration"])
				add("area.grant.duration", expr, exprNumber, "", nil)
			}
		} else {
			expr, _ := grantDurationExpression(area["duration"])
			add("area.duration", expr, exprNumber, "", nil)
		}
	}
	if g, ok := body["grant"].(map[string]any); ok {
		if g["expires"] == nil {
			expr, err := grantDurationExpression(g["duration"])
			if err != nil {
				return err
			}
			add("grant.duration", expr, exprNumber, "", nil)
		}
		if when, ok := g["when"].(string); ok {
			add("grant.when", when, exprBool, "", nil)
		}
	}
	if raw, ok := body["apply"]; ok {
		tables, err := actionApplyTables(raw)
		if err != nil {
			return err
		}
		for i, apply := range tables {
			path, _ := apply["path"].(string)
			parts, _ := rulesource.ParsePath(path)
			var targets []string
			if len(parts) > 2 && parts[1] == "stat" && !objectWritePath(parts, site.selector) {
				targets = []string{rulesource.Path(parts[1:])}
			}
			key := actionApplyKey(raw, i)
			add(key+".formula", apply["formula"], exprDynamic, rulesource.Path(parts), targets)
			add(key+".when", apply["when"], exprBool, "", nil)
		}
	}
	return nil
}

func (c *expressionCompiler) addressType(address string) (exprType, error) {
	if alias, ok := c.aliases[address]; ok {
		address = alias
	} else if owner, ok := strings.CutSuffix(address, ".default"); ok && c.aliases[owner] == address {
		return "", fmt.Errorf("use %s.base to read the instance base", owner)
	}
	if t, ok := c.scalars[address]; ok {
		return t, nil
	}
	if _, ok := c.sites[address]; ok {
		program, err := c.compile(address)
		if err != nil {
			return "", err
		}
		return program.Type, nil
	}
	return "", fmt.Errorf("unknown scalar address %q", address)
}

type conditionCost struct{ bytes, nodes, depth int }

// Link parsed subtrees before type checking so the ordinary resolver sees
// every read in the consuming action (including effect and source reads).
// Charge each use, even when the referenced tree is already compiled.
func (c *expressionCompiler) linkConditions(node **exprNode, depth int, cost *conditionCost) error {
	n := *node
	if n == nil {
		return nil
	}
	cost.nodes++
	cost.depth = max(cost.depth, depth)
	if n.op == "read" && n.path[0] == "condition" {
		if _, ok := c.sites[n.address]; !ok {
			return fmt.Errorf("unknown condition %q", n.address)
		}
		p, err := c.compile(n.address)
		if err != nil {
			return err
		}
		sub := c.conditionCosts[n.address]
		cost.bytes += sub.bytes
		cost.nodes += sub.nodes
		cost.depth = max(cost.depth, depth+sub.depth)
		*node = p.root
	} else {
		if err := c.linkConditions(&n.left, depth+1, cost); err != nil {
			return err
		}
		if err := c.linkConditions(&n.right, depth+1, cost); err != nil {
			return err
		}
		for i := range n.args {
			if err := c.linkConditions(&n.args[i], depth+1, cost); err != nil {
				return err
			}
		}
	}
	if cost.bytes > defs.MaxExpressionBytes || cost.nodes > defs.MaxExpressionNodes || cost.depth > defs.MaxExpressionDepth {
		return fmt.Errorf("expression complexity limit including referenced conditions")
	}
	return nil
}

func (c *expressionCompiler) compile(key string) (*Expression, error) {
	if program := c.programs[key]; program != nil {
		return program, nil
	}
	if c.visiting[key] {
		return nil, fmt.Errorf("cyclic expression dependency at %s", key)
	}
	if c.level >= defs.MaxExpressionDepth {
		return nil, fmt.Errorf("expression dependency depth exceeded at %s", key)
	}
	c.visiting[key] = true
	c.level++
	defer func() { delete(c.visiting, key); c.level-- }()
	site := c.sites[key]
	random := site.workflowRoll || site.periodicImpact || site.kind == "action" && (site.field == "roll" || strings.HasPrefix(site.field, "outcomes.") && strings.HasSuffix(site.field, ".when") || site.writePath != "" || strings.HasPrefix(site.field, "var."))
	root, err := parseExpression(site.source)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", key, err)
	}
	namedCondition := site.kind == "targetAdmission" && site.field == "formula"
	if site.kind == "targetAdmission" {
		cost := conditionCost{bytes: len(site.source)}
		if err := c.linkConditions(&root, 1, &cost); err != nil {
			return nil, fmt.Errorf("%s: %w", key, err)
		}
		if namedCondition {
			c.conditionCosts[key] = cost
		}
	}
	wants := []exprType{site.expected}
	if site.writePath != "" && len(site.targets) == 0 {
		parts, err := rulesource.ParsePath(site.writePath)
		if err != nil {
			return nil, err
		}
		if (site.selector == "select(object)" && (len(parts) != 3 || parts[1] != "object") || site.selector == "select(door)") && parts[0] == "target" {
			return nil, fmt.Errorf("%s: scene object fields are read-only", key)
		}
		want, err := c.resolve(site, parts, exprDynamic)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", key, err)
		}
		wants[0] = want
	}
	if len(site.targets) > 0 {
		wants = nil
		for _, target := range site.targets {
			t, err := c.addressType(target)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", key, err)
			}
			if !slices.Contains(wants, t) {
				wants = append(wants, t)
			}
		}
	}
	var program *Expression
	for _, want := range wants {
		resolve := func(parts []string) (exprType, error) {
			if site.pool != nil {
				return site.pool.countType(parts)
			}
			return c.resolve(site, parts, want)
		}
		p, err := checkExpression(root, resolve, random && site.pool == nil)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", key, err)
		}
		// Inlining a contextual scalar must not let it become a number or
		// string operand in its caller. Require a boolean at the definition.
		if !exprFits(p.Type, want) || namedCondition && p.Type != exprBool {
			if site.callField {
				return nil, fmt.Errorf("%s: expected %s, got %s; match the declared field type", key, want, p.Type)
			}
			return nil, fmt.Errorf("%s: expected %s, got %s", key, want, p.Type)
		}
		if site.callField && len(p.Dependencies) == 0 {
			value, err := (&ExpressionFrame{}).Evaluate(p)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", key, err)
			}
			if _, err = freezeActionStepValue(value); err != nil {
				return nil, fmt.Errorf("%s: %w", key, err)
			}
		}
		if want != exprDynamic {
			p.Type = want
		}
		p.integer = p.Type == exprNumber && (site.workflowRoll || site.kind == "stat" && site.field == "default" && c.stats.types[strings.TrimPrefix(site.owner, "stat.")] != defs.StatTypeNumber || site.kind == "action" && site.field == "roll" || len(site.targets) > 0 && (site.kind == "action" || site.kind == "workflow"))
		if (site.kind == "action" || site.kind == "workflow") && len(site.targets) == 1 {
			parts, _ := rulesource.ParsePath(site.targets[0])
			if len(parts) >= 3 && c.stats.types[rulesource.Path(parts[1:len(parts)-1])] == defs.StatTypeNumber {
				p.integer = false
			}
		}
		// Only reads in the expression require a game target. An effect may
		// happen to modify an action whose own ID starts with "target.".
		for _, dep := range p.Dependencies {
			if strings.HasPrefix(dep, "target.") || strings.HasPrefix(dep, "action.target.") {
				p.UsesOptionalTarget = true
			}
		}
		// Bind context aliases to the addresses they actually depend on.
		if site.kind != "periodic" && slices.Contains(p.Dependencies, "value") {
			ref := site.writePath
			if site.kind == "stat" {
				ref = site.owner
			}
			if ref != "" && !slices.Contains(p.Dependencies, ref) {
				p.Dependencies = append(p.Dependencies, ref)
			}
		}
		if site.kind == "effect" && slices.Contains(p.Dependencies, "target") {
			seen := make(map[string]bool, len(p.Dependencies))
			for _, ref := range p.Dependencies {
				seen[ref] = true
			}
			for _, ref := range site.targets {
				if !seen[ref] {
					seen[ref] = true
					p.Dependencies = append(p.Dependencies, ref)
				}
			}
		}
		for _, dep := range p.Dependencies {
			if site.kind == "action" && (dep == "roll" || strings.HasPrefix(dep, "var.")) {
				local := c.programs[site.owner+"."+dep]
				p.UsesOptionalTarget = p.UsesOptionalTarget || local.UsesOptionalTarget
				p.UsesRandom = p.UsesRandom || local.UsesRandom
			}
		}
		if site.pool != nil {
			if len(p.Dependencies) == 0 {
				return nil, fmt.Errorf("%s: pool total requires a counter", key)
			}
			p.UsesRandom = true
		}
		p.traceName, p.traceFormula = site.field, site.source
		program = p
	}
	if len(wants) > 1 {
		program.Type = exprDynamic
		program.integer = false
		program.matchTarget = true
	}
	c.programs[key] = program
	if site.kind == "stat" {
		// DFS has already compiled each referenced formula, including the owner of value.
		id := strings.TrimPrefix(site.owner, "stat.")
		c.stats.steps = append(c.stats.steps, statStep{id: id, owner: site.owner, field: site.field, formula: program})
		if site.field == "default" {
			switch program.Type {
			case exprNumber:
				if c.stats.types[id] != defs.StatTypeNumber {
					c.stats.types[id] = defs.StatTypeInteger
				}
			case exprText:
				c.stats.types[id] = defs.StatTypeString
			case exprBool:
				c.stats.types[id] = defs.StatTypeBoolean
			}
		}
	}
	return program, nil
}

func (c *expressionCompiler) resolve(site expressionSite, p []string, targetType exprType) (exprType, error) {
	address := rulesource.Path(p)
	if site.kind == "initiative" {
		if address == "score" {
			return exprNumber, nil
		}
		if site.field == "round" && p[0] == "stat" {
			return c.addressType(address)
		}
		return "", fmt.Errorf("unavailable initiative reference %q", address)
	}
	if address == targetNeighborAddress {
		if _, ok := c.sites[site.owner+".target_neighbor.when"]; ok && (site.kind == "targetAdmission" || site.rollLocal) {
			return exprBool, nil
		}
		return "", fmt.Errorf("%s requires target_neighbor and is available in target_when or roll locals", address)
	}
	if read, ok := addressedEffectRead(p); ok {
		self := p[0] == "actor" && read.from == "any"
		if !self && (site.selector != "select(character)" || site.beforeTarget) ||
			site.kind != "targetAdmission" && site.kind != "workflow" && site.kind != "action" && !(self && site.kind == "actionMode" && site.expected == exprBool) ||
			read.from == "from_source" && site.noSource || c.effects[read.effectID] == nil {
			return "", fmt.Errorf("unavailable addressed effect %q", address)
		}
		if c.effectReads[site.owner] == nil {
			c.effectReads[site.owner] = map[string]actionEffectRead{}
		}
		c.effectReads[site.owner][address] = read
		return exprBool, nil
	}
	if site.kind == "neighborFilter" && !(p[0] == "stat" && len(p) > 1 ||
		(p[0] == "actor" || p[0] == "target") && len(p) > 2 && (p[1] == "stat" || p[1] == "tags")) {
		return "", fmt.Errorf("target_neighbor.when may only read actor and neighbor stats or tags: %q", address)
	}
	if p[0] == "target" && site.beforeTarget {
		return "", fmt.Errorf("unavailable target %q; move the local definition to a step after target selection", address)
	}
	if site.callField && p[0] == "target" && site.selector == "" {
		return "", fmt.Errorf("unavailable target %q; declare a compatible selector", address)
	}
	if site.argument && !(p[0] == "local" || p[0] == "result" || p[0] == "param" || p[0] == "stat" || p[0] == "actor" && len(p) > 2 && p[1] == "stat" || p[0] == "source" && !site.noSource || p[0] == "target" && site.selector != "") {
		return "", fmt.Errorf("unavailable argument reference %q", address)
	}
	if (site.kind == "stat" || site.kind == "effect") && len(p) > 2 && p[0] == "actor" && (p[1] == "tags" || p[1] == "appearance") {
		c.stats.usesActorTags = true
	}
	// Visual queries are useful for dressing and presentation, but cannot
	// supply stat, modifier or roll bonuses.
	if len(p) >= 3 && (p[0] == "actor" || p[0] == "target") && p[1] == "appearance" || len(p) >= 4 && p[0] == "action" && p[1] == "target" && p[2] == "appearance" {
		visualWrite := strings.HasPrefix(site.writePath, "actor.appearance.") || strings.HasPrefix(site.writePath, "target.appearance.")
		if !visualWrite && !c.visualActions[site.owner] || site.expected == exprNumber || site.workflowRoll {
			return "", fmt.Errorf("use game tags instead of visual field %q for mechanical bonuses", address)
		}
	}
	if site.kind == "reactionFilter" && !(address == "combat.turn" || p[0] == "stat" && len(p) > 1 || (p[0] == "actor" || p[0] == "target") && len(p) > 2 && (p[1] == "stat" || p[1] == "appearance" || p[1] == "tags")) {
		return "", fmt.Errorf("reaction.target_when may only read combat.turn, actor and target stats, tags or appearance: %q", address)
	}
	if (site.kind == "actionMode" || site.kind == "reactionPrice") && p[0] != "reaction" && p[0] != "stat" && p[0] != "source" && !(p[0] == "actor" && len(p) > 2 && (p[1] == "stat" || p[1] == "appearance" || p[1] == "tags")) {
		return "", fmt.Errorf("reference %q is unavailable before choosing a target", address)
	}
	switch p[0] {
	case "combat":
		if (site.kind == "workflow" || site.kind == "reactionFilter") && address == "combat.turn" {
			return exprText, nil
		}
	case "reaction":
		if c.reactionActions[site.owner] && len(p) == 2 && (site.kind == "action" || site.kind == "workflow" || site.kind == "actionMode" || site.kind == "reactionPrice") {
			switch p[1] {
			case "radius", "min_radius", "max_radius", "angle":
				return exprNumber, nil
			case "distance", "active":
				// Mode costs are quoted separately for reservation and execution.
				modeCost := site.kind == "actionMode" && site.expected == exprNumber
				body := (site.kind == "action" || site.kind == "workflow") && !strings.HasPrefix(site.field, "cost.") && site.field != "range.formula"
				if modeCost || body {
					if p[1] == "active" {
						return exprBool, nil
					}
					return exprNumber, nil
				}
			}
		}
	case "param":
		if site.kind == "workflow" && len(p) == 2 {
			if typ, ok := c.params[site.owner][p[1]]; ok {
				return typ, nil
			}
		}
	case "local":
		if site.kind == "workflow" && len(p) == 2 {
			if typ := site.results[localKey(p[1])]; typ != "" {
				return typ, nil
			}
			return "", fmt.Errorf("local %q is not defined on every path; move its definition before this step", p[1])
		}
	case "result":
		if site.kind == "workflow" && (len(p) == 2 || len(p) == 3) {
			key := p[1]
			if len(p) == 3 {
				key = returnKey(key, p[2])
			}
			if typ, ok := site.results[key]; ok {
				return typ, nil
			}
			return "", fmt.Errorf("result %q is not defined on every path to this step", strings.Join(p[1:], "."))
		}
	case "stat":
		return c.addressType(address)
	case "roll", "var":
		if site.kind == "action" && (p[0] == "roll" && len(p) == 1 || p[0] == "var" && len(p) == 2) {
			if _, exists := c.sites[site.owner+"."+address]; exists {
				return c.addressType(site.owner + "." + address)
			}
		}
	case "value":
		if len(p) == 1 {
			if site.kind == "stat" && site.field != "default" {
				return c.addressType(site.owner)
			}
			if site.writePath != "" {
				return targetType, nil
			}
		}
	case "target":
		if site.kind == "effect" && site.field == "formula" {
			if len(p) == 1 {
				return targetType, nil
			}
			break
		}
		if site.kind == "stat" {
			break
		}
		if site.selector == "select(point)" {
			return "", fmt.Errorf("point target has no character or object fields")
		}
		if site.selector == "select(door)" {
			if len(p) == 2 {
				switch p[1] {
				case "id", "name":
					return exprText, nil
				case "open":
					return exprBool, nil
				}
			}
			return "", fmt.Errorf("unknown door field %q", address)
		}
		if site.selector == "select(object)" {
			if len(p) == 2 && (p[1] == "name" || p[1] == "id") {
				return exprText, nil
			}
			if len(p) == 3 && p[1] == "object" && defs.ValidateID(p[2]) == nil {
				return exprDynamic, nil
			}
			return "", fmt.Errorf("unknown scene object field %q", address)
		}
		if site.selector == "source" {
			return c.instanceField("object", p[1:])
		}
		if site.selector == "self" || site.selector == "select(character)" {
			return c.instanceField("character", p[1:])
		}
		return c.instanceField("target", p[1:])
	case "action":
		if site.kind == "targetAdmission" && address == "action.id" {
			return exprText, nil
		}
		if site.kind == "effect" && len(p) > 2 && p[1] == "target" {
			return c.instanceField("target", p[2:])
		}
	case "actor":
		return c.instanceField("character", p[1:])
	case "source":
		if site.kind != "stat" && len(p) > 1 {
			return c.instanceField("object", p[1:])
		}
	}
	return "", fmt.Errorf("unknown or unavailable reference %q", address)
}

func (c *expressionCompiler) instanceField(kind string, path []string) (exprType, error) {
	if len(path) == 0 {
		return "", fmt.Errorf("expected a scalar instance field")
	}
	if path[0] == "tags" && kind != "object" {
		if len(path) != 2 || !isGameTag(path[1]) {
			return "", fmt.Errorf("unknown game tag %q", rulesource.Path(path))
		}
		return exprText, nil
	}
	if path[0] == "appearance" && kind != "object" {
		if len(path) != 2 || !appearance.IsTag(path[1]) {
			return "", fmt.Errorf("unknown appearance tag %q", rulesource.Path(path))
		}
		return exprText, nil
	}
	if path[0] == "stat" && kind != "object" {
		return c.addressType(rulesource.Path(path))
	}
	if len(path) == 1 && (path[0] == "name" || path[0] == "id") {
		return exprText, nil
	}
	key := rulesource.Path(path)
	if kind == "target" {
		a, b := c.instanceTypes["object"][key], c.instanceTypes["character"][key]
		if a != "" && (b == "" || a == b) {
			return a, nil
		}
		if b != "" && a == "" {
			return b, nil
		}
	} else if typ, ok := c.instanceTypes[kind][key]; ok {
		return typ, nil
	}
	// Custom instance data is open-ended. Its concrete type is checked on read/use.
	return exprDynamic, nil
}

func (s RulesetSnapshot) actionExpressionFrame(id string, bindings map[string]any, rng dice.DiceRNG) *ExpressionFrame {
	return s.actionFrameWithEffects(id, bindings, rng, nil)
}

func (s RulesetSnapshot) actionFrameWithEffects(id string, bindings map[string]any, rng dice.DiceRNG, effects *ActiveEffects) *ExpressionFrame {
	frame := &ExpressionFrame{Bindings: bindings, RNG: rng, Locals: map[string]*Expression{}}
	owner := "action." + id + "."
	if roll := s.expressions[owner+"roll"]; roll != nil {
		frame.Locals["roll"] = roll
		if entries := effects.forTarget(owner + "roll"); len(entries) != 0 {
			ctx := actionEffectContext(bindings)
			ctx.trace = func(e *activeDefinition, g EffectGrant, before, after exprValue) {
				if frame.traceEffect != nil {
					frame.traceEffect(e, g, before, after)
				}
			}
			ctx.skip = func(e *activeDefinition, reason string) {
				if frame.traceSkip != nil {
					frame.traceSkip(e, reason)
				}
			}
			frame.modifyRoll = func(base exprValue) (exprValue, error) {
				ctx.overrides = frame.effectOverrides
				return applyEffects(entries, base, frame, ctx, true)
			}
		}
	}
	if action := s.Registry.Actions[id]; action.V04 != nil {
		vars, _ := action.V04.Values()["var"].(map[string]any)
		for name := range vars {
			key := rulesource.Path([]string{"var", name})
			frame.Locals[key] = s.expressions[owner+key]
		}
	}
	return frame
}

// A visual condition (including an intermediate variable) must not select
// gameplay consequences indirectly through an outcome or reaction.
func onlyVisualConsequences(body map[string]any) bool {
	for _, key := range []string{"roll", "grant", "remove_effect", "area", "consume", "door", "steps", "cost", "success", "on"} {
		if body[key] != nil {
			return false
		}
	}
	if raw, ok := body["apply"]; ok {
		tables, err := actionApplyTables(raw)
		if err != nil {
			return false
		}
		for _, t := range tables {
			path, _ := t["path"].(string)
			if !strings.HasPrefix(path, "actor.appearance.") && !strings.HasPrefix(path, "target.appearance.") {
				return false
			}
		}
	}
	return true
}

package server

import (
	"fmt"
	"math"
	"slices"
	"strings"

	"planar/internal/appearance"
	defs "planar/internal/definition"
	"planar/internal/rulesource"
)

var gameTags = []string{"species", "gender", "age", "profession", "era", "variation"}

func isGameTag(k string) bool { return slices.Contains(gameTags, k) }

type generationPlan struct {
	domains map[string][]string
	presets map[string]generationTemplate
	traits  map[string]generationRule
	rules   []generationRule
}
type generationTemplate struct {
	tags  appearance.GameDomains
	rolls []generationRoll
	rule  generationRule
}
type generationRoll struct {
	stat    string
	current bool
	amount  genAmount
}
type generationRule struct {
	source GenerationSource
	when   map[string]string
	traits []string
	chance map[string]float64
	pools  []traitPool
	items  []generationItem
}
type genAmount struct {
	low, high int64
	expr      *Expression
}
type generationItem struct {
	id       string
	objects  []string
	chance   float64
	amount   genAmount
	equipped bool
}
type traitPool struct {
	order       int
	key         string
	origin      string
	count       genAmount
	max         int
	included    bool
	weights     map[string]float64
	adjustments []traitAdjustment
	inputs      []string
}
type traitAdjustment struct {
	id     string
	weight float64
	when   *Expression
}

func genTable(raw any) (map[string]any, error) {
	if raw == nil {
		return nil, nil
	}
	f, ok := raw.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("expected a table")
	}
	return f, nil
}
func genNumber(raw any) (float64, error) {
	var n float64
	switch x := raw.(type) {
	case int64:
		n = float64(x)
	case int:
		n = float64(x)
	case float64:
		n = x
	default:
		return 0, fmt.Errorf("expected numeric weight")
	}
	if n < 0 || math.IsNaN(n) || math.IsInf(n, 0) {
		return 0, fmt.Errorf("invalid weight %v", n)
	}
	return n, nil
}

func genWeights(raw any) (map[string]float64, error) {
	weights := map[string]float64{}
	switch input := raw.(type) {
	case []string:
		list := make([]any, len(input))
		for i, v := range input {
			list[i] = v
		}
		raw = list
	case map[string]float64:
		table := make(map[string]any, len(input))
		for k, v := range input {
			table[k] = v
		}
		raw = table
	}
	if table, ok := raw.(map[string]any); ok {
		for _, id := range defs.SortedIDs(table) {
			w, err := genNumber(table[id])
			if err != nil {
				return nil, fmt.Errorf("%s: %w", id, err)
			}
			weights[id] = w
		}
	} else {
		ids, err := rulesource.Strings(raw, "distribution", true)
		if err != nil {
			return nil, err
		}
		for _, id := range ids {
			if _, ok := weights[id]; ok {
				return nil, fmt.Errorf("duplicate %q", id)
			}
			weights[id] = 1
		}
	}
	total := 0.0
	for _, id := range defs.SortedIDs(weights) {
		if id == "any" || defs.ValidateID(id) != nil {
			return nil, fmt.Errorf("invalid choice %q", id)
		}
		total += weights[id]
	}
	if total == 0 || math.IsInf(total, 0) || len(weights) > 256 {
		return nil, fmt.Errorf("expected 1–256 options with a positive finite total weight")
	}
	return weights, nil
}

func parseGameTags(raw any) (appearance.GameDomains, error) {
	table, err := genTable(raw)
	if err != nil {
		return nil, err
	}
	tags := appearance.GameDomains{}
	for _, k := range defs.SortedIDs(table) {
		if !isGameTag(k) {
			return nil, fmt.Errorf("unknown game tag %s", k)
		}
		if table[k] == "any" {
			tags[k] = nil
			continue
		}
		tags[k], err = genWeights(table[k])
		if err != nil {
			return nil, fmt.Errorf("tags.%s: %w", k, err)
		}
	}
	return tags, nil
}

func (s *RulesetSnapshot) compileGeneration(check bool) error {
	if s.Registry.mechanics == nil {
		return nil
	}
	g := &generationPlan{domains: map[string][]string{}, traits: map[string]generationRule{}, presets: map[string]generationTemplate{}}
	s.Registry.mechanics.generation = g
	var catalog *appearanceCatalog
	if check && len(s.Generation) > 0 {
		var err error
		catalog, err = activeAppearance(s.Registry.appearance)
		if err != nil {
			return err
		}
	}
	ids := defs.SortedIDs(s.Generation)
	if len(ids) > 1024 {
		return fmt.Errorf("generation: too many rules")
	}
	for _, id := range ids {
		f := s.Generation[id].Values()
		if f["trait"] == true {
			g.traits[id] = generationRule{}
		}
		if raw := f["domains"]; raw != nil {
			if len(f) != 1 {
				return fmt.Errorf("generation.%s: domains must be declared separately", id)
			}
			fields, err := genTable(raw)
			if err != nil || len(fields) == 0 {
				return fmt.Errorf("generation.%s: invalid domains", id)
			}
			for _, k := range defs.SortedIDs(fields) {
				if !isGameTag(k) || g.domains[k] != nil {
					return fmt.Errorf("unknown or duplicate domain %q", k)
				}
				values, err := rulesource.Strings(fields[k], k, false)
				if err != nil || len(values) == 0 {
					return fmt.Errorf("invalid domain %s", k)
				}
				slices.Sort(values)
				if len(slices.Compact(values)) != len(values) {
					return fmt.Errorf("duplicate domain value for %s", k)
				}
				for _, v := range values {
					if catalog != nil {
						if err := catalog.CheckGameValue(k, v); err != nil {
							return err
						}
					}
				}
				g.domains[k] = values
			}
		}
	}
	for _, id := range ids {
		f := s.Generation[id].Values()
		if f["domains"] != nil {
			continue
		}
		r, err := s.compileGenerationRule(id, f, false)
		if err != nil {
			return fmt.Errorf("generation.%s: %w", id, err)
		}
		if r.source.Trait != "" {
			g.traits[id] = r
			continue
		}
		for _, k := range defs.SortedIDs(r.when) {
			v := r.when[k]
			if d := g.domains[k]; len(d) > 0 && !slices.Contains(d, v) {
				return fmt.Errorf("generation.%s: %s outside domain %s", id, v, k)
			}
			if catalog != nil {
				if err := catalog.CheckGameValue(k, v); err != nil {
					return err
				}
			}
		}
		if catalog != nil && len(r.when) > 1 {
			fields := map[string]any{}
			for k, v := range r.when {
				fields[k] = v
			}
			if err := catalog.Check(fields); err != nil {
				return fmt.Errorf("generation.%s: %w", id, err)
			}
		}
		g.rules = append(g.rules, r)
	}
	for _, id := range defs.SortedIDs(s.Registry.Presets) {
		preset := s.Registry.Presets[id]
		if preset.Source == nil {
			continue
		}
		f := preset.Source.Values()
		if f["tags"] == nil && f["generate"] == nil {
			continue
		}
		t, err := s.compileGenerationTemplate(preset)
		if err != nil {
			return fmt.Errorf("preset.%s: %w", id, err)
		}
		g.presets[id] = t
		if check {
			if catalog == nil {
				catalog, err = activeAppearance(s.Registry.appearance)
				if err != nil {
					return err
				}
			}
			if _, _, _, err = catalog.WithOptionalWardrobe().ResolveGameTags(f["appearance"], t.tags, g.domains, "check", false); err != nil {
				return fmt.Errorf("preset.%s: %w", id, err)
			}
		}
	}
	return g.validatePools()
}

func (s RulesetSnapshot) compileGenerationTemplate(p CharacterPresetDefinition) (generationTemplate, error) {
	var t generationTemplate
	var err error
	f := p.Source.Values()
	t.tags, err = parseGameTags(f["tags"])
	if err != nil {
		return t, err
	}
	body, err := genTable(f["generate"])
	if err != nil {
		return t, err
	}
	t.rule, err = s.compileGenerationRule(p.ID, body, true)
	if err != nil {
		return t, err
	}
	for _, key := range []string{"base", "current"} {
		table, err := genTable(body[key])
		if err != nil {
			return t, err
		}
		for _, id := range defs.SortedIDs(table) {
			stat := s.Registry.Stats[id]
			if stat.Default == nil || stat.Type != defs.StatTypeInteger && stat.Type != defs.StatTypeNumber || key == "current" && !stat.IsResource() {
				return t, fmt.Errorf("invalid %s stat %s", key, id)
			}
			if _, exists := p.Stats[id]; exists && key == "base" {
				return t, fmt.Errorf("duplicate base for %s", id)
			}
			amount, err := s.genAmount(table[id], false)
			if err != nil {
				return t, fmt.Errorf("%s.%s: %w", key, id, err)
			}
			t.rolls = append(t.rolls, generationRoll{id, key == "current", amount})
		}
	}
	return t, nil
}

func (s RulesetSnapshot) generationStatType(id string) defs.StatType {
	typ := s.Registry.Stats[id].Type
	if typ == "" && s.Registry.statPlan != nil {
		return s.Registry.statPlan.types[id]
	}
	return typ
}

func (s RulesetSnapshot) generationExpression(text string, inputs, random bool, want exprType) (*Expression, error) {
	root, err := parseExpression(text)
	if err != nil {
		return nil, err
	}
	program, err := checkExpression(root, func(path []string) (exprType, error) {
		if inputs && len(path) >= 2 {
			id := rulesource.Path(path[1:])
			switch path[0] {
			case "stat":
				typ := s.generationStatType(id)
				if typ == defs.StatTypeNumber || typ == defs.StatTypeInteger {
					return exprNumber, nil
				}
			case "tags":
				if isGameTag(id) {
					return exprText, nil
				}
			case "trait":
				if _, ok := s.Registry.mechanics.generation.traits[id]; ok {
					return exprBool, nil
				}
			}
		}
		return "", fmt.Errorf("unknown or unavailable generation input %s", rulesource.Path(path))
	}, random)
	if err != nil {
		return nil, err
	}
	if program.Type != want {
		return nil, fmt.Errorf("expected %s expression", want)
	}
	return program, nil
}

func (s RulesetSnapshot) genAmount(raw any, inputs bool) (genAmount, error) {
	switch v := raw.(type) {
	case int64:
		if v >= -defs.MaxSafeInteger && v <= defs.MaxSafeInteger {
			return genAmount{low: v, high: v}, nil
		}
	case []any:
		if len(v) == 2 {
			a, ok := v[0].(int64)
			b, valid := v[1].(int64)
			if ok && valid && a <= b && a >= -defs.MaxSafeInteger && b <= defs.MaxSafeInteger {
				return genAmount{low: a, high: b}, nil
			}
		}
	case string:
		program, err := s.generationExpression(v, inputs, true, exprNumber)
		return genAmount{expr: program}, err
	}
	return genAmount{}, fmt.Errorf("expected integer, [min,max] or numeric formula")
}

func genRows(raw any) ([]map[string]any, error) {
	if raw == nil {
		return nil, nil
	}
	list, ok := raw.([]any)
	if !ok || len(list) > 128 {
		return nil, fmt.Errorf("expected up to 128 tables")
	}
	rows := make([]map[string]any, 0, len(list))
	for _, entry := range list {
		row, err := genTable(entry)
		if err != nil {
			return nil, err
		}
		rows = append(rows, row)
	}
	return rows, nil
}

func (s RulesetSnapshot) compileGenerationRule(id string, f map[string]any, preset bool) (generationRule, error) {
	g := s.Registry.mechanics.generation
	r := generationRule{source: GenerationSource{Key: "rule:" + id, Name: id}}
	fields := "items caps "
	if preset {
		fields += "base current traits chance pools"
		r.source.Key = "preset:" + id
	} else {
		fields += "name description actions effects "
		if err := s.validateV04Grants(f, "character"); err != nil {
			return r, err
		}
		r.source.Actions = rulesetGrantIDs(f["actions"])
		r.source.Effects = rulesetGrantIDs(f["effects"])
		r.source.Description, _ = f["description"].(string)
		if name, ok := f["name"].(string); ok {
			r.source.Name = name
		}
		if f["trait"] == true {
			fields += "trait"
			r.source.Key = "trait:" + id
			r.source.Trait = id
			if _, err := rulesource.String(f, "name", true); err != nil {
				return r, err
			}
		} else {
			fields += "when traits chance pools"
			when, err := genTable(f["when"])
			if err != nil || len(when) == 0 {
				return r, fmt.Errorf("expected trait = true or when")
			}
			r.when = map[string]string{}
			for k, v := range when {
				value, ok := v.(string)
				if !isGameTag(k) || !ok || value == "" {
					return r, fmt.Errorf("invalid condition %s", k)
				}
				r.when[k] = value
			}
		}
	}
	if err := defs.CheckStepFields(f, fields); err != nil {
		return r, err
	}
	caps, err := genTable(f["caps"])
	if err != nil {
		return r, err
	}
	if len(caps) > 0 {
		r.source.Caps = map[string]int64{}
	}
	for k, raw := range caps {
		n, ok := raw.(int64)
		typ := s.generationStatType(k)
		if !ok || n < 0 || n > defs.MaxSafeInteger || typ != defs.StatTypeNumber && typ != defs.StatTypeInteger {
			return r, fmt.Errorf("invalid cap %s", k)
		}
		r.source.Caps[k] = n
	}
	if raw := f["traits"]; raw != nil {
		r.traits, err = rulesource.Strings(raw, "traits", false)
		if err != nil {
			return r, err
		}
		for i, key := range r.traits {
			if _, ok := g.traits[key]; !ok || slices.Contains(r.traits[:i], key) {
				return r, fmt.Errorf("unknown or duplicate trait %q", key)
			}
		}
	}
	chances, err := genTable(f["chance"])
	if err != nil {
		return r, err
	}
	r.chance = map[string]float64{}
	for key, raw := range chances {
		n, err := genNumber(raw)
		if _, ok := g.traits[key]; !ok || err != nil || n > 1 || slices.Contains(r.traits, key) {
			return r, fmt.Errorf("invalid trait chance %q", key)
		}
		r.chance[key] = n
	}
	items, err := genRows(f["items"])
	if err != nil {
		return r, err
	}
	seen := map[string]bool{}
	for _, row := range items {
		if err := defs.CheckStepFields(row, "id object count chance equipped"); err != nil {
			return r, err
		}
		key, err := rulesource.String(row, "id", true)
		if err != nil || defs.ValidateID(key) != nil || seen[key] {
			return r, fmt.Errorf("invalid or duplicate item reward %q", key)
		}
		seen[key] = true
		item := generationItem{id: key, chance: 1, amount: genAmount{low: 1, high: 1}}
		refs, err := rulesource.Strings(row["object"], "object", true)
		if err != nil || len(refs) == 0 || len(refs) > 256 {
			return r, fmt.Errorf("missing object for %q", key)
		}
		for _, ref := range refs {
			if err := s.validateV04Reference("object", ref); err != nil {
				return r, err
			}
			parts, _ := rulesource.ParsePath(ref)
			obj := rulesource.Path(parts[1:])
			if slices.Contains(item.objects, obj) {
				return r, fmt.Errorf("duplicate object %s", ref)
			}
			item.objects = append(item.objects, obj)
		}
		if v := row["equipped"]; v != nil {
			b, ok := v.(bool)
			if !ok {
				return r, fmt.Errorf("equipped must be boolean")
			}
			item.equipped = b
		}
		if v := row["chance"]; v != nil {
			item.chance, err = genNumber(v)
			if err != nil || item.chance > 1 {
				return r, fmt.Errorf("invalid item chance")
			}
		}
		if v := row["count"]; v != nil {
			item.amount, err = s.genAmount(v, false)
			if err != nil || item.amount.low < 0 || item.amount.high > 2000 {
				return r, fmt.Errorf("invalid item count %q", key)
			}
		}
		r.items = append(r.items, item)
	}
	pools, err := genRows(f["pools"])
	if err != nil {
		return r, err
	}
	for i, row := range pools {
		if err := defs.CheckStepFields(row, "count max include_required weights adjust"); err != nil {
			return r, err
		}
		name := r.source.Name
		if preset {
			name = s.Registry.Presets[id].Name
		}
		p := traitPool{key: fmt.Sprintf("%s/%d", r.source.Key, i), origin: fmt.Sprintf("%s · пул %d", name, i+1)}
		p.count, err = s.genAmount(row["count"], true)
		if err != nil {
			return r, err
		}
		p.weights, err = genWeights(row["weights"])
		if err != nil {
			return r, err
		}
		for key := range p.weights {
			if _, ok := g.traits[key]; !ok {
				return r, fmt.Errorf("unknown trait %q", key)
			}
		}
		if raw := row["include_required"]; raw != nil {
			b, ok := raw.(bool)
			if !ok {
				return r, fmt.Errorf("invalid include_required")
			}
			p.included = b
		}
		limit, ok := row["max"].(int64)
		if !ok || limit < 1 || limit > 128 || p.count.low < 0 || p.count.high > limit {
			return r, fmt.Errorf("pool %d needs max 1–128 enclosing count", i)
		}
		p.max = int(limit)
		changes, err := genRows(row["adjust"])
		if err != nil {
			return r, err
		}
		for _, change := range changes {
			if err := defs.CheckStepFields(change, "trait when weight"); err != nil {
				return r, err
			}
			trait, _ := change["trait"].(string)
			w, err := genNumber(change["weight"])
			if _, ok := p.weights[trait]; !ok || err != nil {
				return r, fmt.Errorf("invalid adjusted weight %s", trait)
			}
			text, _ := change["when"].(string)
			condition, err := s.generationExpression(text, true, false, exprBool)
			if err != nil {
				return r, err
			}
			p.adjustments = append(p.adjustments, traitAdjustment{trait, w, condition})
		}
		r.pools = append(r.pools, p)
	}
	return r, nil
}

// A pool may depend on traits from previous pools. Topologically order
// producers once per ruleset, including the path in cycle diagnostics.
func (g *generationPlan) validatePools() error {
	var pools []*traitPool
	producers := map[string][]*traitPool{}
	add := func(rule generationRule) {
		for i := range rule.pools {
			p := &rule.pools[i]
			pools = append(pools, p)
			for id := range p.weights {
				producers[id] = append(producers[id], p)
			}
		}
	}
	for _, r := range g.rules {
		add(r)
	}
	for _, id := range defs.SortedIDs(g.presets) {
		add(g.presets[id].rule)
	}
	if len(pools) > 1024 {
		return fmt.Errorf("generation: too many trait pools")
	}
	visiting := map[string]bool{}
	var stack []string
	order := 0
	var visit func(*traitPool) error
	visit = func(p *traitPool) error {
		if p.order > 0 {
			return nil
		}
		if visiting[p.key] {
			return fmt.Errorf("cyclic trait dependency: %s", strings.Join(append(stack, p.key), " -> "))
		}
		visiting[p.key] = true
		stack = append(stack, p.key)
		programs := []*Expression{p.count.expr}
		for _, a := range p.adjustments {
			programs = append(programs, a.when)
		}
		for _, e := range programs {
			if e == nil {
				continue
			}
			for _, dep := range e.Dependencies {
				p.inputs = append(p.inputs, dep)
				if id, ok := strings.CutPrefix(dep, "trait."); ok {
					for _, other := range producers[id] {
						if err := visit(other); err != nil {
							return err
						}
					}
				}
			}
		}
		stack = stack[:len(stack)-1]
		visiting[p.key] = false
		order++
		p.order = order
		return nil
	}
	for _, p := range pools {
		if err := visit(p); err != nil {
			return err
		}
	}
	return nil
}

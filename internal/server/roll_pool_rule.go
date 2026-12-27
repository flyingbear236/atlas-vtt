package server

import (
	"fmt"
	"slices"
	"strings"

	defs "planar/internal/definition"
	"planar/internal/rulesource"
)

// Counts are scoped to one side. Only the numeric total and declared boolean
// outcomes escape into the workflow. Composition is frozen before either roll.
type rollPoolRule struct {
	sides  int
	empty  bool
	groups []poolGroupRule
	counts []poolCounter
	flags  []poolFlag
	retry  *rerollRule
	group  string
	limit  int
}

type poolGroupRule struct {
	id, name, size string
	program        *Expression
}

type poolCounter struct {
	id, name, group string
	min, max        int
}

type poolFlag struct {
	id, name string
	when     *Expression
}

func parseRollPool(raw any, role string, comparison bool) (*rollPoolRule, error) {
	fields, ok := raw.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("expected a table")
	}
	if err := defs.CheckStepFields(fields, "sides zero groups counts flags reroll"); err != nil {
		return nil, err
	}
	sides, ok := fields["sides"].(int64)
	if !ok || sides < 2 || sides > defs.MaxExpressionSides {
		return nil, fmt.Errorf("sides: expected 2..%d", defs.MaxExpressionSides)
	}
	if fields["zero"] != "empty" && fields["zero"] != "reject" {
		return nil, fmt.Errorf("zero: choose empty or reject")
	}
	p := &rollPoolRule{sides: int(sides), empty: fields["zero"] == "empty"}
	groups, err := actionStepTableList(fields["groups"], 8)
	if err != nil {
		return nil, fmt.Errorf("groups: %w", err)
	}
	named := map[string]bool{}
	for i, g := range groups {
		if err := defs.CheckStepFields(g, "id name size"); err != nil {
			return nil, fmt.Errorf("groups.%d: %w", i, err)
		}
		id, _ := g["id"].(string)
		name, _ := g["name"].(string)
		size, _ := g["size"].(string)
		if defs.ValidateID(id) != nil || named[id] {
			return nil, fmt.Errorf("groups.%d.id: expected a unique group", i)
		}
		if err := defs.ValidateText("name", name, defs.MaxDefinitionNameRunes, false); err != nil {
			return nil, fmt.Errorf("groups.%d: %w", i, err)
		}
		if size == "" {
			return nil, fmt.Errorf("groups.%d.size: expected a formula", i)
		}
		named[id] = true
		p.groups = append(p.groups, poolGroupRule{id: id, name: name, size: size})
	}
	counts, ok := fields["counts"].(map[string]any)
	if !ok || len(counts) < 1 || len(counts) > 16 {
		return nil, fmt.Errorf("counts: expected 1..16 named counters")
	}
	for _, key := range defs.SortedIDs(counts) {
		entry, ok := counts[key].(map[string]any)
		if !ok || defs.ValidateID(key) != nil {
			return nil, fmt.Errorf("counts.%s: expected a named table", key)
		}
		if err := defs.CheckStepFields(entry, "name group min face"); err != nil {
			return nil, fmt.Errorf("counts.%s: %w", key, err)
		}
		group, err := rulesource.String(entry, "group", false)
		if err != nil || entry["group"] != nil && !named[group] {
			return nil, fmt.Errorf("counts.%s.group: unknown group", key)
		}
		value, exact := entry["face"]
		if exact == (entry["min"] != nil) {
			return nil, fmt.Errorf("counts.%s: choose face or min", key)
		}
		if !exact {
			value = entry["min"]
		}
		n, ok := value.(int64)
		if !ok || n < 1 || n > sides {
			return nil, fmt.Errorf("counts.%s: face out of range", key)
		}
		name, err := rulesource.String(entry, "name", false)
		if err != nil || defs.ValidateText("name", name, defs.MaxDefinitionNameRunes, true) != nil {
			return nil, fmt.Errorf("counts.%s.name: invalid label", key)
		}
		counter := poolCounter{id: key, name: name, group: group, min: int(n), max: p.sides}
		if exact {
			counter.max = counter.min
		}
		p.counts = append(p.counts, counter)
	}
	if raw, exists := fields["flags"]; exists {
		flags, err := actionStepTableList(raw, 8)
		if err != nil {
			return nil, fmt.Errorf("flags: %w", err)
		}
		for i, f := range flags {
			if err := defs.CheckStepFields(f, "id name when"); err != nil {
				return nil, fmt.Errorf("flags.%d: %w", i, err)
			}
			id, _ := f["id"].(string)
			name, _ := f["name"].(string)
			if defs.ValidateID(id) != nil || slices.ContainsFunc(p.flags, func(x poolFlag) bool { return x.id == id }) {
				return nil, fmt.Errorf("flags.%d.id: expected a unique name", i)
			}
			if err := defs.ValidateText("name", name, defs.MaxDefinitionNameRunes, false); err != nil {
				return nil, fmt.Errorf("flags.%d: %w", i, err)
			}
			source, _ := f["when"].(string)
			root, err := parseExpression(source)
			if err != nil {
				return nil, fmt.Errorf("flags.%d.when: %w", i, err)
			}
			condition, err := checkExpression(root, func(path []string) (exprType, error) {
				if len(path) == 1 && path[0] == "total" {
					return exprNumber, nil
				}
				if comparison && len(path) == 1 && path[0] == "won" {
					return exprBool, nil
				}
				return p.countType(path)
			}, false)
			if err != nil {
				return nil, fmt.Errorf("flags.%d.when: %w", i, err)
			}
			if condition.Type != exprBool {
				return nil, fmt.Errorf("flags.%d.when: expected boolean", i)
			}
			p.flags = append(p.flags, poolFlag{id, name, condition})
		}
	}
	if raw, exists := fields["reroll"]; exists {
		cfg, ok := raw.(map[string]any)
		if !ok || role == "" {
			return nil, fmt.Errorf("reroll: requires a roll step and a table")
		}
		if err := defs.CheckStepFields(cfg, "group limit resource amount"); err != nil {
			return nil, fmt.Errorf("reroll: %w", err)
		}
		p.group, _ = cfg["group"].(string)
		if !named[p.group] {
			return nil, fmt.Errorf("reroll.group: unknown group")
		}
		limit, _ := cfg["limit"].(int64)
		if limit < 1 || limit > defs.MaxDicePerRoll {
			return nil, fmt.Errorf("reroll.limit: expected 1..%d", defs.MaxDicePerRoll)
		}
		p.limit = int(limit)
		rr := &rerollRule{role: role, mode: "replace", when: "always"}
		rr.amount, _ = cfg["amount"].(int64)
		rr.resource, _ = cfg["resource"].(string)
		if rr.amount < 1 || rr.amount > defs.MaxSafeInteger || rr.resource == "" {
			return nil, fmt.Errorf("reroll: expected resource and positive amount")
		}
		p.retry = rr
	}
	return p, nil
}

func (p *rollPoolRule) countType(path []string) (exprType, error) {
	if len(path) == 2 && path[0] == "count" {
		if slices.ContainsFunc(p.counts, func(c poolCounter) bool { return c.id == path[1] }) {
			return exprNumber, nil
		}
	}
	return "", fmt.Errorf("unknown pool counter %q", strings.Join(path, "."))
}

func (c *expressionCompiler) compilePool(p *rollPoolRule, site expressionSite, role string, stats map[string]defs.StatDefinition) error {
	if rr := p.retry; rr != nil && !stats[rr.resource].IsResource() {
		return fmt.Errorf("reroll.resource: expected a resource")
	}
	for i := range p.groups {
		g := &p.groups[i]
		root, err := parseExpression(g.size)
		if err != nil {
			return fmt.Errorf("groups.%d.size: %w", i, err)
		}
		g.program, err = checkExpression(root, func(path []string) (exprType, error) {
			own := path[0] == "stat" || path[0] == "actor" && len(path) > 2 && path[1] == "stat"
			if role == "target" {
				own = path[0] == "target" && len(path) > 2 && path[1] == "stat"
			}
			if !own && !(role != "target" && (path[0] == "param" || path[0] == "local" || path[0] == "result")) {
				return "", fmt.Errorf("unavailable pool size reference %s", strings.Join(path, "."))
			}
			return c.resolve(site, path, exprNumber)
		}, false)
		if err != nil {
			return fmt.Errorf("groups.%d.size: %w", i, err)
		}
		if g.program.Type != exprNumber {
			return fmt.Errorf("groups.%d.size: expected number", i)
		}
		if len(g.program.Dependencies) == 0 {
			if _, err := p.size(&ExpressionFrame{}, i); err != nil {
				return err
			}
		}
	}
	return nil
}

func (p *rollPoolRule) size(frame *ExpressionFrame, i int) (int, error) {
	v, err := frame.Evaluate(p.groups[i].program)
	if err != nil || v.typ != exprNumber || !v.num.IsInt() || !v.num.Num().IsInt64() || v.num.Sign() < 0 || v.num.Num().Int64() > defs.MaxDicePerRoll {
		return 0, fmt.Errorf("groups.%d.size: expected integer 0..%d", i, defs.MaxDicePerRoll)
	}
	n := int(v.num.Num().Int64())
	if i == 0 && n == 0 && !p.empty {
		return 0, fmt.Errorf("groups.0.size: empty pool is forbidden")
	}
	return n, nil
}

func (r *rollRule) poolChoice() bool {
	if r != nil {
		for _, p := range r.pools {
			if p != nil && p.retry != nil {
				return true
			}
		}
	}
	return false
}

func (r *rollRule) paidRetry() bool {
	return r != nil && (r.retry != nil && r.retry.amount > 0 || r.poolChoice())
}

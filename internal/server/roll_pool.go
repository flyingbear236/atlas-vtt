package server

import (
	"fmt"
	"slices"
	"strconv"

	defs "planar/internal/definition"
	"planar/internal/dice"
	"planar/internal/rulesource"
)

// Faces stay in acceptance order. The roll ID and one-based position identify
// a die even if equal values are sorted differently by two clients.
type acceptedPool struct {
	ID      string              `json:"id"`
	Groups  []acceptedPoolGroup `json:"groups"`
	Before  map[int]int         `json:"before,omitempty"`
	Summary []string            `json:"summary,omitempty"`
	Flags   []string            `json:"flags,omitempty"`
}

type acceptedPoolGroup struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Count    int    `json:"count"`
	Editable bool   `json:"editable,omitempty"`
}

func (p *rollPoolRule) layout(bindings map[string]any) (*acceptedPool, int, error) {
	frame := ExpressionFrame{Bindings: bindings}
	total, err := p.size(&frame, 0)
	if err != nil {
		return nil, 0, err
	}
	layout := &acceptedPool{ID: id(), Groups: make([]acceptedPoolGroup, len(p.groups))}
	left := total
	for i, g := range p.groups {
		count := total
		if i != 0 {
			n, err := p.size(&frame, i)
			if err != nil {
				return nil, 0, err
			}
			count = min(n, left)
			left -= count
		}
		layout.Groups[i] = acceptedPoolGroup{ID: g.id, Name: g.name, Count: count, Editable: g.id == p.group}
	}
	layout.Groups[0].Count = left
	return layout, total, nil
}

func (p *acceptedPool) limit(rule *rollPoolRule) int {
	for _, group := range p.Groups {
		if group.Editable && group.ID == rule.group {
			return min(group.Count, rule.limit)
		}
	}
	return 0
}

func (p *acceptedPool) selection(rule *rollPoolRule, addresses []string) ([]int, bool) {
	if rule == nil || rule.retry == nil || len(addresses) == 0 || len(addresses) > p.limit(rule) {
		return nil, false
	}
	indexes := make([]int, 0, len(addresses))
	start := 0
	for _, g := range p.Groups {
		if g.Editable && g.ID == rule.group {
			for i := start; i < start+g.Count; i++ {
				if slices.Contains(addresses, p.ID+"."+strconv.Itoa(i+1)) {
					indexes = append(indexes, i)
				}
			}
			break
		}
		start += g.Count
	}
	// No duplicate, protected, foreign or extra address can be consumed.
	return indexes, len(indexes) == len(addresses)
}

func (d *checkDie) rolled() bool { return d.First > 0 || d.Info != nil && d.Info.Pool != nil }

func (p *rollPoolRule) accept(frame *ExpressionFrame, layout *acceptedPool, role, author string, info *actionRollInfo) (*acceptedActionDie, error) {
	d := &acceptedActionDie{Pool: layout, Role: role, By: author, Sides: p.sides}
	if info != nil {
		d.Kind, d.Tags = info.kind, info.tags
	}
	n := 0
	for _, g := range layout.Groups {
		n += g.Count
	}
	if n > 0 {
		faces, err := poolFaces(frame, n, p.sides)
		if err != nil {
			return nil, err
		}
		d.Faces = faces
	}
	return d, nil
}

func poolFaces(frame *ExpressionFrame, n, sides int) ([]int, error) {
	var groups []dice.DiceGroup
	previous := frame.diceTrace
	frame.diceTrace = &groups
	_, err := frame.throw(exprDice{count: n, sides: sides})
	frame.diceTrace = previous
	if err != nil {
		return nil, err
	}
	return groups[0].Results, nil
}

func (p *rollPoolRule) count(info *acceptedActionDie, bindings map[string]any, summarize bool) {
	for _, c := range p.counts {
		offset, n := 0, int64(0)
		for _, group := range info.Pool.Groups {
			if c.group == "" || group.ID == c.group {
				for _, face := range info.Faces[offset : offset+group.Count] {
					if face >= c.min && face <= c.max {
						n++
					}
				}
			}
			offset += group.Count
		}
		bindings[rulesource.Path([]string{"count", c.id})] = n
		if summarize && c.name != "" {
			info.Pool.Summary = append(info.Pool.Summary, fmt.Sprintf("%s · %d", c.name, n))
		}
	}
}

func (p *rollPoolRule) score(d *checkDie, program *Expression) error {
	frame := ExpressionFrame{Bindings: make(map[string]any, len(p.counts))}
	p.count(d.Info, frame.Bindings, true)
	v, err := frame.Evaluate(program)
	if err != nil {
		return err
	}
	if !v.num.IsInt() || !v.num.Num().IsInt64() || v.num.Num().Int64() > defs.MaxSafeInteger || v.num.Num().Int64() < -defs.MaxSafeInteger {
		return fmt.Errorf("invalid pool total")
	}
	d.Total = v.num.Num().Int64()
	return nil
}

// Re-evaluate flags against the *final comparison*, including changes on
// the opposite side. Never mutate the previous persisted frame.
func (p *rollPoolRule) outcomes(info *acceptedActionDie, total int64, won bool, save func(string, bool) error) error {
	if len(p.flags) == 0 {
		return nil
	}
	frame := ExpressionFrame{Bindings: map[string]any{"total": total, "won": won}}
	p.count(info, frame.Bindings, false)
	info.Pool.Flags = nil
	for _, f := range p.flags {
		v, err := frame.Evaluate(f.when)
		if err != nil {
			return err
		}
		if v.flag {
			info.Pool.Flags = append(info.Pool.Flags, f.name)
		}
		if save != nil {
			if err := save(f.id, v.flag); err != nil {
				return err
			}
		}
	}
	return nil
}

func (r *actionExecution) poolOutcomes(progress *actionProgress, step actionStep, final bool) error {
	c := progress.Check
	winner := c.winner(step.check)
	for i, pool := range step.check.pools {
		if pool == nil || len(pool.flags) == 0 {
			continue
		}
		d := &c.Sides[i].Die
		key := step.id
		if i == 1 {
			key = step.check.opponentResult
		}
		info := *d.Info
		layout := *info.Pool
		info.Pool = &layout
		d.Info = &info
		err := pool.outcomes(&info, d.Total, winner == d.Role, func(name string, value bool) error {
			if !final {
				return nil
			}
			if err := r.callContext.recordResult(); err != nil {
				return err
			}
			progress.Results[returnKey(key, name)] = actionStepValue{Type: exprBool, Text: strconv.FormatBool(value)}
			r.frame.Bindings[rulesource.Path([]string{"result", key, name})] = value
			return nil
		})
		if err != nil {
			return err
		}
	}
	return nil
}

func (pool *rollPoolRule) replace(frame *ExpressionFrame, d *checkDie, program *Expression, indexes []int) error {
	faces, err := poolFaces(frame, len(indexes), pool.sides)
	if err != nil {
		return err
	}
	info, layout := *d.Info, *d.Info.Pool
	info.Faces = slices.Clone(info.Faces)
	layout.Flags, layout.Summary = nil, nil
	layout.Before = make(map[int]int, len(indexes))
	for j, index := range indexes {
		layout.Before[index+1] = info.Faces[index]
		info.Faces[index] = faces[j]
	}
	info.Pool = &layout
	d.Info = &info
	return pool.score(d, program)
}

var errPoolPrice = fmt.Errorf("Для переброса не хватает ресурса. Можно оставить исходный результат.")

func (s checkSide) validPool(rule *rollPoolRule, retry bool) bool {
	layout := s.Layout
	if info := s.Die.Info; info != nil && info.Pool != nil {
		if layout != nil || info.Sides < 2 || info.Sides != s.Die.Sides || s.Die.First != 0 {
			return false
		}
		layout = info.Pool
		for _, face := range info.Faces {
			if face < 1 || face > info.Sides {
				return false
			}
		}
		for index, face := range layout.Before {
			if index < 1 || index > len(info.Faces) || face < 1 || face > info.Sides || s.RequestID != "" {
				return false
			}
		}
	} else if layout != nil && (s.Die.rolled() || len(layout.Before) > 0 || s.RequestID == "") {
		return false
	}
	if layout == nil {
		return rule == nil
	}
	if rule == nil || len(layout.Groups) != len(rule.groups) || s.Layout == nil && s.Die.Sides != rule.sides ||
		retry && s.RequestID != "" && (rule.retry == nil || layout.limit(rule) == 0) {
		return false
	}
	if layout.ID == "" || len(layout.Groups) < 1 || len(layout.Groups) > 8 || len(layout.Flags) > 8 {
		return false
	}
	n := 0
	for i, group := range layout.Groups {
		if rule.groups[i].id != group.ID || group.Editable != (group.ID == rule.group) {
			return false
		}
		if group.Count < 0 || group.Count > defs.MaxDicePerRoll-n {
			return false
		}
		n += group.Count
	}
	return s.Layout != nil || len(s.Die.Info.Faces) == n
}

func (p *acceptedPool) preview(sides int) []ActionPreviewPart {
	n := 0
	for _, g := range p.Groups {
		n += g.Count
	}
	return []ActionPreviewPart{{Label: fmt.Sprintf("%dd%d", n, sides)}}
}

func (p *rollPoolRule) preview(bindings map[string]any) []ActionPreviewPart {
	n, err := p.size(&ExpressionFrame{Bindings: bindings}, 0)
	if err != nil {
		return []ActionPreviewPart{{Label: fmt.Sprintf("Пул d%d", p.sides)}}
	}
	return []ActionPreviewPart{{Label: fmt.Sprintf("%dd%d", n, p.sides)}}
}

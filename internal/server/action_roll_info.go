package server

import (
	"fmt"
	"slices"

	defs "planar/internal/definition"
	"planar/internal/dice"
	"planar/internal/rulesource"
)

// A roll can be classified without requiring a replaceable die.
type actionRollInfo struct {
	kind  string
	tags  []string
	pairs map[*exprNode]string
}

type acceptedActionDie struct {
	Pool     *acceptedPool `json:"pool,omitempty"`
	Kind     string        `json:"kind"`
	Tags     []string      `json:"tags,omitempty"`
	Role     string        `json:"role"`
	Sides    int           `json:"sides,omitempty"`
	Faces    []int         `json:"faces,omitempty"`
	Index    int           `json:"index,omitempty"`
	Natural  int           `json:"natural,omitempty"`
	Modifier int64         `json:"modifier,omitempty"`
	By       string        `json:"by,omitempty"`
}

type actionFaceCapture struct {
	info  *actionRollInfo
	order string
}

func parseActionRollInfo(raw any, program *Expression) (*actionRollInfo, error) {
	if raw == nil {
		return nil, nil
	}
	fields, ok := raw.(map[string]any)
	if !ok || program == nil {
		return nil, fmt.Errorf("roll_info requires a roll and a table")
	}
	if err := defs.CheckStepFields(fields, "kind tags face"); err != nil {
		return nil, err
	}
	kind, err := rulesource.String(fields, "kind", true)
	if err != nil || defs.ValidateID(kind) != nil {
		return nil, fmt.Errorf("roll_info.kind requires a valid game tag")
	}
	var tags []string
	if raw, exists := fields["tags"]; exists {
		tags, err = rulesource.Strings(raw, "tags", false)
		if err != nil || len(tags) > 8 || slices.ContainsFunc(tags, func(tag string) bool { return defs.ValidateID(tag) != nil }) {
			return nil, fmt.Errorf("roll_info.tags requires at most eight valid game tags")
		}
	}
	info := &actionRollInfo{kind: kind, tags: tags}
	if raw, present := fields["face"]; present {
		need, ok := raw.(bool)
		if !ok {
			return nil, fmt.Errorf("roll_info.face requires a boolean")
		}
		if need {
			info.pairs = map[*exprNode]string{}
			if !markRollFace(program.root, info.pairs) {
				return nil, fmt.Errorf("roll_info.face needs one additive die or explicit min/max of two identical single dice")
			}
		}
	}
	return info, nil
}

func markRollFace(n *exprNode, pairs map[*exprNode]string) bool {
	switch n.op {
	case "throw":
		return n.literal.(exprDice).count == 1
	case "+":
		return additiveDie(n.left, 1) == 0 && markRollFace(n.right, pairs) ||
			additiveDie(n.right, 1) == 0 && markRollFace(n.left, pairs)
	case "-":
		return additiveDie(n.right, 1) == 0 && markRollFace(n.left, pairs)
	case "if":
		return additiveDie(n.args[0], 1) == 0 && markRollFace(n.args[1], pairs) && markRollFace(n.args[2], pairs)
	case "min", "max":
		if len(n.args) == 2 && n.args[0].op == "throw" && n.args[1].op == "throw" &&
			n.args[0].literal == n.args[1].literal && n.args[0].literal.(exprDice).count == 1 {
			pairs[n] = n.op
			return true
		}
	}
	return false
}

func (c actionFaceCapture) result(groups []dice.DiceGroup, total int64, role, author string) (*acceptedActionDie, error) {
	if c.info == nil {
		return nil, nil
	}
	d := &acceptedActionDie{Kind: c.info.kind, Tags: c.info.tags, Role: role, By: author}
	if c.info.pairs == nil {
		return d, nil
	}
	if len(groups) < 1 || len(groups) > 2 || len(groups) == 2 && c.order == "" {
		return nil, fmt.Errorf("ambiguous accepted die")
	}
	d.Sides = groups[0].Sides
	for _, group := range groups {
		if group.Sides != d.Sides || len(group.Results) != 1 {
			return nil, fmt.Errorf("ambiguous accepted die")
		}
		d.Faces = append(d.Faces, group.Results[0])
	}
	d.Index, d.Natural = 1, d.Faces[0]
	if len(d.Faces) == 2 && (c.order == "max" && d.Faces[1] > d.Natural || c.order == "min" && d.Faces[1] < d.Natural) {
		d.Index, d.Natural = 2, d.Faces[1]
	}
	d.Modifier = total - int64(d.Natural)
	return d, nil
}

func (d *checkDie) acceptReplacement(face int, mode string) error {
	if face < 1 || face > d.Sides || d.First == 0 || d.Second != 0 {
		return fmt.Errorf("invalid replacement die")
	}
	d.Second = face
	if mode == "replace" || mode == "best" && face > d.First || mode == "worst" && face < d.First {
		d.Selected = face
	}
	d.Total = int64(d.Selected) + d.Modifier
	if d.Total > defs.MaxSafeInteger || d.Total < -defs.MaxSafeInteger {
		return fmt.Errorf("reroll total out of range")
	}
	return nil
}

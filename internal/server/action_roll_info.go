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
	kind     string
	tags     []string
	pairs    map[*exprNode]string
	minSides int
}

type acceptedActionDie struct {
	Pool          *acceptedPool    `json:"pool,omitempty"`
	Kind          string           `json:"kind"`
	Tags          []string         `json:"tags,omitempty"`
	Role          string           `json:"role"`
	Sides         int              `json:"sides,omitempty"`
	Faces         []int            `json:"faces,omitempty"`
	Index         int              `json:"index,omitempty"`
	Natural       int              `json:"natural,omitempty"`
	Modifier      int64            `json:"modifier,omitempty"`
	By            string           `json:"by,omitempty"`
	Order         string           `json:"order,omitempty"`
	Before        int              `json:"before,omitempty"`
	ReplacedIndex int              `json:"replacedIndex,omitempty"`
	Extra         []dice.DiceGroup `json:"extra,omitempty"`
}

type actionFaceCapture struct {
	info         *actionRollInfo
	order        string
	first, count int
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
			if keepDieCount(program.root) == 1 {
				info.minSides = additiveKeepDieSides(program.root)
			} else {
				info.minSides = markRollFace(program.root, info.pairs)
			}
			if info.minSides == 0 {
				return nil, fmt.Errorf("roll_info.face needs one additive die, keep_die, or explicit min/max of two identical single dice")
			}
		}
	}
	return info, nil
}

func keepDieCount(n *exprNode) int {
	if n == nil {
		return 0
	}
	if n.op == "keep_die" {
		return 1
	}
	count := keepDieCount(n.left) + keepDieCount(n.right)
	for _, arg := range n.args {
		count += keepDieCount(arg)
	}
	return count
}

func additiveKeepDieSides(n *exprNode) int {
	switch n.op {
	case "keep_die":
		return n.args[0].literal.(exprDice).sides
	case "+":
		return max(additiveKeepDieSides(n.left), additiveKeepDieSides(n.right))
	case "-":
		return additiveKeepDieSides(n.left)
	default:
		return 0
	}
}

func markRollFace(n *exprNode, pairs map[*exprNode]string) int {
	switch n.op {
	case "throw":
		d := n.literal.(exprDice)
		if d.count == 1 {
			return d.sides
		}
	case "+":
		if additiveDie(n.left, 1) == 0 {
			return markRollFace(n.right, pairs)
		}
		if additiveDie(n.right, 1) == 0 {
			return markRollFace(n.left, pairs)
		}
	case "-":
		if additiveDie(n.right, 1) == 0 {
			return markRollFace(n.left, pairs)
		}
	case "if":
		if additiveDie(n.args[0], 1) == 0 {
			return min(markRollFace(n.args[1], pairs), markRollFace(n.args[2], pairs))
		}
	case "min", "max":
		if len(n.args) == 2 && n.args[0].op == "throw" && n.args[1].op == "throw" &&
			n.args[0].literal == n.args[1].literal && n.args[0].literal.(exprDice).count == 1 {
			pairs[n] = n.op
			return n.args[0].literal.(exprDice).sides
		}
	}
	return 0
}

func (c actionFaceCapture) result(groups []dice.DiceGroup, total int64, role, author string) (*acceptedActionDie, error) {
	if c.info == nil {
		return nil, nil
	}
	d := &acceptedActionDie{Kind: c.info.kind, Tags: c.info.tags, Role: role, By: author}
	if c.info.pairs == nil {
		return d, nil
	}
	if c.count > 0 {
		end := c.first + c.count
		d.Extra = append(d.Extra, groups[:c.first]...)
		d.Extra = append(d.Extra, groups[end:]...)
		groups = groups[c.first:end]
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
	d.Order = c.order
	d.selectFace()
	d.Modifier = total - int64(d.Natural)
	return d, nil
}

func (d *acceptedActionDie) selectFace() {
	index := 0
	if len(d.Faces) == 2 {
		index = selectedDieIndex(d.Faces[0], d.Faces[1], d.Order)
	}
	d.Index, d.Natural = index+1, d.Faces[index]
}

func selectedDieIndex(first, second int, order string) int {
	if order == "max" && second > first || order == "min" && second < first {
		return 1
	}
	return 0
}

func (d *checkDie) acceptReplacement(face int, mode string) error {
	if face < 1 || face > d.Sides || d.First == 0 || d.Second != 0 {
		return fmt.Errorf("invalid replacement die")
	}
	d.Second = face
	if mode == "replace" || mode == "best" && face > d.First || mode == "worst" && face < d.First {
		return d.replaceSelectedFace(face, true)
	}
	return nil
}

// Replace only the addressed die. A later intervention preserves the personal
// retry history and any bonuses already included in the running total.
func (d *checkDie) replaceSelectedFace(face int, personal bool) error {
	if info := d.Info; info != nil && info.Index > 0 {
		if info.Index > len(info.Faces) {
			return errActionStepStale
		}
		accepted := *info
		accepted.Faces = slices.Clone(info.Faces)
		if personal {
			accepted.Before = info.Faces[info.Index-1]
			accepted.ReplacedIndex = info.Index
		}
		accepted.Faces[info.Index-1] = face
		accepted.selectFace()
		d.Info, face = &accepted, accepted.Natural
	}
	d.Total += int64(face - d.Selected)
	d.Selected = face
	if d.Total > defs.MaxSafeInteger || d.Total < -defs.MaxSafeInteger {
		return fmt.Errorf("reroll total out of range")
	}
	return nil
}

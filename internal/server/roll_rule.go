package server

import (
	"fmt"
	"time"

	defs "planar/internal/definition"
	"planar/internal/rulesource"
)

// A check extends a roll. The step still exports its numeric total. A contest
// or a DC also exports a separately named boolean for normal branch expressions.
type rollRule struct {
	pools                                                             [2]*rollPoolRule
	role, compare, expression, opponent, tie, success, opponentResult string
	opponentInfo                                                      *actionRollInfo
	other                                                             *Expression
	timeout                                                           time.Duration
	retry                                                             *rerollRule
	bonus                                                             *rollBonusRule
	faceResult                                                        string
	winFace, loseFace                                                 int
	hideThreshold                                                     bool
	ownerRoll                                                         bool
}

type rollBonusRule struct {
	cost  rerollRule
	sides int
}

type rerollRule struct {
	role, mode, when, resource string
	amount                     int64
	auto                       bool
}

func parseRollRule(raw any, selector string) (*rollRule, error) {
	fields, ok := raw.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("expected a table")
	}
	if err := defs.CheckStepFields(fields, "role versus opponent threshold tie success opponent_result reveal timeout reroll opponent_pool face_result win_face lose_face hide_threshold bonus owner_roll"); err != nil {
		return nil, err
	}
	rule := &rollRule{timeout: time.Minute}
	var err error
	for _, f := range []struct {
		name string
		dest *string
	}{{"role", &rule.role}, {"opponent", &rule.opponent}, {"tie", &rule.tie}, {"success", &rule.success}, {"opponent_result", &rule.opponentResult}} {
		*f.dest, err = rulesource.String(fields, f.name, f.name == "role")
		if err != nil {
			return nil, err
		}
	}
	if rule.role != "actor" && (rule.role != "target" || selector != "select(character)") {
		return nil, fmt.Errorf("role: unavailable participant")
	}
	if v, ok := fields["timeout"]; ok {
		seconds, ok := v.(int64)
		if !ok || seconds < 1 || seconds > 600 {
			return nil, fmt.Errorf("timeout: expected 1–600 seconds")
		}
		rule.timeout = time.Duration(seconds) * time.Second
	}
	for _, key := range []string{"versus", "threshold"} {
		if _, ok := fields[key]; ok {
			if rule.compare != "" {
				return nil, fmt.Errorf("versus and threshold are mutually exclusive")
			}
			rule.compare = key
			rule.expression, err = rulesource.String(fields, key, true)
			if err != nil {
				return nil, err
			}
		}
	}
	if rule.opponentResult != "" && (rule.compare != "versus" || defs.ValidateID(rule.opponentResult) != nil) {
		return nil, fmt.Errorf("opponent_result requires versus and a valid result name")
	}
	if _, exists := fields["opponent_result"]; exists && rule.opponentResult == "" {
		return nil, fmt.Errorf("opponent_result requires a result name")
	}
	if rule.compare == "versus" {
		if rule.role != "actor" || selector != "select(character)" {
			return nil, fmt.Errorf("versus requires actor and a selected character")
		}
		if err := defs.ValidateText("opponent", rule.opponent, defs.MaxDefinitionNameRunes, false); err != nil {
			return nil, err
		}
		if rule.tie != "actor" && rule.tie != "target" {
			return nil, fmt.Errorf("tie: choose actor or target")
		}
		if fields["reveal"] != "together" {
			return nil, fmt.Errorf("reveal: expected together")
		}
	} else if rule.tie != "" || rule.opponent != "" || fields["reveal"] != nil {
		return nil, fmt.Errorf("opponent, tie and reveal require versus")
	}
	if rule.compare != "" {
		if err := defs.ValidateID(rule.success); err != nil {
			return nil, fmt.Errorf("success: %w", err)
		}
	} else if rule.success != "" {
		return nil, fmt.Errorf("success requires a comparison")
	}
	if raw, ok := fields["face_result"]; ok {
		name, ok := raw.(string)
		if !ok || defs.ValidateID(name) != nil {
			return nil, fmt.Errorf("face_result: expected a valid result name")
		}
		rule.faceResult = name
	}
	for _, field := range []struct {
		name string
		dest *int
	}{{"win_face", &rule.winFace}, {"lose_face", &rule.loseFace}} {
		if raw, exists := fields[field.name]; exists {
			face, ok := raw.(int64)
			if rule.compare != "threshold" || !ok || face < 1 || face > defs.MaxExpressionSides {
				return nil, fmt.Errorf("%s: expected a legal natural face and a threshold comparison", field.name)
			}
			*field.dest = int(face)
		}
	}
	if rule.winFace != 0 && rule.winFace == rule.loseFace {
		return nil, fmt.Errorf("win_face and lose_face must differ")
	}
	if v, exists := fields["hide_threshold"]; exists {
		hide, ok := v.(bool)
		if !ok || rule.compare != "threshold" {
			return nil, fmt.Errorf("hide_threshold requires a boolean and a threshold comparison")
		}
		rule.hideThreshold = hide
	}
	if v, exists := fields["owner_roll"]; exists {
		ownerRoll, ok := v.(bool)
		if !ok || rule.role != "actor" || rule.compare == "versus" {
			return nil, fmt.Errorf("owner_roll requires a boolean and a single actor")
		}
		rule.ownerRoll = ownerRoll
	}
	if raw, exists := fields["bonus"]; exists {
		values, ok := raw.(map[string]any)
		if !ok || rule.compare != "threshold" {
			return nil, fmt.Errorf("bonus requires a table and a threshold comparison")
		}
		if err := defs.CheckStepFields(values, "stat sides amount"); err != nil {
			return nil, fmt.Errorf("bonus: %w", err)
		}
		stat, statOK := values["stat"].(string)
		sides, sidesOK := values["sides"].(int64)
		if !statOK || defs.ValidateID(stat) != nil || !sidesOK || sides < 2 || sides > defs.MaxExpressionSides {
			return nil, fmt.Errorf("bonus requires a stat id and a valid die size")
		}
		amount := int64(1)
		if raw, exists := values["amount"]; exists {
			amount, ok = raw.(int64)
			if !ok || amount < 1 || amount > defs.MaxSafeInteger {
				return nil, fmt.Errorf("bonus.amount: expected a positive integer")
			}
		}
		rule.bonus = &rollBonusRule{cost: rerollRule{role: rule.role, resource: stat, amount: amount}, sides: int(sides)}
	}
	if raw, ok := fields["opponent_pool"]; ok {
		if rule.compare != "versus" || rule.opponentResult == "" {
			return nil, fmt.Errorf("opponent_pool: requires versus and opponent_result")
		}
		rule.pools[1], err = parseRollPool(raw, "target", true)
		if err != nil {
			return nil, fmt.Errorf("opponent_pool: %w", err)
		}
	}
	if raw, ok := fields["reroll"]; ok {
		values, ok := raw.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("reroll: expected a table")
		}
		if err := defs.CheckStepFields(values, "role mode when resource amount automatic"); err != nil {
			return nil, fmt.Errorf("reroll: %w", err)
		}
		rr := &rerollRule{}
		for _, f := range []struct {
			name string
			dest *string
		}{{"role", &rr.role}, {"mode", &rr.mode}, {"when", &rr.when}, {"resource", &rr.resource}} {
			*f.dest, err = rulesource.String(values, f.name, f.name != "resource")
			if err != nil {
				return nil, fmt.Errorf("reroll: %w", err)
			}
		}
		if rr.role != rule.role && !(rr.role == "target" && rule.compare == "versus") {
			return nil, fmt.Errorf("reroll.role: unavailable participant")
		}
		switch rr.mode {
		case "best", "worst", "replace", "original":
		default:
			return nil, fmt.Errorf("reroll.mode: expected best, worst, replace or original")
		}
		if rr.when != "always" && !(rr.when == "loss" && rule.compare != "") {
			return nil, fmt.Errorf("reroll.when: expected always or loss with comparison")
		}
		if value, exists := values["automatic"]; exists {
			rr.auto, ok = value.(bool)
			if !ok {
				return nil, fmt.Errorf("reroll.automatic: expected boolean")
			}
		}
		if rr.resource != "" || values["amount"] != nil {
			rr.amount, ok = values["amount"].(int64)
			if !ok || rr.amount <= 0 || rr.resource == "" || rr.auto || rr.mode == "original" {
				return nil, fmt.Errorf("reroll.amount: expected a positive voluntary resource cost")
			}
		}
		rule.retry = rr
	}
	return rule, nil
}

// Replacing one die while retaining exactly the original modifier is defined
// only for a single additive die. Reject ambiguous expressions at import.
func additiveDie(n *exprNode, sign int) int {
	if n == nil {
		return 0
	}
	if n.op == "dice" {
		return 2
	}
	if n.op == "throw" {
		if sign != 1 || n.literal.(exprDice).count != 1 {
			return 2
		}
		return 1
	}
	if n.op == "+" {
		return additiveDie(n.left, sign) + additiveDie(n.right, sign)
	}
	if n.op == "-" {
		return additiveDie(n.left, sign) + additiveDie(n.right, -sign)
	}
	count := additiveDie(n.left, 0) + additiveDie(n.right, 0)
	for _, arg := range n.args {
		count += additiveDie(arg, 0)
	}
	return count
}

func (rule *rollRule) validate(primary *Expression, info *actionRollInfo) error {
	if (rule.ownerRoll || rule.faceResult != "" || rule.winFace != 0 || rule.loseFace != 0 || rule.bonus != nil) &&
		(rule.pools[0] != nil || info == nil || info.pairs == nil) {
		return fmt.Errorf("owner_roll, face_result, natural outcomes and bonus require an addressable scalar roll")
	}
	if info != nil && max(rule.winFace, rule.loseFace) > info.minSides {
		return fmt.Errorf("win_face or lose_face exceeds the natural die size")
	}
	if rule.retry != nil {
		i := 0
		if rule.retry.role != rule.role {
			i = 1
		}
		if rule.pools[i] != nil || rule.poolChoice() {
			return fmt.Errorf("reroll: use pool.reroll for a selective retry")
		}
	}
	if primary == nil || rule.pools[0] == nil && additiveDie(primary.root, 1) != 1 && (info == nil || info.pairs == nil) {
		return fmt.Errorf("formula requires one additive die")
	}
	if rule.compare != "" && rule.other == nil {
		return fmt.Errorf("missing comparison")
	}
	if rule.compare == "versus" && rule.pools[1] == nil && additiveDie(rule.other.root, 1) != 1 && (rule.opponentInfo == nil || rule.opponentInfo.pairs == nil) {
		return fmt.Errorf("versus requires one additive die")
	}
	return nil
}

package server

import (
	"fmt"
	"math/big"
	"strconv"
	"strings"
	"time"

	defs "planar/internal/definition"
	"planar/internal/rulesource"
)

// Only the immutable public result enters the journal. Request IDs, token
// bindings and unrevealed dice live exclusively in the pending frame.
type checkDie struct {
	Info     *acceptedActionDie  `json:"info,omitempty"`
	Role     string              `json:"role"`
	Name     string              `json:"name"`
	Label    string              `json:"label"`
	Sides    int                 `json:"sides"`
	First    int                 `json:"first"`
	Second   int                 `json:"second,omitempty"`
	Selected int                 `json:"selected"`
	Modifier int64               `json:"modifier"`
	Total    int64               `json:"total"`
	Mode     string              `json:"mode,omitempty"`
	Reason   string              `json:"reason,omitempty"`
	Paid     *actionProgressCost `json:"paid,omitempty"`
	By       string              `json:"by,omitempty"`
	RetryBy  string              `json:"retryBy,omitempty"`
}
type checkResult struct {
	Step      string     `json:"step"`
	Sides     []checkDie `json:"sides"`
	Threshold *int64     `json:"threshold,omitempty"`
	Tie       string     `json:"tie,omitempty"`
	Winner    string     `json:"winner,omitempty"`
}

type checkSide struct {
	Layout    *acceptedPool       `json:"layout,omitempty"`
	Parts     []ActionPreviewPart `json:"parts,omitempty"`
	Die       checkDie            `json:"die"`
	TokenID   string              `json:"tokenId"`
	RequestID string              `json:"requestId,omitempty"`
}

type pendingCheck struct {
	Sides      []checkSide `json:"sides"`
	Threshold  *int64      `json:"threshold,omitempty"`
	Retry      bool        `json:"retry,omitempty"`
	Generation uint64      `json:"generation"`
	Deadline   time.Time   `json:"deadline"`
}

func validPendingCheck(p *actionProgress, plan compiledAction) bool {
	c := p.Check
	if c == nil {
		return true
	}
	if p.Call != nil || len(c.Sides) < 1 || len(c.Sides) > 2 || c.Deadline.IsZero() || c.Generation == 0 {
		return false
	}
	if p.Step < 0 || p.Step >= len(plan.steps) || plan.steps[p.Step].check == nil {
		return false
	}
	rule := plan.steps[p.Step].check
	if (len(c.Sides) == 2) != (rule.compare == "versus") || c.Sides[0].Die.Role != rule.role {
		return false
	}
	open := 0
	for i, s := range c.Sides {
		d := s.Die
		if !p.OffMap && s.TokenID == "" || d.Role != "actor" && d.Role != "target" || i > 0 && d.Role == c.Sides[0].Die.Role || d.First < 0 || d.First > d.Sides || d.Sides > defs.MaxExpressionSides || d.Second != 0 || d.Selected != d.First {
			return false
		}
		if s.RequestID != "" {
			if c.Retry && rule.pools[i] == nil && (rule.retry == nil || rule.retry.role != d.Role || rule.retry.auto) {
				return false
			}
			open++
		}
		if !s.validPool(rule.pools[i], c.Retry) || c.Retry && !d.rolled() || !c.Retry && (s.RequestID == "") != d.rolled() {
			return false
		}
	}
	return open > 0
}

func (p *actionProgress) checkCharacter(role string) string {
	if role == "actor" {
		return p.Request.CharacterID
	}
	if p.Request.Target != nil {
		return p.Request.Target.CharacterID
	}
	return ""
}

func (p *actionProgress) checkToken(ss *Session, role string) (Token, error) {
	scene := ss.Scenes[p.SceneID]
	cid := p.checkCharacter(role)
	selected := p.Request.ActorTokenID
	if role == "target" {
		selected = p.Request.TargetTokenID
	}
	if p.OffMap && unplacedActionCharacter(ss, cid) {
		return Token{CharacterInstanceID: cid, Name: ss.CharacterInstances[cid].Name}, nil
	}
	var chosen Token
	for _, tid := range ss.sceneTokensForCharacter(cid, p.SceneID, nil) {
		if selected != "" && tid != selected {
			continue
		}
		t := scene.Tokens[tid]
		if t.ID == "" || t.CharacterInstanceID != cid || role == "actor" && !memberCanControlToken(ss.Members[p.OwnerID], t) || t.Hidden && !memberIsGM(ss.Members[p.OwnerID]) {
			continue
		}
		if chosen.ID == "" || chosen.Hidden && !t.Hidden || chosen.Hidden == t.Hidden && tid < chosen.ID {
			chosen = t
		}
	}
	if chosen.ID == "" {
		return Token{}, errActionProgressGone
	}
	return chosen, nil
}

// Preview only the participant's own terms. Never resolve a reference to
// another character or to the other side's equipment in an open request.
func (r *actionExecution) rollPreview(program *Expression, role string) []ActionPreviewPart {
	frame := ExpressionFrame{Bindings: make(map[string]any)}
	for _, path := range program.Dependencies {
		if strings.HasPrefix(path, "target.stat.") && role == "target" || strings.HasPrefix(path, "stat.") && role == "actor" {
			if v, ok := r.frame.Bindings[path]; ok {
				frame.Bindings[path] = v
			}
		} else {
			return nil
		}
	}
	var preview ActionPreview
	appendPreviewExpression(&preview, program.root, &frame, r.registry, 1)
	if len(preview.Notes) > 0 {
		return nil
	}
	return preview.Parts
}

func (r *actionExecution) newCheck(p *actionProgress, step actionStep) (*pendingCheck, error) {
	rule := step.check
	c := &pendingCheck{Deadline: r.session.gameNow(p.SceneID, time.Now()).Add(rule.timeout)}
	roles := []string{rule.role}
	if rule.compare == "versus" {
		roles = append(roles, "target")
	}
	budget := 0
	for i, role := range roles {
		token, err := p.checkToken(r.session, role)
		if err != nil {
			return nil, err
		}
		label := step.name
		if i == 1 {
			label = rule.opponent
		}
		name := token.Name
		if name == "" {
			name = r.session.CharacterInstances[token.CharacterInstanceID].Name
		}
		side := checkSide{TokenID: token.ID, Die: checkDie{Role: role, Label: label, Name: name}}
		manual := p.ManualRolls
		if pool := rule.pools[i]; pool != nil {
			layout, n, err := pool.layout(r.frame.Bindings)
			if err != nil {
				return nil, err
			}
			side.Layout = layout
			manual = manual && n > 0
			budget += n + layout.limit(pool)
		} else {
			budget++
			if rule.retry != nil && rule.retry.role == role {
				budget++
			}
		}
		if budget > defs.MaxDicePerRoll {
			return nil, fmt.Errorf("check: combined dice limit exceeded")
		}
		if manual && !automaticSide(r.session.Scenes[p.SceneID], side) {
			side.RequestID = id()
			program := step.program
			if i == 1 {
				program = rule.other
			}
			if pool := rule.pools[i]; pool != nil {
				side.Parts = side.Layout.preview(pool.sides)
			} else {
				side.Parts = r.rollPreview(program, role)
			}
		}
		c.Sides = append(c.Sides, side)
	}
	if rule.compare == "threshold" {
		dc, err := r.frame.Evaluate(rule.other)
		if err != nil {
			return nil, err
		}
		if !dc.num.IsInt() || !dc.num.Num().IsInt64() {
			return nil, fmt.Errorf("noninteger threshold")
		}
		v := dc.num.Num().Int64()
		c.Threshold = &v
	}
	return c, nil
}

func automaticSide(scene *Scene, side checkSide) bool {
	actor := scene.npcActor(side.TokenID)
	return actor.Enabled && !actor.Manual
}

// Use the normal expression engine with a private trace. A pending die must
// never reach the public roll event, GM trace, preview cache or ACK.
func (r *actionExecution) rollSide(d *checkDie, program *Expression, author string, info *actionRollInfo) error {
	var roll ActionExecutionRoll
	frame := ExpressionFrame{Bindings: r.frame.Bindings, Locals: r.frame.Locals, RNG: r.frame.RNG, diceTrace: &roll.Dice}
	capture := actionFaceCapture{info: info}
	if info != nil {
		frame.faceCapture = &capture
	}
	value, err := frame.Evaluate(program)
	if err != nil {
		return err
	}
	if !value.num.IsInt() || !value.num.Num().IsInt64() {
		return fmt.Errorf("invalid check total")
	}
	d.Info, err = capture.result(roll.Dice, value.num.Num().Int64(), d.Role, author)
	if err != nil {
		return err
	}
	if d.Info != nil && d.Info.Natural != 0 {
		d.First, d.Sides = d.Info.Natural, d.Info.Sides
	} else {
		if len(roll.Dice) != 1 || len(roll.Dice[0].Results) != 1 {
			return fmt.Errorf("invalid check die")
		}
		d.First, d.Sides = roll.Dice[0].Results[0], roll.Dice[0].Sides
		if d.Info != nil {
			d.Info.Faces, d.Info.Natural, d.Info.Index, d.Info.Sides = []int{d.First}, d.First, 1, d.Sides
			d.Info.Modifier = value.num.Num().Int64() - int64(d.First)
		}
	}
	d.Selected, d.Total, d.By = d.First, value.num.Num().Int64(), author
	d.Modifier = d.Total - int64(d.First)
	return nil
}

func (c *pendingCheck) winner(rule *rollRule) string {
	first := c.Sides[0].Die
	if c.Threshold != nil {
		if first.Total >= *c.Threshold {
			return first.Role
		}
		return "threshold"
	}
	if len(c.Sides) < 2 {
		return ""
	}
	other := c.Sides[1].Die
	if first.Total == other.Total {
		return rule.tie
	}
	if first.Total > other.Total {
		return first.Role
	}
	return other.Role
}

func (r *actionExecution) retryPrice(rule *rerollRule, spend bool) (*actionProgressCost, bool, error) {
	if rule.amount == 0 {
		return nil, true, nil
	}
	ref := r.refs[rule.role]
	draft := r.draft(ref.CharacterID)
	field := "stat." + rule.resource + ".current"
	path, err := rulesource.ParsePath(field)
	if err != nil {
		return nil, false, err
	}
	before, write, err := r.savedField(&draft, ref, path)
	if err != nil {
		return nil, false, err
	}
	held := reservedReactionCosts(r.session, r.session.Scenes[r.plan.SceneID], ref.CharacterID, "")
	value, err := exprScalar(before)
	if err != nil || value.typ != exprNumber {
		return nil, false, fmt.Errorf("invalid reroll resource")
	}
	remaining := new(big.Rat).Sub(value.num, big.NewRat(rule.amount, 1))
	if remaining.Cmp(big.NewRat(held[rule.resource], 1)) < 0 {
		return nil, false, nil
	}
	price := &actionProgressCost{Name: r.registry.Stats[rule.resource].Name, Amount: strconv.FormatInt(rule.amount, 10)}
	if spend {
		after, err := tomlStatValue(exprValue{typ: exprNumber, num: remaining}.scalar(), before.Type())
		if err != nil {
			return nil, false, err
		}
		if err = write(after); err != nil {
			return nil, false, err
		}
		r.plan.replacements[ref.CharacterID] = draft
		r.plan.Changes = append(r.plan.Changes, ActionChange{Instance: ref, Field: field, Before: before, After: after})
		r.frame.Bindings[rule.role+"."+field] = after.Interface()
		if rule.role == "actor" {
			r.frame.Bindings[field] = after.Interface()
		}
	}
	return price, true, nil
}

func (r *actionExecution) retryCheck(p *actionProgress, step actionStep, input *actionStepRequest) (bool, error) {
	c, rule := p.Check, step.check
	if rule.retry == nil && !rule.poolChoice() {
		return true, nil
	}
	waiting := false
	for i := range c.Sides {
		side := &c.Sides[i]
		d := &side.Die
		rr, pool := rule.retry, rule.pools[i]
		if pool != nil {
			rr = pool.retry
		}
		if rr == nil || d.Role != rr.role || rr.when == "loss" && c.winner(rule) == rr.role {
			continue
		}
		if c.Retry {
			if side.RequestID == "" {
				continue
			}
			if input == nil || !input.expired && side.RequestID != input.RequestID {
				waiting = true
				continue
			}
			side.RequestID = ""
		}
		d.Reason = rr.when
		if pool != nil && d.Info.Pool.limit(pool) == 0 {
			d.Mode, d.Reason = "original", "protected"
			continue
		}
		auto := automaticSide(r.session.Scenes[p.SceneID], *side)
		if rr.mode == "original" || !rr.auto && (auto || c.Retry && input.ChoiceID == "keep") {
			d.Mode = "original"
			if auto && pool != nil {
				d.Reason = "automatic"
			}
			if c.Retry {
				d.RetryBy = input.answeredBy
				if input.expired {
					d.Reason = "timeout"
				}
			}
			continue
		}
		var indexes []int
		if c.Retry && pool != nil {
			var ok bool
			indexes, ok = d.Info.Pool.selection(pool, input.DiceIDs)
			if !ok || input.ChoiceID != "reroll" {
				return false, errActionStepChoice
			}
		}
		spend := rr.auto || c.Retry
		price, ok, err := r.retryPrice(rr, spend)
		if err != nil {
			return false, err
		}
		if !ok {
			if pool != nil && c.Retry {
				return false, errPoolPrice
			}
			if c.Retry || pool != nil {
				d.Mode, d.Reason = "original", "unavailable"
			}
			continue
		}
		if !spend {
			side.RequestID = id()
			waiting = true
			continue
		}
		frame := ExpressionFrame{RNG: r.frame.RNG}
		if pool != nil {
			program := step.program
			if i == 1 {
				program = rule.other
			}
			if err := pool.replace(&frame, d, program, indexes); err != nil {
				return false, err
			}
		} else {
			value, err := frame.throw(exprDice{count: 1, sides: d.Sides})
			if err != nil {
				return false, err
			}
			if err := d.acceptReplacement(int(value.num.Num().Int64()), rr.mode); err != nil {
				return false, err
			}
		}
		d.Mode, d.Paid = rr.mode, price
		d.RetryBy = "server"
		if !rr.auto {
			d.RetryBy = input.answeredBy
		}
	}
	if waiting && !c.Retry {
		c.Retry, c.Generation = true, 0
		c.Deadline = r.session.gameNow(p.SceneID, time.Now()).Add(rule.timeout)
	}
	return !waiting, nil
}

func (r *actionExecution) runCheck(p *actionProgress, step actionStep, input *actionStepRequest) (bool, error) {
	rule := step.check
	if p.Check == nil {
		c, err := r.newCheck(p, step)
		if err != nil {
			return false, err
		}
		p.Check = c
	}
	c := p.Check
	waiting := false
	for i := range c.Sides {
		side := &c.Sides[i]
		if side.Die.rolled() {
			continue
		}
		author := "server"
		if side.RequestID != "" {
			if input == nil || !input.expired && side.RequestID != input.RequestID {
				waiting = true
				continue
			}
			author = input.answeredBy
		}
		program, info := step.program, step.rollInfo
		if i == 1 {
			program, info = rule.other, rule.opponentInfo
		}
		if pool := rule.pools[i]; pool != nil {
			d := &side.Die
			accepted, err := pool.accept(&ExpressionFrame{RNG: r.frame.RNG}, side.Layout, d.Role, author, info)
			if err != nil {
				return false, err
			}
			d.Info, d.By, d.Sides, side.Layout = accepted, author, pool.sides, nil
			if err := pool.score(d, program); err != nil {
				return false, err
			}
		} else if err := r.rollSide(&side.Die, program, author, info); err != nil {
			return false, err
		}
		side.RequestID = ""
	}
	if waiting {
		return false, nil
	}
	done, err := r.retryCheck(p, step, input)
	if err != nil {
		return false, err
	}
	if !done {
		if c.Generation == 0 && (rule.pools[0] != nil || rule.pools[1] != nil) {
			return false, r.poolOutcomes(p, step, false)
		}
		return false, nil
	}
	if rule.pools[0] != nil || rule.pools[1] != nil {
		if err := r.poolOutcomes(p, step, true); err != nil {
			return false, err
		}
	}
	result := &checkResult{Step: step.id, Threshold: c.Threshold, Tie: rule.tie, Winner: c.winner(rule)}
	for _, side := range c.Sides {
		result.Sides = append(result.Sides, side.Die)
	}
	primary := result.Sides[0]
	if err := r.callContext.recordResult(); err != nil {
		return false, err
	}
	total := strconv.FormatInt(primary.Total, 10)
	p.Results[step.id] = actionStepValue{Type: exprNumber, Text: total}
	r.frame.Bindings[rulesource.Path([]string{"result", step.id})] = primary.Total
	if rule.success != "" {
		if err := r.callContext.recordResult(); err != nil {
			return false, err
		}
		won := result.Winner == primary.Role
		p.Results[rule.success] = actionStepValue{Type: exprBool, Text: strconv.FormatBool(won)}
		r.frame.Bindings[rulesource.Path([]string{"result", rule.success})] = won
	}
	if rule.opponentResult != "" {
		if err := r.callContext.recordResult(); err != nil {
			return false, err
		}
		other := result.Sides[1].Total
		p.Results[rule.opponentResult] = actionStepValue{Type: exprNumber, Text: strconv.FormatInt(other, 10)}
		r.frame.Bindings[rulesource.Path([]string{"result", rule.opponentResult})] = other
	}
	p.Rolls = append(p.Rolls, actionNamedRoll{Name: step.name, Total: total, Check: result})
	p.Check = nil
	return true, nil
}

package server

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	defs "planar/internal/definition"
)

const maxCheckHelpers = 32

func (s *RulesetSnapshot) hasCheckReactions() bool {
	return len(s.recipientChecks) != 0 || len(s.helpRadius) != 0
}

// The candidate list belongs to this roll, including when it lives inside
// call/each. Only its current request can spend anything.
type helpPhase struct {
	Final   bool `json:",omitempty"`
	Options []helpOption
	Waiting bool
	Request string
	NewFace int
}
type helpOption struct {
	Targets    []replyTarget `json:",omitempty"`
	Controller string        `json:",omitempty"`
	ActionSource
	ID, Character, Token, Owners, Object, Policy string
	Side                                         int
	Joined                                       bool
}
type helpResult struct {
	TokenID   string              `json:"tokenId,omitempty"`
	Name      string              `json:"name"`
	Ability   string              `json:"ability"`
	Effect    string              `json:"effect"`
	Before    int64               `json:"before"`
	Original  int                 `json:"original,omitempty"`
	Face      int                 `json:"face,omitempty"`
	Value     int64               `json:"value"`
	Accepted  int64               `json:"accepted"`
	Price     *actionProgressCost `json:"price"`
	Early     bool                `json:"early,omitempty"`
	Automatic bool                `json:"automatic,omitempty"`
}

func validHelpPhase(p *actionProgress, plan compiledAction) bool {
	h := p.Help
	if h == nil {
		return true
	}
	if len(h.Options) == 0 || len(h.Options) > maxCheckHelpers || p.Step < 0 || p.Step >= len(plan.steps) || !p.InCombat && h.Waiting {
		return false
	}
	step := plan.steps[p.Step]
	if step.check == nil && (!step.reducible || h.Final || h.NewFace != 0) {
		return false
	}
	if h.NewFace != 0 && (p.Check == nil || h.Options[0].Side < 0 || h.Options[0].Side >= len(p.Check.Sides) || len(p.Check.Sides[h.Options[0].Side].Die.Assistance) == 0) {
		return false
	}
	if h.Final && (!h.Waiting || h.NewFace != 0 || len(p.Rolls) == 0 || p.Rolls[len(p.Rolls)-1].Check == nil || p.Rolls[len(p.Rolls)-1].Check.Step != p.StepID) {
		return false
	}
	if h.Waiting != (h.Request != "") || h.Waiting && p.Check == nil || h.NewFace < 0 || h.NewFace > defs.MaxExpressionSides || h.NewFace != 0 && !h.Waiting {
		return false
	}
	for _, o := range h.Options {
		if len(o.Targets) > maxCheckHelpers || h.Waiting && h.Final != (len(o.Targets) > 0) && !o.Joined {
			return false
		}
		if o.Policy != "manual" && o.Policy != "ask" && o.Policy != "auto" || o.Side < 0 || o.Side > 1 || o.Side == 1 && (step.check == nil || step.check.compare != "versus") || o.ID == "" || o.Token == "" || o.Character == "" || o.ActionID == "" {
			return false
		}
	}
	return true
}

func (o helpOption) matches(t Token) bool {
	return t.ID == o.Token && t.CharacterInstanceID == o.Character && o.Owners == strings.Join(t.OwnerIDs, "\x00")
}

// Resolve the actual carrier again, even after consent. Neither GM status
// nor a duplicate token transfers a player's authorization to a new owner.
func (o helpOption) eligible(ss *Session, p *actionProgress, reg EffectiveRegistry) (*reactionRule, int64) {
	scene := ss.Scenes[p.SceneID]
	rule := ss.Ruleset.actionPlans[o.ActionID].reaction
	if rule == nil || rule.Help == nil || scene == nil || p.Definition != ss.RegistryRevision {
		return nil, 0
	}
	t := scene.Tokens[o.Token]
	if !o.matches(t) || t.Hidden || t.Opacity <= 0 || p.InCombat && !initiativeContains(scene, t.ID) || ss.tokenCombatError(scene, t) != nil {
		return nil, 0
	}
	inst := ss.CharacterInstances[o.Character]
	if !grantedReaction(inst, reg, o.ActionSource) || preferenceContext(ss, t, o.ActionSource, reg).Object != o.Object {
		return nil, 0
	}
	if len(t.OwnerIDs) > 0 && !slices.ContainsFunc(t.OwnerIDs, func(id string) bool {
		m := ss.Members[id]
		return m != nil && !m.Revoked && memberCanControlToken(m, t) && sceneVisible(scene, m)
	}) {
		return nil, 0
	}
	var target Token
	if rule.Targets == "recipient" {
		if !p.InCombat || p.Request.Target == nil || p.Request.Target.CharacterID != o.Character || p.Request.TargetTokenID != t.ID || p.Request.CharacterID == o.Character {
			return nil, 0
		}
		target = scene.Tokens[p.Request.ActorTokenID]
		if target.CharacterInstanceID != p.Request.CharacterID {
			return nil, 0
		}
	} else if p.Check != nil {
		target = scene.Tokens[p.Check.Sides[o.Side].TokenID]
	} else {
		role := ss.Ruleset.actionPlans[p.Request.ActionID].steps[p.Step].check.role
		if o.Side == 1 {
			role = "target"
		}
		target, _ = p.checkToken(ss, role)
	}
	if target.ID == "" || target.Hidden || target.Opacity <= 0 || target.FloorID != t.FloorID {
		return nil, 0
	}
	if target.CharacterInstanceID == o.Character {
		if !rule.Help.Self || target.ID != t.ID {
			return nil, 0
		}
	} else {
		if rule.Targets == "allies" && ss.auraNPC(target) != ss.auraNPC(t) {
			return nil, 0
		}
		scale := scene.MapTools.Calibration.MetersPerUnit
		if scale <= 0 || math.Hypot(target.X-t.X, target.Y-t.Y)*scale > rule.Radius || !reactionSees(ss, scene, t, target) {
			return nil, 0
		}
	}
	filters := reactionFilterContext{ss: ss}
	if !filters.matches(t, target, rule) {
		return nil, 0
	}
	if program := rule.Help.Program; program != nil {
		v, ok := filters.evaluate(t, target, program)
		if !ok || !v.num.IsInt() || !v.num.Num().IsInt64() || v.num.Num().Int64() > defs.MaxSafeInteger-rule.Help.Sides || v.num.Num().Int64() < -defs.MaxSafeInteger {
			return nil, 0
		}
		return rule, v.num.Num().Int64()
	}
	return rule, 0
}

func (r *actionExecution) helpPrice(o helpOption, rule *reactionRule, spend bool) (*actionProgressCost, bool, error) {
	r.refs["helper"] = ActionInstanceRef{CharacterID: o.Character}
	r.helpReservation = o.ID
	price, ok, err := r.rollDecisionPrice(&rule.Help.Price, true, spend)
	delete(r.refs, "helper")
	r.helpReservation = ""
	return price, ok, err
}

// Read grants without projecting stats for every token in the spatial query.
func eachActionSource(inst CharacterInstance, reg EffectiveRegistry, add func([]string, string)) {
	if inst.Materialized != nil {
		add(inst.Materialized.ActionIDs, "")
	} else {
		add(reg.Presets[inst.PresetID].ActionIDs, "")
	}
	if inst.Generation != nil {
		for _, src := range inst.Generation.Sources {
			add(src.Actions, "")
		}
	}
	for _, item := range effectiveCharacterConfig(inst, reg).Inventory {
		if item.Equipped {
			add(reg.mechanics.objects[item.ObjectID].actions, item.ID)
		}
	}
}

func (r *actionExecution) collectHelpers(p *actionProgress, step actionStep) {
	if p.OffMap || step.check.pools[0] != nil || step.check.pools[1] != nil {
		return
	}
	if c := r.callContext; c != nil {
		if c.reaction || c.forcedCheck {
			return
		}
		if parent := c.parent; parent != nil && r.session.Ruleset.actionPlans[parent.Request.ActionID].steps[parent.Step].call.commit != "each" {
			return
		}
	}
	ss := r.session
	scene := ss.Scenes[p.SceneID]
	radius := ss.Ruleset.helpRadius
	canWait := p.InCombat && !automaticSide(scene, checkSide{TokenID: p.Request.ActorTokenID})
	beforeRoll := p.Check == nil
	if beforeRoll && !canWait {
		return
	}
	// Honor the original reservations first. A paid bonus or a face
	// choice may change which optional contributions are useful.
	var reserved *helpOption
	if p.Help != nil {
		p.Help.Options = slices.DeleteFunc(p.Help.Options, func(o helpOption) bool { return !o.Joined })
		if len(p.Help.Options) != 0 {
			// A declared reply must survive the other side's modifiers.
			at := slices.IndexFunc(p.Help.Options, func(o helpOption) bool { return len(o.Targets) != 0 })
			if at < 0 {
				return
			}
			if len(p.Help.Options) > 1 {
				opts := p.Help.Options
				reply := opts[at]
				copy(opts[at:], opts[at+1:])
				opts[len(opts)-1] = reply
				return
			}
			reserved = &p.Help.Options[at]
		}
	}
	capacity := maxCheckHelpers
	var contributed []string
	if !beforeRoll {
		for _, checked := range p.Check.Sides {
			for _, paid := range checked.Die.Assistance {
				contributed = append(contributed, scene.Tokens[paid.TokenID].CharacterInstanceID)
				capacity--
			}
		}
		if capacity <= 0 {
			p.Help = nil
			return
		}
	}
	var options []helpOption
	priority := func(o helpOption) int64 { return ss.Ruleset.actionPlans[o.ActionID].reaction.Priority }
	for side, info := range []*actionRollInfo{step.rollInfo, step.check.opponentInfo} {
		if side == 1 && step.check.compare != "versus" {
			break
		}
		kind := ""
		if info != nil {
			kind = info.kind
		}
		limit := max(radius[""], radius[kind])
		if limit == 0 {
			continue
		}
		role := step.check.role
		if side == 1 {
			role = "target"
		}
		target, err := p.checkToken(ss, role)
		if err != nil || target.Hidden {
			continue
		}
		tokens := []Token{target}
		if scale := scene.MapTools.Calibration.MetersPerUnit; scale > 0 {
			d := limit / scale
			tokens = scene.ensureRuntime().query(SceneRegion{Left: target.X - d, Right: target.X + d, Top: target.Y - d, Bottom: target.Y + d})
		}
		slices.SortFunc(tokens, func(a, b Token) int { return cmp.Compare(a.ID, b.ID) })
		for _, t := range tokens {
			inst := ss.CharacterInstances[t.CharacterInstanceID]
			if inst.ID == "" || t.Hidden || t.FloorID != target.FloorID || slices.Contains(contributed, inst.ID) {
				continue
			}
			add := func(ids []string, source string) {
				for _, group := range ids {
					for _, action := range r.registry.mechanics.actionLeaves[group] {
						rule := ss.Ruleset.actionPlans[action].reaction
						if rule == nil || rule.Help == nil || rule.Targets == "recipient" {
							continue
						}
						h := rule.Help
						if beforeRoll && !h.Early || h.Kind != "" && h.Kind != kind || h.Tag != "" && (info == nil || !slices.Contains(info.tags, h.Tag)) {
							continue
						}
						// Later ties cannot displace an eligible option.
						if len(options) == capacity && priority(options[capacity-1]) >= rule.Priority {
							continue
						}
						src := ActionSource{ActionID: action, SourceID: source}
						mode, _ := rule.policy(ss, t, src, r.registry)
						if mode != "auto" && (!canWait || mode == "manual" && !beforeRoll || automaticSide(scene, checkSide{TokenID: t.ID})) {
							continue
						}
						o := helpOption{ActionSource: src, Character: inst.ID, Token: t.ID, Policy: mode, Side: side}
						// A fixed bonus doesn't need an inventory or sight check
						// to tell that it cannot change the outcome.
						if !beforeRoll && h.Effect != "best_total" && !o.useful(p.Check, step.check, h, 0) {
							continue
						}
						if slices.ContainsFunc(options, func(v helpOption) bool { return v.Character == inst.ID && v.ActionSource == src && v.Side == side }) {
							continue
						}
						o.Owners = strings.Join(t.OwnerIDs, "\x00")
						o.Object = preferenceContext(ss, t, src, r.registry).Object
						eligible, mod := o.eligible(ss, p, r.registry)
						if eligible == nil || !beforeRoll && h.Effect == "best_total" && !o.useful(p.Check, step.check, h, mod) {
							continue
						}
						if _, ok, err := r.helpPrice(o, rule, false); !ok || err != nil || !beforeRoll && mode == "ask" && !o.canReceive(ss, p) {
							continue
						}
						// Retain the highest priorities in stable order on crowded maps.
						o.ID = id()
						pos := len(options)
						for pos > 0 && priority(options[pos-1]) < rule.Priority {
							pos--
						}
						options = slices.Insert(options, pos, o)
						if len(options) > capacity {
							options = options[:capacity]
						}
					}
				}
			}
			eachActionSource(inst, r.registry, add)

		}
	}
	if reserved != nil {
		options = append(options[:min(len(options), capacity-1)], *reserved)
	} else {
		options = r.recipientOptions(p, step, options, false)
		options = options[:min(len(options), capacity)]
	}
	if len(options) == 0 {
		p.Help = nil
		return
	}
	if p.Help == nil {
		p.Help = &helpPhase{}
	}
	p.Help.Options = options
}

func (o helpOption) useful(c *pendingCheck, check *rollRule, h *helpRule, mod int64) bool {
	d := c.Sides[o.Side].Die
	if h.Effect == "reduce" {
		return check == nil && d.Total > 0
	}
	if h.Effect == "reply" {
		// Success is always from the recipient's perspective.
		defended := (c.winner(check) == d.Role) == (d.Role == "target")
		return defended == (h.When == "success")
	}
	if h.Recipient {
		if c.Threshold == nil || (c.winner(check) == d.Role) != (h.Bonus < 0) || d.Total < -defs.MaxSafeInteger-h.Bonus || d.Total > defs.MaxSafeInteger-h.Bonus {
			return false
		}
		trial := *c
		trial.Sides = slices.Clone(c.Sides)
		trial.Sides[o.Side].Die.Total += h.Bonus
		return trial.winner(check) != c.winner(check)
	}
	// Both a prompt and an automatic payment are observable. Only the
	// first die choice is independent of success. After another helper
	// contributes, even offering that choice would signal a failed check.
	if check.hideThreshold && !o.Joined && (h.Effect != "choose_die" || len(d.Assistance) != 0) {
		return false
	}
	if !o.Joined && len(d.Assistance) > 0 && c.winner(check) == d.Role {
		return false
	}
	if h.Effect == "choose_die" {
		return int64(d.Sides) == h.Sides && !slices.ContainsFunc(d.Assistance, func(a helpResult) bool { return a.Effect == "choose_die" })
	}
	if o.Joined {
		return true
	}
	if c.Threshold == nil && len(c.Sides) < 2 || c.winner(check) == d.Role {
		return false
	}
	if h.Effect == "best_total" {
		return mod > d.Total-h.Sides
	}
	if d.Total > defs.MaxSafeInteger-h.Bonus {
		return false
	}
	trial := *c
	var sides [2]checkSide
	trial.Sides = sides[:len(c.Sides)]
	copy(trial.Sides, c.Sides)
	trial.Sides[o.Side].Die.Total += h.Bonus
	return trial.winner(check) == d.Role
}

// Alternatives are one decision for this character. A late reply cannot
// select a second item, even if it has a different action ID.
func (h *helpPhase) alternative(o helpOption) bool {
	return h.NewFace == 0 && !o.Joined && o.Policy == "ask" && o.Character == h.Options[0].Character && h.Final == (len(o.Targets) != 0)
}
func (h *helpPhase) requestID(i int) string {
	if i == 0 {
		return h.Request
	}
	return h.Options[i].ID
}

// Do not open an eight-second prompt when none of the authorized
// controllers could see the check from the helper's position.
func (o helpOption) canReceive(ss *Session, p *actionProgress) bool {
	scene := ss.Scenes[p.SceneID]
	t := scene.Tokens[o.Token]
	if len(t.OwnerIDs) == 0 {
		return true
	}
	for _, owner := range t.OwnerIDs {
		m := ss.Members[owner]
		if m == nil || m.Revoked || !memberCanControlToken(m, t) {
			continue
		}
		viewer := reactionPeer(ss, scene, reactionFrame{Owner: owner, Request: ActionExecutionRequest{ActorTokenID: o.Token}})
		if audienceForAction(ss, viewer).seesCheck(p) {
			return true
		}
	}
	return false
}

func (r *actionExecution) resolveHelp(p *actionProgress, step actionStep, input *actionStepRequest) (bool, error) {
	phase, c := p.Help, p.Check
	if phase.Waiting && input != nil {
		if input.expired && input.ChoiceID != "unavailable" {
			phase.Options = slices.DeleteFunc(phase.Options, func(o helpOption) bool { return !o.Joined || len(o.Targets) == 0 })
			return true, nil
		}
		if phase.NewFace == 0 {
			if !input.expired {
				for i, o := range phase.Options {
					if phase.alternative(o) && input.RequestID == phase.requestID(i) {
						phase.Options[0], phase.Options[i] = o, phase.Options[0]
						break
					}
				}
				phase.Options = append(phase.Options[:1], slices.DeleteFunc(phase.Options[1:], phase.alternative)...)
			} else {
				input.ChoiceID = "skip"
			}
		}
	}
	if !phase.Waiting {
		for i := range c.Sides {
			c.Sides[i].RequestID = ""
		}
		c.Retry, c.Bonus = false, false
	}
	for len(phase.Options) > 0 {
		o := phase.Options[0]
		if len(o.Targets) != 0 {
			// Only a previously declared response can reach this point.
			return true, nil
		}
		rule, mod := o.eligible(r.session, p, r.registry)
		d := &c.Sides[o.Side].Die
		if phase.NewFace != 0 {
			if rule != nil && input != nil && input.ChoiceID == "replace" {
				if err := d.chooseHelpFace(phase.NewFace); err != nil {
					return false, err
				}
			}
			phase.NewFace = 0
		} else if rule != nil && o.useful(c, step.check, rule.Help, mod) && (input == nil || input.ChoiceID != "skip") {
			ask := !o.Joined && o.Policy == "ask"
			if ask && input == nil {
				if _, ok, err := r.helpPrice(o, rule, false); ok && err == nil && o.canReceive(r.session, p) {
					if !phase.Waiting {
						c.Deadline = r.session.gameNow(p.SceneID, time.Now()).Add(rule.Timeout)
					}
					phase.Waiting, phase.Request, c.Generation = true, id(), 0
					return false, nil
				}
			} else if o.Joined || o.Policy == "auto" || ask {
				waiting, err := r.applyHelp(p, o, rule, mod, ask)
				if waiting || err != nil {
					return false, err
				}
			}
		}
		input = nil
		phase.Options = phase.Options[1:]
		if o.Joined && len(phase.Options) == 0 && rule != nil && rule.Targets != "recipient" {
			r.collectHelpers(p, step)
		}
	}
	return true, nil
}

// Only this transition pays the price. A subsequent face choice can only
// use the stored roll and the existing phase deadline.
func (r *actionExecution) applyHelp(p *actionProgress, o helpOption, rule *reactionRule, mod int64, ask bool) (bool, error) {
	phase, c := p.Help, p.Check
	d := &c.Sides[o.Side].Die
	price, ok, err := r.helpPrice(o, rule, true)
	if err != nil {
		return false, err
	}
	if !ok {
		return false, nil
	}

	h := rule.Help
	result := helpResult{TokenID: o.Token, Name: r.session.Scenes[p.SceneID].Tokens[o.Token].Name, Ability: o.label(r.session, r.registry), Effect: h.Effect, Before: d.Total, Price: price, Early: o.Joined, Automatic: o.Policy == "auto" && !o.Joined}
	if result.Name == "" {
		result.Name = r.session.CharacterInstances[o.Character].Name
	}
	if h.Effect == "choose_die" {
		result.Original = d.Selected
	}
	if h.Effect == "bonus" {
		result.Value = h.Bonus
		d.Total += h.Bonus
	} else {
		f := ExpressionFrame{RNG: r.frame.RNG}
		v, err := f.throw(exprDice{count: 1, sides: int(h.Sides)})
		if err != nil {
			return false, err
		}
		result.Face = int(v.num.Num().Int64())
		result.Value = int64(result.Face) + mod
		if h.Effect == "best_total" {
			d.Total = max(d.Total, result.Value)
		}
	}
	if d.Total > defs.MaxSafeInteger || d.Total < -defs.MaxSafeInteger {
		return false, fmt.Errorf("assisted result out of range")
	}
	result.Accepted = d.Total
	d.Assistance = append(slices.Clone(d.Assistance), result)
	if h.Effect == "choose_die" {
		if ask || o.Joined {
			if !phase.Waiting {
				phase.Waiting = true
				c.Deadline = r.session.gameNow(p.SceneID, time.Now()).Add(rule.Timeout)
			}
			phase.NewFace, phase.Request, c.Generation = result.Face, id(), 0
			return true, nil
		}
		if result.Face > d.Selected {
			if err := d.chooseHelpFace(result.Face); err != nil {
				return false, err
			}
		}
	}

	return false, nil
}

func (d *checkDie) chooseHelpFace(face int) error {
	if face < 1 || face > d.Sides || len(d.Assistance) == 0 {
		return errActionStepStale
	}
	if err := d.replaceSelectedFace(face, false); err != nil {
		return err
	}
	d.Assistance = slices.Clone(d.Assistance)
	d.Assistance[len(d.Assistance)-1].Accepted = d.Total
	return nil
}

func (o helpOption) price(ss *Session) actionProgressCost {
	price := ss.Ruleset.actionPlans[o.ActionID].reaction.Help.Price
	return actionProgressCost{Name: ss.Ruleset.Registry.Stats[price.resource].Name, Amount: strconv.FormatInt(price.amount, 10)}
}

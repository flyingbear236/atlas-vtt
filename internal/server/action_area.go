package server

import (
	"cmp"
	"fmt"
	"math"
	"slices"

	defs "planar/internal/definition"
)

// A call uses the same footprint and obstruction policy as an instant grant.
// Its child owns admission, the roll and all effects on one recipient.
type areaSelection struct {
	AreaSpatial
	areaForm
	radius                       distancePlan
	formula, color, nearest      string
	limit                        *Expression
	random, visibleOnly, limited bool
}

type areaMember struct {
	Character string `json:"character"`
	Token     string `json:"token"`
}

// Only the server stores this list. Done indexes the next member. A manual
// selection moves the chosen member to the front of the remaining suffix.
type areaRoster struct {
	Radius  float64      `json:"radius,omitempty"`
	Targets []areaMember `json:"targets"`
	Count   int          `json:"count"`
}

func parseAreaSelection(table map[string]any, choose bool) (*areaSelection, error) {
	f, ok := table["area"].(map[string]any)
	if !ok {
		return nil, fmt.Errorf("area call requires a shape")
	}
	if err := defs.CheckStepFields(f, "shape radius angle_deg width_m category ignore_obstacles color nearest ties visible_only"); err != nil {
		return nil, err
	}
	if err := validateDistanceFormula(f["radius"]); err != nil {
		return nil, err
	}
	spatial, err := readAreaSpatial(f)
	if err != nil {
		return nil, err
	}
	form, err := readAreaForm(f)
	if err != nil {
		return nil, err
	}
	d := f["radius"].(map[string]any)
	s := &areaSelection{AreaSpatial: spatial, areaForm: form, formula: d["formula"].(string), radius: distancePlan{unit: d["unit"].(string)}, color: defaultAreaColor, limited: table["count"] != nil}
	if raw, ok := f["color"]; ok {
		s.color, _ = raw.(string)
		if !validAreaColor(s.color) {
			return nil, fmt.Errorf("invalid area color")
		}
	}
	if raw, ok := f["visible_only"]; ok {
		if _, ok := raw.(bool); !ok {
			return nil, fmt.Errorf("area.visible_only must be boolean")
		}
	}
	s.visibleOnly = choose || f["visible_only"] == true
	if raw, ok := f["nearest"]; ok {
		s.nearest, _ = raw.(string)
		if choose || s.nearest != "actor" && s.nearest != "center" {
			return nil, fmt.Errorf("area.nearest requires target area and actor or center")
		}
	}
	if !choose && s.limited && s.nearest == "" {
		return nil, fmt.Errorf("area count requires nearest")
	}
	if raw, ok := f["ties"]; ok {
		if s.nearest == "" || raw != "random" {
			return nil, fmt.Errorf("area.ties requires nearest and random")
		}
		s.random = true
	}
	return s, nil
}

func (r *actionExecution) selectArea(call *actionCall, req ActionExecutionRequest) (*areaRoster, error) {
	if r.callContext == nil || r.callContext.audience == nil {
		return nil, errActionTargetNeeded
	}
	a := *r.callContext.audience
	sc := a.scene
	actor := sc.tokenAt(req.ActorTokenID, a.at)
	if actor.ID == "" || actor.CharacterInstanceID != req.CharacterID {
		return nil, errActionTargetNeeded
	}
	s := call.area
	radius, err := s.radius.meters(r.frame)
	if err != nil {
		return nil, err
	}
	area := AreaEffect{AreaSpatial: s.AreaSpatial, areaForm: s.areaForm, FloorID: tokenFloorID(sc, actor), RadiusMeters: radius}
	if err := area.place(auraPoint(actor), req.Point); err != nil {
		return nil, err
	}
	limit := maxAreaRecipients
	if s.limited {
		v, err := r.frame.Evaluate(s.limit)
		if err != nil || v.typ != exprNumber || !v.num.IsInt() || !v.num.Num().IsInt64() || v.num.Sign() <= 0 || v.num.Num().Int64() > maxAreaRecipients {
			return nil, fmt.Errorf("Недопустимый предел целей области (1–%d)", maxAreaRecipients)
		}
		limit = int(v.num.Num().Int64())
	}
	origin := area.Center
	if s.nearest == "actor" {
		origin = auraPoint(actor)
	}
	child := call.candidates[0]
	plan := a.session.Ruleset.actionPlans[child.actionID]
	candidate := ActionExecutionRequest{ActionID: child.actionID, CharacterID: req.CharacterID, ActorTokenID: req.ActorTokenID, at: a.at}
	if call.source == "same" {
		candidate.SourceID = req.SourceID
		if !allowedCallItem(a.session, req.CharacterID, req.SourceID, child) {
			return nil, errCallSelection
		}
	}
	// No per-candidate authentication, registry preparation or actor projection.
	// checkCandidate still handles path effects, links and target_when.
	probe := actionExecution{session: r.session, registry: r.registry, actorState: r.actorState, frame: r.frame}
	probe.result.Actor = r.result.Actor
	if call.source == "same" {
		probe.result.Source = r.result.Source
	}
	ctx := actionCallContext{audience: &a}
	probe.callContext = &ctx
	type ranked struct {
		areaMember
		distance float64
	}
	var found []ranked
	byCharacter := map[string]int{}
	err = area.visitTokens(sc, a.at, r.session.Ruleset.obstaclePlan, func(t Token) bool {
		cid := t.CharacterInstanceID
		if t.Opacity <= 0 || !a.session.acceptsSpatial(sc, cid) || s.visibleOnly && !a.seesTargetToken(t) {
			return true
		}
		if _, ok := a.session.CharacterInstances[cid]; !ok {
			return true
		}
		candidate.Target = &ActionInstanceRef{CharacterID: cid}
		candidate.TargetTokenID = t.ID
		if !a.allowsTargetWrites(plan.targetAccess, candidate.Target) {
			return true
		}
		if !s.visibleOnly {
			a.areaTarget = areaMember{cid, t.ID}
		}
		if plan.targetWhen != nil || plan.movementLink || plan.linkRelease || plan.spatialIn(sc) {
			if probe.checkCandidate(sc, a.peer.member, plan, candidate, false) != nil {
				return true
			}
		}
		item := ranked{areaMember: areaMember{cid, t.ID}}
		if s.nearest != "" {
			item.distance = math.Hypot(t.X-origin.X, t.Y-origin.Y)
		}
		if idx, ok := byCharacter[cid]; ok {
			old := found[idx]
			if item.distance < old.distance || item.distance == old.distance && t.ID < old.Token {
				found[idx] = item
			}
		} else {
			byCharacter[cid] = len(found)
			found = append(found, item)
		}
		return len(found) <= maxAreaRecipients
	})
	if err != nil {
		return nil, err
	}
	if len(found) > maxAreaRecipients {
		return nil, fmt.Errorf("Слишком много участников в области")
	}
	slices.SortFunc(found, func(x, y ranked) int {
		return cmp.Or(cmp.Compare(x.distance, y.distance), cmp.Compare(x.Character, y.Character))
	})
	count := min(limit, len(found))
	if count == 0 && (plan.targetAccess != targetVisible || s.visibleOnly) {
		if call.target == "choose" {
			return nil, fmt.Errorf("В области нет доступных целей")
		}
		return nil, errActionTargetRejected
	}
	if call.target == "choose" {
		if !call.optional && count < limit && s.limited {
			return nil, errActionTargetRejected
		}
	} else {
		// Draw only where a tie crosses the cut. Equal candidates wholly
		// inside the limit keep their stable order and consume no random input.
		if s.random && count > 0 && count < len(found) && found[count-1].distance == found[count].distance {
			if r.frame.RNG == nil {
				return nil, fmt.Errorf("Для жеребьёвки нужен источник случайности")
			}
			lo, hi := count-1, count+1
			for lo > 0 && found[lo-1].distance == found[count].distance {
				lo--
			}
			for hi < len(found) && found[hi].distance == found[count].distance {
				hi++
			}
			for i := lo; i < count; i++ {
				j, err := r.frame.RNG.Intn(hi - i)
				if err != nil {
					return nil, err
				}
				found[i], found[i+j] = found[i+j], found[i]
			}
		}
		found = found[:count]
	}
	roster := &areaRoster{Count: count, Targets: make([]areaMember, len(found))}
	if call.target == "choose" {
		roster.Radius = radius
	}
	for i, t := range found {
		roster.Targets[i] = t.areaMember
	}
	if req.Point != nil {
		area.Visible, area.Color = true, s.color
		r.plan.areaBursts = append(r.plan.areaBursts, area)
	}
	return roster, nil
}

func (a *actionAudience) includesAreaTarget(ref *ActionInstanceRef) bool {
	return a != nil && ref != nil && a.areaTarget.Token != "" && *ref == (ActionInstanceRef{CharacterID: a.areaTarget.Character})
}

func (p *actionProgress) areaToken() string {
	if p != nil && p.Area != nil && p.Call != nil && p.Call.Child != nil && p.Call.Done >= 0 && p.Call.Done < len(p.Area.Targets) {
		t := p.Area.Targets[p.Call.Done]
		if req := p.Call.Child.Request; req.Target != nil && req.Target.CharacterID == t.Character && req.TargetTokenID == t.Token {
			return t.Token
		}
	}
	return ""
}

func (p *actionProgress) chooseAreaTarget(req ActionExecutionRequest) bool {
	if p.Area == nil || req.Target == nil {
		return false
	}
	done := p.Call.Done
	for i, target := range p.Area.Targets[done:] {
		if target.Character == req.Target.CharacterID && target.Token == req.TargetTokenID {
			roster := *p.Area
			roster.Targets = slices.Clone(roster.Targets)
			roster.Targets[done], roster.Targets[done+i] = target, roster.Targets[done]
			p.Area = &roster
			return true
		}
	}
	return false
}

func (r *compoundExecution) advanceAreaChild(req ActionExecutionRequest, previous *actionProgress, input *actionStepRequest, frame compoundFrame, call *actionCall) (ActionExecutionResult, error) {
	a := &r.audience
	t := a.scene.tokenAt(req.TargetTokenID, a.at)
	actor := a.scene.tokenAt(req.ActorTokenID, a.at)
	if req.Target == nil || t.ID == "" || t.Opacity <= 0 || t.CharacterInstanceID != req.Target.CharacterID || tokenFloorID(a.scene, t) != tokenFloorID(a.scene, actor) ||
		!a.session.acceptsSpatial(a.scene, t.CharacterInstanceID) || call.area.visibleOnly && !a.seesTargetToken(t) {
		return ActionExecutionResult{}, errActionTargetRejected
	}
	if previous == nil && call.target == "choose" && frame.parent.Area.Radius > 0 {
		s := call.area
		area := AreaEffect{AreaSpatial: s.AreaSpatial, areaForm: s.areaForm, FloorID: tokenFloorID(a.scene, actor), RadiusMeters: frame.parent.Area.Radius}
		if area.place(auraPoint(actor), frame.parent.Request.Point) != nil || !area.contains(a.scene, t, a.session.Ruleset.obstaclePlan) {
			return ActionExecutionResult{}, errActionTargetRejected
		}
	}
	// Independent calls have the usual per-action limits. Only an unfinished
	// branch survives a pause. Never append its outcomes to the public parent.
	saved, target, manual := r.limits, a.areaTarget, r.manual
	defer func() { r.limits, a.areaTarget, r.manual = saved, target, manual }()
	r.limits = actionCompoundState{Calls: 1}
	if previous != nil && previous.Compound != nil {
		r.limits = *previous.Compound
		r.limits.History = slices.Clone(r.limits.History)
	}
	if !call.area.visibleOnly {
		a.areaTarget = areaMember{t.CharacterInstanceID, t.ID}
		if !a.seesTargetToken(t) {
			r.manual = false
		}
	}
	result, err := r.advance(req, previous, input, frame)
	if err == nil && result.progress != nil && result.progress.Status == "waiting" {
		state := r.limits
		result.progress.Compound = &state
	}
	return result, err
}

func (r *actionExecution) areaTarget(ref *ActionInstanceRef) bool {
	return r.callContext != nil && r.callContext.audience.includesAreaTarget(ref)
}

func (p *actionProgress) validArea(plan compiledAction) bool {
	if p.Area == nil {
		return plan.areaCall == nil
	}
	if plan.areaCall == nil || p.Area.Count < 0 || p.Area.Count > len(p.Area.Targets) || len(p.Area.Targets) > maxAreaRecipients ||
		plan.areaCall.target == "area" && p.Area.Count != len(p.Area.Targets) {
		return false
	}
	seen := map[string]bool{}
	for _, t := range p.Area.Targets {
		if t.Character == "" || t.Token == "" || seen[t.Character] {
			return false
		}
		seen[t.Character] = true
	}
	if c := p.Call; c != nil && plan.steps[p.Step].call == plan.areaCall {
		if c.Count != p.Area.Count || c.Done < 0 || c.Done >= c.Count {
			return false
		}
		if child := c.Child; child != nil {
			target := p.Area.Targets[c.Done]
			if child.Compound == nil || child.Request.ActionID != plan.areaCall.candidates[0].actionID || child.Request.TargetTokenID != target.Token || child.Request.Target == nil || *child.Request.Target != (ActionInstanceRef{CharacterID: target.Character}) {
				return false
			}
		} else if plan.areaCall.target != "choose" {
			return false
		}
	}
	return true
}

package server

import (
	"math"
	"slices"
	"time"

	"planar/internal/dice"
)

// The boundary belongs to the zone. Stopping exactly on it is not an
// exit. Starting there and stepping out is an exit at fraction zero.
func firstPathExit(cuts []float64, inside func(float64) bool) (float64, bool) {
	slices.Sort(cuts)
	was := inside(0)
	for i := 1; i < len(cuts); i++ {
		lo, hi := cuts[i-1], cuts[i]
		if hi-lo <= 1e-13 {
			continue
		}
		now := inside((lo + hi) / 2)
		if was && !now {
			return lo, true
		}
		was = now
	}
	return 0, false
}

func (e preparedEvent) source(scene *Scene) preparedAction {
	if e.Intrinsic != nil {
		return *e.Intrinsic
	}
	p, _ := preparedByID(scene, e.ID)
	return p
}

// Look up only nearby granted actions, once for the unconfirmed segment.
// An intrinsic response uses the same price, owner, visibility and frame
// as a preparation, without creating or consuming a preparation.
func (b *effectClockBatch) exitEvents(scene *Scene, path auraPath) []preparedEvent {
	ss, m := b.ss, b.maneuver
	scale := scene.MapTools.Calibration.MetersPerUnit
	if ss.Ruleset.exitRadius == 0 || scale <= 0 || m != nil && m.Cause != nil && m.Cause.Kind != "walk" ||
		path.From.Hidden || path.From.Opacity <= 0 || path.From.CharacterInstanceID == "" {
		return nil
	}
	d := ss.Ruleset.exitRadius / scale
	box := SceneRegion{Left: min(path.From.X, path.To.X) - d, Right: max(path.From.X, path.To.X) + d,
		Top: min(path.From.Y, path.To.Y) - d, Bottom: max(path.From.Y, path.To.Y) + d}
	reg, err := ss.movementRegistry()
	if err != nil || reg.mechanics == nil {
		return nil
	}
	// A non-nil empty slice records an already inspected segment even
	// when it only has static crossings.
	events := []preparedEvent{}
	for _, owner := range scene.ensureRuntime().query(box) {
		inst := ss.CharacterInstances[owner.CharacterInstanceID]
		if inst.ID == "" || owner.FloorID != path.From.FloorID || inst.ID == path.From.CharacterInstanceID {
			continue
		}
		eachActionSource(inst, reg, func(ids []string, source string) {
			for _, group := range ids {
				for _, action := range reg.mechanics.actionLeaves[group] {
					plan := ss.Ruleset.actionPlans[action]
					r := plan.reaction
					if r == nil || r.Trigger != "before_exit" {
						continue
					}
					src := ActionSource{ActionID: action, SourceID: source}
					key := owner.ID + "\x00" + policyKey(src)
					if m != nil && slices.Contains(m.ReactionSeen, key) {
						continue
					}
					radius := r.Radius / scale
					inside := func(f float64) bool {
						t := path.at(f)
						return math.Hypot(t.X-owner.X, t.Y-owner.Y)*scale <= r.Radius+1e-8
					}
					if inside(1) {
						continue
					}
					cuts := radialPathCuts([]float64{0, 1}, path, owner.X, owner.Y, radius, 0, 360)
					f, ok := firstPathExit(cuts, inside)
					if !ok || !reactionTarget(ss, scene, owner, path.From, r) || !initiativeContains(scene, owner.ID) {
						continue
					}
					policy, _ := r.policy(ss, owner, src, reg)
					if policy == "manual" || policy == "ask" && automaticSide(scene, checkSide{TokenID: owner.ID}) {
						continue
					}
					req := ActionExecutionRequest{ActorTokenID: owner.ID, CharacterID: inst.ID, ActionID: action, SourceID: source}
					if len(plan.modes) == 1 {
						req.ModeID = plan.modes[0].id
					}
					p := &preparedAction{ID: key, Owner: reactionController(ss, scene, owner), OwnerIDs: slices.Clone(owner.OwnerIDs),
						Floor: owner.FloorID, Registry: ss.RegistryRevision, Request: req, X: owner.X, Y: owner.Y, Radius: r.Radius, Remaining: 1}
					if p.Owner != "" {
						events = append(events, preparedEvent{ID: key, Fraction: f, Before: true, Intrinsic: p})
					}
				}
			}
		})
	}
	return events
}

func (b *effectClockBatch) offerBeforeExit(scene *Scene, at Token, event preparedEvent) bool {
	m := b.maneuver
	if slices.Contains(m.ReactionSeen, event.ID) {
		return false
	}
	m.ReactionSeen = append(m.ReactionSeen, event.ID)
	p := event.source(scene)
	r := b.ss.Ruleset.actionPlans[p.Request.ActionID].reaction
	if r == nil || !inPreparedZone(scene, p, r, at) {
		return false
	}
	old := scene.Tokens[at.ID]
	scene.Tokens[at.ID] = at
	defer func() { scene.Tokens[at.ID] = old }()
	return m.offerReaction(scene, b.ss, p, at)
}

func (m *combatManeuver) validExit(ss *Session, scene *Scene, f reactionFrame) bool {
	p := *f.Intrinsic
	_, owner, r, ok := preparationOwner(ss, scene, p)
	target := scene.Tokens[f.TargetToken]
	if !ok || r.Trigger != "before_exit" || f.Request.Target == nil || target.ID != m.Path.From.ID ||
		target.CharacterInstanceID != f.Request.Target.CharacterID || !sameManeuverPoint(target, m.Path.at(m.Fraction)) ||
		!reactionTarget(ss, scene, owner, target, r) || !inPreparedZone(scene, p, r, target) ||
		r.Visibility && !reactionSees(ss, scene, owner, target) {
		return false
	}
	reg, err := ss.movementRegistry()
	if err != nil {
		return false
	}
	src := ActionSource{ActionID: p.Request.ActionID, SourceID: p.Request.SourceID}
	if preferenceContext(ss, owner, src, reg).Object != f.SourceObject {
		return false
	}
	if f.Progress != nil {
		return compoundContextInvalid(ss, f.Progress, time.Now()) == ""
	}
	return reactionTargetMatches(ss, owner, target, r)
}

// The route owns the only pending frame. Use the normal compound executor
// and its addressed steps (including personal choices and target checks).
// Its provisional checkpoints must join the movement transaction so one
// failed save restores the pose, the payment and every child together.
func (b *effectClockBatch) runMovementReply(scene *Scene, s *Server, f reactionFrame, respondent *peer, c Command, rng dice.DiceRNG) (*actionProgress, error) {
	if f.Intrinsic == nil || len(b.ss.Ruleset.actionPlans[f.Request.ActionID].steps) == 0 {
		return b.runReactionFrame(scene, s, f, f.Progress != nil, rng)
	}
	ss := b.ss
	oldRoll := ss.RollRevision
	var commit *actionCommit
	var err error
	cmd := Command{SceneID: scene.ID, at: c.at}
	if f.Progress == nil {
		a := audienceForAction(ss, reactionPeer(ss, scene, f))
		a.movementReply = &f
		a.eventTargetTokenID = f.eventTargetTokenID(ss, scene, ss.Ruleset.actionPlans[f.Request.ActionID].reaction)
		commit, err = s.prepareCompoundAction(a, cmd, f.Request, nil, "", "")
	} else {
		cmd.ActionStep = c.ManeuverAnswer.Input
		commit, err = s.prepareProgressStep(ss, respondent, cmd, "", "", f.Progress, &f)
	}
	if err != nil {
		return nil, err
	}
	for i := len(commit.earlier) - 1; i >= 0; i-- {
		commit.earlier[i].rollback(ss)
	}
	ss.RollRevision = oldRoll
	for _, part := range append(commit.earlier, commit) {
		entry := part.entry
		entry.Checkpoint = true
		var impacted []string
		if part.plan != nil {
			for id, draft := range part.plan.replacements {
				b.stage(draft)
				b.markMechanical(id)
				delete(ss.combatBlockCache, id)
				impacted = append(impacted, id)
			}
		}
		if part != commit || part.plan != nil || entry.Roll != nil || len(entry.NamedRolls) > 0 || entry.hasAnnouncement() || entry.WorkflowState == "interrupted" {
			b.checks = append(b.checks, entry)
			fraction := b.maneuver.Fraction
			b.captureActionImpact(batchImpactEvent{id: entry.ExecutionID, actor: entry.CharacterID, target: f.Request.Target.CharacterID, fraction: &fraction, attack: part.attack}, impacted)
		}
	}
	if progress := commit.progress; progress != nil && progress.Status == "waiting" {
		progress.armDecision()
		return progress, nil
	}
	return nil, nil
}

type exitPreview struct {
	Melee    bool    `json:"melee,omitempty"`
	TokenID  string  `json:"tokenId"`
	Fraction float64 `json:"fraction"`
}

// Preview never arms a response. It reveals neither private preparation
// sectors nor the actions, prices or identities of unseen participants.
func previewExit(ss *Session, scene *Scene, p *peer, path auraPath) *exitPreview {
	if auraPoint(path.From) == auraPoint(path.To) {
		return nil
	}
	b := effectClockBatch{ss: ss}
	events := b.exitEvents(scene, path)
	sortReactionEvents(ss, scene, events)
	if len(events) == 0 {
		return nil
	}
	a := audienceForAction(ss, p)
	defer func() { scene.Tokens[path.From.ID] = path.From }()
	for _, e := range events {
		owner := scene.Tokens[e.Intrinsic.Request.ActorTokenID]
		if !a.seesTargetToken(owner) {
			continue
		}
		at := path.at(e.Fraction)
		scene.Tokens[path.From.ID] = at
		if reactionCandidate(scene, ss, *e.Intrinsic, at) != nil {
			return &exitPreview{Melee: ss.Ruleset.actionPlans[e.Intrinsic.Request.ActionID].spatialPolicy.category == "melee", TokenID: owner.ID, Fraction: e.Fraction}
		}
		scene.Tokens[path.From.ID] = path.From
	}
	return nil
}

package server

import (
	"slices"
	"time"

	defs "planar/internal/definition"
	"planar/internal/maptools"
)

// Optional actions share the initiative's bounded, single-use offers. A new
// version invalidates buttons (including skip) after each accepted decision.
type turnWindowView struct {
	At      string       `json:"at"`
	Version uint64       `json:"version"`
	Options []turnOption `json:"options,omitempty"`
}

type turnOption struct {
	ActionID        string               `json:"actionId"`
	SourceID        string               `json:"sourceId,omitempty"`
	CharacterID     string               `json:"characterId"`
	ActorTokenID    string               `json:"actorTokenId"`
	ModeID          string               `json:"modeId,omitempty"`
	Name            string               `json:"name"`
	Selector        string               `json:"selector,omitempty"`
	Spatial         bool                 `json:"spatial,omitempty"`
	TargetAdmission bool                 `json:"targetAdmission,omitempty"`
	ChecksRange     bool                 `json:"targetRangeChecked,omitempty"`
	RangeMeters     float64              `json:"rangeMeters,omitempty"`
	Movement        any                  `json:"movement,omitempty"`
	Costs           []actionProgressCost `json:"costs,omitempty"`
}

func (ss *Session) turnSourceGranted(req ActionExecutionRequest) bool {
	reg, err := ss.movementRegistry()
	return err == nil && grantedReaction(ss.CharacterInstances[req.CharacterID], reg, ActionSource{ActionID: req.ActionID, SourceID: req.SourceID})
}

func (ss *Session) validTurnOption(sc *Scene, req ActionExecutionRequest, at string) bool {
	if sc == nil || at == "" || ss.CombatSceneID != sc.ID {
		return false
	}
	v := sc.Initiative
	return v.Window == at && v.TurnID != "" && v.TurnID == req.TurnID && v.WindowVersion == req.TurnVersion &&
		v.Active == req.ActorTokenID && sc.Tokens[v.Active].CharacterInstanceID == req.CharacterID &&
		!slices.Contains(v.TurnUsed, req.ActionID)
}

func (ss *Session) turnWindow(sc *Scene, p *peer) *turnWindowView {
	v := sc.Initiative
	if v.Window == "" || sc.Maneuver != nil || ss.CombatSceneID != sc.ID || p == nil || !sceneVisible(sc, p.member) {
		return nil
	}
	t := sc.Tokens[v.Active]
	if !peerCanControlToken(p, t) || t.Hidden && peerUsesPlayerProjection(p) {
		return nil
	}
	if h := ss.battle; h != nil && h.Open != "" && h.Scene == sc.ID {
		return nil
	}
	options := ss.turnOptions(sc, v.Window, peerUsesPlayerProjection(p))
	if len(options) == 0 && v.Window != "turn_end" {
		return nil
	}
	return &turnWindowView{v.Window, v.WindowVersion, options}
}

func (ss *Session) turnOptions(sc *Scene, at string, player bool) []turnOption {
	v := sc.Initiative
	if at == "turn_end" && !v.HasTurnEnd || at == "turn_start" && v.Window != at {
		return nil
	}
	actor, ok := ss.turnActionActor(sc.Tokens[v.Active])
	if !ok {
		return nil
	}
	if status := combatStatusFor(ss.tokenStateRules(actor.registry), actor.state); status != nil && status.Block {
		return nil
	}
	held := reservedReactionCosts(ss, sc, actor.instance.ID, "")
	var options []turnOption
	seen := make(map[string]bool, len(v.TurnUsed))
	for _, used := range v.TurnUsed {
		seen[used] = true
	}
	for _, o := range actor.state.ActionSources {
		plan := ss.Ruleset.actionPlans[o.ActionID]
		if plan.turnAt != at || seen[o.ActionID] || player && plan.targetAccess == targetGM {
			continue
		}
		if move := plan.movement; move != nil && move.area != "" && !slices.ContainsFunc(sc.Areas, func(a AreaEffect) bool {
			return a.Aura != nil && (!player || a.Visible) && a.canMoveCenter(ss, sc, actor.token, move, a.GeometryRevision)
		}) {
			continue
		}
		bindings, _, err := characterActionBindings(actor.instance, actor.state, actor.registry, o)
		if err != nil {
			continue
		}
		frame := ss.Ruleset.actionFrameWithEffects(o.ActionID, bindings, previewNoDiceRNG{}, actor.state.activeEffects)
		probe := actionExecution{session: ss, frame: frame}
		probe.result.Actor.CharacterID = actor.instance.ID
		probe.bindAddressedEffects(plan)
		def := actor.registry.Actions[o.ActionID]
		opt := turnOption{ActionID: o.ActionID, SourceID: o.SourceID, CharacterID: actor.instance.ID, ActorTokenID: v.Active, Name: def.Name, Selector: plan.selector, Movement: def.V04.Values()["movement"]}
		if spatialSelector(plan.selector) {
			opt.Spatial = plan.spatialIn(sc)
			opt.TargetAdmission, opt.ChecksRange = plan.admissionPreview(actor.instance)
		}
		if plan.rangeLimit != nil {
			opt.RangeMeters, _ = plan.rangeLimit.meters(frame)
		}
		quote := func(option turnOption, costs [][]actionCostEntry) {
			payment, err := plan.selectPayment(costs, actor.registry, actor.state, frame, true, true, held)
			if err != nil {
				return
			}
			for _, price := range payment.costs {
				option.Costs = append(option.Costs, actionProgressCost{Name: actor.registry.Stats[price.StatID].Name, Amount: price.Amount})
			}
			options = append(options, option)
			seen[o.ActionID] = true
		}
		if len(plan.modes) == 0 {
			quote(opt, ss.turnCosts(o.ActionID, plan.costs))
		}
		for _, mode := range plan.modes {
			if mode.check(frame) != nil {
				continue
			}
			item := opt
			item.ModeID = mode.id
			if len(plan.modes) > 1 {
				item.Name += " · " + mode.name
			}
			quote(item, mode.costs)
		}
	}
	return options
}

func (ss *Session) turnCosts(id string, costs [][]actionCostEntry) [][]actionCostEntry {
	if override, ok := ss.CombatSettings.Costs[id]; ok {
		if len(override) == 0 {
			return nil
		}
		var entries []actionCostEntry
		for _, stat := range defs.SortedIDs(override) {
			entries = append(entries, actionCostEntry{stat: stat, raw: override[stat]})
		}
		return [][]actionCostEntry{entries}
	}
	return costs
}

func (ss *Session) consumeTurnOption(v *maptools.InitiativeState, action string) {
	if ss.Ruleset.actionPlans[action].turnAt == "" {
		if v.Window == "turn_start" {
			v.Window = ""
		}
		return
	}
	v.TurnUsed = append(slices.Clip(v.TurnUsed), action)
	v.WindowVersion++
}

// Complete the same transaction as the root action. Child calls, receipts,
// previews and mandatory checks cannot consume another offer.
func (m *actionCommit) finishTurnAction(ss *Session, c Command) error {
	sc := ss.Scenes[ss.CombatSceneID]
	if sc == nil || sc.ID != c.SceneID || sc.Initiative.Window == "" || m.turnAction != nil || m.initiativeToken != "" || m.deferred != nil {
		return nil
	}
	req := c.Action
	if m.progress != nil {
		req = &m.progress.Request
	}
	v := &sc.Initiative
	if req == nil || sc.Tokens[v.Active].CharacterInstanceID != req.CharacterID || req.ActorTokenID != "" && req.ActorTokenID != v.Active {
		return nil
	}
	plan := ss.Ruleset.actionPlans[req.ActionID]
	if plan.turnPrompt != "" || plan.reaction != nil && plan.reaction.Only {
		return nil
	}
	if plan.turnAt == "" && v.Window != "turn_start" {
		return nil
	}
	if plan.turnAt != "" && !ss.validTurnOption(sc, *req, plan.turnAt) {
		return nil
	}
	if m.turnScene == nil {
		m.turnScene, m.previousInitiative = sc, *v
		if m.movement != nil {
			m.previousInitiative = m.movement.initiative
		}
	}
	if p := m.progress; p != nil && p.Status != "completed" {
		if p.Status == "waiting" && plan.turnAt != "" {
			return nil
		}
		if len(m.earlier) == 0 && !p.LossCommitted && p.PaymentCommit == "" && len(p.Rolls) == 0 && (p.Call == nil || p.Call.Done == 0) {
			return nil
		}
	}
	ss.consumeTurnOption(v, req.ActionID)
	if v.Window != "turn_end" {
		return nil
	}
	if sc.Maneuver != nil {
		sc.Maneuver.EndTurnAfterChecks = true
		return nil
	}
	if len(ss.turnOptions(sc, "turn_end", false)) != 0 {
		return nil
	}
	b := &effectClockBatch{ss: ss, clockTime: c.at}
	m.turnClock = b
	m.turnRevision, m.turnCharacterRevision = ss.ActionRevision, ss.CharacterRevision
	if m.preparationScene == nil {
		m.preparationScene, m.previousPreparations = sc, sc.Preparations
	}
	if err := b.endPreparedTurn(sc); err != nil {
		return err
	}
	b.commitManeuverChecks()
	if b.hasChanges() {
		ss.CharacterRevision++
	}
	b.reactionNotices = append(b.reactionNotices, prunePreparations(ss, sc)...)
	return nil
}

func (s *Server) expireTurnOptions(ss *Session, now time.Time) {
	sc := ss.Scenes[ss.CombatSceneID]
	if sc == nil || sc.Initiative.Window != "turn_end" || sc.Maneuver != nil || ss.sceneMode(sc.ID) == frozenTime {
		return
	}
	v := sc.Initiative
	if ss.gameNow(sc.ID, now).UnixMilli() < v.WindowDeadline || ss.battle != nil && ss.battle.Open != "" {
		return
	}
	for _, member := range ss.Members {
		if member.Revoked || !memberIsGM(member) {
			continue
		}
		const client = "turn-timeout"
		p := &peer{session: ss.ID, member: member, sceneID: sc.ID, out: make(chan any, 8)}
		cmd := &maptools.InitiativeCommand{Operation: "next", TokenID: v.Active, Round: v.Round, TurnID: v.TurnID, SkipVersion: v.WindowVersion}
		s.command(ss, p, Command{Type: "initiativeUpdate", Client: client, Seq: ss.Receipts[member.ID+":"+client].Seq + 1, SceneID: sc.ID, at: now, BattleContext: ss.combatContext(), InitiativeCommand: cmd})
		return
	}
}

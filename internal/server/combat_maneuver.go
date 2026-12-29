package server

import (
	"cmp"
	"fmt"
	"math"
	"math/big"
	"slices"
	"strconv"
	"strings"
	"time"

	defs "planar/internal/definition"
	"planar/internal/dice"
	geom "planar/internal/geometry"
	"planar/internal/maptools"
)

// One operation can wait in a scene. All fields are server-owned and only
// the peer-specific response card is projected to clients.
type combatManeuver struct {
	Cause            *actionMovementCause `json:",omitempty"`
	ReactionSeen     []string
	ReactionBoundary []string
	Suspended        *reactionFrame
	ID               string
	Version          uint64
	Author           string
	Client           string
	Sequence         uint64
	Turn             string
	RegistryRevision uint64
	GeometryRevision uint64
	Scale            float64
	Resource         string
	IgnoreObstacles  bool
	Path             auraPath
	Fraction         float64
	RawCost          string
	Paid             int64
	Seen             []crossingHit
	Stops            []maneuverStop
	Wait             *maneuverWait
	Boundary         []auraEvent
	Stopped          bool
	Phase            string
	Choice           bool

	// A mandatory turn-end check can hold initiative after preparation.
	EndTurnAfterChecks bool `json:",omitempty"`
}

type maneuverStop struct {
	X        float64 `json:"x"`
	Y        float64 `json:"y"`
	Angle    float64 `json:"angle"`
	Fraction float64 `json:"fraction"`
	Paid     int64   `json:"paid"`
}

type maneuverWait struct {
	Reaction         *reactionFrame
	Event            auraEvent
	Action           string
	GeometryRevision uint64
	FloorRevision    uint64
	Scale            float64
	Responder        string
	Policy           string
}

type maneuverAnswer struct {
	Input   *actionStepRequest `json:"input,omitempty"`
	ID      string             `json:"id"`
	Version uint64             `json:"version"`
	Step    string             `json:"step"`
	Choice  string             `json:"choice,omitempty"`
	Cancel  bool               `json:"cancel,omitempty"`
}

const maxManeuverBoundaries = 256
const waitingManeuverIssue = "Манёвр приостановлен. Сначала разрешите проверку или завершите манёвр"

func combatAuraPeriod(v maptools.InitiativeState) (string, string) {
	return v.TurnID, strconv.FormatInt(v.ElapsedMS, 10) + ":" + strconv.Itoa(v.Round)
}

func sortCombatAuraEvents(scene *Scene, events []auraEvent) {
	type order struct {
		priority   int64
		initiative int
	}
	ranks := map[string]int{}
	for i, e := range scene.Initiative.Entries {
		ranks[e.TokenID] = i + 1
	}
	rules := map[string]order{}
	for _, a := range scene.Areas {
		if a.Aura != nil {
			rank := ranks[a.Aura.TokenID]
			if rank == 0 {
				rank = len(ranks) + 1
			}
			rules[a.ID] = order{a.Aura.Priority, rank}
		}
	}
	slices.SortStableFunc(events, func(a, b auraEvent) int {
		if d := cmp.Compare(a.Fraction, b.Fraction); d != 0 {
			return d
		}
		x, y := rules[a.AreaID], rules[b.AreaID]
		if d := cmp.Compare(y.priority, x.priority); d != 0 {
			return d
		}
		return cmp.Compare(x.initiative, y.initiative)
	})
}

func findAura(scene *Scene, id string) (AreaEffect, bool) {
	for _, a := range scene.Areas {
		if a.ID == id && a.Aura != nil {
			return a, true
		}
	}
	return AreaEffect{}, false
}

func (m *combatManeuver) waitFor(ss *Session, scene *Scene, a AreaEffect, e auraEvent) {
	t := scene.Tokens[e.Target.ID]
	responder := ""
	if !ss.auraNPC(t) {
		for _, id := range t.OwnerIDs {
			if p := ss.Members[id]; p != nil && !p.Revoked && !memberIsGM(p) {
				responder = id
				break
			}
		}
	}
	m.Version++
	m.Wait = &maneuverWait{Event: e, Action: a.Aura.Action, GeometryRevision: a.GeometryRevision, FloorRevision: scene.Floors[t.FloorID].GeometryRevision, Scale: scene.MapTools.Calibration.MetersPerUnit, Responder: responder, Policy: a.Aura.Continuation}
}

func maneuverPath(old Token, c Command) auraPath {
	to := old
	to.X, to.Y = c.Token.X, c.Token.Y
	if c.LookAngle != nil {
		to.LookAngle = *c.LookAngle
	}
	return auraPath{From: old, To: to}
}

func (b *effectClockBatch) beginManeuver(scene *Scene, p *peer, c Command, path auraPath, events []auraEvent) (Token, error) {
	// Existing validation owns authority, turn, heading, geometry and the
	// quoted price. The executor checks affordability as the route unfolds.
	quote := movementPreviewResult{validateIntent: true}
	if _, err := planCombatMove(b.ss, scene, p, c, path.From, &quote); err != nil {
		return path.From, err
	}
	return b.beginValidatedManeuver(scene, p, c, path, events, nil)
}

func (b *effectClockBatch) beginValidatedManeuver(scene *Scene, p *peer, c Command, path auraPath, events []auraEvent, reactions []preparedEvent) (Token, error) {
	if c.Seq == 0 {
		return path.From, fmt.Errorf("Для манёвра нужна надёжная команда")
	}
	b.maneuver = &combatManeuver{
		ID: id(), Author: p.member.ID, Client: c.Client, Sequence: c.Seq, Turn: scene.Initiative.TurnID, RegistryRevision: b.ss.RegistryRevision,
		GeometryRevision: c.CombatMove.GeometryRevision, Scale: c.CombatMove.Scale, Resource: c.CombatMove.Resource,
		Path: path, RawCost: "0", IgnoreObstacles: !peerUsesPlayerProjection(p) && c.IgnoreObstacles,
	}
	return b.advanceManeuver(scene, path.From, events, reactions)
}

// Cumulative unrounded price. Allocate the original millimetre distance
// over fractions of the route, so splitting a neutral route cannot charge
// extra units. Re-evaluate the multiplier after each committed consequence.
func (b *effectClockBatch) maneuverPrice(scene *Scene, from, to Token, terrain *big.Rat) (*big.Rat, int64, error) {
	m := b.maneuver
	if m.Cause != nil {
		rate, left, err := b.ruleMovementPrice(scene, m.Path, m.Cause.Payer, m.Resource)
		if err == nil && terrain != nil {
			rate.Mul(rate, terrain)
		}
		return rate, left, err
	}
	reg, err := b.areaRegistry()
	if err != nil {
		return nil, 0, err
	}
	if !movementLimited(b.ss, scene) && !paidTurns(b.ss, scene) {
		return new(big.Rat), 0, nil
	}
	c := b.ss.CharacterInstances[from.CharacterInstanceID]
	state, err := characterStatsForRegistry(c, reg)
	if err != nil {
		return nil, 0, err
	}
	remaining, maximum, err := movementBudgetFromState(state, m.Resource)
	if err != nil {
		return nil, 0, err
	}
	rate := new(big.Rat)
	if movementLimited(b.ss, scene) && auraPoint(m.Path.From) != auraPoint(m.Path.To) {
		distance, ok := movementCost(scene.MapTools.Calibration, auraPoint(m.Path.From), auraPoint(m.Path.To))
		if !ok {
			return nil, 0, fmt.Errorf("Некорректная длина манёвра")
		}
		mult, err := budgetMultiplier(state, m.Resource)
		if err != nil {
			return nil, 0, err
		}
		if terrain != nil {
			mult = terrain
		} else {
			// Static local modifiers retain their ordinary segment semantics.
			hits, err := movementCrossings(b.ss, scene, from.FloorID, auraPoint(from), auraPoint(to), m.IgnoreObstacles)
			if err != nil {
				return nil, 0, err
			}
			if grants := localCrossingGrants(hits); len(grants) > 0 {
				preset := reg.Presets[c.PresetID]
				local, err := projectSpatialCharacterStats(c, &preset, reg, grants, nil)
				if err != nil {
					return nil, 0, err
				}
				mult, err = budgetMultiplier(local, m.Resource)
				if err != nil {
					return nil, 0, err
				}
			}
		}
		rate.Mul(big.NewRat(distance, 1), mult)
	}
	if paidTurns(b.ss, scene) && headingChange(m.Path.From.LookAngle, m.Path.To.LookAngle) > 0 {
		percent, ok := turnCostPercent(state.StatValues["stat."+m.Resource+".turn_cost_percent"])
		turn, valid := turnCost(maximum, m.Path.From.LookAngle, m.Path.To.LookAngle, percent)
		if !ok || !valid {
			return nil, 0, fmt.Errorf("Некорректная стоимость поворота")
		}
		rate.Add(rate, big.NewRat(turn, 1))
	}
	return rate, remaining, nil
}

func ceilManeuverCost(cost *big.Rat) (int64, error) {
	n, rem := new(big.Int), new(big.Int)
	n.QuoRem(cost.Num(), cost.Denom(), rem)
	if rem.Sign() > 0 {
		n.Add(n, big.NewInt(1))
	}
	if !n.IsInt64() || n.Int64() > defs.MaxSafeInteger {
		return 0, fmt.Errorf("Стоимость манёвра слишком велика")
	}
	return n.Int64(), nil
}

// Returns the actually affordable fraction. It may end before the next
// event after a slow, a resource write or a change to turn cost.
func (b *effectClockBatch) payManeuver(scene *Scene, from Token, goal float64) (float64, error) {
	m := b.maneuver
	to := m.Path.at(goal)
	if m.Resource != "" && m.movementPayer(from) == from.CharacterInstanceID && (m.Cause == nil || m.Cause.Kind == "walk") && slices.ContainsFunc(scene.Areas, b.ss.terrainArea) {
		reg, err := b.areaRegistry()
		if err != nil {
			return m.Fraction, err
		}
		hits, err := movementCrossings(b.ss, scene, from.FloorID, auraPoint(from), auraPoint(to), m.IgnoreObstacles)
		if err != nil {
			return m.Fraction, err
		}
		spans, err := b.ss.terrainSpans(scene, auraPath{from, to}, reg, m.Resource, localCrossingGrants(hits))
		if err != nil {
			return m.Fraction, err
		}
		start := m.Fraction
		for _, span := range spans {
			end := goal
			if span.end < 1 {
				end = start + (goal-start)*span.end
			}
			actual, err := b.payManeuverSpan(scene, from, end, span.multiplier)
			if err != nil || actual < end || end == goal {
				return actual, err
			}
		}
	}
	return b.payManeuverSpan(scene, from, goal, nil)
}

func (b *effectClockBatch) payManeuverSpan(scene *Scene, from Token, goal float64, terrain *big.Rat) (float64, error) {
	m := b.maneuver
	rate, remaining, err := b.maneuverPrice(scene, from, m.Path.at(goal), terrain)
	if err != nil {
		return m.Fraction, err
	}
	raw, ok := new(big.Rat).SetString(m.RawCost)
	if !ok {
		return m.Fraction, fmt.Errorf("Некорректная сохранённая стоимость")
	}
	step := new(big.Rat).Sub(new(big.Rat).SetFloat64(goal), new(big.Rat).SetFloat64(m.Fraction))
	amount := new(big.Rat).Add(raw, new(big.Rat).Mul(step, rate))
	if terrain != nil {
		amount = terrainAmount(amount)
	}
	payer := m.movementPayer(from)
	var held int64
	if payer != "" && m.Resource != "" {
		held = reservedReactionCosts(b.ss, scene, payer, "")[m.Resource]
	}
	available := big.NewRat(m.Paid+max(0, remaining-held), 1)
	if amount.Cmp(available) > 0 {
		// A rounded debit is not permission to move after a block
		// or a change that removed the available budget.
		if rate.Sign() <= 0 || remaining <= held {
			return m.Fraction, nil
		}
		span := new(big.Rat).Quo(new(big.Rat).Sub(available, raw), rate)
		f, _ := span.Float64()
		actual := m.Fraction + f
		if actual <= m.Fraction {
			return m.Fraction, nil
		}
		goal = min(actual, math.Nextafter(goal, m.Fraction))
		amount = available
	}
	cumulative, err := ceilManeuverCost(amount)
	if err != nil {
		return m.Fraction, err
	}
	charge := cumulative - m.Paid
	if charge > 0 {
		c := b.ss.CharacterInstances[payer]
		b.stage(WithResourceCurrent(c, m.Resource, defs.IntegerStatValue(remaining-charge)))
		b.markMechanical(c.ID)
	}
	m.Paid, m.Fraction, m.RawCost = cumulative, goal, amount.RatString()
	return goal, nil
}

func (b *effectClockBatch) maneuverStaticPrefix(scene *Scene, from, to Token, start float64) error {
	m := b.maneuver
	hits, err := movementCrossingsAt(b.ss, scene, from.FloorID, auraPoint(from), auraPoint(to), m.IgnoreObstacles, true)
	if err != nil {
		return err
	}
	var added []crossingHit
	for _, h := range hits {
		if h.Rule.Duration == nil || slices.ContainsFunc(m.Seen, func(p crossingHit) bool {
			return p.Rule.Effect == h.Rule.Effect && *p.Rule.Duration == *h.Rule.Duration
		}) {
			continue
		}
		m.Seen = append(m.Seen, h)
		added = append(added, h)
	}
	if len(m.Seen) > maxSpatialGrants {
		return fmt.Errorf("Слишком много пространственных эффектов")
	}
	return b.applyMovementGrants(scene, from, added, start, m.Fraction)
}

func (b *effectClockBatch) applyMovementGrants(scene *Scene, from Token, added []crossingHit, start, end float64) error {
	cid := from.CharacterInstanceID
	if len(added) == 0 || !b.ss.acceptsSpatial(scene, cid) {
		return nil
	}
	reg, err := b.areaRegistry()
	if err != nil {
		return err
	}
	slices.SortStableFunc(added, func(a, b crossingHit) int {
		if n := cmp.Compare(a.Fraction, b.Fraction); n != 0 {
			return n
		}
		if n := cmp.Compare(a.Rule.Effect, b.Rule.Effect); n != 0 {
			return n
		}
		return cmp.Compare(a.Source, b.Source)
	})
	for _, h := range added {
		if h.Rule.Duration == nil {
			continue
		}
		before := b.ss.CharacterInstances[cid]
		c, err := applyCrossingGrants(b.ss, reg, before, []crossingHit{h})
		if err != nil {
			return err
		}
		b.stage(c)
		b.markMechanical(c.ID)
		if len(c.TimedEffects) < len(before.TimedEffects) {
			if err := b.reconcileEffectSource(c.ID); err != nil {
				return err
			}
		}
		if reg.mechanics.effects[h.Rule.Effect].threat {
			b.npcThreats.add(b.ss, scene, from, auraPoint(from), b.clockTime)
		}
		fraction := start + (end-start)*h.Fraction
		b.captureImpact("", "", c.ID, []string{c.ID}, &fraction)
	}
	return nil
}

// The segment planner can also supply another participant's event here.
// One transaction publishes the endpoint of all executed automatic segments.
func (b *effectClockBatch) advanceManeuver(scene *Scene, from Token, events []auraEvent, reactions []preparedEvent) (Token, error) {
	m := b.maneuver
	areaID := m.areaID()
	b.sweeping = true
	defer func() { b.sweeping = false }()
	if events == nil {
		path := auraPath{From: from, To: m.Path.To}
		reason := "move"
		if m.Cause != nil {
			reason = m.Cause.Kind
		}
		if areaID != "" {
			var err error
			events, err = b.centerEvents(scene, path, false)
			if err != nil {
				return from, err
			}
		} else {
			events = b.ss.auraEvents(scene, &path, reason)
		}
	}
	atBoundary := m.Boundary
	m.Boundary = nil
	if stop, err := b.applyManeuverBoundary(scene, from, atBoundary); stop || err != nil {
		return from, err
	}
	if m.Fraction == 1 {
		b.offerBoundaryReactions(scene, from)
		return from, b.validateAuraMove()
	}
	cause := m.movementReason()
	base := m.Fraction
	if reactions == nil && areaID == "" {
		reactions = b.reactionEvents(scene, auraPath{From: from, To: m.Path.To})
	}
	// Deferred entries follow all interceptions and actual contacts at
	// this same point, including after reload.
	if len(m.ReactionBoundary) > 0 && (len(events) == 0 || events[0].Fraction > 1e-12) && (len(reactions) == 0 || reactions[0].Fraction > 1e-12) && b.offerBoundaryReactions(scene, from) {
		return from, b.validateAuraMove()
	}
	for {
		goal := 1.0
		if len(events) > 0 {
			goal = base + (1-base)*events[0].Fraction
		}
		// Merge the sorted contact streams. Only the next real boundary
		// is committed; a pause discards all future geometry.
		if len(reactions) > 0 {
			goal = min(goal, base+(1-base)*reactions[0].Fraction)
		}
		count := 0
		for count < len(reactions) && math.Abs(base+(1-base)*reactions[count].Fraction-goal) <= 1e-12 {
			count++
		}
		current := reactions[:count]
		reactions = reactions[count:]
		end := m.Path.at(goal)
		limits := b.ss.movementLimits(from, cause)
		limits.ignoreObstacles = m.IgnoreObstacles
		if issue := scene.movementIssue(from.FloorID, auraPoint(from), auraPoint(end), limits); issue != "" {
			// Reject an impossible first stop before committing action costs.
			// A resumed maneuver keeps its prior consequences and payments.
			if m.Version == 0 && len(m.Stops) == 0 {
				return from, fmt.Errorf("%s", issue)
			}
			m.Stopped = true
			b.reactionNotice(scene, m.Author, "Манёвр остановлен. "+issue)
			return from, b.validateAuraMove()
		}
		if areaID == "" {
			if err := b.ss.checkMovementLinks(scene, from, auraPoint(end), cause, b.clockTime); err != nil {
				m.Stopped = true
				b.reactionNotice(scene, m.Author, "Манёвр остановлен. "+err.Error())
				return from, b.validateAuraMove()
			}
		}
		followers, err := b.ss.linkedPaths(scene, from, auraPoint(end), b.clockTime, false, areaID)
		if err != nil {
			if m.Version == 0 && len(m.Stops) == 0 {
				return from, err
			}
			m.Stopped = true
			b.reactionNotice(scene, m.Author, "Манёвр остановлен. "+err.Error())
			return from, b.validateAuraMove()
		}
		start, paid, raw := m.Fraction, m.Paid, m.RawCost
		checkStop := len(limits.passage) != 0 && !limits.ignoreObstacles && scene.ObstacleSettings.Collisions && m.Resource != ""
		var resources map[string]defs.StatValue
		if checkStop {
			// WithResourceCurrent replaces the map on every debit.
			resources = b.ss.CharacterInstances[m.movementPayer(from)].ResourceCurrent
		}
		actual := goal
		if areaID != "" {
			m.Fraction = goal
		} else {
			actual, err = b.payManeuver(scene, from, goal)
		}
		if err != nil {
			return from, err
		}
		end = m.Path.at(actual)
		// Check the actual stop after all terrain spans. The budget can
		// expire exactly between spans, even without a partial span.
		if actual < goal && actual > start && checkStop && scene.obstacleIndex(scene.Floors[from.FloorID], limits.presets).containsPoint(auraPoint(end)) {
			if paid != m.Paid {
				payer := b.ss.CharacterInstances[m.movementPayer(from)]
				payer.ResourceCurrent = resources
				b.stage(payer)
			}
			m.Fraction, m.Paid, m.RawCost = start, paid, raw
			b.reactionNotice(scene, m.Author, "Манёвр остановлен. "+movementPlacementIssue)
			return from, b.validateAuraMove()
		}
		if actual < goal && len(followers) != 0 {
			followers, err = b.ss.followerPaths(scene, from, auraPoint(end), b.clockTime, false)
			if err != nil {
				return from, err
			}
		}
		if m.Cause != nil && areaID == "" && !scene.movementDestinationFreeAt(from, auraPoint(end), b.clockTime, followers...) {
			return from, errRuleMovement
		}
		if areaID != "" {
			if err := b.stageCenter(scene, end); err != nil {
				return from, err
			}
		}
		if err := b.stageFollowers(scene, followers, false); err != nil {
			return from, err
		}
		if areaID == "" {
			if m.Phase == "" {
				b.sight.record(b.ss, scene, auraPath{from, end}, start, actual)
			}
			if err := b.maneuverStaticPrefix(scene, from, end, start); err != nil {
				return from, err
			}
			// Commit static memberships at the actual endpoint, including
			// pauses and affordable prefixes. Future segments stay untouched.
			if len(scene.Areas) != 0 {
				boundary, transit := b.ss.realtimeAreaEntries(scene, from, end)
				if err := b.reconcileRealtimeMove(scene, from, end, boundary, transit); err != nil {
					return from, err
				}
			}
		}
		if len(m.Stops) >= maxManeuverBoundaries {
			return from, fmt.Errorf("Слишком много границ на пути")
		}
		m.Stops = append(m.Stops, maneuverStop{end.X, end.Y, end.LookAngle, actual, m.Paid})
		if actual < goal {
			return end, b.validateAuraMove()
		}
		n := 0
		for n < len(events) && math.Abs(base+(1-base)*events[n].Fraction-goal) <= 1e-12 {
			n++
		}
		if len(m.ReactionSeen)+len(current) > maxManeuverBoundaries {
			return from, fmt.Errorf("Слишком много реакций на пути")
		}
		for _, event := range current {
			if !event.Before && !slices.Contains(m.ReactionBoundary, event.ID) {
				m.ReactionBoundary = append(m.ReactionBoundary, event.ID)
			}
		}
		for _, event := range current {
			if event.Before && b.offerBeforeExit(scene, end, event) {
				return end, b.validateAuraMove()
			}
		}
		if stop, err := b.applyManeuverBoundary(scene, end, events[:n]); stop || err != nil {
			return end, err
		}
		// An automatic grant can turn a stationary candidate into a
		// passenger. Discard its former, now fictitious exit.
		if areaID != "" && goal < 1 && slices.ContainsFunc(events[:n], func(e auraEvent) bool { return e.Enter && b.ss.areaPassenger(areaID, e.Target) }) {
			base = goal
			events, err = b.centerEvents(scene, auraPath{end, m.Path.To}, false)
			if err != nil {
				return end, err
			}
		} else {
			events = events[n:]
		}
		if blocked, err := b.blockedDuringMove(end); blocked || err != nil {
			m.Stopped = blocked
			if err != nil {
				return end, err
			}
			return end, b.validateAuraMove()
		}
		if b.offerBoundaryReactions(scene, end) {
			return end, b.validateAuraMove()
		}
		if goal == 1 {
			return end, b.validateAuraMove()
		}
		from = end
	}
}

func sameManeuverPoint(a, b Token) bool {
	return math.Abs(a.X-b.X) <= 1e-8 && math.Abs(a.Y-b.Y) <= 1e-8
}

func (b *effectClockBatch) applyManeuverBoundary(scene *Scene, at Token, events []auraEvent) (bool, error) {
	m := b.maneuver
	for i, e := range events {
		a, ok := findAura(scene, e.AreaID)
		if !ok {
			continue
		}
		source, ok := a.auraSourceAt(scene, b.clockTime)
		if !ok || source.ID != e.Source.ID {
			continue
		}
		target := scene.tokenAt(e.Target.ID, b.clockTime)
		if source.ID == at.ID && (at.ID != "" || a.ID == m.areaID()) {
			source = at
		}
		if target.ID == at.ID {
			target = at
		}
		if !b.ss.auraTarget(a.Aura, source, target, true) || source.FloorID != target.FloorID ||
			!sameManeuverPoint(source, e.Source) || !sameManeuverPoint(target, e.Target) {
			continue
		}
		ready := b.auraEligible(scene, a, e, a.Aura.Contacts[target.CharacterInstanceID], b.auraClock(scene, a))
		changed, err := b.applyAuraEvent(scene, e)
		if err != nil {
			return false, err
		}
		if b.realtimeCheck != nil {
			return true, b.validateAuraMove()
		}
		if changed && m.Phase == "" {
			fraction := m.Fraction
			b.captureImpact("", "", target.CharacterInstanceID, []string{target.CharacterInstanceID}, &fraction)
		}
		blocked, err := b.blockedDuringMove(at)
		if err != nil {
			return false, err
		}
		if at.ID != "" && target.ID == at.ID && changed && e.Enter && b.ss.areaPassenger(a.ID, target) {
			blocked = true
		}
		// Only combat has a resumable choice. A real-time passage uses
		// the same automatic contact as ordinary real-time movement.
		if m.Wait != nil || b.ss.CombatSceneID == scene.ID && changed && ready && a.Aura.Continuation == "choice" && !blocked && m.Fraction < 1 {
			if m.Wait == nil {
				m.Version++
				m.Choice = true
			}
			if m.Fraction == 1 || m.areaID() != "" {
				m.Boundary = slices.Clone(events[i+1:])
			}
			return true, b.validateAuraMove()
		}
		if blocked || changed && ready && a.Aura.Continuation == "stop" {
			m.Stopped = true
			return true, b.validateAuraMove()
		}
	}
	return false, nil
}

func (m *combatManeuver) step() string {
	if m.Wait != nil && m.Wait.Reaction != nil {
		if m.Wait.Reaction.Progress != nil || m.Wait.Event.Reason == "execute" {
			return "reactionRoll"
		}
		return "reaction"
	}
	if m.Choice {
		return "continue"
	}
	return "roll"
}

func (m *combatManeuver) actionStillValid(ss *Session, scene *Scene) (AreaEffect, bool) {
	if m.Wait == nil || m.RegistryRevision != ss.RegistryRevision || m.Turn != scene.Initiative.TurnID {
		return AreaEffect{}, false
	}
	w := m.Wait
	a, ok := findAura(scene, w.Event.AreaID)
	if !ok || a.Paused || !a.Aura.active(true) || a.GeometryRevision != w.GeometryRevision || a.Aura.Action != w.Action {
		return AreaEffect{}, false
	}
	source, ok := a.auraSource(scene)
	target := scene.Tokens[w.Event.Target.ID]
	if !ok || target.ID == "" || source.ID != w.Event.Source.ID || target.CharacterInstanceID != w.Event.Target.CharacterInstanceID ||
		!ss.auraTarget(a.Aura, source, target, true) || source.FloorID != target.FloorID ||
		w.Scale != scene.MapTools.Calibration.MetersPerUnit || w.FloorRevision != scene.Floors[target.FloorID].GeometryRevision ||
		!sameManeuverPoint(source, w.Event.Source) || !sameManeuverPoint(target, w.Event.Target) {
		return AreaEffect{}, false
	}
	return a, true
}

func (b *effectClockBatch) answerManeuver(scene *Scene, p *peer, c Command, rng dice.DiceRNG) (Token, error) {
	return b.answerManeuverWithServer(scene, p, c, rng, nil)
}

func (b *effectClockBatch) answerManeuverWithServer(scene *Scene, p *peer, c Command, rng dice.DiceRNG, s *Server) (Token, error) {
	saved := scene.Maneuver
	answer := c.ManeuverAnswer
	if saved == nil || saved.Wait == nil && !saved.Choice || answer == nil || c.Seq == 0 || saved.ID != answer.ID || saved.Version != answer.Version || saved.step() != answer.Step ||
		b.ss.CombatSceneID != scene.ID || p.sceneID != scene.ID || !previewContextMatches(p, c) {
		return Token{}, fmt.Errorf("Ответ устарел")
	}
	b.movementStart = saved.Fraction
	m := *saved
	m.Seen = slices.Clone(saved.Seen)
	m.Stops = slices.Clone(saved.Stops)
	m.ReactionSeen = slices.Clone(saved.ReactionSeen)
	m.ReactionBoundary = slices.Clone(saved.ReactionBoundary)
	from := m.currentPose(scene)
	if m.areaID() != "" {
		cause := *m.Cause
		m.Cause = &cause
	}
	gm := memberIsGM(p.member) && !p.playerPreview
	if m.Wait != nil && m.Wait.Reaction != nil {
		if deadline := m.Wait.Reaction.Deadline; !deadline.IsZero() && (b.ss.sceneMode(scene.ID) == frozenTime || !b.ss.gameNow(scene.ID, c.at).Before(deadline) && answer.Choice != "decline") {
			return from, errActionStepStale
		}
		if s == nil {
			return from, fmt.Errorf("Reaction executor unavailable")
		}
		b.maneuver = &m
		return b.answerPrepared(scene, s, p, c, from, rng)
	}
	if m.Choice {
		if !gm && (p.member.ID != m.Author || !peerCanControlToken(p, m.movementActor(scene, from))) {
			return from, fmt.Errorf("Решение доступно автору манёвра")
		}
		if answer.Choice != "continue" && answer.Choice != "stop" && !answer.Cancel {
			return from, fmt.Errorf("Выберите продолжение или остановку")
		}
	} else {
		target := scene.Tokens[m.Wait.Event.Target.ID]
		if !gm && (m.Wait.Responder != p.member.ID || !peerCanControlToken(p, target) || b.ss.auraNPC(target)) {
			return from, fmt.Errorf("Проверка назначена другому участнику")
		}
		if answer.Choice != "" || answer.Cancel && !gm {
			return from, fmt.Errorf("Обязательную проверку может закрыть ведущий")
		}
	}
	b.maneuver = &m
	m.Choice = false
	if answer.Cancel || answer.Choice == "stop" {
		m.Wait = nil
		m.Stopped = true
		if m.Phase == "turn_start" || m.Phase == "turn_end" {
			return from, b.turnAuraEvents(scene, from, m.Phase)
		}
		return from, nil
	}
	policy := ""
	if m.Wait != nil {
		a, valid := m.actionStillValid(b.ss, scene)
		if !valid {
			m.Wait = nil
			if m.Phase == "turn_start" || m.Phase == "turn_end" {
				return from, b.turnAuraEvents(scene, from, m.Phase)
			}
			return from, nil
		}
		policy = m.Wait.Policy
		if m.areaID() != "" && !m.canResume(b.ss, scene, from) {
			m.Wait = nil
			m.Stopped = true
			return from, nil
		}
		if err := b.resolveAuraAction(scene, m.Wait.Event, a.Aura.Action, p.member, rng); err != nil {
			return from, err
		}
		m.Wait = nil
		// All entrants have reached this boundary. Stopping the remaining
		// path must not suppress a simultaneous recipient's mandatory roll.
		if m.areaID() != "" && len(m.Boundary) != 0 {
			events := m.Boundary
			m.Boundary = nil
			if stop, err := b.applyManeuverBoundary(scene, from, events); stop || err != nil {
				return from, err
			}
		}
	}
	if m.Phase == "contact" {
		t := scene.Tokens[scene.Initiative.Active]
		m.Phase = "turn_start"
		m.Path = auraPath{From: t, To: t}
		return from, b.turnAuraEvents(scene, t, m.Phase)
	}
	if m.Phase != "" {
		return from, b.turnAuraEvents(scene, from, m.Phase)
	}
	blocked, err := b.blockedDuringMove(from)
	if err != nil {
		return from, err
	}
	if policy == "stop" || blocked || !m.canResume(b.ss, scene, from) || m.areaID() == "" && saved.Wait != nil && b.ss.areaPassenger(saved.Wait.Event.AreaID, from) {
		m.Stopped = true
		return from, nil
	}
	if policy == "choice" && m.Fraction < 1 {
		m.Version++
		m.Choice = true
		return from, nil
	}
	return b.advanceManeuver(scene, from, nil, nil)
}

func (m *combatManeuver) canResume(ss *Session, scene *Scene, from Token) bool {
	author := ss.Members[m.Author]
	actor := m.movementActor(scene, from)
	if author == nil || author.Revoked || from.CharacterInstanceID != m.Path.From.CharacterInstanceID || !sceneVisible(scene, author) || actor.ID == "" || !memberCanControlToken(author, actor) || ss.tokenCombatError(scene, actor) != nil {
		return false
	}
	if m.Cause != nil {
		reg, err := ss.movementRegistry()
		if m.areaID() != "" {
			a, ok := findAura(scene, m.areaID())
			if !ok || !a.canMoveCenter(ss, scene, actor, ss.Ruleset.actionPlans[m.Cause.Action].movement, m.Cause.AreaRevision) || !memberIsGM(author) && !a.Visible {
				return false
			}
		}
		if err != nil || !grantedReaction(ss.CharacterInstances[m.Cause.Actor], reg, ActionSource{ActionID: m.Cause.Action, SourceID: m.Cause.Source}) ||
			actor.CharacterInstanceID != m.Cause.Actor || actor.FloorID != from.FloorID ||
			from.Hidden && !memberIsGM(author) ||
			m.areaID() == "" && !scene.movementDestinationFreeAt(from, auraPoint(m.Path.To), time.Time{}) || !m.canContinueWalk(ss, scene, author, actor) {
			return false
		}
	}
	at := m.Path.at(m.Fraction)
	return m.Turn == scene.Initiative.TurnID && m.RegistryRevision == ss.RegistryRevision && m.Scale == scene.MapTools.Calibration.MetersPerUnit &&
		m.GeometryRevision == scene.Floors[from.FloorID].GeometryRevision && from.FloorID == at.FloorID &&
		auraPoint(from) == auraPoint(at) && from.LookAngle == at.LookAngle
}

func (m *combatManeuver) movementActor(scene *Scene, from Token) Token {
	if m.Cause != nil {
		return scene.Tokens[m.Cause.ActorToken]
	}
	return from
}

func (b *effectClockBatch) recordManeuverCheck(scene *Scene, author *Member, r ActionExecutionResult) {
	entry := actionJournalEntry{
		ActionEvent: ActionEvent{
			ExecutionID: id(), SceneID: scene.ID, CharacterID: r.Actor.CharacterID, ActionID: r.ActionID,
			UserID: author.ID, AuthorName: author.Name, CharacterName: b.ss.CharacterInstances[r.Actor.CharacterID].Name,
			ActionName: b.ss.Ruleset.Registry.Actions[r.ActionID].Name, Timestamp: time.Now().UTC(),
			WorkflowID: b.maneuver.ID, WorkflowState: "completed", Roll: r.Roll, Outcomes: r.Outcomes, Messages: r.Messages,
		},
		Details: []byte("{}"), Target: r.Target, MessageAccess: messageAccess(r), Checkpoint: true,
	}
	b.checks = append(b.checks, entry)
}

func (b *effectClockBatch) commitManeuverChecks() {
	for i := range b.checks {
		e := &b.checks[i]
		e.Revision = b.ss.ActionRevision + 1
		(&actionCommit{entry: *e}).apply(b.ss)
	}
}

func (b *effectClockBatch) turnAuraEvents(scene *Scene, t Token, phase string) error {
	if t.ID == "" || !scene.hasAuras() {
		return nil
	}
	var events []auraEvent
	for _, a := range scene.Areas {
		if a.Aura == nil || a.Paused || !a.Aura.active(true) || !a.Aura.hasTrigger(phase) || !a.Aura.Contacts[t.CharacterInstanceID].Inside {
			continue
		}
		if b.ss.Ruleset.actionPlans[a.Aura.Action].movementLink && !b.ss.areaPassenger(a.ID, t) {
			continue
		}
		if source, ok := a.auraSource(scene); ok {
			events = append(events, auraEvent{AreaID: a.ID, Source: source, Target: t, Enter: true, Reason: phase})
		}
	}
	if len(events) == 0 {
		return nil
	}
	sortAuraEvents(events)
	sortCombatAuraEvents(scene, events)
	if b.maneuver == nil {
		b.maneuver = &combatManeuver{ID: id(), Turn: scene.Initiative.TurnID, RegistryRevision: b.ss.RegistryRevision, Path: auraPath{t, t}, Phase: phase, RawCost: "0"}
	}
	for _, e := range events {
		if _, err := b.applyAuraEvent(scene, e); err != nil {
			return err
		}
		if b.maneuver.Wait != nil {
			return nil
		}
	}
	return b.validateAuraMove()
}

func (b *effectClockBatch) beginCombatAtAura(scene *Scene, stopped Token) (maptools.InitiativeState, error) {
	e := *b.realtimeCheck
	a, ok := findAura(scene, e.AreaID)
	old := scene.Initiative
	if !ok {
		return old, fmt.Errorf("Источник ауры недоступен")
	}
	// Keep the existing roster and enroll the tokens directly involved.
	draft := old
	draft.Entries = slices.Clone(draft.Entries)
	for _, t := range []Token{stopped, e.Target, e.Source} {
		if t.ID == "" {
			continue
		}
		if !slices.ContainsFunc(draft.Entries, func(v maptools.InitiativeEntry) bool { return v.TokenID == t.ID }) {
			draft.Entries = append(draft.Entries, maptools.InitiativeEntry{TokenID: t.ID})
		}
	}
	scene.Initiative = draft
	original := scene.Tokens[stopped.ID]
	rt := scene.ensureRuntime()
	rt.remove(original)
	scene.Tokens[stopped.ID] = stopped
	rt.add(stopped)
	defer func() {
		rt.remove(stopped)
		scene.Tokens[original.ID] = original
		rt.add(original)
		scene.Initiative = old
	}()
	b.realtimeCheck = nil
	// Starting combat advances the clock. Do not retry the boundary while
	// that transition is preparing the first turn.
	b.sweeping = true
	defer func() { b.sweeping = false }()
	next, err := b.initiative(scene, &maptools.InitiativeCommand{Operation: "start"}, b.clockTime)
	if err != nil {
		return old, err
	}
	scene.Initiative = next
	b.maneuver = &combatManeuver{ID: id(), Turn: next.TurnID, RegistryRevision: b.ss.RegistryRevision, Path: auraPath{stopped, stopped}, Phase: "contact", RawCost: "0"}
	b.maneuver.waitFor(b.ss, scene, a, e)
	b.sweeping = false
	if err := b.reconcileAreaModifiers(true); err != nil {
		return old, err
	}
	return next, nil
}

func (m *combatManeuver) involves(tokenID string) bool {
	return m.Path.From.ID == tokenID || m.Cause != nil && m.Cause.ActorToken == tokenID || m.Suspended != nil && (m.Suspended.Request.ActorTokenID == tokenID || m.Suspended.TargetToken == tokenID) || m.Wait != nil && (m.Wait.Event.Source.ID == tokenID || m.Wait.Event.Target.ID == tokenID)
}

func (b *effectClockBatch) initiativeWithAuras(scene *Scene, cmd *maptools.InitiativeCommand, now time.Time) (maptools.InitiativeState, error) {
	old := scene.Initiative
	if cmd == nil {
		return old, fmt.Errorf("Укажите команду инициативы")
	}
	if cmd.Operation == "announceEvent" {
		return old, b.announceEvent(scene, cmd.EventID)
	}
	if cmd.SkipVersion != 0 && (cmd.Operation != "next" || old.Window != "turn_end" || cmd.SkipVersion != old.WindowVersion || cmd.TurnID != old.TurnID) ||
		cmd.Operation == "next" && old.Window == "turn_end" && cmd.SkipVersion == 0 {
		return old, errTurnActionUnavailable
	}
	if !scene.hasAuras() && old.Window == "" && !old.HasTurnEnd {
		next, err := b.initiative(scene, cmd, now)
		if err == nil && cmd.Operation == "end" {
			scene.Maneuver = nil
		}
		return next, err
	}
	b.clockTime = now
	if b.ss.CombatSceneID == scene.ID && cmd.Operation == "next" && b.requiredTurnAction(scene) {
		return old, errRequiredTurnAction
	}
	if b.ss.CombatSceneID == scene.ID && old.Active != "" && !slices.Contains(old.Acted, scene.Tokens[old.Active].CharacterInstanceID) && (cmd.Operation == "next" || cmd.Operation == "remove" && old.Active == cmd.TokenID) {
		endOptions := cmd.Operation == "next" && cmd.SkipVersion == 0 && old.HasTurnEnd
		if b.ss.sceneMode(scene.ID) == frozenTime {
			return old, fmt.Errorf("симуляция сцены приостановлена")
		}
		old.Window = ""
		if err := b.turnAuraEvents(scene, scene.Tokens[old.Active], "turn_end"); err != nil {
			return old, err
		}
		if b.maneuver != nil && b.maneuver.Wait != nil {
			b.maneuver.EndTurnAfterChecks = endOptions
			scene.Maneuver = b.maneuver
			return old, nil
		}
		b.maneuver = nil
		if endOptions && len(b.ss.turnOptions(scene, "turn_end", false)) != 0 {
			old.Window = "turn_end"
			old.WindowVersion++
			old.WindowDeadline = b.ss.gameNow(scene.ID, now).Add(actionStepLifetime).UnixMilli()
			return old, nil
		}
	}
	next, err := b.initiative(scene, cmd, now)
	if err != nil {
		return old, err
	}
	scene.Maneuver = nil
	if cmd.Operation == "end" {
		// A new battle starts new per-turn and per-round eligibility.
		for i, a := range scene.Areas {
			if a.Aura == nil {
				continue
			}
			for cid, c := range a.Aura.Contacts {
				changed := false
				for j, h := range c.History {
					if h.Turn != "" || h.Round != "" || h.Phase != "" {
						h.Turn, h.Round, h.Phase = "", "", ""
						c.History[j] = h
						changed = true
					}
				}
				if changed {
					b.mutableAura(scene, i).Contacts[cid] = c
				}
			}
		}
		return next, nil
	}
	if next.TurnID != old.TurnID {
		turn, round := combatAuraPeriod(next)
		for i, a := range scene.Areas {
			if a.Aura == nil || a.Aura.Limit == "" {
				continue
			}
			for cid, c := range a.Aura.Contacts {
				if !c.keep(a.Aura.auraRule, b.auraClock(scene, a), true, turn, round) {
					delete(b.mutableAura(scene, i).Contacts, cid)
				}
			}
		}
	}
	if initiativeEdges(scene, old, next).turnStart != "" && b.ss.CombatSceneID == scene.ID {
		scene.Initiative = next
		if err := b.turnAuraEvents(scene, scene.Tokens[next.Active], "turn_start"); err != nil {
			return old, err
		}
		if b.maneuver != nil && b.maneuver.Wait != nil {
			scene.Maneuver = b.maneuver
		}
	}
	return next, nil
}

// Preparation and the end of its turn commit together. A required aura
// check can defer the turn advance until its usual response has resolved.
func (b *effectClockBatch) endPreparedTurn(scene *Scene) error {
	b.maneuver = nil
	scene.Maneuver = nil
	scene.Initiative.Window = ""
	next, err := b.initiativeWithAuras(scene, &maptools.InitiativeCommand{Operation: "next"}, b.clockTime)
	if err != nil {
		return err
	}
	scene.Initiative = next
	if b.maneuver != nil && b.maneuver.Phase == "turn_end" && b.maneuver.Wait != nil {
		b.maneuver.EndTurnAfterChecks = true
	}
	return nil
}

type maneuverRoute struct {
	From geom.ScenePoint `json:"from"`
	To   geom.ScenePoint `json:"to"`
}

type maneuverView struct {
	Route *maneuverRoute `json:"route,omitempty"`
	Melee bool           `json:"melee,omitempty"`

	Progress   *actionProgressView `json:"progress,omitempty"`
	StatNames  map[string]string   `json:"statNames,omitempty"`
	SkipOnly   bool                `json:"skipOnly,omitempty"`
	Interrupt  bool                `json:"interrupt,omitempty"`
	ServerTime int64               `json:"serverTime,omitempty"`
	Deadline   int64               `json:"deadline,omitempty"`
	Frozen     bool                `json:"frozen,omitempty"`
	Costs      []actionModeCost    `json:"costs,omitempty"`
	Reason     string              `json:"reason,omitempty"`
	TargetName string              `json:"targetName,omitempty"`
	CanResume  bool                `json:"canResume,omitempty"`
	Obsolete   bool                `json:"obsolete,omitempty"`
	ID         string              `json:"id"`
	Version    uint64              `json:"version"`
	Step       string              `json:"step"`
	TokenID    string              `json:"tokenId,omitempty"`
	Responder  string              `json:"responder,omitempty"`
	Name       string              `json:"name,omitempty"`
	CanAnswer  bool                `json:"canAnswer,omitempty"`
	CanCancel  bool                `json:"canCancel,omitempty"`
	Paid       int64               `json:"paid,omitempty"`
}

func projectManeuver(ss *Session, scene *Scene, p *peer, v *peerVision) *maneuverView {
	m := scene.Maneuver
	if m == nil || ss.CombatSceneID != scene.ID {
		return nil
	}
	gm := memberIsGM(p.member) && !p.playerPreview
	t := m.currentPose(scene)
	out := &maneuverView{Step: m.step()}
	if m.Author == p.member.ID && m.Phase == "" {
		out.Paid = m.Paid
	}
	if gm || tokenVisibleToPeer(p, t) && t.ID != "" && t.Opacity > 0 && tokenFloorID(scene, t) == currentFloorForPeer(p, scene) && tokenInVision(p, scene, v, t) {
		out.TokenID = t.ID
	}
	if m.Phase == "" && out.TokenID != "" && (gm || m.Author == p.member.ID && peerCanControlToken(p, m.movementActor(scene, t))) && m.Fraction < 1 {
		out.Route = &maneuverRoute{From: auraPoint(m.Path.From), To: auraPoint(m.Path.To)}
	}
	if w := m.Wait; w != nil && w.Reaction != nil && w.Reaction.Intrinsic != nil && w.Reaction.Progress != nil {
		a := audienceForAction(ss, p)
		if p.member.ID == w.Reaction.Owner {
			a.eventTargetTokenID = w.Reaction.eventTargetTokenID(ss, scene, ss.Ruleset.actionPlans[w.Action].reaction)
		}
		if view := projectActionProgress(ss, a, w.Reaction.Progress); view != nil {
			out.ID, out.Version, out.Progress = m.ID, m.Version, view
			return out
		}
		if m.Author == p.member.ID {
			out.Step = "waiting"
			return out
		}
		return nil
	}
	responder := m.Author
	if m.Wait != nil {
		responder = m.Wait.Responder
	}
	respondent := m.movementActor(scene, t)
	if m.Wait != nil {
		respondent = scene.Tokens[m.Wait.Event.Target.ID]
	}
	canAnswer := gm || respondent.ID != "" && responder == p.member.ID && peerCanControlToken(p, respondent)
	if !canAnswer && (m.Wait == nil || m.Wait.Reaction == nil) {
		if m.Author != p.member.ID {
			return nil
		}
		out.Step = "waiting"
		return out
	}
	if responder != "" {
		if member := ss.Members[responder]; member != nil && !member.Revoked {
			out.Responder = member.Name
		}
	}
	if responder == "" {
		out.Responder = "Ведущий"
	}
	if m.Wait != nil && m.Wait.Reaction != nil {
		if until := m.Wait.Reaction.Deadline; !until.IsZero() {
			out.Deadline, out.ServerTime, out.Frozen = until.UnixMilli(), ss.gameNow(scene.ID, time.Now()).UnixMilli(), ss.sceneMode(scene.ID) == frozenTime
		}
		if !canAnswer {
			if m.Author != p.member.ID {
				return nil
			}
			out.Step, out.Responder = "waiting", ""
			return out
		}
	}
	if canAnswer {
		out.ID, out.Version = m.ID, m.Version
		out.CanAnswer = !out.Frozen && (out.Deadline == 0 || out.ServerTime < out.Deadline)
		out.CanCancel = gm && !m.Choice
		if p.member.ID == m.Author || gm && (m.Wait == nil || m.Wait.Reaction == nil) {
			out.Paid = m.Paid
		}
		out.CanResume = m.Choice && m.canResume(ss, scene, t)
		if m.Choice {
			if m.Cause != nil && m.RegistryRevision == ss.RegistryRevision {
				out.Name = ss.Ruleset.Registry.Actions[m.Cause.Action].Name
			}
			if out.TokenID != "" {
				out.TargetName = t.Name
			}
			out.Reason = "Пройденный участок сохранён. Без ответа движение закончится здесь."
			if !out.CanResume {
				out.Reason = "Условия изменились. Продолжить путь нельзя"
			} else if m.areaID() != "" {
				names := m.visiblePassengers(ss, scene, p, v, gm)
				if len(names) == 1 {
					out.Reason += " С областью переместится " + names[0] + "."
				} else if len(names) > 1 {
					out.Reason += " С областью переместятся " + strings.Join(names, ", ") + "."
				}
			}
		}
		if m.Wait != nil {
			if f := m.Wait.Reaction; f != nil {
				out.Name = ss.Ruleset.Registry.Actions[f.Request.ActionID].Name
				out.CanCancel = gm
				costs, err := reactionPrice(ss, scene, *f)
				out.Costs = costs
				if len(costs) > 0 {
					out.StatNames = make(map[string]string, len(costs))
					for _, cost := range costs {
						out.StatNames[cost.StatID] = ss.Ruleset.Registry.Stats[cost.StatID].Name
					}
				}
				out.SkipOnly = gm && f.Owner != p.member.ID && !f.Deadline.IsZero()
				out.Obsolete = !m.reactionFrameValid(ss, scene, *f) || err != nil
				if f.Progress != nil {
					out.Reason = "Продолжение действия"
				} else {
					out.Reason = map[string]string{"exit": "Цель покидает зону", "appearance": "Цель обнаружена в секторе", "enter": "Цель вошла в зону", "defend": "Объявлено действие против персонажа"}[m.Wait.Event.Reason]
				}
				if f.Intrinsic != nil && f.Progress == nil {
					out.Melee = ss.Ruleset.actionPlans[f.Request.ActionID].spatialPolicy.category == "melee"
					out.Reason = ss.CharacterInstances[f.Request.CharacterID].Name + " · До выхода цели из зоны. При пропуске движение продолжится"
				}
				if rule := ss.Ruleset.actionPlans[f.Request.ActionID].reaction; rule != nil && rule.Interrupt != "" && m.Suspended != nil {
					out.Interrupt = true
					out.Reason = "Прервать действие до применения. При пропуске оно продолжится"
				}
				target := scene.Tokens[f.TargetToken]
				if gm || target.ID != "" && tokenVisibleToPeer(p, target) && tokenFloorID(scene, target) == currentFloorForPeer(p, scene) && tokenInVision(p, scene, v, target) {
					out.TargetName = target.Name
				}
				return out
			}
			if _, valid := m.actionStillValid(ss, scene); valid {
				action := ss.Ruleset.Registry.Actions[m.Wait.Action]
				out.Name = action.Name
				out.Reason = "Контакт с областью. " + action.Description
				if m.Phase == "turn_end" {
					out.Reason = "Конец хода. " + action.Description
				}
				if action.Description == "" {
					out.Reason += "Бросок без затрат."
				}
				if m.Phase == "" {
					out.Reason += " Без ответа манёвр прервётся, пройденный путь сохранится."
				}
				if gm || tokenVisibleToPeer(p, respondent) && respondent.Opacity > 0 &&
					tokenFloorID(scene, respondent) == currentFloorForPeer(p, scene) && tokenInVision(p, scene, v, respondent) {
					out.TargetName = respondent.Name
				}
			} else {
				out.Name = "Условия проверки изменились"
				out.Obsolete = true
			}
		}
	}
	return out
}

func (s *Server) publishManeuverState(ss *Session, scene *Scene, t Token, stops []maneuverStop) {
	s.publishMapState(ss, scene)
	if len(stops) == 0 {
		return
	}
	for p := range s.peers {
		// Intermediate coordinates can identify a hidden area or an unseen
		// responder. Players already receive the authoritative endpoint.
		if p.session == ss.ID && p.sceneID == scene.ID && sceneVisible(scene, p.member) && memberIsGM(p.member) && !p.playerPreview {
			s.send(p, map[string]any{"type": "maneuverStops", "sceneId": scene.ID, "tokenId": t.ID, "floorId": t.FloorID, "stops": stops})
		}
	}
}

// Validate the persisted execution envelope without requiring its original
// ruleset or target to still exist. Such windows close through the regular
// answer path when their conditions changed while waiting.
func validateManeuvers(ss *Session) error {
	for _, scene := range ss.Scenes {
		m := scene.Maneuver
		if m == nil {
			continue
		}
		validSource := scene.Tokens[m.Path.From.ID].ID != ""
		if m.areaID() != "" {
			validSource = m.Path.From.ID == "" && m.Path.To.ID == "" && scene.Tokens[m.Cause.ActorToken].ID != "" && defs.ValidateID(m.areaID()) == nil && m.Cause.Payer == ""
		}
		if ss.CombatSceneID != scene.ID || m.ID == "" || m.Version == 0 || m.Choice == (m.Wait != nil) ||
			m.Turn == "" || !validSource || !geom.ValidNumber(m.Fraction) || m.Fraction < 0 || m.Fraction > 1 ||
			len(m.RawCost) > 4096 || len(m.Stops) > maxManeuverBoundaries || len(m.Seen) > maxSpatialGrants || len(m.Boundary) > maxManeuverBoundaries || len(m.ReactionSeen) > maxManeuverBoundaries || len(m.ReactionBoundary) > maxPreparedActions ||
			m.Paid < 0 || m.Paid > defs.MaxSafeInteger {
			return fmt.Errorf("invalid stored maneuver on scene %s", scene.ID)
		}
		if w := m.Wait; w != nil && w.Reaction != nil && w.Reaction.Intrinsic != nil && w.Reaction.Progress != nil {
			p := w.Reaction.Progress
			if p.SceneID != scene.ID || p.CampaignID != ss.ID || p.OwnerID != w.Reaction.Owner || p.Request.ActionID != w.Action || p.Compound == nil ||
				p.Definition == ss.RegistryRevision && validateActionCallState(ss.Ruleset.actionPlans, p, p, 1) != nil {
				return fmt.Errorf("invalid movement reply")
			}
		}
		amount, ok := new(big.Rat).SetString(m.RawCost)
		if !ok || amount.Sign() < 0 {
			return fmt.Errorf("invalid stored maneuver price")
		}
		paid, err := ceilManeuverCost(amount)
		if err != nil || m.Paid != paid {
			return fmt.Errorf("stored maneuver price does not match debit")
		}
		for _, hit := range m.Seen {
			if hit.Rule.Duration == nil {
				return fmt.Errorf("invalid stored crossing grant")
			}
		}
	}
	return nil
}

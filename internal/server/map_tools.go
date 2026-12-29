package server

import (
	"fmt"
	"maps"
	"math"
	"slices"
	"sort"
	"time"

	"planar/internal/maptools"
)

// Calibration changes the default for future tokens only. A separate
// diameter edit scales placed tokens by a common factor across all floors.
func rescaleSceneTokens(old maptools.MapToolSettings, next *maptools.MapToolSettings, tokens map[string]Token) map[string]Token {
	base := maptools.NormalizedMapTools(old).DefaultTokenSize
	factor := next.Calibration.MetersPerUnit
	if factor <= 0 {
		return nil
	}
	if factor != old.Calibration.MetersPerUnit {
		next.DefaultTokenSize = min(maptools.MaxTokenSize, max(maptools.MinTokenSize, .75/factor))
		next.DefaultTokenMeters = next.DefaultTokenSize * factor
		return nil
	}
	target := next.DefaultTokenSize
	if target == base {
		return nil
	}

	smallest, largest := base, base
	for _, token := range tokens {
		smallest = min(smallest, token.Size)
		largest = max(largest, token.Size)
	}
	multiplier := min(max(target/base, maptools.MinTokenSize/smallest), maptools.MaxTokenSize/largest)
	next.DefaultTokenSize = min(maptools.MaxTokenSize, max(maptools.MinTokenSize, base*multiplier))
	next.DefaultTokenMeters = next.DefaultTokenSize * factor
	if multiplier == 1 || len(tokens) == 0 {
		return nil
	}
	resized := make(map[string]Token, len(tokens))
	for id, token := range tokens {
		token.Size = min(maptools.MaxTokenSize, max(maptools.MinTokenSize, token.Size*multiplier))
		resized[id] = token
	}
	return resized
}

type initiativeViewEntry struct {
	maptools.InitiativeEntry
	Name      string `json:"name"`
	NeedsRoll bool   `json:"needsRoll,omitempty"`
	Waiting   bool   `json:"waiting,omitempty"`
}

type initiativePosition struct {
	FloorID string  `json:"floorId"`
	X       float64 `json:"x"`
	Y       float64 `json:"y"`
	Size    float64 `json:"size"`
}

func turnPosition(scene *Scene, t Token) initiativePosition {
	return initiativePosition{FloorID: tokenFloorID(scene, t), X: t.X, Y: t.Y, Size: t.Size}
}

type initiativeView struct {
	Window             *turnWindowView         `json:"window,omitempty"`
	Cycles             bool                    `json:"cycles,omitempty"`
	Rolling            bool                    `json:"rolling,omitempty"`
	Events             []rulesetEventView      `json:"events,omitempty"`
	ExitPreview        bool                    `json:"exitPreview,omitempty"`
	RealtimeMoveEpoch  uint64                  `json:"realtimeMoveEpoch,omitempty"`
	Preparations       []preparationView       `json:"preparations,omitempty"`
	Maneuver           *maneuverView           `json:"maneuver,omitempty"`
	SettingsRevision   uint64                  `json:"settingsRevision"`
	ActionRollMode     string                  `json:"actionRollMode,omitempty"`
	TurnIndicator      string                  `json:"turnIndicator,omitempty"`
	ActivePosition     *initiativePosition     `json:"activePosition,omitempty"`
	TurnID             string                  `json:"turnId,omitempty"`
	TurnCost           *TurnCostRule           `json:"turnCost,omitempty"`
	MovementResource   string                  `json:"movementResource,omitempty"`
	MovementPolicy     maptools.MovementPolicy `json:"movementPolicy"`
	MovementTurn       string                  `json:"movementTurn,omitempty"`
	MovementReady      []string                `json:"movementReady,omitempty"`
	MovementUsed       []string                `json:"movementUsed,omitempty"`
	TurnActions        []*actionProgressView   `json:"turnActions,omitempty"`
	InCombat           bool                    `json:"inCombat"`
	OtherCombat        bool                    `json:"otherCombat,omitempty"`
	ElapsedMS          int64                   `json:"elapsedMs,omitempty"`
	EffectTimeDisabled bool                    `json:"effectTimeDisabled"`
	RealIntervalMS     int64                   `json:"realIntervalMs"`
	Processed          bool                    `json:"processed,omitempty"`
	Entries            []initiativeViewEntry   `json:"entries"`
	Active             string                  `json:"active"`
	Round              int                     `json:"round"`
	RoundSeconds       float64                 `json:"roundSeconds"`
}

func currentInitiative(scene *Scene) maptools.InitiativeState {
	v := scene.Initiative
	v.Entries = make([]maptools.InitiativeEntry, 0, len(scene.Initiative.Entries))
	for _, e := range scene.Initiative.Entries {
		if _, ok := scene.Tokens[e.TokenID]; ok {
			v.Entries = append(v.Entries, e)
		}
	}
	if v.RoundSeconds == 0 {
		v.RoundSeconds = 6
	}
	if len(v.Entries) == 0 {
		v.Rolling = false
		v.Active = ""
		v.Round = 0
	} else if v.Active != "" {
		if _, ok := scene.Tokens[v.Active]; !ok {
			v.Active = v.Entries[0].TokenID
		}
	}
	return v
}

func applyInitiative(scene *Scene, c *maptools.InitiativeCommand) (maptools.InitiativeState, bool) {
	return editInitiative(scene, currentInitiative(scene), c, false)
}

func sortInitiative(entries []maptools.InitiativeEntry) {
	sort.SliceStable(entries, func(i, j int) bool { return entries[i].Score > entries[j].Score })
}

func editInitiative(scene *Scene, v maptools.InitiativeState, c *maptools.InitiativeCommand, cycles bool) (maptools.InitiativeState, bool) {
	if c == nil {
		return v, false
	}
	index := func(token string) int {
		for i, e := range v.Entries {
			if e.TokenID == token {
				return i
			}
		}
		return -1
	}
	switch c.Operation {
	case "move":
		from, target := index(c.TokenID), index(c.TargetTokenID)
		if from < 0 || target < 0 || from == target {
			return v, false
		}
		to := target
		if c.After {
			to++
		}
		if from < to {
			to--
		}
		if from == to {
			return v, false
		}
		entry := v.Entries[from]
		rest := slices.Delete(v.Entries, from, from+1)
		// With cycles the score is a remaining balance, independent of priority.
		if !cycles {
			if to < len(rest) {
				entry.Score = min(1e9, rest[to].Score+1)
				if to > 0 {
					entry.Score = min(entry.Score, rest[to-1].Score)
				}
			} else {
				entry.Score = max(-1e9, rest[to-1].Score-1)
			}
		}
		v.Entries = slices.Insert(rest, to, entry)
	case "set", "add":
		if _, ok := scene.Tokens[c.TokenID]; !ok || !maptools.RegionNumber(c.Score) {
			return v, false
		}
		i := index(c.TokenID)
		if c.Operation == "add" && (i >= 0 || c.Score != 0) {
			return v, false
		}
		if i >= 0 {
			if cycles && v.Entries[i].PendingRoll != c.TurnID {
				return v, false
			}
			if v.Entries[i].PendingRoll != "" {
				acceptCycleScore(scene, v.Entries, c.TokenID, c.Score)
			} else {
				v.Entries[i].Score = c.Score
			}
		} else {
			if len(v.Entries) >= maptools.MaxInitiativeEntries || cycles && c.TurnID != "" {
				return v, false
			}
			entry := maptools.InitiativeEntry{TokenID: c.TokenID, Score: c.Score}
			if v.Rolling && c.Operation == "add" {
				entry.PendingRoll = id()
				cid := scene.Tokens[c.TokenID].CharacterInstanceID
				for _, previous := range v.Entries {
					if cid != "" && scene.Tokens[previous.TokenID].CharacterInstanceID == cid && previous.PendingRoll == "" {
						entry.Score, entry.PendingRoll = previous.Score, ""
						break
					}
				}
			}
			v.Entries = append(v.Entries, entry)
		}
		sortInitiative(v.Entries)
	case "remove":
		i := index(c.TokenID)
		if i < 0 {
			return v, false
		}
		v.Entries = append(v.Entries[:i], v.Entries[i+1:]...)
		if v.Active == c.TokenID {
			v.Active = ""
			if len(v.Entries) > 0 {
				if i >= len(v.Entries) {
					i = 0
					v.Round++
				}
				v.Active = v.Entries[i].TokenID
			}
		}
		if len(v.Entries) == 0 {
			v.Round = 0
			v.Rolling = false
		}
	case "start":
		v.Active = ""
		v.Round = 0
		if len(v.Entries) > 0 {
			v.Active = v.Entries[0].TokenID
			v.Round = 1
		}
		v.Acted = nil
		v.ElapsedMS = 0
		v.RoundSpanMS = 0
		v.Processed = false
	case "combatSettings":
		if c.CombatSettings == nil {
			return v, false
		}
	case "combatOptions":
		if c.ActionRollMode == "" && c.TurnIndicator == "" {
			return v, false
		}
	case "movementPolicy":
		if c.MovementPolicy == nil {
			return v, false
		}
	case "effectTime":
		if c.EffectTimeDisabled == nil {
			return v, false
		}
	case "interval":
		if !maptools.ValidClockSeconds(c.RoundSeconds, true) {
			return v, false
		}
	case "next":
		if len(v.Entries) == 0 {
			return v, false
		}
		if v.Rolling {
			break
		}
		i := index(v.Active) + 1
		if v.Round == 0 {
			v.Round = 1
		}
		if i >= len(v.Entries) {
			i = 0
			v.Round++
		}
		v.Active = v.Entries[i].TokenID
	case "previous":
		if v.Processed {
			return v, false
		}
		i := index(v.Active)
		if i < 0 {
			return v, false
		}
		if i == 0 {
			if v.Round <= 1 {
				return v, false
			}
			v.Round--
			i = len(v.Entries)
		}
		v.Active = v.Entries[i-1].TokenID
	case "reset", "end":
		if v.Rolling {
			v.Rolling = false
			for i := range v.Entries {
				v.Entries[i].PendingRoll = ""
			}
		}
		v.Acted = nil
		v.Processed = false
		v.ElapsedMS = 0
		v.RoundSpanMS = 0
		v.Active = ""
		v.Round = 0
	case "clear":
		v.Entries = nil
		v.Active = ""
		v.Round = 0
	case "duration":
		if !maptools.ValidClockSeconds(c.RoundSeconds, false) {
			return v, false
		}
		v.RoundSeconds = c.RoundSeconds
	default:
		return v, false
	}
	return v, maptools.ValidInitiative(v)
}

func (b *effectClockBatch) initiative(scene *Scene, cmd *maptools.InitiativeCommand, now time.Time) (maptools.InitiativeState, error) {
	b.clockTime = now
	old := currentInitiative(scene)
	rule := b.ss.Ruleset.initiative
	draft := old
	draft.Entries = slices.Clone(old.Entries)
	next, ok := editInitiative(scene, draft, cmd, rule != nil)
	if !ok {
		return old, fmt.Errorf("некорректное изменение инициативы")
	}
	ss := b.ss
	active := ss.CombatSceneID == scene.ID
	if cmd.Operation == "next" && active && b.requiredTurnAction(scene) {
		return old, errRequiredTurnAction
	}
	if ss.sceneMode(scene.ID) == frozenTime && cmd.Operation != "end" {
		return old, fmt.Errorf("симуляция сцены приостановлена")
	}
	// Evaluate first-turn costs and refills with the new roster, even
	// before the transaction commits the initiative and its clock indexes.
	if ss.sim != nil && (cmd.Operation == "start" || active && (cmd.Operation == "add" || cmd.Operation == "set")) {
		before := ss.sim.battle
		defer func() { ss.sim.battle = before }()
	}
	switch cmd.Operation {
	case "add", "set":
		if cid := scene.Tokens[cmd.TokenID].CharacterInstanceID; active && cid != "" && !ss.inBattle(cid) {
			if err := b.enterBattle(scene, now, cid); err != nil {
				return old, err
			}
			if ss.sim != nil {
				ss.sim.battle = ss.combatants()
				ss.sim.battle[cid] = true
				if len(ss.sim.links[cid]) > 0 {
					if err := b.reconcileAreaScope(true, map[string]bool{cid: true}); err != nil {
						return old, err
					}
				}
			}
		}
		// An empty battle already stops realtime movement, but has no turn yet.
		if active && len(old.Entries) == 0 {
			next.Active = next.Entries[0].TokenID
			next.Round = 1
			if rule != nil {
				openCycleRolls(&next)
				if cmd.Operation == "set" {
					next.Entries[0].PendingRoll = ""
				}
			}
		}
	case "start":
		if ss.CombatSceneID != "" {
			return old, fmt.Errorf("в кампании уже идёт бой")
		}
		if !maptools.ValidClockSeconds(next.RoundSeconds, false) {
			return old, fmt.Errorf("укажите длительность раунда с точностью до миллисекунды")
		}
		if err := b.enterBattle(scene, now, ""); err != nil {
			return old, err
		}
		ss.CombatSceneID = scene.ID
		if ss.sim != nil {
			ss.sim.battle = ss.combatants()
		}
		if scene.hasAuras() || ss.sim != nil && len(ss.sim.links) > 0 {
			if err := b.reconcileAreaModifiers(true); err != nil {
				return old, err
			}
		}
		next.RoundSpanMS = int64(math.Round(next.RoundSeconds * 1000))
		if rule != nil && len(next.Entries) > 0 {
			openCycleRolls(&next)
		}
	case "end":
		if !active {
			return old, fmt.Errorf("бой не начат")
		}
		// A live actor will rebase only newly real timers on publication.
		if ss.sim == nil {
			for id := range ss.timedRecipients {
				for ref := range ss.characterReferences[id] {
					if ref.SceneID != scene.ID {
						continue
					}
					c := cloneCharacterInstance(ss.CharacterInstances[id])
					for i := range c.TimedEffects {
						c.TimedEffects[i].anchor = now
					}
					b.stage(c)
					break
				}
			}
		}
		b.resetAreaAnchors(now, scene)
		ss.CombatSceneID = ""
		if scene.hasAuras() {
			if err := b.reconcileAreaModifiers(true); err != nil {
				return old, err
			}
		}
	case "combatSettings":
		if ss.CombatSceneID != "" && (!maps.Equal(cmd.CombatSettings.Refills, ss.CombatSettings.Refills) || !maps.EqualFunc(cmd.CombatSettings.Costs, ss.CombatSettings.Costs, func(a, b map[string]float64) bool { return maps.Equal(a, b) })) {
			return old, fmt.Errorf("Стоимость и восстановление ресурсов изменяются вне боя")
		}
		if err := validateCombatSettings(ss, *cmd.CombatSettings); err != nil {
			return old, err
		}
		if cmd.CombatSettings.Revision != ss.CombatSettings.Revision {
			return old, fmt.Errorf("Настройки изменились, откройте их заново")
		}
		oldRefills := ss.CombatSettings.Refills
		nextSettings := *cmd.CombatSettings
		if nextSettings.ActionRollMode == "" {
			nextSettings.ActionRollMode = ss.CombatSettings.ActionRollMode
		}
		if nextSettings.TurnIndicator == "" {
			nextSettings.TurnIndicator = ss.CombatSettings.TurnIndicator
		}
		ss.CombatSettings = nextSettings
		ss.CombatSettings.Revision++
		if !maps.Equal(oldRefills, nextSettings.Refills) {
			ss.rebuildBoundaryRefills()
		}
	case "combatOptions":
		if err := validateCombatOptions(cmd.ActionRollMode, cmd.TurnIndicator); err != nil {
			return old, err
		}
		if cmd.ActionRollMode != "" {
			ss.CombatSettings.ActionRollMode = cmd.ActionRollMode
		}
		if cmd.TurnIndicator != "" {
			ss.CombatSettings.TurnIndicator = cmd.TurnIndicator
		}
	case "movementPolicy":
		if ss.CombatSceneID != "" {
			return old, fmt.Errorf("Настройки перемещения изменяются вне боя")
		}
		ss.MovementPolicy = *cmd.MovementPolicy
	case "effectTime":
		if ss.CombatSceneID != "" {
			return old, fmt.Errorf("учёт времени изменяется вне боя")
		}
		if ss.EffectTimeDisabled != *cmd.EffectTimeDisabled {
			if !ss.EffectTimeDisabled {
				if err := b.advanceReal(now, true, true); err != nil {
					return old, err
				}
			}
			for id := range ss.timedRecipients {
				c := cloneCharacterInstance(ss.CharacterInstances[id])
				for i := range c.TimedEffects {
					c.TimedEffects[i].anchor = now
					if d := ss.Ruleset.Registry.mechanics.effects[c.TimedEffects[i].EffectID]; d == nil || d.tickIntervalMS == 0 {
						c.TimedEffects[i].ProgressMS = 0
					}
				}
				b.stage(c)
			}
			b.resetAreaAnchors(now, nil)
			ss.EffectTimeDisabled = *cmd.EffectTimeDisabled
		}
	case "interval":
		if err := b.changeInterval(int64(math.Round(cmd.RoundSeconds*1000)), now); err != nil {
			return old, err
		}
	case "next", "remove":
		if cmd.Operation == "remove" && (!active || old.Active == next.Active) {
			break
		}
		if !active {
			return old, fmt.Errorf("сначала начните бой")
		}
		if old.Rolling {
			if err := rule.startCycle(&next); err != nil {
				return old, err
			}
			break
		}
		cid := scene.Tokens[old.Active].CharacterInstanceID
		ms := old.RoundSpanMS
		if err := b.reconcileAreaModifiers(false); err != nil {
			return old, err
		}
		if cid != "" && initiativeEdges(scene, old, next).turnEnd != "" {
			if err := b.advance(cid, now, ms, true, false, false); err != nil {
				return old, err
			}
			if err := b.areaCombatTurn(scene, cid, ms); err != nil {
				return old, err
			}
			if err := b.refillBudgets(cid, "turn_end"); err != nil {
				return old, err
			}
			if err := b.deliverEffectBoundary(effectBoundary{At: "turn_end", Scene: scene.ID, Character: cid}, old.TurnID, ms); err != nil {
				return old, err
			}
			next.Acted = append(slices.Clone(old.Acted), cid)
		}
		next.Processed = true
		if rule != nil && len(next.Entries) > 0 {
			if err := rule.selectNext(scene, old, &next); err != nil {
				return old, err
			}
		}
	case "clear", "reset":
		if active {
			return old, fmt.Errorf("сначала завершите бой")
		}
	case "previous":
		if active {
			return old, fmt.Errorf("возврат хода во время боя недоступен")
		}
	}
	edges := initiativeEdges(scene, old, next)
	if active && edges.roundEnd {
		if err := b.areaCombatRound(scene, old.RoundSpanMS); err != nil {
			return old, err
		}
		if err := b.reconcileExpiry(); err != nil {
			return old, err
		}
		if err := b.deliverEffectBoundary(effectBoundary{At: "round_end", Scene: scene.ID}, "", old.RoundSpanMS); err != nil {
			return old, err
		}
		if !ss.EffectTimeDisabled {
			next.ElapsedMS += old.RoundSpanMS
		}
		next.RoundSpanMS = int64(math.Round(next.RoundSeconds * 1000))
		next.Acted = nil
		if rule != nil {
			if err := rule.newRound(b, scene, &next); err != nil {
				return old, err
			}
			edges = initiativeEdges(scene, old, next)
		}
	}
	// All personal start consumers use the same confirmed transition.
	if ss.CombatSceneID == scene.ID && edges.advance {
		cid := scene.Tokens[next.Active].CharacterInstanceID
		if edges.roundStart {
			if err := b.deliverEffectBoundary(effectBoundary{At: "round_start", Scene: scene.ID}, "", next.RoundSpanMS); err != nil {
				return old, err
			}
		}
		if err := b.refillAtBoundary(edges, cid); err != nil {
			return old, err
		}
		if edges.turnStart != "" && cid != "" {
			if err := b.deliverEffectBoundary(effectBoundary{At: "turn_start", Scene: scene.ID, Character: cid}, "", next.RoundSpanMS); err != nil {
				return old, err
			}
			if err := b.advancePhase(cid, now, next.RoundSpanMS, true, false, false, true); err != nil {
				return old, err
			}
			if err := b.areaCombatTurnPhase(scene, cid, next.RoundSpanMS, true); err != nil {
				return old, err
			}
			if err := b.refillBudgets(cid, "turn_start"); err != nil {
				return old, err
			}
		}
		if err := b.reconcileAreaModifiers(b.areaMembershipChanged); err != nil {
			return old, err
		}
	}
	if edges.advance || cmd.Operation == "start" || cmd.Operation == "end" {
		next.TurnID = id()
		next.TurnActions = nil
		next.TurnUsed, next.HasTurnEnd = nil, false
		next.Window, next.WindowVersion, next.WindowDeadline = "", 0, 0
	}
	if ss.CombatSceneID != scene.ID || next.Active == "" {
		next.TurnID = ""
	}
	if err := b.beginMovementTurn(scene, old, &next, cmd.Operation); err != nil {
		return old, err
	}
	if edges.turnStart != "" && ss.CombatSceneID == scene.ID {
		ss.openTurnActions(scene, scene.Tokens[edges.turnStart], &next)
	}
	if !maptools.ValidInitiative(next) {
		return old, fmt.Errorf("превышен предел трекера")
	}
	return next, nil
}

func projectInitiative(ss *Session, scene *Scene, player bool) initiativeView {
	v := currentInitiative(scene)
	out := initiativeView{InCombat: ss.CombatSceneID != "" && ss.CombatSceneID == scene.ID, OtherCombat: !player && ss.CombatSceneID != "" && ss.CombatSceneID != scene.ID, Processed: v.Processed, ElapsedMS: v.ElapsedMS, RealIntervalMS: ss.realInterval(), EffectTimeDisabled: ss.EffectTimeDisabled, Entries: make([]initiativeViewEntry, 0, len(v.Entries)), Round: v.Round, RoundSeconds: v.RoundSeconds}
	out.ExitPreview = out.InCombat && ss.Ruleset.exitRadius > 0
	out.Cycles, out.Rolling = ss.Ruleset.initiative != nil, v.Rolling
	if !player && ss.Ruleset.Registry.mechanics != nil {
		out.Events = ss.Ruleset.Registry.mechanics.eventOptions
	}
	out.TurnID = v.TurnID
	out.RealtimeMoveEpoch = scene.RealtimeMoveEpoch
	out.SettingsRevision = ss.CombatSettings.Revision
	out.ActionRollMode = ss.CombatSettings.ActionRollMode
	out.TurnIndicator = ss.CombatSettings.TurnIndicator
	out.MovementResource = movementResourceID(ss.Ruleset.Registry.Stats)
	out.TurnCost = rulesetTurnCost(ss)
	out.MovementPolicy = ss.MovementPolicy
	out.MovementTurn = v.MovementTurn
	for _, e := range v.Entries {
		t, exists := scene.Tokens[e.TokenID]
		if !exists || player && t.Hidden {
			continue
		}
		name := ss.CharacterInstances[t.CharacterInstanceID].Name
		if name == "" {
			name = t.Name
		}
		entry := initiativeViewEntry{InitiativeEntry: e, Name: name, NeedsRoll: e.PendingRoll != ""}
		if player {
			entry.PendingRoll = ""
		}
		if out.Cycles && out.InCombat && !entry.NeedsRoll && e.TokenID != v.Active {
			eligible, _ := ss.Ruleset.initiative.admits(e.Score)
			entry.Waiting = !eligible
		}
		out.Entries = append(out.Entries, entry)
		if slices.Contains(v.MovementReady, t.CharacterInstanceID) {
			out.MovementReady = append(out.MovementReady, e.TokenID)
		}
		if slices.Contains(v.MovementUsed, t.CharacterInstanceID) {
			out.MovementUsed = append(out.MovementUsed, e.TokenID)
		}
		if v.Active == e.TokenID {
			out.Active = v.Active
			if out.InCombat && out.TurnIndicator == "arrow" {
				position := turnPosition(scene, t)
				out.ActivePosition = &position
			}
		}
	}
	return out
}

func initiativeContains(scene *Scene, tokenID string) bool {
	if scene == nil {
		return false
	}
	for _, e := range scene.Initiative.Entries {
		if e.TokenID == tokenID {
			return true
		}
	}
	return false
}

func (s *Server) publishMapState(ss *Session, scene *Scene) {
	for p := range s.peers {
		if p.session == ss.ID && p.sceneID == scene.ID && sceneVisible(scene, p.member) {
			s.sendMapState(ss, scene, p)
		}
	}
}

func (s *Server) sendMapState(ss *Session, scene *Scene, p *peer) {
	floor := currentFloorForPeer(p, scene)
	view := visionForPeer(ss, scene, p, floor)
	player := peerUsesPlayerProjection(p)
	message := map[string]any{"type": "mapState", "sceneId": scene.ID, "revision": scene.Revision, "mapTools": maptools.NormalizedMapTools(scene.MapTools), "initiative": projectInitiativeForPeer(ss, scene, p, player, view), "combatHud": combatHUD(ss, scene, p.member, p)}
	if ss.CombatSceneID == scene.ID {
		message["movementWalls"] = projectMovementWalls(ss, scene, floor, p.region, view, player)
	}
	s.send(p, message)
}

// A per-connection token bucket limits incoming fan-out without involving the
// reliable outbox, the scene spatial index, or the persistence scheduler.
func (p *peer) allowMapEvent(now time.Time) bool {
	if p.mapEventAt.IsZero() {
		p.mapEventBudget = 40
	} else {
		p.mapEventBudget = math.Min(40, p.mapEventBudget+now.Sub(p.mapEventAt).Seconds()*25)
	}
	p.mapEventAt = now
	if p.mapEventBudget < 1 {
		return false
	}
	p.mapEventBudget--
	return true
}

func (s *Server) mapEventCommand(ss *Session, p *peer, c Command) {
	scene := ss.Scenes[p.sceneID]
	if !sceneVisible(scene, p.member) || c.SceneID != p.sceneID || c.FloorID != p.floorID || scene.Floors[c.FloorID].ID == "" {
		return
	}
	reject := func(message string) {
		s.send(p, map[string]any{"type": "mapError", "sceneId": scene.ID, "floorId": c.FloorID, "message": message})
	}
	now := time.Now()
	if c.Type == "mapSync" {
		// A full drawing snapshot can be substantially larger than a delta.
		if !p.mapSyncAt.IsZero() && now.Sub(p.mapSyncAt) < 500*time.Millisecond {
			return
		}
		p.mapSyncAt = now
		var batches []maptools.MapInk
		if f := scene.mapInk[c.FloorID]; f != nil {
			batches = f.Batches
		}
		// Copy slice header; existing batches and points are immutable. Subsequent
		// appends cannot change the contents visible to the websocket writer.
		s.send(p, map[string]any{"type": "mapInkSnapshot", "sceneId": scene.ID, "floorId": c.FloorID, "batches": batches, "inkOverBudget": maptools.MapInkOverBudget(scene.mapInk[c.FloorID])})
		return
	}
	e := c.MapEvent
	if !p.allowMapEvent(now) || e == nil || len(e.ID) > 80 || len(e.Stroke) > 80 {
		return
	}
	player := peerUsesPlayerProjection(p)
	settings := maptools.NormalizedMapTools(scene.MapTools)
	switch e.Kind {
	case "ink":
		if player && settings.BlockDrawing {
			reject("Ведущий запретил рисование")
			return
		}
		if e.ID == "" || !maptools.ValidMapInk(e.Ink) {
			reject("Некорректный штрих")
			return
		}
		if scene.mapInk == nil {
			scene.mapInk = make(map[string]*maptools.MapInkFloor)
		}
		f := scene.mapInk[c.FloorID]
		if f == nil {
			f = &maptools.MapInkFloor{}
			scene.mapInk[c.FloorID] = f
		}
		// A client can name its gesture, never the history entry or its position.
		ink := *e.Ink
		ink.Stroke = ""
		if !player {
			entry, err := s.beginInkEdit(ss, scene, p, c)
			if err != nil {
				reject(err.Error())
				return
			}
			ink.Stroke = entry
		}
		f.LastOrder++
		ink.Order = f.LastOrder
		// Eraser color is unused; do not retain arbitrary client strings.
		if ink.Erase {
			ink.Color = ""
		}
		e = &maptools.MapEvent{Kind: "ink", ID: e.ID, Ink: &ink}
		f.Batches = append(f.Batches, *e.Ink)
		f.Points += len(e.Ink.Points)
	case "clear":
		if player {
			reject("Очистка холста доступна ведущему")
			return
		}
		delete(scene.mapInk, c.FloorID)
		// Clearing releases the whole canvas, including redo buffers for this floor.
		for key, entry := range ss.edits {
			if entry.Kind == inkEditKind && entry.SceneID == scene.ID && entry.Floor == c.FloorID {
				delete(ss.edits, key)
			}
		}
		s.publishEdits(ss, scene.ID)
		e = &maptools.MapEvent{Kind: "clear"}
	case "laser":
		if player && settings.BlockLaser {
			return
		}
		if !maptools.ValidMapPoint(e.B) {
			return
		}
		e = &maptools.MapEvent{Kind: "laser", ID: e.ID, B: e.B}
	case "ruler":
		if !maptools.ValidMapPoint(e.A) || !maptools.ValidMapPoint(e.B) {
			return
		}
		e = &maptools.MapEvent{Kind: "ruler", ID: e.ID, A: e.A, B: e.B}
	case "emote":
		token, ok := scene.Tokens[e.ID]
		if !ok || e.Emote < 1 || e.Emote > 6 || !previewContextMatches(p, c) ||
			tokenFloorID(scene, token) != c.FloorID || !peerCanControlToken(p, token) {
			return
		}
		// The sender starts immediately. Echoing would restart the two-second animation.
		event := &maptools.MapEvent{Kind: "emote", ID: token.ID, Emote: e.Emote}
		msg := map[string]any{"type": "mapEvent", "sceneId": scene.ID, "floorId": c.FloorID, "event": event}
		for other := range s.peers {
			if other != p && other.session == ss.ID && other.sceneID == scene.ID && other.floorID == c.FloorID &&
				!other.invalidated && sceneVisible(scene, other.member) && other.region != nil &&
				tokenIntersectsRegion(token, *other.region) && viewerCanSeeToken(ss, scene, other, token, true) {
				other.enqueue(msg)
			}
		}
		return
	case "end": // End a pointer/ruler gesture immediately.
		e = &maptools.MapEvent{Kind: "end"}
	default:
		return
	}
	s.broadcastMapEvent(ss, scene, p, c.FloorID, e, nil)
}

func (s *Server) broadcastMapEvent(ss *Session, scene *Scene, p *peer, floor string, e *maptools.MapEvent, batches []maptools.MapInk) {
	if p.mapSender == "" {
		p.mapSender = id()
	}
	msg := map[string]any{"type": "mapEvent", "sceneId": scene.ID, "floorId": floor, "sender": p.mapSender, "memberId": p.member.ID, "event": e}
	if batches != nil {
		msg["batches"] = batches
	}
	transient := e.Kind == "laser" || e.Kind == "ruler" || e.Kind == "end"
	if !transient {
		msg["inkOverBudget"] = maptools.MapInkOverBudget(scene.mapInk[floor])
	}
	for other := range s.peers {
		if other.session != ss.ID || other.sceneID != scene.ID || other.floorID != floor || !sceneVisible(scene, other.member) {
			continue
		}
		if transient {
			if !other.invalidated {
				other.enqueue(msg)
			}
		} else {
			s.send(other, msg)
		}
	}
}

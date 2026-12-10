package main

import (
	"fmt"
	"maps"
	"math"
	"slices"
	"sort"
	"time"
)

const (
	warnMapInkPoints     = 12000 // Per floor, including eraser operations.
	warnMapInkBatches    = 2048
	maxMapInkBatchPoints = 48
	maxInitiativeEntries = 128
	minTokenSize         = .01
	maxTokenSize         = 1024
	defaultTokenSize     = 80
)

// Calibration is expressed in scene coordinates, never viewport/device pixels.
// A zero calibration means that no physical distance is known yet. CellSize
// is the independently chosen visual grid spacing in scene units.
type MapCalibration struct {
	MetersPerUnit float64    `json:"metersPerUnit"`
	CellSize      float64    `json:"cellSize"`
	Origin        ScenePoint `json:"origin"`
}

// distanceMeters is the canonical server-side distance for future range and
// movement rules. A missing scale is explicit instead of assuming grid units.
func (c MapCalibration) distanceMeters(a, b ScenePoint) (float64, bool) {
	if !(c.MetersPerUnit > 0) || !validMapPoint(a) || !validMapPoint(b) {
		return 0, false
	}
	d := math.Hypot(b.X-a.X, b.Y-a.Y) * c.MetersPerUnit
	return d, !math.IsInf(d, 0) && !math.IsNaN(d)
}

type MapToolSettings struct {
	Calibration        MapCalibration `json:"calibration"`
	Unit               string         `json:"unit"`
	BlockDrawing       bool           `json:"blockDrawing"`
	BlockLaser         bool           `json:"blockLaser"`
	GridHidden         bool           `json:"gridHidden,omitempty"`
	DefaultTokenSize   float64        `json:"defaultTokenSize"`
	DefaultTokenMeters float64        `json:"defaultTokenMeters,omitempty"`
}

type MapToolPatch struct {
	Calibration      *MapCalibration `json:"calibration,omitempty"`
	Unit             *string         `json:"unit,omitempty"`
	BlockDrawing     *bool           `json:"blockDrawing,omitempty"`
	BlockLaser       *bool           `json:"blockLaser,omitempty"`
	GridHidden       *bool           `json:"gridHidden,omitempty"`
	DefaultTokenSize *float64        `json:"defaultTokenSize,omitempty"`
}

func normalizedMapTools(v MapToolSettings) MapToolSettings {
	if v.Unit == "" {
		v.Unit = "m"
	}
	if v.DefaultTokenSize == 0 {
		v.DefaultTokenSize = defaultTokenSize
	}
	return v
}

func validMapTools(v MapToolSettings) bool {
	v = normalizedMapTools(v)
	c := v.Calibration
	if v.Unit != "m" && v.Unit != "ft" && v.Unit != "cm" {
		return false
	}
	if !validTokenSize(v.DefaultTokenSize) || math.IsNaN(v.DefaultTokenMeters) || v.DefaultTokenMeters < 0 || v.DefaultTokenMeters > maxTokenSize*1e8 {
		return false
	}
	if c == (MapCalibration{}) {
		return true
	}
	return regionNumber(c.Origin.X) && regionNumber(c.Origin.Y) && regionNumber(c.CellSize) && c.CellSize >= .01 && c.CellSize <= 1e8 && c.MetersPerUnit >= 1e-12 && c.MetersPerUnit <= 1e8 && c.CellSize*c.MetersPerUnit <= 1e9
}

func patchMapTools(old MapToolSettings, p *MapToolPatch) (MapToolSettings, bool) {
	if p == nil {
		return old, false
	}
	next := normalizedMapTools(old)
	if p.Calibration != nil {
		next.Calibration = *p.Calibration
	}
	if p.Unit != nil {
		if *p.Unit == "" {
			return old, false
		}
		next.Unit = *p.Unit
	}
	if p.BlockDrawing != nil {
		next.BlockDrawing = *p.BlockDrawing
	}
	if p.BlockLaser != nil {
		next.BlockLaser = *p.BlockLaser
	}
	if p.GridHidden != nil {
		next.GridHidden = *p.GridHidden
	}
	if p.DefaultTokenSize != nil {
		if *p.DefaultTokenSize == 0 {
			return old, false
		}
		next.DefaultTokenSize = *p.DefaultTokenSize
	}
	if !validMapTools(next) {
		return old, false
	}
	if p.DefaultTokenSize != nil && next.Calibration.MetersPerUnit > 0 {
		next.DefaultTokenMeters = next.DefaultTokenSize * next.Calibration.MetersPerUnit
	}
	return next, true
}

func validTokenSize(size float64) bool {
	return size >= minTokenSize && size <= maxTokenSize
}

// Keep one multiplier for the whole scene so individual size adjustments
// survive a default size change or recalibration, including at the size limits.
func rescaleSceneTokens(old MapToolSettings, next *MapToolSettings, tokens map[string]Token) map[string]Token {
	base := normalizedMapTools(old).DefaultTokenSize
	factor := next.Calibration.MetersPerUnit
	if factor <= 0 {
		return nil
	}
	target := next.DefaultTokenSize
	if factor != old.Calibration.MetersPerUnit {
		if next.DefaultTokenMeters == 0 {
			next.DefaultTokenMeters = 1
			if old.Calibration.MetersPerUnit > 0 && base != defaultTokenSize {
				// A nonstandard default in a previously calibrated scene was set explicitly.
				next.DefaultTokenMeters = base * old.Calibration.MetersPerUnit
			}
		}
		target = next.DefaultTokenMeters / factor
	}
	if target == base {
		return nil
	}

	smallest, largest := base, base
	for _, token := range tokens {
		smallest = min(smallest, token.Size)
		largest = max(largest, token.Size)
	}
	multiplier := min(max(target/base, minTokenSize/smallest), maxTokenSize/largest)
	next.DefaultTokenSize = min(maxTokenSize, max(minTokenSize, base*multiplier))
	if multiplier == 1 || len(tokens) == 0 {
		return nil
	}
	resized := make(map[string]Token, len(tokens))
	for id, token := range tokens {
		token.Size = min(maxTokenSize, max(minTokenSize, token.Size*multiplier))
		resized[id] = token
	}
	return resized
}

// Initiative order is independent of the camera/floor. Only public token names
// are projected to players. Entries reference tokens rather than characters.
type InitiativeEntry struct {
	TokenID string  `json:"tokenId"`
	Score   float64 `json:"score"`
}
type InitiativeState struct {
	TurnID        string            `json:"turnId,omitempty"`
	MovementTurn  string            `json:"movementTurn,omitempty"`
	MovementReady []string          `json:"movementReady,omitempty"`
	MovementUsed  []string          `json:"movementUsed,omitempty"`
	MovementRound []string          `json:"movementRound,omitempty"`
	RoundSpanMS   int64             `json:"roundSpanMs,omitempty"` // fixed when the round opens
	Acted         []string          `json:"acted,omitempty"`       // character ids whose personal turn ended this round
	ElapsedMS     int64             `json:"elapsedMs,omitempty"`
	Processed     bool              `json:"processed,omitempty"`
	Entries       []InitiativeEntry `json:"entries"`
	Active        string            `json:"active"`
	Round         int               `json:"round"`
	RoundSeconds  float64           `json:"roundSeconds,omitempty"`
}
type InitiativeCommand struct {
	CombatSettings     *CombatSettings `json:"combatSettings,omitempty"`
	ActionRollMode     string          `json:"actionRollMode,omitempty"`
	TurnIndicator      string          `json:"turnIndicator,omitempty"`
	TurnID             string          `json:"turnId,omitempty"`
	Round              int             `json:"round,omitempty"`
	MovementPolicy     *MovementPolicy `json:"movementPolicy,omitempty"`
	EffectTimeDisabled *bool           `json:"effectTimeDisabled,omitempty"`
	Operation          string          `json:"operation"`
	TokenID            string          `json:"tokenId,omitempty"`
	Score              float64         `json:"score,omitempty"`
	RoundSeconds       float64         `json:"roundSeconds,omitempty"`
}
type initiativeViewEntry struct {
	InitiativeEntry
	Name string `json:"name"`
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
	SettingsRevision   uint64                `json:"settingsRevision"`
	ActionRollMode     string                `json:"actionRollMode,omitempty"`
	TurnIndicator      string                `json:"turnIndicator,omitempty"`
	ActivePosition     *initiativePosition   `json:"activePosition,omitempty"`
	TurnID             string                `json:"turnId,omitempty"`
	TurnCost           *TurnCostRule         `json:"turnCost,omitempty"`
	MovementResource   string                `json:"movementResource,omitempty"`
	MovementPolicy     MovementPolicy        `json:"movementPolicy"`
	MovementTurn       string                `json:"movementTurn,omitempty"`
	MovementReady      []string              `json:"movementReady,omitempty"`
	MovementUsed       []string              `json:"movementUsed,omitempty"`
	InCombat           bool                  `json:"inCombat"`
	OtherCombat        bool                  `json:"otherCombat,omitempty"`
	ElapsedMS          int64                 `json:"elapsedMs,omitempty"`
	EffectTimeDisabled bool                  `json:"effectTimeDisabled"`
	RealIntervalMS     int64                 `json:"realIntervalMs"`
	Processed          bool                  `json:"processed,omitempty"`
	Entries            []initiativeViewEntry `json:"entries"`
	Active             string                `json:"active"`
	Round              int                   `json:"round"`
	RoundSeconds       float64               `json:"roundSeconds"`
}

func validInitiative(v InitiativeState) bool {
	if len(v.TurnID) > 128 || len(v.MovementReady) > maxInitiativeEntries || len(v.MovementUsed) > maxInitiativeEntries || len(v.MovementRound) > maxInitiativeEntries || len(v.MovementTurn) > 128 || v.RoundSpanMS < 0 || v.RoundSpanMS > 86400000 || len(v.Acted) > maxInitiativeEntries || v.ElapsedMS < 0 || len(v.Entries) > maxInitiativeEntries || v.Round < 0 || v.Round > 1000000000 || !regionNumber(v.RoundSeconds) || v.RoundSeconds < 0 || v.RoundSeconds > 86400 {
		return false
	}
	seen := make(map[string]bool, len(v.Entries))
	for _, e := range v.Entries {
		if e.TokenID == "" || len(e.TokenID) > 128 || seen[e.TokenID] || !regionNumber(e.Score) {
			return false
		}
		seen[e.TokenID] = true
	}
	return v.Active == "" || seen[v.Active]
}

func currentInitiative(scene *Scene) InitiativeState {
	v := scene.Initiative
	v.Entries = make([]InitiativeEntry, 0, len(scene.Initiative.Entries))
	for _, e := range scene.Initiative.Entries {
		if _, ok := scene.Tokens[e.TokenID]; ok {
			v.Entries = append(v.Entries, e)
		}
	}
	if v.RoundSeconds == 0 {
		v.RoundSeconds = 6
	}
	if len(v.Entries) == 0 {
		v.Active = ""
		v.Round = 0
	} else if v.Active != "" {
		if _, ok := scene.Tokens[v.Active]; !ok {
			v.Active = v.Entries[0].TokenID
		}
	}
	return v
}

func applyInitiative(scene *Scene, c *InitiativeCommand) (InitiativeState, bool) {
	v := currentInitiative(scene)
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
	case "set":
		if _, ok := scene.Tokens[c.TokenID]; !ok || !regionNumber(c.Score) {
			return v, false
		}
		i := index(c.TokenID)
		if i >= 0 {
			v.Entries[i].Score = c.Score
		} else {
			if len(v.Entries) >= maxInitiativeEntries {
				return v, false
			}
			v.Entries = append(v.Entries, InitiativeEntry{c.TokenID, c.Score})
		}
		sort.SliceStable(v.Entries, func(i, j int) bool { return v.Entries[i].Score > v.Entries[j].Score })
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
		}
	case "start":
		if len(v.Entries) == 0 {
			return v, false
		}
		v.Active = v.Entries[0].TokenID
		v.Round = 1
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
		if !validClockSeconds(c.RoundSeconds, true) {
			return v, false
		}
	case "next":
		if len(v.Entries) == 0 {
			return v, false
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
		if !validClockSeconds(c.RoundSeconds, false) {
			return v, false
		}
		v.RoundSeconds = c.RoundSeconds
	default:
		return v, false
	}
	return v, validInitiative(v)
}

func validClockSeconds(seconds float64, real bool) bool {
	minimum := 0.001
	if real {
		minimum = 1
	}
	return regionNumber(seconds) && seconds >= minimum && seconds <= 86400 && math.Abs(seconds*1000-math.Round(seconds*1000)) < 1e-7
}

func (b *effectClockBatch) initiative(scene *Scene, cmd *InitiativeCommand, now time.Time) (InitiativeState, error) {
	b.clockTime = now
	old := currentInitiative(scene)
	next, ok := applyInitiative(scene, cmd)
	if !ok {
		return old, fmt.Errorf("некорректное изменение инициативы")
	}
	ss := b.ss
	active := ss.CombatSceneID == scene.ID
	switch cmd.Operation {
	case "start":
		if ss.CombatSceneID != "" {
			return old, fmt.Errorf("в кампании уже идёт бой")
		}
		if !validClockSeconds(next.RoundSeconds, false) {
			return old, fmt.Errorf("укажите длительность раунда с точностью до миллисекунды")
		}
		if err := b.advanceReal(now, true, true); err != nil {
			return old, err
		}
		ss.CombatSceneID = scene.ID
		next.RoundSpanMS = int64(math.Round(next.RoundSeconds * 1000))
	case "end":
		if !active {
			return old, fmt.Errorf("бой не начат")
		}
		for id := range ss.timedRecipients {
			c := cloneCharacterInstance(ss.CharacterInstances[id])
			if len(c.TimedEffects) == 0 {
				continue
			}
			for i := range c.TimedEffects {
				c.TimedEffects[i].anchor = now
				if d := ss.Ruleset.Registry.mechanics.effects[c.TimedEffects[i].EffectID]; d == nil || d.tickIntervalMS == 0 {
					c.TimedEffects[i].ProgressMS = 0
				}
			}
			b.stage(c)
		}
		b.resetAreaAnchors(now)
		ss.CombatSceneID = ""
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
		nextSettings := *cmd.CombatSettings
		if nextSettings.ActionRollMode == "" {
			nextSettings.ActionRollMode = ss.CombatSettings.ActionRollMode
		}
		if nextSettings.TurnIndicator == "" {
			nextSettings.TurnIndicator = ss.CombatSettings.TurnIndicator
		}
		ss.CombatSettings = nextSettings
		ss.CombatSettings.Revision++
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
			b.resetAreaAnchors(now)
			ss.EffectTimeDisabled = *cmd.EffectTimeDisabled
		}
	case "interval":
		if ss.CombatSceneID == "" {
			if err := b.advanceReal(now, true, true); err != nil {
				return old, err
			}
		}
		ss.RealIntervalMS = int64(math.Round(cmd.RoundSeconds * 1000))
	case "next", "remove":
		if cmd.Operation == "remove" && (!active || old.Active == next.Active) {
			break
		}
		if !active {
			return old, fmt.Errorf("сначала начните бой")
		}
		cid := scene.Tokens[old.Active].CharacterInstanceID
		ms := old.RoundSpanMS
		if err := b.reconcileAreaModifiers(false); err != nil {
			return old, err
		}
		if cid != "" && !slices.Contains(old.Acted, cid) {
			if err := b.advance(cid, now, ms, true, false, false); err != nil {
				return old, err
			}
			if err := b.areaCombatTurn(scene, cid, ms); err != nil {
				return old, err
			}
			if err := b.refillBudgets(cid, "turn_end"); err != nil {
				return old, err
			}
			next.Acted = append(slices.Clone(old.Acted), cid)
		}
		next.Processed = true
	case "clear", "reset":
		if active {
			return old, fmt.Errorf("сначала завершите бой")
		}
	case "previous":
		if active {
			return old, fmt.Errorf("возврат хода во время боя недоступен")
		}
	}
	if active && old.Round > 0 && next.Round > old.Round {
		b.areaCombatRound(scene, old.RoundSpanMS)
		if err := b.reconcileAreaModifiers(b.areaMembershipChanged); err != nil {
			return old, err
		}
		if !ss.EffectTimeDisabled {
			next.ElapsedMS += old.RoundSpanMS
		}
		next.RoundSpanMS = int64(math.Round(next.RoundSeconds * 1000))
		next.Acted = nil
	}
	// A start-phase effect is charged once per character per round, before movement refill.
	if ss.CombatSceneID == scene.ID && (cmd.Operation == "start" || cmd.Operation == "next" || cmd.Operation == "remove" && old.Active != next.Active) {
		cid := scene.Tokens[next.Active].CharacterInstanceID
		if cid != "" && !slices.Contains(next.Acted, cid) {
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
	if cmd.Operation == "start" || cmd.Operation == "next" || old.Active != next.Active || old.Round != next.Round {
		next.TurnID = id()
	}
	if ss.CombatSceneID != scene.ID {
		next.TurnID = ""
	}
	if err := b.beginMovementTurn(scene, old, &next, cmd.Operation); err != nil {
		return old, err
	}
	if !validInitiative(next) {
		return old, fmt.Errorf("превышен предел трекера")
	}
	return next, nil
}

func projectInitiative(ss *Session, scene *Scene, player bool) initiativeView {
	v := currentInitiative(scene)
	out := initiativeView{InCombat: ss.CombatSceneID != "" && ss.CombatSceneID == scene.ID, OtherCombat: !player && ss.CombatSceneID != "" && ss.CombatSceneID != scene.ID, Processed: v.Processed, ElapsedMS: v.ElapsedMS, RealIntervalMS: ss.realInterval(), EffectTimeDisabled: ss.EffectTimeDisabled, Entries: make([]initiativeViewEntry, 0, len(v.Entries)), Round: v.Round, RoundSeconds: v.RoundSeconds}
	out.TurnID = v.TurnID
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
		out.Entries = append(out.Entries, initiativeViewEntry{e, name})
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
	view := visionForPeer(ss, scene, p, currentFloorForPeer(p, scene))
	s.send(p, map[string]any{"type": "mapState", "sceneId": scene.ID, "revision": scene.Revision, "mapTools": normalizedMapTools(scene.MapTools), "initiative": projectInitiativeForPeer(ss, scene, p, peerUsesPlayerProjection(p), view), "combatHud": combatHUD(ss, scene, p.member, p)})
}

// Shared drawing is intentionally runtime-only. A bounded, ordered log of
// vector batches is replayed only on entering a floor or reconnecting.
// Every peer may erase; erase operations use the same authoritative ordering.
type MapInk struct {
	Points []ScenePoint `json:"points"`
	Width  float64      `json:"width"`
	Color  string       `json:"color,omitempty"`
	Erase  bool         `json:"erase,omitempty"`
}
type mapInkFloor struct {
	Batches []MapInk
	Points  int
}

// The former aggregate limits are advisory; individual batch validation
// and per-connection rate limiting still apply.
func mapInkOverBudget(f *mapInkFloor) bool {
	return f != nil && (f.Points > warnMapInkPoints || len(f.Batches) > warnMapInkBatches)
}

type MapEvent struct {
	Kind string     `json:"kind"`
	ID   string     `json:"id,omitempty"`
	Ink  *MapInk    `json:"ink,omitempty"`
	A    ScenePoint `json:"a"`
	B    ScenePoint `json:"b"`
}

func validMapPoint(p ScenePoint) bool { return regionNumber(p.X) && regionNumber(p.Y) }
func validMapInk(v *MapInk) bool {
	if v == nil || len(v.Points) == 0 || len(v.Points) > maxMapInkBatchPoints || !regionNumber(v.Width) || v.Width < .01 || v.Width > 4096 {
		return false
	}
	if !v.Erase {
		switch v.Color {
		case "#f4f4f4", "#ff5b67", "#ffcc55", "#65d68a", "#65b9ff", "#c899ff", "#20252a":
		default:
			return false
		}
	}
	for _, p := range v.Points {
		if !validMapPoint(p) {
			return false
		}
	}
	return true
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
		var batches []MapInk
		if f := scene.mapInk[c.FloorID]; f != nil {
			batches = f.Batches
		}
		// Copy slice header; existing batches and points are immutable. Subsequent
		// appends cannot change the contents visible to the websocket writer.
		s.send(p, map[string]any{"type": "mapInkSnapshot", "sceneId": scene.ID, "floorId": c.FloorID, "batches": batches, "inkOverBudget": mapInkOverBudget(scene.mapInk[c.FloorID])})
		return
	}
	e := c.MapEvent
	if !p.allowMapEvent(now) || e == nil || len(e.ID) > 80 {
		return
	}
	player := peerUsesPlayerProjection(p)
	settings := normalizedMapTools(scene.MapTools)
	switch e.Kind {
	case "ink":
		if player && settings.BlockDrawing {
			reject("Ведущий запретил рисование")
			return
		}
		if e.ID == "" || !validMapInk(e.Ink) {
			reject("Некорректный штрих")
			return
		}
		if scene.mapInk == nil {
			scene.mapInk = make(map[string]*mapInkFloor)
		}
		f := scene.mapInk[c.FloorID]
		if f == nil {
			f = &mapInkFloor{}
			scene.mapInk[c.FloorID] = f
		}
		// Eraser color is unused; do not retain arbitrary client strings.
		if e.Ink.Erase {
			e.Ink.Color = ""
		}
		e = &MapEvent{Kind: "ink", ID: e.ID, Ink: e.Ink}
		f.Batches = append(f.Batches, *e.Ink)
		f.Points += len(e.Ink.Points)
	case "clear":
		if player {
			reject("Очистка холста доступна ведущему")
			return
		}
		delete(scene.mapInk, c.FloorID)
		e = &MapEvent{Kind: "clear"}
	case "laser":
		if player && settings.BlockLaser {
			return
		}
		if !validMapPoint(e.B) {
			return
		}
		e = &MapEvent{Kind: "laser", ID: e.ID, B: e.B}
	case "ruler":
		if !validMapPoint(e.A) || !validMapPoint(e.B) {
			return
		}
		e = &MapEvent{Kind: "ruler", ID: e.ID, A: e.A, B: e.B}
	case "end": // End a pointer/ruler gesture immediately.
		e = &MapEvent{Kind: "end"}
	default:
		return
	}
	if p.mapSender == "" {
		p.mapSender = id()
	}
	msg := map[string]any{"type": "mapEvent", "sceneId": scene.ID, "floorId": c.FloorID, "sender": p.mapSender, "memberId": p.member.ID, "event": e}
	if e.Kind == "ink" || e.Kind == "clear" {
		msg["inkOverBudget"] = mapInkOverBudget(scene.mapInk[c.FloorID])
	}
	for other := range s.peers {
		if other.session != ss.ID || other.sceneID != scene.ID || other.floorID != c.FloorID || !sceneVisible(scene, other.member) {
			continue
		}
		if e.Kind == "laser" || e.Kind == "ruler" || e.Kind == "end" {
			select {
			case other.out <- msg:
			default:
			}
		} else {
			s.send(other, msg)
		}
	}
}

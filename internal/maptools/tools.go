package maptools

import (
	"math"

	defs "planar/internal/definition"
	geom "planar/internal/geometry"
)

const (
	WarnMapInkPoints     = 12000 // Per floor, including eraser operations.
	warnMapInkBatches    = 2048
	maxMapInkBatchPoints = 48
	MaxInitiativeEntries = 128
	MinTokenSize         = .01
	MaxTokenSize         = 1024
	DefaultTokenSize     = 80
)

// Calibration is expressed in scene coordinates, never viewport/device pixels.
// A zero calibration means that no physical distance is known yet. CellSize
// is the independently chosen visual grid spacing in scene units.
type MapCalibration struct {
	MetersPerUnit float64         `json:"metersPerUnit"`
	CellSize      float64         `json:"cellSize"`
	Origin        geom.ScenePoint `json:"origin"`
}

// distanceMeters is the canonical server-side distance for future range and
// movement rules. A missing scale is explicit instead of assuming grid units.
func (c MapCalibration) DistanceMeters(a, b geom.ScenePoint) (float64, bool) {
	if !(c.MetersPerUnit > 0) || !ValidMapPoint(a) || !ValidMapPoint(b) {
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

func NormalizedMapTools(v MapToolSettings) MapToolSettings {
	if v.Unit == "" {
		v.Unit = "m"
	}
	if v.DefaultTokenSize == 0 {
		v.DefaultTokenSize = DefaultTokenSize
	}
	return v
}

func ValidMapTools(v MapToolSettings) bool {
	v = NormalizedMapTools(v)
	c := v.Calibration
	if v.Unit != "m" && v.Unit != "ft" && v.Unit != "cm" {
		return false
	}
	if !ValidTokenSize(v.DefaultTokenSize) || math.IsNaN(v.DefaultTokenMeters) || v.DefaultTokenMeters < 0 || v.DefaultTokenMeters > MaxTokenSize*1e8 {
		return false
	}
	if c == (MapCalibration{}) {
		return true
	}
	return RegionNumber(c.Origin.X) && RegionNumber(c.Origin.Y) && RegionNumber(c.CellSize) && c.CellSize >= .01 && c.CellSize <= 1e8 && c.MetersPerUnit >= 1e-12 && c.MetersPerUnit <= 1e8 && c.CellSize*c.MetersPerUnit <= 1e9
}

func PatchMapTools(old MapToolSettings, p *MapToolPatch) (MapToolSettings, bool) {
	if p == nil {
		return old, false
	}
	next := NormalizedMapTools(old)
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
	if !ValidMapTools(next) {
		return old, false
	}
	if p.DefaultTokenSize != nil && next.Calibration.MetersPerUnit > 0 {
		next.DefaultTokenMeters = next.DefaultTokenSize * next.Calibration.MetersPerUnit
	}
	return next, true
}

func ValidTokenSize(size float64) bool {
	return size >= MinTokenSize && size <= MaxTokenSize
}

// Initiative order is independent of the camera/floor. Only public token names
// are projected to players. Entries reference tokens rather than characters.
type InitiativeEntry struct {
	TokenID     string  `json:"tokenId"`
	Score       float64 `json:"score"`
	PendingRoll string  `json:"pendingRoll,omitempty"`
}

// One prompt or one use per authored action, regardless of equipment copies.
const MaxTurnActions = defs.MaxActionsPerRegistry

type TurnAction struct {
	CharacterID string `json:"characterId"`
	ActionID    string `json:"actionId"`
	SourceID    string `json:"sourceId,omitempty"`
}

type InitiativeState struct {
	Window         string            `json:"window,omitempty"`
	WindowVersion  uint64            `json:"windowVersion,omitempty"`
	WindowDeadline int64             `json:"windowDeadline,omitempty"`
	HasTurnEnd     bool              `json:"hasTurnEnd,omitempty"`
	TurnUsed       []string          `json:"turnUsed,omitempty"`
	Rolling        bool              `json:"rolling,omitempty"` // between rounds, before the GM opens the first turn
	TurnActions    []TurnAction      `json:"turnActions,omitempty"`
	TurnID         string            `json:"turnId,omitempty"`
	MovementTurn   string            `json:"movementTurn,omitempty"`
	MovementReady  []string          `json:"movementReady,omitempty"`
	MovementUsed   []string          `json:"movementUsed,omitempty"`
	MovementRound  []string          `json:"movementRound,omitempty"`
	RoundSpanMS    int64             `json:"roundSpanMs,omitempty"` // fixed when the round opens
	Acted          []string          `json:"acted,omitempty"`       // character ids whose personal turn ended this round
	ElapsedMS      int64             `json:"elapsedMs,omitempty"`
	Processed      bool              `json:"processed,omitempty"`
	Entries        []InitiativeEntry `json:"entries"`
	Active         string            `json:"active"`
	Round          int               `json:"round"`
	RoundSeconds   float64           `json:"roundSeconds,omitempty"`
}

type InitiativeCommand struct {
	SkipVersion        uint64          `json:"skipVersion,omitempty"`
	CombatSettings     *CombatSettings `json:"combatSettings,omitempty"`
	ActionRollMode     string          `json:"actionRollMode,omitempty"`
	TurnIndicator      string          `json:"turnIndicator,omitempty"`
	TurnID             string          `json:"turnId,omitempty"`
	Round              int             `json:"round,omitempty"`
	MovementPolicy     *MovementPolicy `json:"movementPolicy,omitempty"`
	EffectTimeDisabled *bool           `json:"effectTimeDisabled,omitempty"`
	Operation          string          `json:"operation"`
	EventID            string          `json:"eventId,omitempty"`
	TokenID            string          `json:"tokenId,omitempty"`
	TargetTokenID      string          `json:"targetTokenId,omitempty"`
	After              bool            `json:"after,omitempty"`
	Score              float64         `json:"score,omitempty"`
	RoundSeconds       float64         `json:"roundSeconds,omitempty"`
}

func ValidInitiative(v InitiativeState) bool {
	if len(v.TurnUsed)+len(v.TurnActions) > MaxTurnActions {
		return false
	}
	if v.Window != "" && (v.Window != "turn_start" && v.Window != "turn_end" || v.Active == "" || v.TurnID == "" || v.WindowVersion == 0 || v.Window == "turn_end" && v.WindowDeadline == 0) {
		return false
	}
	if v.Rolling && (v.Active != "" || v.Round == 0 || len(v.Entries) == 0) {
		return false
	}
	if len(v.TurnID) > 128 || len(v.MovementReady) > MaxInitiativeEntries || len(v.MovementUsed) > MaxInitiativeEntries || len(v.MovementRound) > MaxInitiativeEntries || len(v.MovementTurn) > 128 || v.RoundSpanMS < 0 || v.RoundSpanMS > 86400000 || len(v.Acted) > MaxInitiativeEntries || v.ElapsedMS < 0 || len(v.Entries) > MaxInitiativeEntries || v.Round < 0 || v.Round > 1000000000 || !RegionNumber(v.RoundSeconds) || v.RoundSeconds < 0 || v.RoundSeconds > 86400 {
		return false
	}
	seen := make(map[string]bool, len(v.Entries))
	for _, e := range v.Entries {
		if e.TokenID == "" || len(e.TokenID) > 128 || seen[e.TokenID] || !RegionNumber(e.Score) || len(e.PendingRoll) > 128 || e.PendingRoll != "" && !v.Rolling {
			return false
		}
		seen[e.TokenID] = true
	}
	return v.Active == "" || seen[v.Active]
}

func ValidClockSeconds(seconds float64, real bool) bool {
	minimum := 0.001
	if real {
		minimum = 1
	}
	return RegionNumber(seconds) && seconds >= minimum && seconds <= 86400 && math.Abs(seconds*1000-math.Round(seconds*1000)) < 1e-7
}

// Shared drawing is intentionally runtime-only. An ordered log of
// vector batches is replayed only on entering a floor or reconnecting.
// Every peer may erase; erase operations use the same authoritative ordering.
type MapInk struct {
	// Assigned by the server. Order includes other authors and erasers.
	Stroke string            `json:"stroke,omitempty"`
	Order  uint64            `json:"order,omitempty"`
	Points []geom.ScenePoint `json:"points"`
	Width  float64           `json:"width"`
	Color  string            `json:"color,omitempty"`
	Erase  bool              `json:"erase,omitempty"`
}

type MapInkFloor struct {
	LastOrder uint64
	Batches   []MapInk
	Points    int
}

// The former aggregate limits are advisory; individual batch validation
// and per-connection rate limiting still apply.
func MapInkOverBudget(f *MapInkFloor) bool {
	return f != nil && (f.Points > WarnMapInkPoints || len(f.Batches) > warnMapInkBatches)
}

type MapEvent struct {
	Stroke string          `json:"stroke,omitempty"`
	Kind   string          `json:"kind"`
	ID     string          `json:"id,omitempty"`
	Emote  int             `json:"emote,omitempty"`
	Ink    *MapInk         `json:"ink,omitempty"`
	A      geom.ScenePoint `json:"a"`
	B      geom.ScenePoint `json:"b"`
}

func ValidMapPoint(p geom.ScenePoint) bool { return RegionNumber(p.X) && RegionNumber(p.Y) }

func ValidMapInk(v *MapInk) bool {
	if v == nil || len(v.Points) == 0 || len(v.Points) > maxMapInkBatchPoints || !RegionNumber(v.Width) || v.Width < .01 || v.Width > 4096 {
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
		if !ValidMapPoint(p) {
			return false
		}
	}
	return true
}

func RegionNumber(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) && math.Abs(v) <= 1e9 }

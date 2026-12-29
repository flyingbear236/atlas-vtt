package board

import (
	"fmt"

	defs "planar/internal/definition"
	geom "planar/internal/geometry"
)

const (
	maxObstacleNodes           = 8192
	MaxObstacleSegments        = 8192
	MaxObstaclePresets         = 128
	MaxObstaclePatchEntries    = 128
	MaxObstacleReferences      = 16
	maxFloorObstacleReferences = 8192
	maxObstacleReferenceBytes  = 1024
)

type ObstacleSettings struct {
	Collisions        bool `json:"collisions"`
	FieldOfView       bool `json:"fieldOfView"`
	FogOfWar          bool `json:"fogOfWar,omitempty"`
	HideOutsideVision bool `json:"hideOutsideVision,omitempty"`
	HideWallLines     bool `json:"hideWallLines,omitempty"`
	// Strict mode keeps new terrain behind the last server-confirmed contour.
	StrictVisionPrediction bool `json:"strictVisionPrediction,omitempty"`
	SpatialActions         bool `json:"spatialActions"`
}

// Nil fields inherit. A non-nil empty map or slice clears the inherited field.
// Category values are true for blocked and false for explicitly allowed.
type ObstacleProperties struct {
	MovementSide       *int              `json:"movementSide,omitempty"`
	ActionSide         *int              `json:"actionSide,omitempty"`
	EffectSide         *int              `json:"effectSide,omitempty"`
	MovementEffectSide *int              `json:"movementEffectSide,omitempty"`
	CrossingEffects    *[]CrossingEffect `json:"crossingEffects,omitempty"`
	PublicPreview      *bool             `json:"publicPreview,omitempty"`
	BlocksMovement     *bool             `json:"blocksMovement,omitempty"`
	BlocksVision       *bool             `json:"blocksVision,omitempty"`
	Actions            *map[string]bool  `json:"actions,omitempty"`
	Areas              *map[string]bool  `json:"areas,omitempty"`
	ActorEffects       *[]string         `json:"actorEffects,omitempty"`
	TargetEffects      *[]string         `json:"targetEffects,omitempty"`
}

// CrossingEffect is a grant to the actor whose movement or action intersects geometry.
// A missing duration is a trajectory-local modifier; zero is an immediate write;
// positive durations are seconds, and -1 is unlimited.
const StandardLedgeEffectID = "atlas_ledge_descent"

type CrossingEffect struct {
	PreviewText string `json:"previewText,omitempty"`
	Event       string `json:"event"`
	Category    string `json:"category,omitempty"`
	Effect      string `json:"effect"`
	Duration    *int64 `json:"duration,omitempty"`
}

func HasCrossingEvent(refs *[]CrossingEffect, event string) bool {
	if refs != nil {
		for _, r := range *refs {
			if r.Event == event {
				return true
			}
		}
	}
	return false
}

type ObstaclePreset struct {
	Name       string             `json:"name"`
	Kind       string             `json:"kind"`
	Properties ObstacleProperties `json:"properties"`
	Color      string             `json:"color,omitempty"`
	LineWidth  float64            `json:"lineWidth,omitempty"`
	VisionSide int                `json:"visionSide,omitempty"`
	HideTokens bool               `json:"hideTokens,omitempty"`
}

type ObstacleSegment struct {
	A          string             `json:"a"`
	B          string             `json:"b"`
	Kind       string             `json:"kind"`
	PresetID   string             `json:"presetId,omitempty"`
	Overrides  ObstacleProperties `json:"overrides"`
	Open       bool               `json:"open,omitempty"`
	Hidden     bool               `json:"hidden,omitempty"`
	Color      *string            `json:"color,omitempty"`
	LineWidth  *float64           `json:"lineWidth,omitempty"`
	VisionSide *int               `json:"visionSide,omitempty"`
	HideTokens *bool              `json:"hideTokens,omitempty"`
}

// The segment key is also the door's stable identity, scoped to scene/floor.
type ObstacleGeometry struct {
	Nodes    map[string]geom.ScenePoint `json:"nodes"`
	Segments map[string]ObstacleSegment `json:"segments"`
}

type ObstaclePatch struct {
	ObstacleGeometry
	Remove []string `json:"remove,omitempty"`
}

type CompiledObstaclePresets struct {
	Values            map[string]ObstaclePreset `json:"-"`
	Movement          string                    `json:"-"`
	IndividualPassage bool                      `json:"-"`
}

func (p *CompiledObstaclePresets) HasIndividualPassage() bool {
	return p != nil && p.IndividualPassage
}

func (p *CompiledObstaclePresets) MovementSignature() string {
	if p == nil {
		return ""
	}
	return p.Movement
}

func ValidObstacleKind(kind string) bool {
	switch kind {
	case "wall", "window", "door", "custom":
		return true
	}
	return false
}

func ValidateObstacleProperties(p ObstacleProperties, effects map[string]*defs.RulesetFields, checkEffects bool) error {
	for _, side := range []*int{p.MovementSide, p.ActionSide, p.EffectSide, p.MovementEffectSide} {
		if side != nil && (*side < -1 || *side > 1) {
			return geom.ErrInvalidGeometry
		}
	}
	totalBytes := 0
	for _, categories := range []*map[string]bool{p.Actions, p.Areas} {
		if categories == nil {
			continue
		}
		if len(*categories) > MaxObstacleReferences {
			return geom.ErrGeometryLimitExceeded
		}
		for category := range *categories {
			totalBytes += len(category)
			if err := defs.ValidateID(category); err != nil {
				return fmt.Errorf("obstacle category %q: %w", category, err)
			}
		}
	}
	for _, refs := range []*[]string{p.ActorEffects, p.TargetEffects} {
		if refs == nil {
			continue
		}
		if len(*refs) > MaxObstacleReferences {
			return geom.ErrGeometryLimitExceeded
		}
		seen := map[string]bool{}
		for _, ref := range *refs {
			totalBytes += len(ref)
			if defs.ValidateID(ref) != nil || seen[ref] || checkEffects && effects[ref] == nil {
				return fmt.Errorf("invalid obstacle effect %q", ref)
			}
			if checkEffects {
				f := effects[ref].Values()
				if f["kind"] == "periodic" || f["scope"] == "source" {
					return fmt.Errorf("spatial effect %q must be an actor-scoped modifier", ref)
				}
			}
			seen[ref] = true
		}
	}
	if p.CrossingEffects != nil {
		if len(*p.CrossingEffects) > MaxObstacleReferences {
			return geom.ErrGeometryLimitExceeded
		}
		for _, r := range *p.CrossingEffects {
			totalBytes += len(r.Effect) + len(r.Category) + len(r.Event) + len(r.PreviewText)
			if r.PreviewText != "" {
				if err := defs.ValidateCrossingPreview(r.PreviewText, effects[r.Effect], checkEffects); err != nil {
					return err
				}
			}
			if (r.Event != "move" && r.Event != "action") || defs.ValidateID(r.Effect) != nil || r.Category != "" && (r.Event != "action" || defs.ValidateID(r.Category) != nil) || r.Duration != nil && (*r.Duration < -1 || *r.Duration > 86400) {
				return fmt.Errorf("invalid crossing effect %q", r.Effect)
			}
			if checkEffects {
				def := effects[r.Effect]
				if def == nil {
					if r.Effect == StandardLedgeEffectID && r.Event == "move" && r.Duration == nil {
						continue
					}
					return fmt.Errorf("unknown crossing effect %q", r.Effect)
				}
				f := def.Values()
				periodic := f["kind"] == "periodic"
				if f["scope"] == "source" || r.Duration == nil && periodic || r.Duration != nil && *r.Duration == 0 && !periodic || r.Duration != nil && *r.Duration != 0 && f["tick_at"] == "immediate" {
					return fmt.Errorf("invalid crossing effect lifetime %q", r.Effect)
				}
			}
		}
	}
	if totalBytes > maxObstacleReferenceBytes {
		return geom.ErrGeometryLimitExceeded
	}
	return nil
}

func (s ObstacleSegment) Properties(presets *CompiledObstaclePresets) ObstacleProperties {
	if s.Open {
		return ObstacleProperties{}
	}
	properties := ObstacleProperties{}
	if presets != nil {
		properties = presets.Values[s.PresetID].Properties
	}
	o := s.Overrides
	if o.MovementSide != nil {
		properties.MovementSide = o.MovementSide
	}
	if o.ActionSide != nil {
		properties.ActionSide = o.ActionSide
	}
	if o.EffectSide != nil {
		properties.EffectSide = o.EffectSide
	}
	if o.MovementEffectSide != nil {
		properties.MovementEffectSide = o.MovementEffectSide
	}
	if o.CrossingEffects != nil {
		properties.CrossingEffects = o.CrossingEffects
	}

	if o.PublicPreview != nil {
		properties.PublicPreview = o.PublicPreview
	}
	if o.BlocksMovement != nil {
		properties.BlocksMovement = o.BlocksMovement
	}
	if o.BlocksVision != nil {
		properties.BlocksVision = o.BlocksVision
	}
	if o.Actions != nil {
		properties.Actions = o.Actions
	}
	if o.Areas != nil {
		properties.Areas = o.Areas
	}
	if o.ActorEffects != nil {
		properties.ActorEffects = o.ActorEffects
	}
	if o.TargetEffects != nil {
		properties.TargetEffects = o.TargetEffects
	}
	return properties
}

func (s ObstacleSegment) Visual(presets *CompiledObstaclePresets) (color string, side int, hide bool) {
	if presets != nil {
		p := presets.Values[s.PresetID]
		color, side, hide = p.Color, p.VisionSide, p.HideTokens
	}
	if s.Color != nil {
		color = *s.Color
	}
	if s.VisionSide != nil {
		side = *s.VisionSide
	}
	if s.HideTokens != nil {
		hide = *s.HideTokens
	}
	return
}

// Line thickness is a screen-space presentation property, never collision geometry.
func ValidObstacleLineWidth(width float64) bool { return width >= 1 && width <= 8 }

func (s ObstacleSegment) ResolvedLineWidth(presets *CompiledObstaclePresets) float64 {
	if s.LineWidth != nil {
		return *s.LineWidth
	}
	if presets != nil {
		if width := presets.Values[s.PresetID].LineWidth; width != 0 {
			return width
		}
	}
	return 1.5
}

func validateObstacleSegment(g *ObstacleGeometry, key string, segment ObstacleSegment) error {
	a, aOK := g.Nodes[segment.A]
	b, bOK := g.Nodes[segment.B]
	if segment.LineWidth != nil && !ValidObstacleLineWidth(*segment.LineWidth) || segment.VisionSide != nil && (*segment.VisionSide < -1 || *segment.VisionSide > 1) || segment.Color != nil && *segment.Color != "" && !ValidWallColor(*segment.Color) {
		return geom.ErrInvalidGeometry
	}
	if defs.ValidateID(key) != nil || !aOK || !bOK || geom.SamePoint(a, b) ||
		!ValidObstacleKind(segment.Kind) || segment.Kind != "door" && (segment.Open || segment.Hidden) ||
		segment.PresetID != "" && defs.ValidateID(segment.PresetID) != nil {
		return geom.ErrInvalidGeometry
	}
	return ValidateObstacleProperties(segment.Overrides, nil, false)
}

func ValidWallColor(s string) bool {
	if len(s) != 7 || s[0] != '#' {
		return false
	}
	for _, c := range s[1:] {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F') {
			return false
		}
	}
	return true
}

func ValidateObstacleGeometry(g *ObstacleGeometry) error {
	if g == nil {
		return nil
	}
	if len(g.Nodes) > maxObstacleNodes || len(g.Segments) > MaxObstacleSegments {
		return geom.ErrGeometryLimitExceeded
	}
	for key, point := range g.Nodes {
		normalized, err := geom.QuantizePoint(point)
		if defs.ValidateID(key) != nil || err != nil || normalized != point {
			return geom.ErrInvalidGeometry
		}
	}
	used := make(map[string]bool, len(g.Nodes))
	totalReferences := 0
	for key, segment := range g.Segments {
		if err := validateObstacleSegment(g, key, segment); err != nil {
			return err
		}
		used[segment.A], used[segment.B] = true, true
		p := segment.Overrides
		for _, categories := range []*map[string]bool{p.Actions, p.Areas} {
			if categories != nil {
				totalReferences += len(*categories)
			}
		}
		for _, refs := range []*[]string{p.ActorEffects, p.TargetEffects} {
			if refs != nil {
				totalReferences += len(*refs)
			}
		}
		if p.CrossingEffects != nil {
			totalReferences += len(*p.CrossingEffects)
		}
		if totalReferences > maxFloorObstacleReferences {
			return geom.ErrGeometryLimitExceeded
		}
	}
	if len(used) != len(g.Nodes) {
		return geom.ErrInvalidGeometry
	}
	return nil
}

func DecodeObstaclePreset(fields *defs.RulesetFields) (ObstaclePreset, error) {
	f := fields.Values()
	if err := defs.CheckStepFields(f, "name kind blocks_movement blocks_vision actions areas actor_effects target_effects public_preview color line_width vision_side hide_tokens movement_side action_side effect_side movement_effect_side crossing_effects"); err != nil {
		return ObstaclePreset{}, err
	}
	name, _ := f["name"].(string)
	kind, _ := f["kind"].(string)
	if defs.ValidateText("name", name, 120, false) != nil || !ValidObstacleKind(kind) {
		return ObstaclePreset{}, fmt.Errorf("invalid obstacle name or kind")
	}
	props, err := DecodeSpatialProperties(f)
	p := ObstaclePreset{Name: name, Kind: kind, Properties: props}
	if err != nil {
		return p, err
	}
	if v, exists := f["color"]; exists {
		var ok bool
		p.Color, ok = v.(string)
		if !ok || p.Color != "" && !ValidWallColor(p.Color) {
			return p, geom.ErrInvalidGeometry
		}
	}
	if v, exists := f["line_width"]; exists {
		switch n := v.(type) {
		case int64:
			p.LineWidth = float64(n)
		case float64:
			p.LineWidth = n
		default:
			return p, geom.ErrInvalidGeometry
		}
		if !ValidObstacleLineWidth(p.LineWidth) {
			return p, geom.ErrInvalidGeometry
		}
	}
	if v, exists := f["vision_side"]; exists {
		n, ok := v.(int64)
		if !ok || n < -1 || n > 1 {
			return p, geom.ErrInvalidGeometry
		}
		p.VisionSide = int(n)
	}
	if v, exists := f["hide_tokens"]; exists {
		var ok bool
		p.HideTokens, ok = v.(bool)
		if !ok {
			return p, geom.ErrInvalidGeometry
		}
	}
	return p, nil
}

func DecodeSpatialProperties(f map[string]any) (ObstacleProperties, error) {
	var props ObstacleProperties
	for key, dest := range map[string]**int{"movement_side": &props.MovementSide, "action_side": &props.ActionSide, "effect_side": &props.EffectSide, "movement_effect_side": &props.MovementEffectSide} {
		if v, exists := f[key]; exists {
			n, ok := v.(int64)
			if !ok || n < -1 || n > 1 {
				return props, geom.ErrInvalidGeometry
			}
			value := int(n)
			*dest = &value
		}
	}

	for key, dest := range map[string]**bool{"public_preview": &props.PublicPreview, "blocks_movement": &props.BlocksMovement, "blocks_vision": &props.BlocksVision} {
		if v, exists := f[key]; exists {
			value, ok := v.(bool)
			if !ok {
				return props, fmt.Errorf("%s must be a boolean", key)
			}
			*dest = &value
		}
	}
	for key, dest := range map[string]**map[string]bool{"actions": &props.Actions, "areas": &props.Areas} {
		if v, exists := f[key]; exists {
			raw, ok := v.(map[string]any)
			if !ok || len(raw) > MaxObstacleReferences {
				return props, fmt.Errorf("%s must be a category table", key)
			}
			values := make(map[string]bool, len(raw))
			for category, rawValue := range raw {
				value, ok := rawValue.(bool)
				if !ok {
					return props, fmt.Errorf("%s.%s must be a boolean", key, category)
				}
				values[category] = value
			}
			*dest = &values
		}
	}
	for key, dest := range map[string]**[]string{"actor_effects": &props.ActorEffects, "target_effects": &props.TargetEffects} {
		if v, exists := f[key]; exists {
			raw, ok := v.([]any)
			if !ok || len(raw) > MaxObstacleReferences {
				return props, fmt.Errorf("%s must be an effect list", key)
			}
			values := make([]string, 0, len(raw))
			for _, entry := range raw {
				value, ok := entry.(string)
				if !ok {
					return props, fmt.Errorf("%s must contain effect identifiers", key)
				}
				values = append(values, value)
			}
			*dest = &values
		}
	}
	if raw, exists := f["crossing_effects"]; exists {
		rows, ok := raw.([]any)
		if !ok || len(rows) > MaxObstacleReferences {
			return props, fmt.Errorf("crossing_effects must be an array of tables")
		}
		values := make([]CrossingEffect, 0, len(rows))
		for _, row := range rows {
			m, ok := row.(map[string]any)
			if !ok {
				return props, fmt.Errorf("invalid crossing effect")
			}
			if err := defs.CheckStepFields(m, "event category effect duration preview_text"); err != nil {
				return props, err
			}
			r := CrossingEffect{}
			if v, exists := m["preview_text"]; exists {
				r.PreviewText, ok = v.(string)
				if !ok || r.PreviewText == "" {
					return props, fmt.Errorf("invalid crossing preview_text")
				}
			}
			r.Event, _ = m["event"].(string)
			r.Effect, _ = m["effect"].(string)
			if v, exists := m["category"]; exists {
				r.Category, ok = v.(string)
				if !ok {
					return props, fmt.Errorf("invalid crossing category")
				}
			}
			if v, exists := m["duration"]; exists {
				n, ok := v.(int64)
				if !ok {
					return props, fmt.Errorf("crossing duration must be integer seconds")
				}
				r.Duration = &n
			}
			values = append(values, r)
		}
		props.CrossingEffects = &values
	}
	return props, ValidateObstacleProperties(props, nil, false)
}

// Side returns zero for a symmetric policy.
func Side(value *int) int {
	if value == nil {
		return 0
	}
	return *value
}

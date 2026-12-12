package main

import (
	"fmt"
	"maps"
	"strings"
)

const (
	maxObstacleNodes           = 8192
	maxObstacleSegments        = 8192
	maxObstaclePresets         = 128
	maxObstaclePatchEntries    = 128
	maxObstacleReferences      = 16
	maxFloorObstacleReferences = 8192
	maxObstacleReferenceBytes  = 1024
)

type ObstacleSettings struct {
	Collisions        bool `json:"collisions"`
	FieldOfView       bool `json:"fieldOfView"`
	HideOutsideVision bool `json:"hideOutsideVision,omitempty"`
	// Strict mode keeps new terrain behind the last server-confirmed contour.
	StrictVisionPrediction bool `json:"strictVisionPrediction,omitempty"`
	SpatialActions         bool `json:"spatialActions"`
}

// Nil fields inherit. A non-nil empty map or slice clears the inherited field.
// Category values are true for blocked and false for explicitly allowed.
type ObstacleProperties struct {
	PublicPreview  *bool            `json:"publicPreview,omitempty"`
	BlocksMovement *bool            `json:"blocksMovement,omitempty"`
	BlocksVision   *bool            `json:"blocksVision,omitempty"`
	Actions        *map[string]bool `json:"actions,omitempty"`
	Areas          *map[string]bool `json:"areas,omitempty"`
	ActorEffects   *[]string        `json:"actorEffects,omitempty"`
	TargetEffects  *[]string        `json:"targetEffects,omitempty"`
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
	Nodes    map[string]ScenePoint      `json:"nodes"`
	Segments map[string]ObstacleSegment `json:"segments"`
}

type ObstaclePatch struct {
	ObstacleGeometry
	Remove []string `json:"remove,omitempty"`
}

type compiledObstaclePresets struct {
	values   map[string]ObstaclePreset
	movement string
}

func (p *compiledObstaclePresets) movementSignature() string {
	if p == nil {
		return ""
	}
	return p.movement
}

func validObstacleKind(kind string) bool {
	switch kind {
	case "wall", "window", "door", "custom":
		return true
	}
	return false
}

func validateObstacleProperties(p ObstacleProperties, effects map[string]*RulesetFields, checkEffects bool) error {
	totalBytes := 0
	for _, categories := range []*map[string]bool{p.Actions, p.Areas} {
		if categories == nil {
			continue
		}
		if len(*categories) > maxObstacleReferences {
			return errGeometryLimitExceeded
		}
		for category := range *categories {
			totalBytes += len(category)
			if err := validateID(category); err != nil {
				return fmt.Errorf("obstacle category %q: %w", category, err)
			}
		}
	}
	for _, refs := range []*[]string{p.ActorEffects, p.TargetEffects} {
		if refs == nil {
			continue
		}
		if len(*refs) > maxObstacleReferences {
			return errGeometryLimitExceeded
		}
		seen := map[string]bool{}
		for _, ref := range *refs {
			totalBytes += len(ref)
			if validateID(ref) != nil || seen[ref] || checkEffects && effects[ref] == nil {
				return fmt.Errorf("invalid obstacle effect %q", ref)
			}
			if checkEffects {
				f := effects[ref].values
				if f["kind"] == "periodic" || f["scope"] == "source" {
					return fmt.Errorf("spatial effect %q must be an actor-scoped modifier", ref)
				}
			}
			seen[ref] = true
		}
	}
	if totalBytes > maxObstacleReferenceBytes {
		return errGeometryLimitExceeded
	}
	return nil
}

func (s ObstacleSegment) properties(presets *compiledObstaclePresets) ObstacleProperties {
	if s.Open {
		return ObstacleProperties{}
	}
	properties := ObstacleProperties{}
	if presets != nil {
		properties = presets.values[s.PresetID].Properties
	}
	o := s.Overrides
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

func (s ObstacleSegment) visual(presets *compiledObstaclePresets) (color string, side int, hide bool) {
	if presets != nil {
		p := presets.values[s.PresetID]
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
func validObstacleLineWidth(width float64) bool { return width >= 1 && width <= 8 }

func (s ObstacleSegment) lineWidth(presets *compiledObstaclePresets) float64 {
	if s.LineWidth != nil {
		return *s.LineWidth
	}
	if presets != nil {
		if width := presets.values[s.PresetID].LineWidth; width != 0 {
			return width
		}
	}
	return 1.5
}

func validateObstacleSegment(g *ObstacleGeometry, key string, segment ObstacleSegment) error {
	a, aOK := g.Nodes[segment.A]
	b, bOK := g.Nodes[segment.B]
	if segment.LineWidth != nil && !validObstacleLineWidth(*segment.LineWidth) || segment.VisionSide != nil && (*segment.VisionSide < -1 || *segment.VisionSide > 1) || segment.Color != nil && *segment.Color != "" && !validWallColor(*segment.Color) {
		return errInvalidGeometry
	}
	if validateID(key) != nil || !aOK || !bOK || samePoint(a, b) ||
		!validObstacleKind(segment.Kind) || segment.Kind != "door" && (segment.Open || segment.Hidden) ||
		segment.PresetID != "" && validateID(segment.PresetID) != nil {
		return errInvalidGeometry
	}
	return validateObstacleProperties(segment.Overrides, nil, false)
}

func validateObstacleReferences(segment ObstacleSegment, rules RulesetSnapshot) error {
	if segment.PresetID != "" && rules.ObstaclePresets[segment.PresetID] == nil {
		return fmt.Errorf("unknown obstacle preset %q", segment.PresetID)
	}
	return validateObstacleProperties(segment.Overrides, rules.Registry.Effects, true)
}

func validWallColor(s string) bool {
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
func validateObstacleGeometry(g *ObstacleGeometry) error {
	if g == nil {
		return nil
	}
	if len(g.Nodes) > maxObstacleNodes || len(g.Segments) > maxObstacleSegments {
		return errGeometryLimitExceeded
	}
	for key, point := range g.Nodes {
		normalized, err := quantizePoint(point)
		if validateID(key) != nil || err != nil || normalized != point {
			return errInvalidGeometry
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
		if totalReferences > maxFloorObstacleReferences {
			return errGeometryLimitExceeded
		}
	}
	if len(used) != len(g.Nodes) {
		return errInvalidGeometry
	}
	return nil
}

func patchObstacles(old *ObstacleGeometry, patch *ObstaclePatch, rules RulesetSnapshot) (*ObstacleGeometry, error) {
	if patch == nil || len(patch.Nodes)+len(patch.Segments)+len(patch.Remove) == 0 {
		return nil, errInvalidGeometry
	}
	if len(patch.Nodes)+len(patch.Segments)+len(patch.Remove) > maxObstaclePatchEntries {
		return nil, errGeometryLimitExceeded
	}
	next := &ObstacleGeometry{Nodes: map[string]ScenePoint{}, Segments: map[string]ObstacleSegment{}}
	if old != nil {
		maps.Copy(next.Nodes, old.Nodes)
		maps.Copy(next.Segments, old.Segments)
	}
	for _, key := range patch.Remove {
		if _, exists := next.Segments[key]; !exists {
			return nil, errInvalidGeometry
		}
		delete(next.Segments, key)
	}
	for key, point := range patch.Nodes {
		normalized, err := quantizePoint(point)
		if err != nil || validateID(key) != nil {
			return nil, errInvalidGeometry
		}
		next.Nodes[key] = normalized
	}
	for key, segment := range patch.Segments {
		if err := validateObstacleReferences(segment, rules); err != nil {
			return nil, err
		}
		next.Segments[key] = segment
	}
	used := make(map[string]bool, len(next.Nodes))
	for _, segment := range next.Segments {
		used[segment.A], used[segment.B] = true, true
	}
	maps.DeleteFunc(next.Nodes, func(key string, _ ScenePoint) bool { return !used[key] })
	if err := validateObstacleGeometry(next); err != nil {
		return nil, err
	}
	if len(next.Segments) == 0 {
		return nil, nil
	}
	return next, nil
}

func validateSceneObstacleReferences(scene *Scene, rules RulesetSnapshot) error {
	for _, floor := range scene.Floors {
		if floor.Obstacles == nil {
			continue
		}
		for _, segment := range floor.Obstacles.Segments {
			if err := validateObstacleReferences(segment, rules); err != nil {
				return fmt.Errorf("%s / %s: %w", scene.Name, floor.Name, err)
			}
		}
	}
	return nil
}

func validateCampaignObstacleReferences(scenes map[string]*Scene, rules RulesetSnapshot) error {
	for _, scene := range scenes {
		if err := validateSceneObstacleReferences(scene, rules); err != nil {
			return err
		}
	}
	return nil
}

func compileObstaclePresets(s RulesetSnapshot) (*compiledObstaclePresets, error) {
	if len(s.ObstaclePresets) == 0 {
		return nil, nil
	}
	if len(s.ObstaclePresets) > maxObstaclePresets {
		return nil, errGeometryLimitExceeded
	}
	compiled := &compiledObstaclePresets{values: make(map[string]ObstaclePreset, len(s.ObstaclePresets))}
	var movement strings.Builder
	for _, key := range sortedDefinitionIDs(s.ObstaclePresets) {
		if err := validateID(key); err != nil {
			return nil, fmt.Errorf("obstacle.%s: %w", key, err)
		}
		preset, err := decodeObstaclePreset(s.ObstaclePresets[key])
		if err == nil {
			err = validateObstacleProperties(preset.Properties, s.Registry.Effects, true)
		}
		if err != nil {
			return nil, fmt.Errorf("obstacle.%s: %w", key, err)
		}
		compiled.values[key] = preset
		if blocks := preset.Properties.BlocksMovement; blocks != nil && *blocks {
			movement.WriteString(key)
			movement.WriteByte(0)
		}
	}
	compiled.movement = movement.String()
	return compiled, nil
}

func decodeObstaclePreset(fields *RulesetFields) (ObstaclePreset, error) {
	f := fields.values
	if err := checkStepFields(f, "name kind blocks_movement blocks_vision actions areas actor_effects target_effects public_preview color line_width vision_side hide_tokens"); err != nil {
		return ObstaclePreset{}, err
	}
	name, _ := f["name"].(string)
	kind, _ := f["kind"].(string)
	if validateText("name", name, 120, false) != nil || !validObstacleKind(kind) {
		return ObstaclePreset{}, fmt.Errorf("invalid obstacle name or kind")
	}
	props, err := decodeSpatialProperties(f)
	p := ObstaclePreset{Name: name, Kind: kind, Properties: props}
	if err != nil {
		return p, err
	}
	if v, exists := f["color"]; exists {
		var ok bool
		p.Color, ok = v.(string)
		if !ok || p.Color != "" && !validWallColor(p.Color) {
			return p, errInvalidGeometry
		}
	}
	if v, exists := f["line_width"]; exists {
		switch n := v.(type) {
		case int64:
			p.LineWidth = float64(n)
		case float64:
			p.LineWidth = n
		default:
			return p, errInvalidGeometry
		}
		if !validObstacleLineWidth(p.LineWidth) {
			return p, errInvalidGeometry
		}
	}
	if v, exists := f["vision_side"]; exists {
		n, ok := v.(int64)
		if !ok || n < -1 || n > 1 {
			return p, errInvalidGeometry
		}
		p.VisionSide = int(n)
	}
	if v, exists := f["hide_tokens"]; exists {
		var ok bool
		p.HideTokens, ok = v.(bool)
		if !ok {
			return p, errInvalidGeometry
		}
	}
	return p, nil
}

func decodeSpatialProperties(f map[string]any) (ObstacleProperties, error) {
	var props ObstacleProperties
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
			if !ok || len(raw) > maxObstacleReferences {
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
			if !ok || len(raw) > maxObstacleReferences {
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
	return props, nil
}

func compileObstaclePresetEdit(r RulesetSnapshot, key string, p ObstaclePreset) (RulesetSnapshot, error) {
	if !r.usesV04() && rulesetSnapshotHasContent(r) {
		return RulesetSnapshot{}, fmt.Errorf("Пресеты препятствий требуют рулсет v0.4")
	}
	p.Name = strings.TrimSpace(p.Name)
	if validateID(key) != nil || validateText("name", p.Name, 120, false) != nil || !validObstacleKind(p.Kind) {
		return RulesetSnapshot{}, fmt.Errorf("Некорректный идентификатор, название или тип пресета")
	}
	if err := validateObstacleProperties(p.Properties, r.Registry.Effects, true); err != nil {
		return RulesetSnapshot{}, err
	}
	if p.LineWidth != 0 && !validObstacleLineWidth(p.LineWidth) || p.VisionSide < -1 || p.VisionSide > 1 || p.Color != "" && !validWallColor(p.Color) {
		return RulesetSnapshot{}, errInvalidGeometry
	}
	fields := map[string]any{"name": p.Name, "kind": p.Kind}
	if p.Color != "" {
		fields["color"] = p.Color
	}
	if p.LineWidth != 0 {
		fields["line_width"] = p.LineWidth
	}
	if p.VisionSide != 0 {
		fields["vision_side"] = int64(p.VisionSide)
	}
	if p.HideTokens {
		fields["hide_tokens"] = true
	}
	o := p.Properties
	if o.PublicPreview != nil {
		fields["public_preview"] = *o.PublicPreview
	}
	if o.BlocksMovement != nil {
		fields["blocks_movement"] = *o.BlocksMovement
	}
	if o.BlocksVision != nil {
		fields["blocks_vision"] = *o.BlocksVision
	}
	if o.Actions != nil {
		fields["actions"] = *o.Actions
	}
	if o.Areas != nil {
		fields["areas"] = *o.Areas
	}
	if o.ActorEffects != nil {
		fields["actor_effects"] = *o.ActorEffects
	}
	if o.TargetEffects != nil {
		fields["target_effects"] = *o.TargetEffects
	}
	next, err := newRulesetFields(fields)
	if err != nil {
		return RulesetSnapshot{}, err
	}
	files := make(map[string]string, len(r.Files)+1)
	for name, file := range r.Files {
		files[name] = file.Source
	}
	if r.ObstaclePresets[key] != nil {
		owner, err := definitionFileOwner(r, "obstacle", key)
		if err != nil {
			return RulesetSnapshot{}, err
		}
		files[owner], err = rewriteMechanicSource(owner, files[owner], "obstacle", key, next)
		if err != nil {
			return RulesetSnapshot{}, err
		}
	} else {
		file := "obstacle-presets.toml"
		for i := 2; ; i++ {
			if manifest, exists := r.Files[file]; !exists || strings.HasPrefix(manifest.Source, "# ATLAS obstacle presets\n") {
				break
			}
			file = fmt.Sprintf("obstacle-presets-%d.toml", i)
		}
		if files[file] == "" {
			files[file] = "# ATLAS obstacle presets\n"
		}
		files[file] = strings.TrimRight(files[file], "\r\n") + "\n\n[" + rulesetPath(append([]string{"obstacle"}, strings.Split(key, ".")...)) + "]\n" + next.toml
	}
	return compileRulesetPackage(rulesetPackage{Files: files, Media: r.Media})
}

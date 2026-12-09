package main

import (
	"fmt"
	"slices"
	"time"
)

// AreaSpatial is stored with each placement. Category policies belong to the
// ruleset's obstacles; a placed area only names the category it propagates as.
type AreaSpatial struct {
	PublicPreview   bool             `json:"publicPreview,omitempty"`
	BlocksVision    bool             `json:"blocksVision,omitempty"`
	Category        string           `json:"category,omitempty"`
	IgnoreObstacles bool             `json:"ignoreObstacles,omitempty"`
	Actions         *map[string]bool `json:"actions,omitempty"`
	ActorEffects    *[]string        `json:"actorEffects,omitempty"`
	TargetEffects   *[]string        `json:"targetEffects,omitempty"`
}

type areaGeometryPatch struct {
	AreaSpatial
	Center       ScenePoint `json:"center"`
	RadiusMeters float64    `json:"radiusMeters"`
	Revision     uint64     `json:"revision"`
}

func (b *effectClockBatch) editAreaGeometry(scene *Scene, id, floor string, patch *areaGeometryPatch) error {
	if patch == nil || !validMapPoint(patch.Center) || !regionNumber(patch.RadiusMeters) || patch.RadiusMeters <= 0 {
		return fmt.Errorf("Некорректная геометрия области")
	}
	if err := patch.AreaSpatial.validate(b.ss.Ruleset.Registry.Effects, true); err != nil {
		return err
	}
	i := slices.IndexFunc(scene.Areas, func(a AreaEffect) bool { return a.ID == id })
	if i < 0 || scene.Areas[i].FloorID != floor || scene.Areas[i].GeometryRevision != patch.Revision {
		return fmt.Errorf("Область уже изменена или находится на другом этаже")
	}
	a := scene.Areas[i]
	a.Center, a.RadiusMeters, a.AreaSpatial = patch.Center, patch.RadiusMeters, patch.AreaSpatial
	a.GeometryRevision++
	a.Paused = false
	if !(a.radiusWorld(scene) > 0 && a.radiusWorld(scene) <= maxAreaWorldRadius) ||
		len(a.recipients(scene, b.ss.Ruleset.obstaclePlan)) > maxAreaRecipients {
		return fmt.Errorf("Превышен лимит радиуса или получателей области")
	}
	next := slices.Clone(scene.Areas)
	next[i] = a
	b.clockTime = time.Now()
	b.areaStage(scene, next)
	if err := b.reconcileAreaModifiers(true); err != nil {
		return err
	}
	if scene.Areas[i].Paused {
		return fmt.Errorf("Превышен лимит активных эффектов")
	}
	return nil
}

func (a AreaSpatial) validate(effects map[string]*RulesetFields, checkEffects bool) error {
	if a.Category != "" {
		if err := validateID(a.Category); err != nil {
			return fmt.Errorf("area category: %w", err)
		}
	}
	return validateObstacleProperties(ObstacleProperties{Actions: a.Actions, ActorEffects: a.ActorEffects, TargetEffects: a.TargetEffects}, effects, checkEffects)
}

func areaSpatialField(key string) bool {
	switch key {
	case "public_preview", "blocks_vision", "category", "ignore_obstacles", "actions", "actor_effects", "target_effects":
		return true
	}
	return false
}

func readAreaSpatial(fields map[string]any) (AreaSpatial, error) {
	var out AreaSpatial
	if raw, exists := fields["category"]; exists {
		var ok bool
		out.Category, ok = raw.(string)
		if !ok {
			return out, fmt.Errorf("area.category must be a string")
		}
	}
	if raw, exists := fields["ignore_obstacles"]; exists {
		var ok bool
		out.IgnoreObstacles, ok = raw.(bool)
		if !ok {
			return out, fmt.Errorf("area.ignore_obstacles must be a boolean")
		}
	}
	// Policy fields have the same TOML shape and limits as obstacle policies.
	props, err := decodeSpatialProperties(fields)
	if err != nil {
		return out, err
	}
	out.Actions, out.ActorEffects, out.TargetEffects = props.Actions, props.ActorEffects, props.TargetEffects
	out.PublicPreview = props.PublicPreview != nil && *props.PublicPreview
	out.BlocksVision = props.BlocksVision != nil && *props.BlocksVision
	return out, out.validate(nil, false)
}

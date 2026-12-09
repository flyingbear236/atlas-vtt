package main

// A GM explicitly opts in to exposing reactions for visible geometry. Effect
// identifiers and formulas remain server-side even for public reactions.
type publicActionPolicy struct {
	Actions  map[string]bool `json:"actions,omitempty"`
	Modified bool            `json:"modified,omitempty"`
	Category string          `json:"category,omitempty"`
}
type publicActionEdge struct {
	FloorID string             `json:"floorId"`
	A       ScenePoint         `json:"a"`
	B       ScenePoint         `json:"b"`
	DoorID  string             `json:"doorId,omitempty"`
	Preset  string             `json:"preset,omitempty"`
	Policy  publicActionPolicy `json:"policy"`
}

func actionHintPolicy(actions *map[string]bool, actor, target *[]string, category string) publicActionPolicy {
	p := publicActionPolicy{Category: category, Modified: actor != nil && len(*actor) > 0 || target != nil && len(*target) > 0}
	if actions != nil {
		p.Actions = *actions
	}
	return p
}
func projectActionHints(ss *Session, scene *Scene, floor string, region *SceneRegion, v *peerVision, player bool) []publicActionEdge {
	out := []publicActionEdge{}
	if !player || !scene.ObstacleSettings.SpatialActions || region == nil {
		return out
	}
	f := scene.spatialFloor(floor, ss.Ruleset.obstaclePlan)
	if f.publicActions == 0 {
		return out
	}
	bounds := scene.Floors[floor].RenderBounds
	visible := func(p ScenePoint) bool {
		return (bounds == nil || pointInPolygon(*bounds, p)) && visionSeesDoor(v, floor, p)
	}
	f.actions.within(AABB{MinX: region.Left, MinY: region.Top, MaxX: region.Right, MaxY: region.Bottom}, func(e obstacleEdge) {
		a, b := ScenePoint{e[0], e[1]}, ScenePoint{e[2], e[3]}
		if !visible(a) || !visible(b) || !visible(ScenePoint{(a.X + b.X) / 2, (a.Y + b.Y) / 2}) {
			return
		}
		for _, hit := range f.actionProperties[e] {
			p := hit.properties
			segment := f.source.Segments[hit.id]
			if segment.Hidden || p.PublicPreview == nil || !*p.PublicPreview {
				continue
			}
			hint := publicActionEdge{FloorID: floor, A: a, B: b, Preset: hit.preset, Policy: actionHintPolicy(p.Actions, p.ActorEffects, p.TargetEffects, "")}
			if segment.Kind == "door" {
				hint.DoorID = hit.id
			}
			out = append(out, hint)
		}
	})
	return out
}

package server

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"planar/internal/board"
	defs "planar/internal/definition"
	geom "planar/internal/geometry"
)

// A trajectory collects effects without changing a character. The same grant
// evaluator is used by action commits and both kinds of movement.
type crossingHit struct {
	Rule     board.CrossingEffect `json:"rule"`
	Source   string               `json:"source"`
	Public   bool                 `json:"public,omitempty"`
	Fraction float64              `json:"fraction,omitempty"`
}

func collectCrossing(out *[]crossingHit, refs *[]board.CrossingEffect, event, category, source string, public bool, position ...float64) error {
	if refs == nil {
		return nil
	}
	for _, rule := range *refs {
		if rule.Event != event || rule.Category != "" && rule.Category != category {
			continue
		}
		// One application per identical effect/lifetime per trajectory, including a
		// shared vertex of split edges. Distinct effects can coexist.
		fraction := 0.0
		if len(position) > 0 {
			fraction = position[0]
		}
		if i := slices.IndexFunc(*out, func(h crossingHit) bool {
			return h.Rule.Effect == rule.Effect && (h.Rule.Duration == nil && rule.Duration == nil || h.Rule.Duration != nil && rule.Duration != nil && *h.Rule.Duration == *rule.Duration)
		}); i >= 0 {
			if len(position) > 0 && fraction < (*out)[i].Fraction {
				(*out)[i] = crossingHit{Rule: rule, Source: source, Public: public, Fraction: fraction}
			}
			continue
		}
		if len(*out) >= maxSpatialGrants {
			return fmt.Errorf("Слишком много пространственных эффектов")
		}
		*out = append(*out, crossingHit{Rule: rule, Source: source, Public: public, Fraction: fraction})
	}
	return nil
}

func localCrossingGrants(hits []crossingHit) []EffectGrant {
	var out []EffectGrant
	for _, h := range hits {
		if h.Rule.Duration == nil {
			out = append(out, EffectGrant{EffectID: h.Rule.Effect, SourceID: h.Source})
		}
	}
	return out
}

func movementCrossings(ss *Session, scene *Scene, floor string, from, to geom.ScenePoint, ignore bool, entered ...func(AreaEffect)) ([]crossingHit, error) {
	return movementCrossingsAt(ss, scene, floor, from, to, ignore, false, entered...)
}

func movementCrossingsAt(ss *Session, scene *Scene, floor string, from, to geom.ScenePoint, ignore, locate bool, entered ...func(AreaEffect)) ([]crossingHit, error) {
	if from == to {
		return nil, nil
	}
	var out []crossingHit
	f := scene.spatialFloor(floor, ss.Ruleset.obstaclePlan)
	var failure error
	if !ignore && scene.ObstacleSettings.Collisions {
		f.movements.within(segmentBounds(from, to), func(e obstacleEdge) {
			if failure != nil || !e.blocks(from, to) {
				return
			}
			for _, hit := range f.movementProperties[e] {
				p := hit.properties
				if appliesOnSide(board.Side(p.MovementEffectSide), e, from) {
					var at []float64
					if locate && board.HasCrossingEvent(p.CrossingEffects, "move") {
						at = []float64{crossingEdgeFraction(from, to, e)}
					}
					failure = collectCrossing(&out, p.CrossingEffects, "move", "", "obstacle:"+floor+":"+hit.id, p.PublicPreview != nil && *p.PublicPreview && !scene.Floors[floor].Obstacles.Segments[hit.id].Hidden, at...)
					if failure != nil {
						return
					}
				}
			}
		})
	}
	if failure != nil {
		return nil, failure
	}
	for _, a := range scene.Areas {
		if a.FloorID != floor || a.Paused || !board.HasCrossingEvent(a.CrossingEffects, "move") {
			continue
		}
		// Entry, including a segment that passes entirely through the area.
		// Remaining inside or exiting does not repeatedly grant an effect.
		if a.containsPoint(scene, from, ss.Ruleset.obstaclePlan) || !areaIntersectsAction(a, scene, ss.Ruleset.obstaclePlan, from, to) {
			continue
		}
		if len(entered) > 0 && entered[0] != nil {
			entered[0](a)
		}
		var at []float64
		if locate {
			at = []float64{crossingAreaFraction(a, ss, scene, from, to)}
		}
		if err := collectCrossing(&out, a.CrossingEffects, "move", "", "area:"+a.ID, a.PublicPreview && a.Visible, at...); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func applyCrossingGrants(ss *Session, registry EffectiveRegistry, c CharacterInstance, hits []crossingHit, reports ...*actionExecution) (CharacterInstance, error) {
	original := c
	changed := false
	hits = slices.Clone(hits)
	slices.SortFunc(hits, func(a, b crossingHit) int {
		if c := strings.Compare(a.Rule.Effect, b.Rule.Effect); c != 0 {
			return c
		}
		return strings.Compare(a.Source, b.Source)
	})
	for _, h := range hits {
		if h.Rule.Duration == nil {
			continue
		}
		if registry.mechanics == nil {
			return original, fmt.Errorf("Нет механики эффектов")
		}
		d := registry.mechanics.effects[h.Rule.Effect]
		if d == nil || d.sourceScope || d.needsSource {
			return original, fmt.Errorf("Некорректный пространственный эффект")
		}
		duration := *h.Rule.Duration
		if !changed {
			c = cloneCharacterInstance(c)
			changed = true
		}
		e := TimedEffect{ID: id(), EffectID: h.Rule.Effect, Recipient: c.ID, Source: ActionInstanceRef{CharacterID: c.ID}}
		if d.periodic != nil {
			for _, dep := range d.periodic.formula.Dependencies {
				if strings.HasPrefix(dep, "source.") {
					return original, fmt.Errorf("Пространственный эффект требует источник-предмет")
				}
			}
		}
		if duration == 0 || d.periodic != nil && ss.EffectTimeDisabled {
			if d.periodic == nil {
				return original, fmt.Errorf("Мгновенный эффект должен изменять характеристику")
			}
			next, changes, err := periodicWriteChanges(ss, registry, c, e, d.periodic)
			if err != nil {
				return original, err
			}
			c = next
			if len(reports) > 0 {
				r := reports[0]
				r.plan.Changes = append(r.plan.Changes, changes...)
				r.recordOperation(c, ActionOperation{Kind: "grant", Instance: e.Source, EffectID: e.EffectID}, "spatial."+e.EffectID, "Пространственный эффект применён.")
			}
			continue
		}
		if d.periodic != nil && d.tickImmediate {
			return original, fmt.Errorf("Мгновенный эффект не может иметь длительность")
		}
		e.RemainingMS = duration * 1000
		if duration == -1 {
			e.RemainingMS = -1
		}
		if ss.EffectTimeDisabled {
			e.Permanent = true
			e.RemainingMS = 0
		}
		if len(c.TimedEffects) >= maxTimedEffects {
			return original, fmt.Errorf("Превышен лимит эффектов персонажа")
		}
		c.TimedEffects = append(c.TimedEffects, e)
		if len(reports) > 0 {
			reports[0].recordOperation(c, ActionOperation{Kind: "grant", Instance: e.Source, EffectID: e.EffectID, TimedID: e.ID, DurationMS: e.RemainingMS}, "spatial."+e.EffectID, "Наложен пространственный эффект.")
		}
	}
	if !changed {
		return c, nil
	}
	total := ss.effectTotal(nil) + len(c.TimedEffects)
	if ss.sim != nil {
		total -= ss.sim.counts[c.ID]
	} else if ss.timedRecipients[c.ID] {
		total -= len(ss.CharacterInstances[c.ID].TimedEffects)
	}
	if total > maxCampaignTimedEffects {
		return original, fmt.Errorf("Превышен лимит эффектов кампании")
	}
	if err := ValidateCharacterInstance(c, registry); err != nil {
		return original, err
	}
	c, _, err := preserveResourceCurrents(original, registry, c, registry, "")
	return c, err
}

func validCrossingHits(hits []crossingHit) bool {
	if len(hits) > maxSpatialGrants {
		return false
	}
	for _, h := range hits {
		if len(h.Source) > 1024 || strings.TrimSpace(h.Source) == "" || defs.ValidateID(h.Rule.Effect) != nil || h.Rule.Event != "action" || board.ValidateObstacleProperties(board.ObstacleProperties{CrossingEffects: &[]board.CrossingEffect{h.Rule}}, nil, false) != nil {
			return false
		}
	}
	return true
}

// A guide is complete only when every relevant crossing can be checked locally.
// Hidden or out-of-vision geometry keeps the authoritative preview fallback.
type movementWallGuide struct {
	Complete bool         `json:"complete"`
	Region   *SceneRegion `json:"region,omitempty"`
	Edges    [][]float64  `json:"edges,omitempty"`
}

type movementAreaHint struct {
	Exact        bool            `json:"exact,omitempty"`
	ID           string          `json:"id"`
	Revision     uint64          `json:"revision,omitempty"`
	Center       geom.ScenePoint `json:"center"`
	RadiusMeters float64         `json:"radiusMeters"`
	Clipped      bool            `json:"clipped,omitempty"`
}

type movementAreaGuide struct {
	Complete bool               `json:"complete"`
	Region   *SceneRegion       `json:"region,omitempty"`
	Areas    []movementAreaHint `json:"areas,omitempty"`
}

func projectMovementWalls(ss *Session, scene *Scene, floor string, region *SceneRegion, v *peerVision, player bool) movementWallGuide {
	out := movementWallGuide{Complete: true}
	if !scene.ObstacleSettings.Collisions {
		return out
	}
	f := scene.spatialFloor(floor, ss.Ruleset.obstaclePlan)
	if len(f.movements.edges) == 0 {
		return out
	}
	// Never reveal the approximate position of private sources by changing
	// completeness as the player's camera moves across the floor.
	if player && (f.privateMovements || region == nil) {
		return movementWallGuide{}
	}
	covered := 0
	unknown := false
	visit := func(e obstacleEdge) {
		a, b := geom.ScenePoint{X: e[0], Y: e[1]}, geom.ScenePoint{X: e[2], Y: e[3]}
		if player {
			visible := func(p geom.ScenePoint) bool {
				return renderAllowsPoint(scene.Floors[floor], p) && visionSeesDoor(v, floor, p)
			}
			if !visible(a) || !visible(b) || !visible(geom.ScenePoint{X: (a.X + b.X) / 2, Y: (a.Y + b.Y) / 2}) {
				unknown = true
				return
			}
		}
		for _, hit := range f.movementProperties[e] {
			out.Edges = append(out.Edges, []float64{e[0], e[1], e[2], e[3], float64(board.Side(hit.properties.MovementEffectSide))})
		}
		covered++
	}
	if !player {
		for _, e := range f.movements.edges {
			visit(e)
		}
	} else {
		f.movements.within(geom.AABB{MinX: region.Left, MinY: region.Top, MaxX: region.Right, MaxY: region.Bottom}, visit)
	}
	if unknown {
		return movementWallGuide{}
	}
	if player && covered != len(f.movements.edges) {
		copy := *region
		out.Region = &copy
	}
	slices.SortFunc(out.Edges, func(a, b []float64) int {
		for i := range a {
			if a[i] < b[i] {
				return -1
			}
			if a[i] > b[i] {
				return 1
			}
		}
		return 0
	})
	return out
}

// Reuse the already authorized area projection. Do not expose hidden area
// locations, identifiers, or the number of unprojected sources.
func projectMovementAreas(ss *Session, scene *Scene, floor string, region *SceneRegion, player bool, views []areaView) movementAreaGuide {
	out := movementAreaGuide{Complete: true}
	if len(scene.Areas) == 0 {
		return out
	}
	// As with walls, private effects retain a floor-wide conservative fallback.
	relevant := 0
	for _, a := range scene.Areas {
		if a.FloorID != floor || a.Paused || !board.HasCrossingEvent(a.CrossingEffects, "move") && !ss.terrainArea(a) {
			continue
		}
		if player && (!a.Visible || !a.PublicPreview) {
			return movementAreaGuide{}
		}
		relevant++
	}
	if relevant == 0 {
		return out
	}
	visible := make(map[string]areaView, len(views))
	for _, v := range views {
		if v.FloorID == floor {
			visible[v.ID] = v
		}
	}
	for _, a := range scene.Areas {
		if a.FloorID != floor || a.Paused || !board.HasCrossingEvent(a.CrossingEffects, "move") && !ss.terrainArea(a) {
			continue
		}
		r := a.extentWorld(scene)
		if player && region != nil && !circleBounds(a.Center, r).Intersects(geom.AABB{MinX: region.Left, MinY: region.Top, MaxX: region.Right, MaxY: region.Bottom}) {
			continue
		}
		v, ok := visible[a.ID]
		if !ok {
			return movementAreaGuide{}
		}
		out.Areas = append(out.Areas, movementAreaHint{ID: a.ID, Revision: a.GeometryRevision, Center: a.Center, RadiusMeters: a.extent(a.RadiusMeters), Clipped: len(v.Contour) > 0 || v.ReuseContour, Exact: a.Shape != "" || ss.terrainArea(a)})
	}
	if player && region != nil && len(out.Areas) != relevant {
		copy := *region
		out.Region = &copy
	}
	slices.SortFunc(out.Areas, func(a, b movementAreaHint) int { return strings.Compare(a.ID, b.ID) })
	return out
}

func (s *Server) sendMovementPreview(ss *Session, p *peer, c Command) {
	now := time.Now()
	if now.Sub(p.movementPreviewAt) < 65*time.Millisecond {
		return
	}
	p.movementPreviewAt = now
	scene := ss.Scenes[p.sceneID]
	if c.Seq != 0 || c.SceneID != p.sceneID || scene == nil || !sceneVisible(scene, p.member) || p.playerPreview && !scene.Published || c.CombatMove == nil || !previewContextMatches(p, c) || !peerCanControlToken(p, scene.Tokens[c.Token.ID]) {
		return
	}
	result := movementPreviewResult{}
	_, err := planCombatMove(ss, scene, p, c, scene.Tokens[c.Token.ID], &result)
	reason := ""
	if err != nil {
		reason = err.Error()
	} else if ss.Ruleset.exitRadius > 0 && scene.Maneuver == nil {
		path := maneuverPath(scene.Tokens[c.Token.ID], c)
		result.Exit = previewExit(ss, scene, p, path)
	}
	s.send(p, map[string]any{"type": "movementPreview", "sceneId": scene.ID, "nonce": c.MovementPreviewID, "result": result, "reason": reason})
}

// Parameter along the accepted straight segment. Collinear contacts use the
// first projected endpoint. Geometry checks already established intersection.
func crossingEdgeFraction(from, to geom.ScenePoint, e obstacleEdge) float64 {
	dx, dy := to.X-from.X, to.Y-from.Y
	ex, ey := e[2]-e[0], e[3]-e[1]
	denom := dx*ey - dy*ex
	if denom != 0 {
		return max(0, min(1, ((e[0]-from.X)*ey-(e[1]-from.Y)*ex)/denom))
	}
	l := dx*dx + dy*dy
	if l == 0 {
		return 0
	}
	return max(0, min(1, min(((e[0]-from.X)*dx+(e[1]-from.Y)*dy)/l, ((e[2]-from.X)*dx+(e[3]-from.Y)*dy)/l)))
}
func crossingAreaFraction(a AreaEffect, ss *Session, scene *Scene, from, to geom.ScenePoint) float64 {
	geometry := a.geometry(scene, ss.Ruleset.obstaclePlan)
	if (a.Shape != "" && a.Shape != "circle") || len(geometry.index.edges) > 0 {
		path := auraPath{Token{X: from.X, Y: from.Y}, Token{X: to.X, Y: to.Y}}
		cuts := geometry.pathCuts(path)
		for i := 1; i < len(cuts); i++ {
			if geometry.contains(auraPoint(path.at(cuts[i-1]))) || geometry.contains(auraPoint(path.at((cuts[i-1]+cuts[i])/2))) {
				return cuts[i-1]
			}
		}
		return 1
	}
	dx, dy := to.X-from.X, to.Y-from.Y
	l := dx*dx + dy*dy
	if l == 0 {
		return 0
	}
	t := ((a.Center.X-from.X)*dx + (a.Center.Y-from.Y)*dy) / l
	x, y := from.X+t*dx-a.Center.X, from.Y+t*dy-a.Center.Y
	r := a.radiusWorld(scene)
	return max(0, min(1, t-math.Sqrt(max(0, (r*r-x*x-y*y)/l))))
}

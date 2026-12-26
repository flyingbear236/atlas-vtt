package server

import (
	"math"
	"sort"
	"strings"
	"time"

	"planar/internal/board"
	geom "planar/internal/geometry"
	"planar/internal/maptools"
	"planar/internal/raster"
)

const (
	layerKindVisual = "visual"
	layerKindTokens = "tokens"
)

const legacyLayerKindWalkable = "walkable"

type SceneBounds struct {
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
}

type Layer struct {
	ID      string  `json:"id"`
	FloorID string  `json:"floorId"`
	Name    string  `json:"name"`
	Kind    string  `json:"kind"`
	Order   int     `json:"order"`
	Visible bool    `json:"visible"`
	Opacity float64 `json:"opacity"`
	Locked  bool    `json:"locked"`
	// Older saves used the layer flag as an unconditional override.
	IndividualLocks bool `json:"individualLocks,omitempty"`
}

type SceneElement struct {
	ID          string             `json:"id"`
	FloorID     string             `json:"floorId"`
	LayerID     string             `json:"layerId"`
	AssetID     string             `json:"assetId"`
	Name        string             `json:"name"`
	Transform   raster.Transform   `json:"transform"`
	ZOrder      int                `json:"zOrder"`
	Visible     bool               `json:"visible"`
	Locked      bool               `json:"locked"`
	Opacity     float64            `json:"opacity"`
	Interaction *ObjectInteraction `json:"interaction,omitempty"`
}

type TransitionEndpoint struct {
	FloorID  string          `json:"floorId"`
	Position geom.ScenePoint `json:"position"`
	Radius   float64         `json:"radius"`
	Name     string          `json:"name,omitempty"`
	Shape    string          `json:"shape,omitempty"`
	Width    float64         `json:"width,omitempty"`
	Height   float64         `json:"height,omitempty"`
	Rotation float64         `json:"rotation,omitempty"`
}

type Transition struct {
	ID            string             `json:"id"`
	Name          string             `json:"name"`
	EndpointA     TransitionEndpoint `json:"endpointA"`
	EndpointB     TransitionEndpoint `json:"endpointB"`
	Direction     string             `json:"direction"`
	ShowToPlayers bool               `json:"showToPlayers,omitempty"`
	// Empty keeps the original all-or-none setting. A single visible endpoint
	// uses ShowToPlayers=false so older readers won't reveal its counterpart.
	VisibleEndpoint string `json:"visibleEndpoint,omitempty"`
	ShowName        bool   `json:"showName,omitempty"`
}

func validSceneBounds(bounds SceneBounds) bool {
	return geom.ValidNumber(bounds.Width) && geom.ValidNumber(bounds.Height) && bounds.Width >= 1 && bounds.Height >= 1 && bounds.Width <= geom.MaxSceneDimension && bounds.Height <= geom.MaxSceneDimension
}

func validTransform(transform raster.Transform) bool {
	return geom.ValidNumber(transform.X) && geom.ValidNumber(transform.Y) && geom.ValidNumber(transform.Width) && geom.ValidNumber(transform.Height) && geom.ValidNumber(transform.Rotation) &&
		transform.Width > 0 && transform.Height > 0 && transform.Width <= geom.MaxSceneDimension && transform.Height <= geom.MaxSceneDimension
}

func orderedFloors(scene *Scene) []board.Floor {
	floors := make([]board.Floor, 0, len(scene.Floors))
	for _, floor := range scene.Floors {
		floors = append(floors, floor)
	}
	sort.Slice(floors, func(i, j int) bool {
		if floors[i].Order != floors[j].Order {
			return floors[i].Order < floors[j].Order
		}
		return floors[i].ID < floors[j].ID
	})
	return floors
}

func orderedLayers(scene *Scene, floorID string) []Layer {
	layers := make([]Layer, 0, len(scene.Layers))
	for _, layer := range scene.Layers {
		if layer.FloorID == floorID {
			layers = append(layers, layer)
		}
	}
	sort.Slice(layers, func(i, j int) bool {
		if layers[i].Order != layers[j].Order {
			return layers[i].Order < layers[j].Order
		}
		return layers[i].ID < layers[j].ID
	})
	return layers
}

func firstFloorID(scene *Scene) string {
	floors := orderedFloors(scene)
	if len(floors) == 0 {
		return ""
	}
	return floors[0].ID
}

func firstLayerID(scene *Scene, floorID string) string {
	layers := orderedLayers(scene, floorID)
	for _, layer := range layers {
		if layer.Kind == layerKindVisual {
			return layer.ID
		}
	}
	return ""
}

func layerIDByKind(scene *Scene, floorID, kind string) string {
	for _, layer := range scene.Layers {
		if layer.FloorID == floorID && layer.Kind == kind {
			return layer.ID
		}
	}
	return ""
}

func tokenFloorID(scene *Scene, token Token) string {
	if scene.Floors[token.FloorID].ID != "" {
		return token.FloorID
	}
	return firstFloorID(scene)
}

type floorView struct {
	Floor board.Floor
	Alpha float64
}

// visibleFloorViews is the shared compositing rule used by delivery,
// authorization and rendering. The current floor is always materialized even
// at alpha zero; the other floor is omitted when it cannot affect the image.
func visibleFloorViews(scene *Scene, currentFloorID string) []floorView {
	floors := orderedFloors(scene)
	if len(floors) == 0 {
		return nil
	}
	current := 0
	for i := range floors {
		if floors[i].ID == currentFloorID {
			current = i
			break
		}
	}
	if current == 0 {
		views := []floorView{{Floor: floors[0], Alpha: floors[0].Opacity}}
		if len(floors) > 1 {
			alpha := floors[1].Opacity * floors[1].OpacityWhenViewedFromBelow
			if alpha > 0 {
				views = append(views, floorView{Floor: floors[1], Alpha: alpha})
			}
		}
		return views
	}
	views := make([]floorView, 0, 2)
	if floors[0].Opacity > 0 {
		views = append(views, floorView{Floor: floors[0], Alpha: floors[0].Opacity})
	}
	views = append(views, floorView{Floor: floors[current], Alpha: floors[current].Opacity})
	return views
}

func visibleFloorSet(scene *Scene, currentFloorID string) map[string]float64 {
	visible := make(map[string]float64, geom.MaxSceneFloors)
	for _, view := range visibleFloorViews(scene, currentFloorID) {
		visible[view.Floor.ID] = view.Alpha
	}
	return visible
}

func currentFloorForMember(scene *Scene, member *Member, preferred string) string {
	if scene == nil {
		return ""
	}
	if member == nil || memberIsGM(member) {
		if scene.Floors[preferred].ID != "" {
			return preferred
		}
		return firstFloorID(scene)
	}
	owned := make([]Token, 0)
	for _, token := range scene.Tokens {
		if tokenOwnedBy(token, member.ID) && !token.Hidden {
			owned = append(owned, token)
		}
	}
	sort.Slice(owned, func(i, j int) bool { return owned[i].ID < owned[j].ID })
	if len(owned) > 0 {
		return tokenFloorID(scene, owned[0])
	}
	if scene.Floors[preferred].ID != "" {
		return preferred
	}
	return firstFloorID(scene)
}

func activeTokenForMember(scene *Scene, member *Member, tokenID string) (Token, bool) {
	if scene == nil || member == nil || memberIsGM(member) || tokenID == "" {
		return Token{}, false
	}
	token, ok := scene.Tokens[tokenID]
	return token, ok && tokenOwnedBy(token, member.ID) && !token.Hidden
}

func peerUsesPlayerProjection(peer *peer) bool {
	return peer != nil && peer.member != nil && (!memberIsGM(peer.member) || peer.playerPreview)
}

func (s *Server) setPeerPlayerPreview(peer *peer, enabled bool) {
	if peer.previewRevision == 0 {
		peer.previewRevision = 1
	}
	if peer.playerPreview == enabled {
		return
	}
	delete(s.previewPeers, peer.previewAssetKey)
	if enabled && peer.wallScene != nil {
		s.leaveWallEditor(s.sessions[peer.session], peer)
	}
	peer.playerPreview = enabled
	peer.previewFogDisabled = false
	peer.visionMode = ""
	peer.previewRevision++
	peer.previewChoicesSent = false
	peer.previewAssetKey = ""
	if enabled {
		peer.previewAssetKey = id()
		s.previewPeers[peer.previewAssetKey] = peer
	}
}

func previewContextMatches(peer *peer, command Command) bool {
	if peer == nil || !memberIsGM(peer.member) {
		return true
	}
	// Existing editor clients predate previewRevision. Their commands remain
	// valid until this particular peer has switched projection for the first
	// time. Afterwards the generation is mandatory in both modes.
	if !peer.playerPreview && peer.previewRevision <= 1 && command.PreviewRevision == 0 {
		return true
	}
	return command.PreviewRevision == peer.previewRevision
}

func activeTokenForPeer(peer *peer, scene *Scene, tokenID string) (Token, bool) {
	if peer == nil || peer.member == nil || scene == nil || tokenID == "" {
		return Token{}, false
	}
	if memberIsGM(peer.member) {
		token, ok := scene.Tokens[tokenID]
		return token, ok && (!peer.playerPreview || !scene.ObstacleSettings.FieldOfView || !token.Hidden)
	}
	return activeTokenForMember(scene, peer.member, tokenID)
}

func peerCanControlToken(p *peer, token Token) bool {
	if p.playerPreview && memberIsGM(p.member) {
		return token.ID != "" && token.ID == p.activeTokenID && !token.Hidden
	}
	return memberCanControlToken(p.member, token)
}

func currentFloorForPeer(peer *peer, scene *Scene) string {
	if peer == nil {
		return firstFloorID(scene)
	}
	if peer.member == nil || (memberIsGM(peer.member) && !peer.playerPreview) {
		if peer.activeTokenID != "" {
			if _, ok := activeTokenForPeer(peer, scene, peer.activeTokenID); !ok {
				peer.activeTokenID = ""
			}
		}
		return currentFloorForMember(scene, peer.member, peer.floorID)
	}
	if token, ok := activeTokenForPeer(peer, scene, peer.activeTokenID); ok {
		return tokenFloorID(scene, token)
	}
	peer.activeTokenID = ""
	if memberIsGM(peer.member) {
		return currentFloorForMember(scene, nil, peer.floorID)
	}
	owned := make([]Token, 0)
	for id := range scene.ensureRuntime().ownedTokens[peer.member.ID] {
		token := scene.Tokens[id]
		if !token.Hidden {
			owned = append(owned, token)
		}
	}
	sort.Slice(owned, func(i, j int) bool { return owned[i].ID < owned[j].ID })
	if len(owned) > 0 {
		peer.activeTokenID = owned[0].ID
		return tokenFloorID(scene, owned[0])
	}
	peer.activeTokenID = ""
	return currentFloorForMember(scene, nil, peer.floorID)
}

func elementIntersectsRenderBounds(element SceneElement, bounds *geom.Polygon) bool {
	if bounds == nil {
		return true
	}
	t := element.Transform
	cx, cy := t.X+t.Width/2, t.Y+t.Height/2
	angle := t.Rotation * math.Pi / 180
	c, sine := math.Cos(angle), math.Sin(angle)
	ring := make([]geom.ScenePoint, 0, 4)
	for _, corner := range [][2]float64{{-t.Width / 2, -t.Height / 2}, {t.Width / 2, -t.Height / 2}, {t.Width / 2, t.Height / 2}, {-t.Width / 2, t.Height / 2}} {
		ring = append(ring, geom.ScenePoint{X: cx + corner[0]*c - corner[1]*sine, Y: cy + corner[0]*sine + corner[1]*c})
	}
	elementBounds := geom.AABB{MinX: ring[0].X, MinY: ring[0].Y, MaxX: ring[0].X, MaxY: ring[0].Y}
	for _, point := range ring[1:] {
		elementBounds.MinX = math.Min(elementBounds.MinX, point.X)
		elementBounds.MinY = math.Min(elementBounds.MinY, point.Y)
		elementBounds.MaxX = math.Max(elementBounds.MaxX, point.X)
		elementBounds.MaxY = math.Max(elementBounds.MaxY, point.Y)
	}
	if !elementBounds.Intersects(geom.PolygonBounds(*bounds)) {
		return false
	}
	for _, hole := range bounds.Holes {
		if geom.RingsIntersect(ring, hole) {
			return true
		}
	}
	if geom.RingsIntersect(ring, bounds.Outer) || geom.PointInPolygon(*bounds, ring[0]) {
		return true
	}
	return geom.RingLocation(ring, bounds.Outer[0]) != geom.PointOutside
}

func initializeFloorRenderBounds(scene *Scene, floorID string, width, height float64) bool {
	floor, ok := scene.Floors[floorID]
	if !ok || floor.RenderBounds != nil {
		return false
	}
	for _, element := range scene.Elements {
		if element.FloorID == floorID {
			return false
		}
	}
	bounds, err := geom.RectanglePolygon(geom.AABB{MaxX: width, MaxY: height})
	if err != nil {
		return false
	}
	floor.RenderBounds = &bounds
	floor.GeometryRevision++
	scene.Floors[floorID] = floor
	return true
}

func addFloorLayers(scene *Scene, floorID string) {
	maxOrder := -1
	for _, layer := range scene.Layers {
		if layer.FloorID == floorID && layer.Order > maxOrder {
			maxOrder = layer.Order
		}
	}
	if firstLayerID(scene, floorID) == "" {
		baseID := id()
		scene.Layers[baseID] = Layer{ID: baseID, FloorID: floorID, Name: "Основа", Kind: layerKindVisual, Order: maxOrder + 1, Visible: true, Opacity: 1}
		maxOrder++
	}
	if layerIDByKind(scene, floorID, layerKindTokens) == "" {
		tokenLayerID := id()
		scene.Layers[tokenLayerID] = Layer{ID: tokenLayerID, FloorID: floorID, Name: "Токены", Kind: layerKindTokens, Order: maxOrder + 1, Visible: true, Opacity: 1}
	}
}

func defaultObstacleSettings() board.ObstacleSettings {
	return board.ObstacleSettings{Collisions: true, SpatialActions: true}
}

func newScene(sceneID, name string) *Scene {
	floorID := id()
	baseID, objectsID := id(), id()
	scene := &Scene{
		ID:               sceneID,
		Name:             name,
		ModelVersion:     geom.SceneModelVersion,
		ObstacleSettings: defaultObstacleSettings(),
		MapTools:         maptools.MapToolSettings{Unit: "m", DefaultTokenSize: 75, DefaultTokenMeters: .75, Calibration: maptools.MapCalibration{MetersPerUnit: .01, CellSize: 100}},
		Bounds:           SceneBounds{Width: geom.DefaultSceneWidth, Height: geom.DefaultSceneHeight},
		Floors: map[string]board.Floor{floorID: {
			ID: floorID, Name: "Этаж 1", Order: 0, Opacity: 1,
			WalkableMode: board.WalkableModeExclude, WalkableComponents: []geom.WalkableComponent{},
		}},
		Layers:      map[string]Layer{},
		Elements:    map[string]SceneElement{},
		Tokens:      map[string]Token{},
		Transitions: map[string]Transition{},
	}
	scene.Layers[baseID] = Layer{ID: baseID, FloorID: floorID, Name: "Основа", Kind: layerKindVisual, Order: 0, Visible: true, Opacity: 1}
	scene.Layers[objectsID] = Layer{ID: objectsID, FloorID: floorID, Name: "Объекты", Kind: layerKindVisual, Order: 1, Visible: true, Opacity: 1}
	addFloorLayers(scene, floorID)
	return scene
}

func removeLegacyWalkableLayers(scene *Scene) bool {
	if scene == nil {
		return false
	}
	changed := false
	for layerID, layer := range scene.Layers {
		if layer.Kind == legacyLayerKindWalkable {
			delete(scene.Layers, layerID)
			changed = true
		}
	}
	return changed
}

// ensureSceneStructure repairs optional structure only within the current model.
// Older model versions are rejected by newServer instead of being guessed into
// the new authoritative walkable representation.
func ensureSceneStructure(scene *Scene) bool {
	if scene == nil || scene.ModelVersion != geom.SceneModelVersion {
		return false
	}
	changed := removeLegacyWalkableLayers(scene)
	if scene.MapTools.Calibration.MetersPerUnit <= 0 && (scene.ObstacleSettings.FieldOfView || scene.ObstacleSettings.SpatialActions) {
		scene.ObstacleSettings.FieldOfView, scene.ObstacleSettings.SpatialActions = false, false
		scene.ObstacleSettingsRevision++
		changed = true
	}
	if scene.Tokens == nil {
		scene.Tokens = map[string]Token{}
		changed = true
	}
	if scene.Floors == nil {
		scene.Floors = map[string]board.Floor{}
	}
	if scene.Layers == nil {
		scene.Layers = map[string]Layer{}
	}
	if scene.Elements == nil {
		scene.Elements = map[string]SceneElement{}
	}
	// Materialize the old effective state once. Explicit unlocks then survive reload.
	for id, layer := range scene.Layers {
		if layer.Kind == layerKindVisual && layer.Locked && !layer.IndividualLocks {
			setLayerLocks(scene, id, true)
			layer.IndividualLocks = true
			scene.Layers[id] = layer
			changed = true
		}
	}
	if scene.Transitions == nil {
		scene.Transitions = map[string]Transition{}
	}
	if len(scene.Floors) == 0 {
		floorID := id()
		scene.Floors[floorID] = board.Floor{ID: floorID, Name: "Этаж 1", Order: 0, Opacity: 1, WalkableMode: board.WalkableModeExclude, WalkableComponents: []geom.WalkableComponent{}}
		changed = true
	}
	floorID := firstFloorID(scene)
	if len(scene.Layers) == 0 {
		baseID, objectsID := id(), id()
		scene.Layers[baseID] = Layer{ID: baseID, FloorID: floorID, Name: "Основа", Kind: layerKindVisual, Order: 0, Visible: true, Opacity: 1}
		scene.Layers[objectsID] = Layer{ID: objectsID, FloorID: floorID, Name: "Объекты", Kind: layerKindVisual, Order: 1, Visible: true, Opacity: 1}
		changed = true
	}
	for layerID, layer := range scene.Layers {
		if layer.Kind == "" {
			layer.Kind = layerKindVisual
			scene.Layers[layerID] = layer
			changed = true
		}
	}
	for floorKey, floor := range scene.Floors {
		// Older floors started unrestricted. The first map image may have
		// initialized render bounds, but a manual toggle costs its own revision.
		untouched := floor.GeometryRevision == 0 || floor.GeometryRevision == 1 && floor.RenderBounds != nil
		if untouched && floor.WalkableMode == board.WalkableModeUnrestricted && len(floor.WalkableComponents) == 0 {
			floor.WalkableMode = board.WalkableModeExclude
			scene.Floors[floorKey] = floor
			changed = true
		}
		before := len(scene.Layers)
		addFloorLayers(scene, floorKey)
		if len(scene.Layers) != before {
			changed = true
		}
	}
	for tokenID, token := range scene.Tokens {
		if token.FloorID == "" {
			token.FloorID = floorID
			changed = true
		}
		tokenLayerID := layerIDByKind(scene, token.FloorID, layerKindTokens)
		if token.LayerID != tokenLayerID {
			token.LayerID = tokenLayerID
			changed = true
		}
		scene.Tokens[tokenID] = token
	}
	if !validSceneBounds(scene.Bounds) {
		width, height := geom.DefaultSceneWidth, geom.DefaultSceneHeight
		for _, token := range scene.Tokens {
			width = math.Max(width, token.X+token.Size)
			height = math.Max(height, token.Y+token.Size)
		}
		scene.Bounds = SceneBounds{Width: width, Height: height}
		changed = true
	}
	return changed
}

func validRenderFeather(width int) bool {
	return width >= 0 && width <= 256
}

func validateSceneStructure(scene *Scene, assets map[string]raster.Asset, members map[string]*Member, characterSets ...map[string]CharacterInstance) bool {
	if scene == nil || !maptools.ValidMapTools(scene.MapTools) || !maptools.ValidInitiative(scene.Initiative) || scene.ID == "" || strings.TrimSpace(scene.Name) == "" || scene.ModelVersion != geom.SceneModelVersion || !validSceneBounds(scene.Bounds) || len(scene.Floors) == 0 || len(scene.Floors) > geom.MaxSceneFloors || scene.Tokens == nil || scene.Elements == nil || scene.Layers == nil || scene.Transitions == nil {
		return false
	}
	for floorID, floor := range scene.Floors {
		if floor.ID != floorID || strings.TrimSpace(floor.Name) == "" || !geom.ValidNumber(floor.Opacity) || floor.Opacity < 0 || floor.Opacity > 1 || !geom.ValidNumber(floor.OpacityWhenViewedFromBelow) || floor.OpacityWhenViewedFromBelow < 0 || floor.OpacityWhenViewedFromBelow > 1 || !validRenderFeather(floor.RenderFeather) || !validFloorGeometry(floor) {
			return false
		}
		if layerIDByKind(scene, floorID, layerKindTokens) == "" {
			return false
		}
	}
	kindCounts := map[string]map[string]int{}
	for layerID, layer := range scene.Layers {
		if layer.ID != layerID || scene.Floors[layer.FloorID].ID == "" || strings.TrimSpace(layer.Name) == "" || (layer.Kind != layerKindVisual && layer.Kind != layerKindTokens) || layer.Opacity < 0 || layer.Opacity > 1 {
			return false
		}
		if kindCounts[layer.FloorID] == nil {
			kindCounts[layer.FloorID] = map[string]int{}
		}
		kindCounts[layer.FloorID][layer.Kind]++
	}
	for floorID := range scene.Floors {
		if kindCounts[floorID][layerKindTokens] != 1 {
			return false
		}
	}
	for elementID, element := range scene.Elements {
		layer := scene.Layers[element.LayerID]
		asset := assets[element.AssetID]
		if element.ID != elementID || layer.ID == "" || layer.Kind != layerKindVisual || element.FloorID != layer.FloorID || (!(element.AssetID == "" && element.Interaction != nil) && (asset.ID == "" || !raster.IsSceneRasterKind(asset.Kind))) || !validTransform(element.Transform) || element.Opacity < 0 || element.Opacity > 1 {
			return false
		}
	}
	for tokenID, token := range scene.Tokens {
		layer := scene.Layers[token.LayerID]
		invalidCharacter := len(characterSets) != 0 && (token.CharacterInstanceID == "" || characterSets[0][token.CharacterInstanceID].ID == "")
		if token.ID != tokenID || scene.Floors[token.FloorID].ID == "" || layer.Kind != layerKindTokens || layer.FloorID != token.FloorID || !geom.ValidNumber(token.X) || !geom.ValidNumber(token.Y) || !geom.ValidNumber(token.LookAngle) || token.LookAngle < 0 || token.LookAngle >= 360 || !geom.ValidNumber(token.Opacity) || token.Opacity < 0 || token.Opacity > 1 || !maptools.ValidTokenSize(token.Size) || !validateTokenOwners(token, members) || (token.Asset != "" && (assets[token.Asset].ID == "" || !raster.IsCharacterArtworkAsset(assets[token.Asset]))) || invalidCharacter {
			return false
		}
	}
	for transitionID, transition := range scene.Transitions {
		if transition.ID != transitionID || !validTransition(scene, transition) {
			return false
		}
	}
	return true
}

func validFloorGeometry(floor board.Floor) bool {
	for kind, draft := range floor.AreaDrafts {
		if !validAreaDraft(kind, &draft) {
			return false
		}
	}
	if board.ValidateObstacleGeometry(floor.Obstacles) != nil {
		return false
	}
	if !board.ValidWalkableMode(floor.WalkableMode) || floor.WalkableComponents == nil || !board.WalkableGeometryWithinLimits(floor.WalkableComponents) {
		return false
	}
	ids := make(map[string]bool, len(floor.WalkableComponents))
	previousID := ""
	for _, component := range floor.WalkableComponents {
		if component.ID == "" || ids[component.ID] || previousID > component.ID {
			return false
		}
		normalized, err := geom.NormalizePolygon(component.Polygon)
		if err != nil || !board.PolygonsEqual(normalized, component.Polygon) {
			return false
		}
		ids[component.ID] = true
		previousID = component.ID
	}
	if floor.RenderBounds == nil || len(floor.RenderBounds.Outer) == 0 {
		return len(floor.RenderBoundsExtra) == 0 && (floor.RenderBounds == nil || len(floor.RenderBounds.Holes) == 0)
	}
	polygons := renderPolygons(floor)
	if len(polygons) > geom.MaxWalkableComponents || !geom.PolygonsWithinVertexLimit(polygons, geom.MaxGeometryResultVertices) {
		return false
	}
	for _, polygon := range polygons {
		normalized, err := geom.NormalizePolygon(polygon)
		if err != nil || !board.PolygonsEqual(normalized, polygon) {
			return false
		}
	}

	return true
}

func elementIntersectsRegion(element SceneElement, region SceneRegion) bool {
	// Exact OBB/AABB separating-axis test keeps rotated maps spatially lazy and
	// prevents an out-of-bounds element's asset metadata from leaking to Player.
	t := element.Transform
	cx, cy := t.X+t.Width/2, t.Y+t.Height/2
	rx, ry := (region.Left+region.Right)/2, (region.Top+region.Bottom)/2
	dx, dy := cx-rx, cy-ry
	hw, hh := t.Width/2, t.Height/2
	rw, rh := (region.Right-region.Left)/2, (region.Bottom-region.Top)/2
	angle := t.Rotation * math.Pi / 180
	c, sine := math.Cos(angle), math.Sin(angle)
	if math.Abs(dx) > rw+math.Abs(c)*hw+math.Abs(sine)*hh || math.Abs(dy) > rh+math.Abs(sine)*hw+math.Abs(c)*hh {
		return false
	}
	if math.Abs(dx*c+dy*sine) > hw+rw*math.Abs(c)+rh*math.Abs(sine) {
		return false
	}
	return math.Abs(-dx*sine+dy*c) <= hh+rw*math.Abs(sine)+rh*math.Abs(c)
}

func transitionContains(endpoint TransitionEndpoint, point geom.ScenePoint) bool {
	dx, dy := point.X-endpoint.Position.X, point.Y-endpoint.Position.Y
	if endpoint.Shape == "rect" {
		angle := endpoint.Rotation * math.Pi / 180
		c, sine := math.Cos(angle), math.Sin(angle)
		return math.Abs(dx*c+dy*sine) <= endpoint.Width/2+1e-7 && math.Abs(-dx*sine+dy*c) <= endpoint.Height/2+1e-7
	}
	return endpoint.Radius > 0 && math.Hypot(dx, dy) <= endpoint.Radius
}

func validTransition(scene *Scene, transition Transition) bool {
	if key := transition.VisibleEndpoint; key != "" && (transition.ShowToPlayers || key != "endpointA" && key != "endpointB") {
		return false
	}
	if transition.Direction != "bidirectional" && transition.Direction != "AToB" && transition.Direction != "BToA" {
		return false
	}
	for _, endpoint := range []TransitionEndpoint{transition.EndpointA, transition.EndpointB} {
		if scene.Floors[endpoint.FloorID].ID == "" || !geom.ValidNumber(endpoint.Position.X) || !geom.ValidNumber(endpoint.Position.Y) {
			return false
		}
		switch endpoint.Shape {
		case "", "circle":
			if !geom.ValidNumber(endpoint.Radius) || endpoint.Radius < 8 || endpoint.Radius > geom.MaxSceneDimension {
				return false
			}
		case "rect":
			if !geom.ValidNumber(endpoint.Width) || !geom.ValidNumber(endpoint.Height) || !geom.ValidNumber(endpoint.Rotation) || endpoint.Width < 8 || endpoint.Height < 8 || endpoint.Width > geom.MaxSceneDimension || endpoint.Height > geom.MaxSceneDimension {
				return false
			}
		default:
			return false
		}
	}
	return true
}

func transitionForMove(scene *Scene, token Token, next geom.ScenePoint) (TransitionEndpoint, bool) {
	previous := geom.ScenePoint{X: token.X, Y: token.Y}
	matchedID := ""
	destination := TransitionEndpoint{}
	for transitionID, transition := range scene.Transitions {
		// Do not re-arm this transition while standing in either of its zones.
		if token.FloorID == transition.EndpointA.FloorID && transitionContains(transition.EndpointA, previous) || token.FloorID == transition.EndpointB.FloorID && transitionContains(transition.EndpointB, previous) {
			continue
		}
		var candidate TransitionEndpoint
		matched := false
		if token.FloorID == transition.EndpointA.FloorID && transition.Direction != "BToA" && transitionContains(transition.EndpointA, next) {
			candidate, matched = transition.EndpointB, true
		} else if token.FloorID == transition.EndpointB.FloorID && transition.Direction != "AToB" && transitionContains(transition.EndpointB, next) {
			candidate, matched = transition.EndpointA, true
		}
		if matched && !validTransition(scene, transition) {
			continue
		}
		if matched && (matchedID == "" || transitionID < matchedID) {
			matchedID, destination = transitionID, candidate
		}
	}
	return destination, matchedID != ""
}

// refreshAssetOrphans is the single campaign-wide reference tracker. Character
// avatars are included here; future handout references belong here as well.
func refreshAssetOrphans(session *Session, now time.Time) bool {
	references := make(map[string]int, len(session.Assets))
	session.editorPins(references)
	references[session.Cover]++
	for _, scene := range session.Scenes {
		references[scene.Cover]++
		for _, element := range scene.Elements {
			if element.AssetID != "" {
				references[element.AssetID]++
			}
			for _, assetID := range objectMediaIDs(element.Interaction) {
				references[assetID]++
			}
		}
	}
	for _, assetID := range session.ItemArtwork {
		references[assetID]++
	}
	for _, assetID := range session.EffectArtwork {
		references[assetID]++
	}
	for _, entry := range session.MediaLibrary.Files {
		references[entry.AssetID]++
	}
	for _, assetID := range session.Ruleset.Media {
		references[assetID]++
	}
	for _, preset := range session.Ruleset.Registry.Presets {
		if preset.AvatarAssetID != "" {
			references[preset.AvatarAssetID]++
		}
	}
	for _, instance := range session.CharacterInstances {
		if id := characterPortraitAsset(session, instance); id != "" {
			references[id]++
		}
		if instance.AvatarAssetID != nil && *instance.AvatarAssetID != "" {
			references[*instance.AvatarAssetID]++
		}
	}
	// A live derived representation keeps its source chain alive. Provenance is
	// not a client-visible asset reference, but it is a retention/GC reference.
	queue := make([]string, 0, len(references))
	seen := make(map[string]bool, len(references))
	for assetID, count := range references {
		if count > 0 {
			queue = append(queue, assetID)
		}
	}
	for len(queue) > 0 {
		assetID := queue[0]
		queue = queue[1:]
		if seen[assetID] {
			continue
		}
		seen[assetID] = true
		if sourceID := session.Assets[assetID].ProvenanceSourceID(); sourceID != "" {
			references[sourceID]++
			queue = append(queue, sourceID)
		}
	}
	changed := false
	stamp := now.Unix()
	for assetID, asset := range session.Assets {
		if asset.RetentionPolicy == "" {
			asset.RetentionPolicy = raster.AssetReclaimable
			changed = true
		}
		orphan := asset.RetentionPolicy == raster.AssetReclaimable && references[assetID] == 0
		if orphan && asset.OrphanSince == nil {
			asset.OrphanSince = &stamp
			changed = true
		} else if !orphan && asset.OrphanSince != nil {
			asset.OrphanSince = nil
			changed = true
		}
		session.Assets[assetID] = asset
	}
	return changed
}

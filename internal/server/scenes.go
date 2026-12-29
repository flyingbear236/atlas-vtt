package server

import (
	"math"
	"slices"
	"sort"
	"time"

	"planar/internal/board"
	geom "planar/internal/geometry"
	"planar/internal/maptools"
	"planar/internal/raster"
)

const (
	maxSceneTokens         = 100000
	sceneSpatialCell       = 2048.0
	maxElementSpatialCells = 256
	maxSceneRegionSpan     = 524288.0
)

// Scene owns mutable play state. Assets themselves remain campaign-owned and
// are referenced by ID, so sharing an image never duplicates its storage.
type Scene struct {
	Background         bool  `json:"background,omitempty"`
	GameMS             int64 `json:"gameMs,omitempty"`
	gameAnchor         time.Time
	nextAreaClock      time.Time
	SavedFears         map[string]npcFearSave     `json:"savedFears,omitempty"`
	SavedDecisions     map[string]npcDecisionSave `json:"savedDecisions,omitempty"`
	wallEditors        int
	npcFloors          map[string]*npcFloorGeometry
	npcGeometryVersion uint64

	motions map[string]manualMotion
	// First committed angle per token while a free combat turn is being previewed.
	combatHeadings    map[string]float64
	npcRoutes         map[string]*npcRoute
	npcNav            map[string]*npcNavigation
	npcVersion        uint64
	NPCBehavior       *npcBehavior `json:"npcBehavior,omitempty"`
	npcPending        map[string]*npcRoute
	npcPlaces         map[string]*npcPlaces
	npcWork           npcWork
	NPCOrders         map[string]npcOrder `json:"npcOrders,omitempty"`
	visionMemory      map[memoryObserverKey]*observerMemory
	Fog               *fogGrid                `json:"fog,omitempty"`
	RealtimeMoveEpoch uint64                  `json:"realtimeMoveEpoch,omitempty"`
	ID                string                  `json:"id"`
	Name              string                  `json:"name"`
	Cover             string                  `json:"cover,omitempty"`
	Published         bool                    `json:"published"`
	Revision          uint64                  `json:"revision"`
	ModelVersion      int                     `json:"modelVersion"`
	Bounds            SceneBounds             `json:"bounds"`
	Floors            map[string]board.Floor  `json:"floors"`
	Layers            map[string]Layer        `json:"layers"`
	Elements          map[string]SceneElement `json:"elements"`
	Tokens            map[string]Token        `json:"tokens"`
	Transitions       map[string]Transition   `json:"transitions"`

	Preparations             []preparedAction         `json:"preparations,omitempty"`
	Maneuver                 *combatManeuver          `json:"maneuver,omitempty"`
	Areas                    []AreaEffect             `json:"areas,omitempty"`
	MapTools                 maptools.MapToolSettings `json:"mapTools,omitempty"`
	Initiative               maptools.InitiativeState `json:"initiative,omitempty"`
	ObstacleSettings         board.ObstacleSettings   `json:"obstacleSettings"`
	ObstacleSettingsRevision uint64                   `json:"obstacleSettingsRevision,omitempty"`
	mapInk                   map[string]*maptools.MapInkFloor

	// runtime is rebuilt from Tokens after startup and is never persisted. It
	// keeps normal viewport work proportional to the requested region instead of
	// forcing every peer or asset request to scan the complete Scene.
	runtime *sceneRuntime
}

// SceneSummary is deliberately small. Campaign Home must not reveal scene
// contents, revisions or map references. Cover is optional presentation data.
type SceneSummary struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Published bool   `json:"published"`
	Cover     string `json:"cover,omitempty"`
}

type SceneMetadata struct {
	ID        string      `json:"id"`
	Name      string      `json:"name"`
	Published bool        `json:"published"`
	Revision  uint64      `json:"revision"`
	Bounds    SceneBounds `json:"bounds"`
}

// SceneRegion is the bounded piece of Scene state materialized by region-aware
// clients. The client asks for viewport + prefetch; the server independently
// caps the span so one request cannot accidentally turn back into a full-scene
// snapshot.
type SceneRegion struct {
	Left   float64 `json:"left"`
	Top    float64 `json:"top"`
	Right  float64 `json:"right"`
	Bottom float64 `json:"bottom"`
}

func (r SceneRegion) valid() bool {
	return maptools.RegionNumber(r.Left) && maptools.RegionNumber(r.Top) && maptools.RegionNumber(r.Right) && maptools.RegionNumber(r.Bottom) &&
		r.Right > r.Left && r.Bottom > r.Top &&
		r.Right-r.Left <= maxSceneRegionSpan && r.Bottom-r.Top <= maxSceneRegionSpan
}

func tokenIntersectsRegion(t Token, r SceneRegion) bool {
	half := t.Size / 2
	return t.X+half >= r.Left && t.X-half <= r.Right && t.Y+half >= r.Top && t.Y-half <= r.Bottom
}

type spatialCell struct{ X, Y int }

type sceneRuntime struct {
	scene              *Scene
	buckets            map[spatialCell]map[string]struct{}
	cells              map[string][]spatialCell
	elementBuckets     map[spatialCell]map[string]struct{}
	elementCells       map[string][]spatialCell
	oversizedElements  map[string]struct{}
	assetAll           map[string]int
	assetPublic        map[string]int
	assetAllByFloor    map[string]map[string]int
	assetPublicByFloor map[string]map[string]int
	staticPublicAssets map[string]map[string]int
	preparedWalkable   map[string]preparedWalkableGeometry
	preparedObstacles  map[string]preparedObstacles
	obstacleBuilds     uint64
	spatial            *sceneSpatialGeometry
	ownedTokens        map[string]map[string]bool
	indexed            int
	elementIndexed     int
	revision           uint64
}

func newSceneRuntime(scene *Scene) *sceneRuntime {
	rt := &sceneRuntime{
		scene:              scene,
		buckets:            map[spatialCell]map[string]struct{}{},
		cells:              make(map[string][]spatialCell, len(scene.Tokens)),
		elementBuckets:     map[spatialCell]map[string]struct{}{},
		elementCells:       make(map[string][]spatialCell, len(scene.Elements)),
		oversizedElements:  map[string]struct{}{},
		assetAll:           map[string]int{},
		assetPublic:        map[string]int{},
		assetAllByFloor:    map[string]map[string]int{},
		assetPublicByFloor: map[string]map[string]int{},
		staticPublicAssets: map[string]map[string]int{},
		preparedWalkable:   map[string]preparedWalkableGeometry{},
		preparedObstacles:  map[string]preparedObstacles{},
		ownedTokens:        map[string]map[string]bool{},
		revision:           scene.Revision,
	}
	if scene.runtime != nil {
		rt.spatial = scene.runtime.spatial
		if rt.spatial != nil {
			for floor := range rt.spatial.floors {
				if _, ok := scene.Floors[floor]; !ok {
					delete(rt.spatial.floors, floor)
					delete(rt.spatial.opacity, floor)
				}
			}
		}
		rt.obstacleBuilds = scene.runtime.obstacleBuilds
		for floorID, prepared := range scene.runtime.preparedObstacles {
			if floor, ok := scene.Floors[floorID]; ok && floor.Obstacles == prepared.geometry {
				rt.preparedObstacles[floorID] = prepared
			}
		}
	}
	for _, token := range scene.Tokens {
		rt.add(token)
		rt.addOwnedToken(token)
	}
	for _, element := range scene.Elements {
		rt.addElement(element)
	}
	return rt
}

func (scene *Scene) ensureRuntime() *sceneRuntime {
	// Count/revision checks also keep tests and maintenance code that replace a
	// whole token map from silently leaving the ephemeral index stale.
	if scene.runtime == nil || scene.runtime.revision != scene.Revision || scene.runtime.indexed != len(scene.Tokens) || scene.runtime.elementIndexed != len(scene.Elements) {
		scene.runtime = newSceneRuntime(scene)
	}
	return scene.runtime
}

func (scene *Scene) rebuildRuntime() { scene.runtime = newSceneRuntime(scene) }

func (scene *Scene) applyTokenRuntimeChange(old Token, existed bool, next Token, nextExists bool) {
	previousRevision := uint64(0)
	if scene.Revision > 0 {
		previousRevision = scene.Revision - 1
	}
	if scene.runtime == nil || scene.runtime.revision != previousRevision {
		// A rare out-of-band replacement (tests/maintenance/map revision) is
		// cheaper and safer to repair once than to keep a subtly stale index.
		scene.rebuildRuntime()
		return
	}
	ownersChanged := !existed || !nextExists || !slices.Equal(old.OwnerIDs, next.OwnerIDs)
	if existed {
		scene.runtime.remove(old)
		if ownersChanged {
			scene.runtime.removeOwnedToken(old)
		}
	}
	if nextExists {
		scene.runtime.add(next)
		if ownersChanged {
			scene.runtime.addOwnedToken(next)
		}
	}
	scene.runtime.revision = scene.Revision
}

func (scene *Scene) applyElementRuntimeChange(old SceneElement, existed bool, next SceneElement, nextExists bool) {
	previousRevision := uint64(0)
	if scene.Revision > 0 {
		previousRevision = scene.Revision - 1
	}
	if scene.runtime == nil || scene.runtime.revision != previousRevision {
		scene.rebuildRuntime()
		return
	}
	if existed {
		scene.runtime.removeElement(old)
	}
	if nextExists {
		scene.runtime.addElement(next)
	}
	scene.runtime.revision = scene.Revision
}

func (rt *sceneRuntime) addOwnedToken(token Token) {
	for _, owner := range token.OwnerIDs {
		if rt.ownedTokens[owner] == nil {
			rt.ownedTokens[owner] = map[string]bool{}
		}
		rt.ownedTokens[owner][token.ID] = true
	}
}

func (rt *sceneRuntime) removeOwnedToken(token Token) {
	for _, owner := range token.OwnerIDs {
		delete(rt.ownedTokens[owner], token.ID)
		if len(rt.ownedTokens[owner]) == 0 {
			delete(rt.ownedTokens, owner)
		}
	}
}

func (rt *sceneRuntime) add(token Token) {
	rt.indexed++
	half := token.Size / 2
	x0, x1 := int(math.Floor((token.X-half)/sceneSpatialCell)), int(math.Floor((token.X+half)/sceneSpatialCell))
	y0, y1 := int(math.Floor((token.Y-half)/sceneSpatialCell)), int(math.Floor((token.Y+half)/sceneSpatialCell))
	keys := make([]spatialCell, 0, (x1-x0+1)*(y1-y0+1))
	for y := y0; y <= y1; y++ {
		for x := x0; x <= x1; x++ {
			key := spatialCell{X: x, Y: y}
			bucket := rt.buckets[key]
			if bucket == nil {
				bucket = map[string]struct{}{}
				rt.buckets[key] = bucket
			}
			bucket[token.ID] = struct{}{}
			keys = append(keys, key)
		}
	}
	rt.cells[token.ID] = keys
	if token.Asset != "" {
		rt.assetAll[token.Asset]++
		incrementFloorAsset(rt.assetAllByFloor, tokenFloorID(rt.scene, token), token.Asset)
		if !token.Hidden {
			rt.assetPublic[token.Asset]++
			incrementFloorAsset(rt.assetPublicByFloor, tokenFloorID(rt.scene, token), token.Asset)
		}
	}
}

func (rt *sceneRuntime) remove(token Token) {
	if _, ok := rt.cells[token.ID]; !ok {
		return
	}
	for _, key := range rt.cells[token.ID] {
		bucket := rt.buckets[key]
		delete(bucket, token.ID)
		if len(bucket) == 0 {
			delete(rt.buckets, key)
		}
	}
	delete(rt.cells, token.ID)
	rt.indexed--
	if token.Asset != "" {
		if rt.assetAll[token.Asset] <= 1 {
			delete(rt.assetAll, token.Asset)
		} else {
			rt.assetAll[token.Asset]--
		}
		decrementFloorAsset(rt.assetAllByFloor, tokenFloorID(rt.scene, token), token.Asset)
		if !token.Hidden {
			if rt.assetPublic[token.Asset] <= 1 {
				delete(rt.assetPublic, token.Asset)
			} else {
				rt.assetPublic[token.Asset]--
			}
			decrementFloorAsset(rt.assetPublicByFloor, tokenFloorID(rt.scene, token), token.Asset)
		}
	}
}

func elementCellRange(element SceneElement) (int, int, int, int) {
	t := element.Transform
	hw, hh := t.Width/2, t.Height/2
	angle := t.Rotation * math.Pi / 180
	c, sine := math.Abs(math.Cos(angle)), math.Abs(math.Sin(angle))
	extentX, extentY := c*hw+sine*hh, sine*hw+c*hh
	cx, cy := t.X+hw, t.Y+hh
	return int(math.Floor((cx - extentX) / sceneSpatialCell)), int(math.Floor((cx + extentX) / sceneSpatialCell)),
		int(math.Floor((cy - extentY) / sceneSpatialCell)), int(math.Floor((cy + extentY) / sceneSpatialCell))
}

func elementCells(element SceneElement) ([]spatialCell, bool) {
	x0, x1, y0, y1 := elementCellRange(element)
	cellCount := int64(x1-x0+1) * int64(y1-y0+1)
	if cellCount > maxElementSpatialCells {
		return nil, true
	}
	keys := make([]spatialCell, 0, int(cellCount))
	for y := y0; y <= y1; y++ {
		for x := x0; x <= x1; x++ {
			keys = append(keys, spatialCell{X: x, Y: y})
		}
	}
	return keys, false
}

func (rt *sceneRuntime) elementPublic(element SceneElement) bool {
	layer, ok := rt.scene.Layers[element.LayerID]
	floor := rt.scene.Floors[element.FloorID]
	return ok && layer.Kind == layerKindVisual && element.Visible && layer.Visible && element.Opacity > 0 && layer.Opacity > 0 && renderAllowsElement(floor, element)
}

func incrementFloorAsset(index map[string]map[string]int, floorID, assetID string) {
	if index[floorID] == nil {
		index[floorID] = map[string]int{}
	}
	index[floorID][assetID]++
}

func decrementFloorAsset(index map[string]map[string]int, floorID, assetID string) {
	assets := index[floorID]
	if assets[assetID] <= 1 {
		delete(assets, assetID)
	} else {
		assets[assetID]--
	}
	if len(assets) == 0 {
		delete(index, floorID)
	}
}

func (rt *sceneRuntime) addElement(element SceneElement) {
	rt.elementIndexed++
	keys, oversized := elementCells(element)
	if oversized {
		rt.oversizedElements[element.ID] = struct{}{}
	}
	for _, key := range keys {
		bucket := rt.elementBuckets[key]
		if bucket == nil {
			bucket = map[string]struct{}{}
			rt.elementBuckets[key] = bucket
		}
		bucket[element.ID] = struct{}{}
	}
	rt.elementCells[element.ID] = keys
	if element.AssetID != "" {
		rt.assetAll[element.AssetID]++
		incrementFloorAsset(rt.assetAllByFloor, element.FloorID, element.AssetID)
		if rt.elementPublic(element) {
			rt.assetPublic[element.AssetID]++
			incrementFloorAsset(rt.assetPublicByFloor, element.FloorID, element.AssetID)
			if element.Interaction == nil {
				incrementFloorAsset(rt.staticPublicAssets, element.FloorID, element.AssetID)
			}
		}
	}
}

func (rt *sceneRuntime) removeElement(element SceneElement) {
	if _, ok := rt.elementCells[element.ID]; !ok {
		return
	}
	for _, key := range rt.elementCells[element.ID] {
		bucket := rt.elementBuckets[key]
		delete(bucket, element.ID)
		if len(bucket) == 0 {
			delete(rt.elementBuckets, key)
		}
	}
	delete(rt.elementCells, element.ID)
	delete(rt.oversizedElements, element.ID)
	rt.elementIndexed--
	if element.AssetID != "" {
		if rt.assetAll[element.AssetID] <= 1 {
			delete(rt.assetAll, element.AssetID)
		} else {
			rt.assetAll[element.AssetID]--
		}
		decrementFloorAsset(rt.assetAllByFloor, element.FloorID, element.AssetID)
		if rt.elementPublic(element) {
			if rt.assetPublic[element.AssetID] <= 1 {
				delete(rt.assetPublic, element.AssetID)
			} else {
				rt.assetPublic[element.AssetID]--
			}
			decrementFloorAsset(rt.assetPublicByFloor, element.FloorID, element.AssetID)
			if element.Interaction == nil {
				decrementFloorAsset(rt.staticPublicAssets, element.FloorID, element.AssetID)
			}
		}
	}
}

func (rt *sceneRuntime) query(region SceneRegion) []Token {
	x0, x1 := int(math.Floor(region.Left/sceneSpatialCell)), int(math.Floor(region.Right/sceneSpatialCell))
	y0, y1 := int(math.Floor(region.Top/sceneSpatialCell)), int(math.Floor(region.Bottom/sceneSpatialCell))
	// Most local sweeps fit in one cell. Its IDs are already unique, and
	// only the actual matches need space in the result.
	if x0 == x1 && y0 == y1 {
		out := []Token{}
		for id := range rt.buckets[spatialCell{X: x0, Y: y0}] {
			if token, ok := rt.scene.Tokens[id]; ok && tokenIntersectsRegion(token, region) {
				out = append(out, token)
			}
		}
		return out
	}
	ids := map[string]struct{}{}
	cellCount := (x1 - x0 + 1) * (y1 - y0 + 1)
	if cellCount > len(rt.buckets) {
		for key, bucket := range rt.buckets {
			if key.X < x0 || key.X > x1 || key.Y < y0 || key.Y > y1 {
				continue
			}
			for id := range bucket {
				ids[id] = struct{}{}
			}
		}
	} else {
		for y := y0; y <= y1; y++ {
			for x := x0; x <= x1; x++ {
				for id := range rt.buckets[spatialCell{X: x, Y: y}] {
					ids[id] = struct{}{}
				}
			}
		}
	}
	out := make([]Token, 0, len(ids))
	for id := range ids {
		if token, ok := rt.scene.Tokens[id]; ok && tokenIntersectsRegion(token, region) {
			out = append(out, token)
		}
	}
	return out
}

func (rt *sceneRuntime) queryElements(region SceneRegion) []SceneElement {
	x0, x1 := int(math.Floor(region.Left/sceneSpatialCell)), int(math.Floor(region.Right/sceneSpatialCell))
	y0, y1 := int(math.Floor(region.Top/sceneSpatialCell)), int(math.Floor(region.Bottom/sceneSpatialCell))
	ids := map[string]struct{}{}
	for elementID := range rt.oversizedElements {
		ids[elementID] = struct{}{}
	}
	cellCount := (x1 - x0 + 1) * (y1 - y0 + 1)
	if cellCount > len(rt.elementBuckets) {
		for key, bucket := range rt.elementBuckets {
			if key.X < x0 || key.X > x1 || key.Y < y0 || key.Y > y1 {
				continue
			}
			for elementID := range bucket {
				ids[elementID] = struct{}{}
			}
		}
	} else {
		for y := y0; y <= y1; y++ {
			for x := x0; x <= x1; x++ {
				for elementID := range rt.elementBuckets[spatialCell{X: x, Y: y}] {
					ids[elementID] = struct{}{}
				}
			}
		}
	}
	out := make([]SceneElement, 0, len(ids))
	for elementID := range ids {
		if element, ok := rt.scene.Elements[elementID]; ok && elementIntersectsRegion(element, region) {
			out = append(out, element)
		}
	}
	return out
}

func firstScene(ss *Session) *Scene {
	var first *Scene
	for _, scene := range ss.Scenes {
		if first == nil || scene.ID < first.ID {
			first = scene
		}
	}
	return first
}

func ssScene(ss *Session, sceneID string) *Scene {
	if ss == nil || sceneID == "" {
		return nil
	}
	return ss.Scenes[sceneID]
}

func sceneVisible(scene *Scene, member *Member) bool {
	return scene != nil && (memberIsGM(member) || scene.Published)
}

func (s *Server) sceneList(ss *Session, member *Member) []SceneSummary {
	out := make([]SceneSummary, 0, len(ss.Scenes))
	for _, scene := range ss.Scenes {
		if sceneVisible(scene, member) {
			out = append(out, SceneSummary{ID: scene.ID, Name: scene.Name, Published: scene.Published, Cover: scene.Cover})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func (s *Server) snapshotCampaign(ss *Session, member *Member) any {
	registry, _ := MergeDefinitionRegistries(sessionRegistries(ss))
	snapshot := map[string]any{
		"type":                 "campaignSnapshot",
		"simulation":           s.simulationView(ss, member),
		"id":                   ss.ID,
		"name":                 ss.Name,
		"campaignRevision":     ss.CampaignRevision,
		"objectGlow":           normalizedObjectGlow(ss.ObjectGlow),
		"visionVisual":         visionVisualSettings(ss),
		"visionVisualRevision": ss.CampaignRevision,
		"registryRevision":     ss.RegistryRevision,
		"scenes":               s.sceneList(ss, member),
		"you":                  *member,
	}
	if memberIsGM(member) {
		snapshot["editorCatalog"] = ss.catalogEdits(member.ID)
	}
	for key, value := range resourceOverlayPayload(ss, member, registry) {
		snapshot[key] = value
	}
	return snapshot
}

func sceneEntryPoint(scene *Scene, member *Member) *geom.ScenePoint {
	if scene == nil || member == nil {
		return nil
	}
	for _, token := range scene.Tokens {
		if tokenOwnedBy(token, member.ID) && (memberIsGM(member) || !token.Hidden) {
			return &geom.ScenePoint{X: token.X, Y: token.Y}
		}
	}
	return nil
}

// TokenLocator is enough to render and focus the token list. Its name is the
// character's presented name; artwork and sheet data remain scoped to spatial
// snapshots and explicit character subscriptions.
type TokenLocator struct {
	TransitionRevision uint64 `json:"transitionRevision,omitempty"`

	ID       string   `json:"id"`
	Name     string   `json:"name"`
	FloorID  string   `json:"floorId"`
	X        float64  `json:"x"`
	Y        float64  `json:"y"`
	Size     float64  `json:"size"`
	Rotation float64  `json:"rotation"`
	Color    string   `json:"color"`
	OwnerIDs []string `json:"ownerIds"`
	Hidden   bool     `json:"hidden"`
}

// GM locators keep a lightweight character link for sheets outside the viewport.
// Player locators deliberately exclude character IDs and artwork metadata.
type GMTokenLocator struct {
	Appearance *appearanceRecord `json:"appearance,omitempty"`
	TokenLocator
	CharacterInstanceID string  `json:"characterInstanceId,omitempty"`
	Asset               string  `json:"asset,omitempty"`
	Opacity             float64 `json:"opacity"`
}

func gmTokenLocator(token Token) GMTokenLocator {
	return GMTokenLocator{Appearance: token.Appearance, TokenLocator: tokenLocator(token), CharacterInstanceID: token.CharacterInstanceID, Asset: token.Asset, Opacity: token.Opacity}
}

func gmTokenCatalog(session *Session, registry EffectiveRegistry, scene *Scene) map[string]GMTokenLocator {
	catalog := make(map[string]GMTokenLocator, len(scene.Tokens))
	for id, token := range scene.Tokens {
		catalog[id] = gmTokenLocator(presentToken(session, registry, token))
	}
	return catalog
}

func tokenLocator(token Token) TokenLocator {
	return TokenLocator{
		TransitionRevision: token.TransitionRevision,

		ID:       token.ID,
		Name:     token.Name,
		FloorID:  token.FloorID,
		X:        token.X,
		Y:        token.Y,
		Size:     token.Size,
		Rotation: token.Rotation,
		Color:    token.Color,
		OwnerIDs: append([]string(nil), token.OwnerIDs...),
		Hidden:   token.Hidden,
	}
}

func presentToken(session *Session, registry EffectiveRegistry, token Token) Token {
	presented := cloneToken(token)
	presented.Name = ""
	presented.Asset = ""
	instance, exists := session.CharacterInstances[token.CharacterInstanceID]
	if !exists {
		return presented
	}
	presented.Name = instance.Name
	presented.Asset = effectiveCharacterAvatar(session, instance, registry)
	presented.Appearance = displayedAppearance(instance, presented.Asset)
	return presented
}

func tokenHasLocator(token Token, member *Member) bool {
	return member != nil && !memberIsGM(member) && tokenOwnedBy(token, member.ID) && !token.Hidden
}

func ownedTokenLocators(session *Session, registry EffectiveRegistry, scene *Scene, member *Member) map[string]TokenLocator {
	owned := map[string]TokenLocator{}
	if scene == nil || member == nil || memberIsGM(member) {
		return owned
	}
	for tokenID, token := range scene.Tokens {
		if !tokenHasLocator(token, member) {
			continue
		}
		owned[tokenID] = tokenLocator(presentToken(session, registry, token))
	}
	return owned
}

func ownedTokenListAvatars(session *Session, registry EffectiveRegistry, scene *Scene, member *Member) map[string]any {
	avatars := map[string]any{}
	if scene == nil || member == nil || memberIsGM(member) {
		return avatars
	}
	for tokenID, token := range scene.Tokens {
		if !tokenHasLocator(token, member) {
			continue
		}
		presented := presentToken(session, registry, token)
		if presented.Asset != "" {
			avatars[tokenID] = presented.Asset
		} else if presented.Appearance != nil {
			avatars[tokenID] = presented.Appearance
		}
	}
	return avatars
}

func tokenListAvatarsForPeer(session *Session, registry EffectiveRegistry, scene *Scene, member *Member, peer *peer) map[string]any {
	if member == nil || !memberIsGM(member) || peer == nil || !peer.playerPreview {
		return ownedTokenListAvatars(session, registry, scene, member)
	}
	avatars := make(map[string]any, len(scene.Tokens))
	for tokenID, token := range scene.Tokens {
		if scene.ObstacleSettings.FieldOfView && !visionOwnToken(peer, token) {
			continue
		}
		presented := presentToken(session, registry, token)
		if presented.Asset != "" {
			avatars[tokenID] = presented.Asset
		} else if presented.Appearance != nil {
			avatars[tokenID] = presented.Appearance
		}
	}
	return avatars
}

func tokenLocatorsForPeer(session *Session, registry EffectiveRegistry, scene *Scene, peer *peer) map[string]TokenLocator {
	if peer == nil || peer.member == nil || scene == nil {
		return map[string]TokenLocator{}
	}
	if !memberIsGM(peer.member) {
		return ownedTokenLocators(session, registry, scene, peer.member)
	}
	locators := map[string]TokenLocator{}
	if !peer.playerPreview {
		return locators
	}
	for tokenID, token := range scene.Tokens {
		if scene.ObstacleSettings.FieldOfView && !visionOwnToken(peer, token) {
			continue
		}
		locators[tokenID] = tokenLocator(presentToken(session, registry, token))
	}
	return locators
}

type previewTokenChoice struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	FloorID string `json:"floorId"`
}

func previewTokenRoster(ss *Session, scene *Scene) []previewTokenChoice {
	choices := []previewTokenChoice{}
	for _, token := range scene.Tokens {
		if !token.Hidden {
			choices = append(choices, previewTokenChoice{token.ID, ss.CharacterInstances[token.CharacterInstanceID].Name, tokenFloorID(scene, token)})
		}
	}
	return choices
}

func (s *Server) snapshotScene(ss *Session, member *Member, sceneID string, region *SceneRegion) any {
	scene := ss.Scenes[sceneID]
	return s.snapshotSceneAtFloor(ss, member, sceneID, region, currentFloorForMember(scene, member, ""))
}

func (s *Server) snapshotSceneAtFloor(ss *Session, member *Member, sceneID string, region *SceneRegion, floorID string) any {
	return s.snapshotSceneAtFloorProjection(ss, member, sceneID, region, floorID, !memberIsGM(member), nil)
}

func (s *Server) snapshotSceneAtFloorProjection(ss *Session, member *Member, sceneID string, region *SceneRegion, floorID string, playerProjection bool, p *peer) any {
	scene := ss.Scenes[sceneID]
	if !sceneVisible(scene, member) {
		return s.snapshotCampaign(ss, member)
	}
	if scene.Floors[floorID].ID == "" {
		floorID = currentFloorForMember(scene, member, "")
	}
	visibleFloors := visibleFloorSet(scene, floorID)
	if p == nil && playerProjection && scene.ObstacleSettings.FieldOfView {
		p = &peer{member: member, sceneID: scene.ID, floorID: floorID, playerPreview: memberIsGM(member)}
		if !memberIsGM(member) {
			currentFloorForPeer(p, scene)
		}
	}
	visionStarted := time.Now()
	vision := visionForPeerAt(ss, scene, p, floorID, visionStarted)
	visionMs := float64(time.Since(visionStarted).Microseconds()) / 1000
	registry, _ := MergeDefinitionRegistries(sessionRegistries(ss))
	tokens := map[string]Token{}
	elements := map[string]SceneElement{}
	assets := make(map[string]raster.Asset)

	if region != nil {
		runtime := scene.ensureRuntime()
		for _, token := range runtime.queryAt(*region, visionStarted) {
			if _, visible := visibleFloors[tokenFloorID(scene, token)]; visible && (!playerProjection || !token.Hidden) && tokenInVision(p, scene, vision, token) {
				presented := presentToken(ss, registry, token)
				tokens[token.ID] = presented
				if asset, ok := ss.Assets[presented.Asset]; ok {
					assets[asset.ID] = raster.PublicAsset(asset)
				}
			}
		}
		for _, element := range runtime.queryElements(*region) {
			if _, visible := visibleFloors[element.FloorID]; !visible {
				continue
			}
			if playerProjection && !runtime.elementPublic(element) {
				continue
			}
			if !elementInVision(vision, element) {
				continue
			}
			elements[element.ID] = projectObjectElement(element)
			if asset, ok := ss.Assets[element.AssetID]; ok {
				assets[asset.ID] = raster.PublicAsset(asset)
			}
		}
	}

	members := make(map[string]Member, len(ss.Members))
	for memberID, campaignMember := range ss.Members {
		members[memberID] = *campaignMember
	}
	online := map[string]bool{}
	for p := range s.peers {
		if p.session == ss.ID {
			online[p.member.ID] = true
		}
	}
	metadata := SceneMetadata{ID: scene.ID, Name: scene.Name, Published: scene.Published, Revision: scene.Revision, Bounds: scene.Bounds}
	var entry *geom.ScenePoint
	if region == nil && (!playerProjection || !memberIsGM(member)) {
		entry = sceneEntryPoint(scene, member)
	}
	layers := make(map[string]Layer, len(scene.Layers))
	for layerID, layer := range scene.Layers {
		if !playerProjection {
			layers[layerID] = layer
		} else if _, visible := visibleFloors[layer.FloorID]; visible {
			layers[layerID] = layer
		}
	}
	markers := []map[string]any{}
	if playerProjection {
		for _, transition := range scene.Transitions {
			for i, endpoint := range [...]TransitionEndpoint{transition.EndpointA, transition.EndpointB} {
				if !transition.ShowToPlayers && transition.VisibleEndpoint != [2]string{"endpointA", "endpointB"}[i] {
					continue
				}
				if _, ok := visibleFloors[endpoint.FloorID]; ok {
					marker := map[string]any{"floorId": endpoint.FloorID, "position": endpoint.Position}
					if transition.ShowName {
						marker["name"] = transition.Name
					}
					markers = append(markers, marker)
				}
			}
		}
	}
	transitions := scene.Transitions
	if playerProjection {
		// Transition geometry is editor state. Runtime triggering is authoritative
		// on the server, so players do not need endpoint metadata.
		transitions = map[string]Transition{}
	}
	floors := make(map[string]board.Floor, len(scene.Floors))
	for key, floor := range scene.Floors {
		floor.Obstacles = nil
		draft := floor.EditorDrafts[member.ID]
		floor.EditorDrafts = nil
		floor.AreaDrafts = draft.Areas
		floor.ObstacleDraft = draft.Obstacle
		if playerProjection {
			floor.AreaDrafts = nil
			floor.ObstacleDraft = nil
		}
		floors[key] = floor
	}
	areas := areasForPeer(ss, scene, playerProjection, floorID, region, vision, p)
	movementAreas := projectMovementAreas(ss, scene, floorID, region, playerProjection, areas)
	snapshot := map[string]any{
		"type":                  "snapshot",
		"id":                    ss.ID,
		"name":                  ss.Name,
		"scene":                 metadata,
		"revision":              scene.Revision,
		"currentFloorId":        floorID,
		"areas":                 trackAreaContours(p, areas, false),
		"movementAreas":         movementAreas,
		"movementWalls":         projectMovementWalls(ss, scene, floorID, region, vision, playerProjection),
		"mapTools":              maptools.NormalizedMapTools(scene.MapTools),
		"initiative":            projectInitiativeForPeer(ss, scene, p, playerProjection, vision),
		"combatHud":             combatHUD(ss, scene, member, p),
		"objectGlow":            normalizedObjectGlow(ss.ObjectGlow),
		"visionVisual":          visionVisualSettings(ss),
		"visionVisualRevision":  ss.CampaignRevision,
		"floors":                floors,
		"obstacles":             projectObstacles(ss, scene, floorID, playerProjection),
		"actionDoors":           projectActionDoors(ss, scene, floorID, region, vision, playerProjection),
		"actionHints":           p.trackActionHints(projectActionHints(ss, scene, floorID, region, vision, playerProjection)),
		"spatialActionsEnabled": scene.ObstacleSettings.SpatialActions,
		"fieldOfViewEnabled":    scene.ObstacleSettings.FieldOfView,
		"layers":                layers,
		"elements":              elements,
		"tokens":                tokens,
		"characterDisplays":     characterDisplaysForViewer(ss, registry, tokens, member, p != nil && p.playerPreview),
		"ownedTokens":           ownedTokenLocators(ss, registry, scene, member),
		"tokenListAvatars":      tokenListAvatarsForPeer(ss, registry, scene, member, p),
		"appearanceCatalog":     ss.appearanceRevision(),
		"transitions":           transitions,
		"transitionMarkers":     markers,
		"assets":                assets,
		"members":               members,
		"you":                   *member,
		"online":                online,
		"region":                region,
		"entry":                 entry,
	}
	if ss.CombatSceneID != scene.ID {
		scene.projectMotions(snapshot, p, tokens, time.Now())
	}
	if vision != nil {
		presentation := decorateVisionAngles(ss, p, vision, tokens)
		snapshot["vision"] = presentation
		p.predictionGeometrySent, p.predictionGeometryPublicSent = presentation.PredictionGeometry, presentation.PredictionGeometryPublic
		snapshot["visionDiagnostic"] = map[string]float64{"visionMs": visionMs, "buildMs": vision.buildMs}
		p.visionSent, p.visionElements = vision, elements
		p.visionTokens = make(map[string]Token, len(tokens))
		for id := range tokens {
			p.visionTokens[id] = scene.tokenAt(id, visionStarted)
		}
		scene.pruneMemory()
		scene.reconcileMemory(ss, p, vision, p.visionTokens, "", false, visionStarted)
		snapshot["memory"] = scene.projectMemory(ss, p, vision, p.visionTokens, true, nil)
	} else if p != nil {
		p.memorySent = nil
		p.vision, p.visionSent, p.visionTokens, p.visionElements = nil, nil, nil, nil
		p.predictionGeometrySent, p.predictionGeometryPublicSent = nil, false
	}
	if p != nil {
		s.observeFog(scene, p, vision, true)
		if cones := p.coneUpdate(ss, scene, true); cones != nil {
			snapshot["visionCones"] = cones
		} else {
			p.cones = nil
		}
	}
	if !playerProjection {
		snapshot["obstacleSettings"] = scene.ObstacleSettings
		snapshot["obstacleSettingsRevision"] = scene.ObstacleSettingsRevision
		snapshot["obstaclePresets"] = obstaclePresetProjection(ss.Ruleset)
		if region == nil {
			snapshot["obstacleOptions"] = obstacleEditorOptions(ss.Ruleset)
		}
		snapshot["registryRevision"] = ss.RegistryRevision
	}
	for key, value := range resourceOverlayPayload(ss, member, registry) {
		snapshot[key] = value
	}
	if p != nil {
		snapshot["ownedTokens"] = tokenLocatorsForPeer(ss, registry, scene, p)
	}
	if !playerProjection && region == nil {
		snapshot["combatSettings"] = combatSettingsForMember(ss, member, false)
		snapshot["tokenCatalog"] = gmTokenCatalog(ss, registry, scene)
		snapshot["manualAreaOptions"] = manualAreaOptions(ss)
	}
	if !playerProjection && region == nil {
		snapshot["elementCatalog"] = sceneElementCatalog(scene)
	}
	if !playerProjection && memberIsGM(member) {
		snapshot["npcAdmin"] = scene.npcAdminView(ss, nil)
	}
	if npc := projectNPCPlans(ss, scene, p, registry, region, floorID, nil, visionStarted, true); npc != nil {
		snapshot["npcPlans"] = npc
	}
	if p != nil {
		s.markNPCSight(ss, scene)
	}
	return snapshot
}

// The editor catalog deliberately omits asset references. It supports the GM
// tree and navigation without authorizing or loading image bytes outside the
// current spatial region.
func sceneElementCatalog(scene *Scene) map[string]SceneElement {
	catalog := make(map[string]SceneElement, len(scene.Elements))
	for elementID, element := range scene.Elements {
		catalog[elementID] = catalogElement(element)
	}
	return catalog
}

func catalogElement(element SceneElement) SceneElement {
	element.AssetID = ""
	return projectObjectElement(element)
}

// Delivery is local to one Scene subscription. Scene revision describes the
// authoritative state; delivery describes only events actually sent to this
// peer, so filtered region-local events do not look like packet loss.
func (s *Server) snapshotSceneForPeer(ss *Session, p *peer) any {
	if p.previewRevision == 0 {
		p.previewRevision = 1
	}
	if p.playerPreview && p.previewAssetKey == "" {
		p.previewAssetKey = id()
		s.previewPeers[p.previewAssetKey] = p
	}
	scene := ss.Scenes[p.sceneID]
	p.floorID = currentFloorForPeer(p, scene)
	snapshot := s.snapshotSceneAtFloorProjection(ss, p.member, p.sceneID, p.region, p.floorID, peerUsesPlayerProjection(p), p)
	if value, ok := snapshot.(map[string]any); ok && value["type"] == "snapshot" {
		value["battleContext"] = ss.combatContext()
		value["wallEditing"] = scene.wallEditors > 0
		if memberIsGM(p.member) && !p.playerPreview {
			value["wallEditorSession"] = p.wallEditorSession
			value["combatHistory"] = ss.combatView(scene.ID)
			value["editorHistory"] = ss.editorView(scene.ID, p.member.ID)
			if f := scene.Floors[p.floorID]; f.ObstacleDraft != nil || len(f.AreaDrafts) > 0 {
				value["legacyDrafts"] = board.EditorDrafts{Obstacle: f.ObstacleDraft, Areas: f.AreaDrafts}
			}
		}
		value["delivery"] = p.delivery
		value["activeTokenId"] = p.activeTokenID
		value["playerPreview"] = p.playerPreview
		value["previewRevision"] = p.previewRevision
		if p.playerPreview {
			value["previewAssetKey"] = p.previewAssetKey
		}
		if p.playerPreview && memberIsGM(p.member) && scene.ObstacleSettings.FieldOfView {
			if !p.previewChoicesSent {
				value["previewTokenChoices"] = previewTokenRoster(ss, scene)
				p.previewChoicesSent = true
			}
		} else {
			p.previewChoicesSent = false
		}
		if scene.ObstacleSettings.FieldOfView && peerUsesPlayerProjection(p) {
			if p.visionAssetKey == "" {
				p.visionAssetKey = id()
			}
			value["visionAssetKey"] = p.visionAssetKey
		}
		if token, ok := activeTokenForPeer(p, scene, p.activeTokenID); ok {
			// Only the authorized active character ID is exposed. Other player
			// locators remain lightweight and do not disclose character links.
			if !p.playerPreview || peerCanControlToken(p, token) {
				value["activeCharacterId"] = token.CharacterInstanceID
			}
			if p.region == nil && peerUsesPlayerProjection(p) {
				value["entry"] = &geom.ScenePoint{X: token.X, Y: token.Y}
			}
		}
	}
	return snapshot
}

func (s *Server) publishCampaign(ss *Session) {
	for p := range s.peers {
		if p.session == ss.ID {
			s.send(p, s.snapshotCampaign(ss, p.member))
		}
	}
}

func (s *Server) publishSceneSnapshot(ss *Session, sceneID string) {
	s.publishEditorSnapshot(ss, sceneID, false)
}

func (s *Server) publishEditorSnapshot(ss *Session, sceneID string, tokens bool) {
	var catalog map[string]GMTokenLocator
	if scene := ss.Scenes[sceneID]; scene != nil {
		for floor := range scene.mapInk {
			if scene.Floors[floor].ID == "" {
				delete(scene.mapInk, floor)
			}
		}
	}
	for p := range s.peers {
		if p.session == ss.ID && p.sceneID == sceneID {
			snapshot := s.snapshotSceneForPeer(ss, p)
			// Structural operations are rare and can create, move or remove many
			// elements at once. Refresh the GM-only catalog with that snapshot;
			// ordinary viewport snapshots intentionally omit it.
			if memberIsGM(p.member) && !p.playerPreview {
				if value, ok := snapshot.(map[string]any); ok && value["type"] == "snapshot" {
					if scene := ss.Scenes[sceneID]; scene != nil {
						value["elementCatalog"] = sceneElementCatalog(scene)
						if tokens {
							if catalog == nil {
								registry, _ := MergeDefinitionRegistries(sessionRegistries(ss))
								catalog = gmTokenCatalog(ss, registry, scene)
							}
							value["tokenCatalog"] = catalog
						}
					}
				}
			}
			s.send(p, snapshot)
		}
	}
}

// Asset access is derived from currently accessible scene state. Knowing a
// campaign asset ID alone is not authorization. Runtime reference counts avoid
// rescanning all Scene objects for every binary tile/image request.
func assetVisibleTo(ss *Session, member *Member, sceneID, assetID string) bool {
	return assetVisibleToAtToken(ss, member, sceneID, assetID, "")
}

func assetVisibleToAtToken(ss *Session, member *Member, sceneID, assetID, activeTokenID string) bool {
	asset, ok := ss.Assets[assetID]
	if !ok {
		return false
	}
	if raster.IsCharacterArtworkAsset(asset) && avatarAssetVisibleTo(ss, member, assetID) {
		return true
	}
	return rasterVisibleToAtToken(ss, member, sceneID, assetID, activeTokenID, true)
}

func sceneRasterVisibleToAtToken(ss *Session, member *Member, sceneID, assetID, activeTokenID string) bool {
	return rasterVisibleToAtToken(ss, member, sceneID, assetID, activeTokenID, false)
}

func rasterVisibleToAtToken(ss *Session, member *Member, sceneID, assetID, activeTokenID string, includeTokens bool) bool {
	asset, ok := ss.Assets[assetID]
	if !ok {
		return false
	}
	scene := ss.Scenes[sceneID]
	if !sceneVisible(scene, member) {
		return false
	}
	rt := scene.ensureRuntime()
	if memberIsGM(member) {
		return rt.assetAll[assetID] > 0
	}
	floorID := currentFloorForMember(scene, member, "")
	if token, ok := activeTokenForMember(scene, member, activeTokenID); ok {
		floorID = tokenFloorID(scene, token)
	}
	visibleFloors := visibleFloorSet(scene, floorID)
	if scene.ObstacleSettings.FieldOfView {
		return fovRasterVisible(ss, scene, member, nil, visibleFloors, assetID, includeTokens)
	}
	if includeTokens && raster.IsCharacterArtworkAsset(asset) {
		registry, err := MergeDefinitionRegistries(sessionRegistries(ss))
		if err == nil {
			for _, token := range scene.Tokens {
				if _, visible := visibleFloors[token.FloorID]; visible && !token.Hidden && presentToken(ss, registry, token).Asset == assetID {
					return true
				}
			}
		}
	}
	for visibleFloorID := range visibleFloors {
		if rt.assetPublicByFloor[visibleFloorID][assetID] > 0 {
			return true
		}
	}
	return false
}

func assetVisibleToPeer(ss *Session, peer *peer, assetID string) bool {
	return rasterVisibleToPeer(ss, peer, assetID, true)
}

func rasterVisibleToPeer(ss *Session, peer *peer, assetID string, includeTokens bool) bool {
	asset, ok := ss.Assets[assetID]
	if !ok || peer == nil || peer.member == nil {
		return false
	}
	scene := ss.Scenes[peer.sceneID]
	if !sceneVisible(scene, peer.member) {
		return false
	}
	runtime := scene.ensureRuntime()
	if !peerUsesPlayerProjection(peer) {
		if includeTokens && raster.IsCharacterArtworkAsset(asset) && avatarAssetVisibleTo(ss, peer.member, assetID) {
			return true
		}
		return runtime.assetAll[assetID] > 0
	}
	visibleFloors := visibleFloorSet(scene, currentFloorForPeer(peer, scene))
	if scene.ObstacleSettings.FieldOfView {
		return fovRasterVisible(ss, scene, peer.member, peer, visibleFloors, assetID, includeTokens)
	}
	for visibleFloorID := range visibleFloors {
		if runtime.assetPublicByFloor[visibleFloorID][assetID] > 0 {
			return true
		}
	}
	if includeTokens && raster.IsCharacterArtworkAsset(asset) {
		registry, _ := MergeDefinitionRegistries(sessionRegistries(ss))
		for _, token := range scene.Tokens {
			_, floorVisible := visibleFloors[token.FloorID]
			if !token.Hidden && floorVisible && presentToken(ss, registry, token).Asset == assetID {
				return true
			}
		}
	}
	return false
}

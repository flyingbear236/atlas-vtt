package server

import (
	"fmt"
	geom "planar/internal/geometry"
	"planar/internal/maptools"
)

type brushPlacement struct {
	CharacterID string `json:"characterId"`
	TokenID     string `json:"tokenId"`
	Group       string `json:"group,omitempty"`
}
type brushBatch struct {
	batch    []collectionToken
	points   []geom.ScenePoint
	behavior *npcBehavior
	result   generationResult
}

// Probe the same lattice as the commit without generating a party on each stroke.
func (ss *Session) brushCapacity(p *peer, c Command, maximum int) (any, error) {
	scene := ss.Scenes[p.sceneID]
	if scene == nil || scene.ID != c.SceneID || currentFloorForPeer(p, scene) != c.FloorID || scene.Floors[c.FloorID].ID == "" || layerIDByKind(scene, c.FloorID, layerKindTokens) == "" {
		return nil, problem("forbidden", "floorId", "Этаж недоступен")
	}
	if c.NPCSpawn == nil || len(c.NPCSpawn.Mask) == 0 || !c.NPCSpawn.Mask.valid() || !c.NPCSpawn.Bounds.valid() || maximum < 0 || maximum > maxNPCRoutesPerScene {
		return nil, problem("invalid_request", "npcSpawn", "Проверьте область и максимум")
	}
	if maximum == 0 {
		maximum = maxNPCRoutesPerScene
	}
	req := *c.NPCSpawn
	req.Count = min(maximum, maxSceneTokens-len(scene.Tokens))
	if req.Enable && scene.NPCBehavior != nil {
		req.Count = min(req.Count, maxNPCRoutesPerScene-len(scene.NPCBehavior.Actors))
	}
	if req.Count <= 0 {
		return nil, problem("limit", "sceneId", "Достигнут лимит токенов или NPC сцены")
	}
	req.PreviewID = "capacity"
	req.limits = &tokenMovementLimits{presets: ss.Ruleset.obstaclePlan}
	size := maptools.NormalizedMapTools(scene.MapTools).DefaultTokenSize
	points, _ := scene.npcSpawnPoints(c.FloorID, req, size, c.at)
	return map[string]int{"found": len(points)}, nil
}

func (req *npcSpawnRequest) fitsFloor(scene *Scene, floor string, p geom.ScenePoint, size float64) bool {
	if !CanOccupyTokenPoint(scene, floor, p) {
		return false
	}
	if req.limits == nil {
		return true
	}
	for _, dir := range [...]geom.ScenePoint{{X: 1}, {X: -1}, {Y: 1}, {Y: -1}, {X: .707, Y: .707}, {X: .707, Y: -.707}, {X: -.707, Y: .707}, {X: -.707, Y: -.707}} {
		q := geom.ScenePoint{X: p.X + dir.X*size/2, Y: p.Y + dir.Y*size/2}
		if !CanOccupyTokenPoint(scene, floor, q) || !scene.movementAllowed(floor, p, q, *req.limits) {
			return false
		}
	}
	return true
}

func (ss *Session) brushSpace(p *peer, c Command, key string) (any, error) {
	if c.NPCSpawn == nil {
		return nil, problem("invalid_request", "npcSpawn", "Укажите геометрию")
	}
	req := *c.NPCSpawn
	req.PreviewID = key
	c.NPCSpawn = &req
	_, err := ss.prepareBrush(p, c)
	if err != nil {
		if issue, ok := err.(*generationProblem); ok && issue.Code == "insufficient_space" {
			return issue, nil
		}
		return nil, err
	}
	return map[string]int{"found": req.Count, "required": req.Count}, nil
}

// Resolves both geometry and simulation against the current scene. No scene
// writes, root creation or reservations while building the batch.
func (ss *Session) prepareBrush(p *peer, c Command) (*brushBatch, error) {
	scene := ss.Scenes[p.sceneID]
	req := c.NPCSpawn
	if !generationGM(ss, p, c) || scene == nil || c.SceneID != "" && scene.ID != c.SceneID || currentFloorForPeer(p, scene) != c.FloorID || scene.Floors[c.FloorID].ID == "" || layerIDByKind(scene, c.FloorID, layerKindTokens) == "" {
		return nil, problem("forbidden", "floorId", "Этаж недоступен")
	}
	d, err := ss.draft(p.member.ID, req.PreviewID, "brush", c.at)
	if err != nil {
		return nil, err
	}
	if req.Count != 0 || req.Enable || len(req.Groups)+len(req.Placements) != 0 {
		return nil, problem("invalid_request", "npcSpawn", "Состав и поведение зафиксированы предпросмотром")
	}
	req.Count, req.Enable, req.Groups = len(d.members), d.simulation.Enabled, d.simulation.Groups
	if len(scene.Tokens)+req.Count > maxSceneTokens {
		return nil, problem("limit", "sceneId", "Превышен лимит токенов")
	}
	size := maptools.NormalizedMapTools(scene.MapTools).DefaultTokenSize
	req.limits = &tokenMovementLimits{presets: ss.Ruleset.obstaclePlan}
	if !req.Bounds.valid() || len(req.Mask) == 0 || !req.Mask.valid() || req.Center != (geom.ScenePoint{}) {
		return nil, problem("invalid_request", "npcSpawn.bounds", "Закрасьте область для кисти")
	}
	points, err := scene.npcSpawnPoints(c.FloorID, *req, size, c.at)
	if err != nil {
		found := len(points)
		return nil, &generationProblem{Code: "insufficient_space", Path: "npcSpawn", Message: fmt.Sprintf("Свободно %d из %d мест", len(points), req.Count), Found: &found, Required: req.Count}
	}
	b := &brushBatch{points: points, behavior: scene.NPCBehavior}
	enabled := req.Enable
	b.result.Enabled = &enabled
	staged := Scene{NPCBehavior: scene.NPCBehavior, Tokens: make(map[string]Token, req.Count)}
	ids := make([]string, req.Count)
	for i, ch := range d.members {
		if _, exists := ss.CharacterInstances[ch.ID]; exists {
			return nil, problem("revision_conflict", ch.ID, "Экземпляр уже создан")
		}
		b.batch = append(b.batch, collectionToken{character: ch, created: true})
		ids[i] = id()
		staged.Tokens[ids[i]] = Token{ID: ids[i], CharacterInstanceID: ch.ID, FloorID: c.FloorID}
		item := brushPlacement{CharacterID: ch.ID, TokenID: ids[i]}
		if len(req.Groups) > 0 {
			item.Group = req.Groups[i%len(req.Groups)]
		}
		b.result.Placed = append(b.result.Placed, item)
	}
	if req.Enable || len(req.Groups) > 0 {
		b.behavior, err = staged.spawnBehavior(ss, req, ids)
		if err != nil {
			return nil, problem("limit", "simulation", err.Error())
		}
	}
	req.prepared = b
	return b, nil
}

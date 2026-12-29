package server

import (
	"fmt"
	"math"
	"math/rand/v2"
	"time"

	geom "planar/internal/geometry"
	"planar/internal/maptools"
)

type npcSpawnRequest struct {
	placement  *actionPlacement
	PreviewID  string `json:"previewId,omitempty"`
	prepared   *brushBatch
	limits     *tokenMovementLimits
	Placements []collectionPlacement `json:"placements,omitempty"`
	Center     geom.ScenePoint       `json:"center,omitempty"`
	Groups     []string              `json:"groups,omitempty"`
	Mask       npcMask               `json:"mask,omitempty"`
	Count      int                   `json:"count"`
	Bounds     SceneRegion           `json:"bounds"`
	Enable     bool                  `json:"enable"`
}

// Sample a bounded lattice in random order without replacement. Spacing
// guarantees that new tokens do not overlap each other. Mark existing
// footprints once, including the current position of travelling NPCs.
func (scene *Scene) npcSpawnPoints(floor string, req npcSpawnRequest, size float64, at time.Time) ([]geom.ScenePoint, error) {
	b := req.Bounds
	width, height := b.Right-b.Left, b.Bottom-b.Top
	if !req.Mask.valid() || !b.valid() || !maptools.ValidTokenSize(size) || width < size || height < size ||
		!geom.ValidNumber(b.Left) || !geom.ValidNumber(b.Right) || !geom.ValidNumber(b.Top) || !geom.ValidNumber(b.Bottom) {
		return nil, fmt.Errorf("Выберите область не меньше размера токена")
	}
	const limit = 2048
	budget := min(limit, 64+req.Count*4)
	if req.PreviewID != "" {
		// Reducing the request to the measured capacity must not change the lattice.
		budget = limit
	}
	nx := int(min(float64(budget), math.Floor(width/size)))
	ny := int(min(float64(budget), math.Floor(height/size)))
	cols := min(nx, max(1, int(math.Round(math.Sqrt(float64(budget)*width/height)))))
	rows := min(ny, max(1, budget/cols))
	if cols*rows < req.Count && req.PreviewID == "" {
		return nil, fmt.Errorf("Слишком мало места для %d токенов", req.Count)
	}
	dx, dy := width/float64(cols), height/float64(rows)
	occupied := make([]bool, cols*rows)
	center := geom.ScenePoint{X: b.Left + width/2, Y: b.Top + height/2}
	centerFree := req.PreviewID != "" && (cols%2 == 0 || rows%2 == 0)
	for _, t := range scene.ensureRuntime().queryAt(b, at) {
		if t.FloorID != floor {
			continue
		}
		half := (size + t.Size) / 2
		if centerFree && math.Abs(t.X-center.X) < half && math.Abs(t.Y-center.Y) < half {
			centerFree = false
		}
		x0, x1 := (t.X-half-b.Left)/dx-.5, (t.X+half-b.Left)/dx-.5
		y0, y1 := (t.Y-half-b.Top)/dy-.5, (t.Y+half-b.Top)/dy-.5
		for y := max(0, int(math.Floor(y0))+1); y < min(rows, int(math.Ceil(y1))); y++ {
			for x := max(0, int(math.Floor(x0))+1); x < min(cols, int(math.Ceil(x1))); x++ {
				occupied[y*cols+x] = true
			}
		}
	}
	points := make([]geom.ScenePoint, 0, req.Count)
	var order []int
	if req.PreviewID != "" {
		order = channelRNG(req.PreviewID, "mask").Perm(len(occupied))
	} else {
		order = rand.Perm(len(occupied))
	}
	for _, i := range order {
		if occupied[i] {
			continue
		}
		p := geom.ScenePoint{X: b.Left + (float64(i%cols)+.5)*dx, Y: b.Top + (float64(i/cols)+.5)*dy}
		if req.Mask.fits(b, p, size/2) && req.fitsFloor(scene, floor, p, size) {
			points = append(points, p)
			if len(points) == req.Count {
				return points, nil
			}
		}
	}
	// A round dab can fit a token even when every cell of a 2×2 grid
	// clips the rim. Only use the centre when the grid yielded nothing.
	if len(points) == 0 && centerFree && req.Mask.fits(b, center, size/2) && req.fitsFloor(scene, floor, center, size) {
		points = append(points, center)
		if req.Count == 1 {
			return points, nil
		}
	}
	return points, fmt.Errorf("Нашлось только %d свободных мест из %d. Увеличьте область", len(points), req.Count)
}

func (scene *Scene) spawnNPCs(ss *Session, c Command, clock *effectClockBatch) (func(), error) {
	return scene.spawnTokenBatch(ss, c, clock, nil)
}

// One reliable command, one revision and one rollback for the whole batch.
func (scene *Scene) spawnTokenBatch(ss *Session, c Command, clock *effectClockBatch, history *editorBefore) (func(), error) {
	req := c.NPCSpawn
	layer := layerIDByKind(scene, c.FloorID, layerKindTokens)
	if req == nil || req.Count < 1 || req.Count > maxNPCRoutesPerScene || layer == "" || scene.Floors[c.FloorID].ID == "" || len(c.Token.Color) > 32 || len(scene.Tokens)+req.Count > maxSceneTokens {
		return nil, fmt.Errorf("Проверьте этаж, лимит сцены и количество токенов (1–512)")
	}
	oldBehavior := scene.NPCBehavior
	configured := req.Enable || len(req.Groups) > 0
	if len(req.Groups) > 32 {
		return nil, fmt.Errorf("Выберите до 32 групп")
	}
	seen := map[string]bool{}
	for _, g := range req.Groups {
		if seen[g] || g != "" && !validNPCGroup(g) {
			return nil, fmt.Errorf("Проверьте группы NPC")
		}
		seen[g] = true
	}
	if configured && oldBehavior != nil && len(oldBehavior.Actors)+req.Count > maxNPCRoutesPerScene {
		return nil, fmt.Errorf("На сцене можно настроить до 512 NPC")
	}
	size := maptools.NormalizedMapTools(scene.MapTools).DefaultTokenSize
	var points []geom.ScenePoint
	var err error
	if req.prepared != nil {
		points = req.prepared.points
	} else if len(req.Placements) > 0 {
		points, err = scene.collectionPoints(c.FloorID, req, size, c.at)
	} else {
		points, err = scene.npcSpawnPoints(c.FloorID, *req, size, c.at)
	}
	if err != nil {
		return nil, err
	}
	var registry EffectiveRegistry
	if req.placement != nil {
		registry = req.placement.registry
	} else {
		registry, err = MergeDefinitionRegistries(sessionRegistries(ss))
		if err != nil {
			return nil, err
		}
	}
	var batch []collectionToken
	var catalog *appearanceCatalog
	if req.prepared != nil {
		batch = req.prepared.batch
	} else if len(req.Placements) > 0 {
		batch, err = ss.collectionTokens(req, registry)
		if err != nil {
			return nil, err
		}
		// Record only pre-existing heroes. A newly linked preset may occur
		// more than once in this batch, so check before inserting any tokens.
		if history != nil {
			history.linkedCharacters = map[string]bool{}
			for _, item := range batch {
				id := item.character.ID
				if _, exists := ss.CharacterInstances[id]; exists {
					history.linkedCharacters[id] = true
				}
			}
		}
	} else {
		catalog, err = activeAppearance(registry.appearance)
		if err != nil {
			return nil, err
		}
	}
	oldRev := ss.CharacterRevision
	ids := make([]string, 0, len(points))
	rollback := func() {
		clock.rollback()
		scene.NPCBehavior = oldBehavior
		ss.CharacterRevision = oldRev
		for i, key := range ids {
			t := scene.Tokens[key]
			updateCharacterReference(ss, scene.ID, t, true, Token{}, false)
			delete(scene.Tokens, key)
			if batch == nil || batch[i].created {
				delete(ss.CharacterInstances, t.CharacterInstanceID)
			}
		}
		scene.runtime = nil
	}
	for i, p := range points {
		var ch CharacterInstance
		owners := []string{}
		if batch == nil {
			ch = characterBase(nextCharacterID(ss), nil)
			ch.Appearance, err = catalog.GenerateNPC(newAppearanceSeed())
			if err != nil {
				rollback()
				return nil, err
			}
			ch.Name = fmt.Sprintf("NPC %d", len(scene.Tokens)+1)
		} else {
			ch = batch[i].character
			owners = batch[i].owners
			if p := req.placement; p != nil && p.actorToken != "" {
				for _, owner := range scene.Tokens[p.actorToken].OwnerIDs {
					if m := ss.Members[owner]; m != nil && !m.Revoked && !memberIsGM(m) {
						owners = append(owners, owner)
					}
				}
			}
		}
		if err = ValidateCharacterInstance(ch, registry); err == nil && registry.statPlan != nil {
			_, err = characterStatsForRegistry(ch, registry)
		}
		if err != nil {
			rollback()
			return nil, err
		}
		t := Token{CharacterInstanceID: ch.ID, FloorID: c.FloorID, LayerID: layer, X: p.X, Y: p.Y, Size: size, Color: c.Token.Color, Opacity: 1, OwnerIDs: owners}
		if req.prepared != nil {
			t.ID = req.prepared.result.Placed[i].TokenID
		} else {
			t.ID = id()
		}
		ss.CharacterInstances[ch.ID] = ch
		scene.Tokens[t.ID] = t
		updateCharacterReference(ss, scene.ID, Token{}, false, t, true)
		ids = append(ids, t.ID)
	}
	scene.runtime = nil
	if req.prepared != nil {
		scene.NPCBehavior = req.prepared.behavior
	} else if configured {
		next, err := scene.spawnBehavior(ss, req, ids)
		if err != nil {
			rollback()
			return nil, err
		}
		scene.NPCBehavior = next
	}
	if scene.hasAuras() {
		clock.clockTime = c.at
		if err := clock.reconcileAreaModifiers(true); err != nil {
			rollback()
			return nil, err
		}
	}
	if req.placement != nil {
		req.placement.ids = ids
	} else {
		ss.CharacterRevision++
	}
	return rollback, nil
}

func (scene *Scene) spawnBehavior(ss *Session, req *npcSpawnRequest, ids []string) (*npcBehavior, error) {
	op := "enable"
	if !req.Enable {
		op = "disable"
	}
	next, _, err := scene.editNPCs(ss, &npcEdit{Operation: op, IDs: ids})
	if err != nil {
		return nil, err
	}
	if len(req.Groups) > 0 {
		for i, id := range ids {
			if g := req.Groups[i%len(req.Groups)]; g != "" {
				a := next.Actors[id]
				a.Settings.Groups = []string{g}
				next.Actors[id] = a
			}
		}
		for _, g := range req.Groups {
			if g != "" {
				next.Groups = append(next.Groups, g)
			}
		}
		next.Groups = next.groupNames()
		if err := next.validate(); err != nil {
			return nil, err
		}
	}
	return next, nil
}

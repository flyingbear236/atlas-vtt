package server

import (
	"errors"
	"math"
	"slices"
	"time"

	geom "planar/internal/geometry"
)

const saveCharacterBeforeRepeating = "Чтобы разместить повторно, сохраните в кампании"

type collectionPlacement struct {
	Key   string `json:"key"`
	Copy  bool   `json:"copy,omitempty"`
	Count int    `json:"count"`
}

type collectionToken struct {
	character CharacterInstance
	owners    []string
	created   bool
}

// Resolve a batch once, before inserting anything. Repeated links to an
// imported definition share a single, lazily allocated campaign character.
func (ss *Session) collectionTokens(req *npcSpawnRequest, r EffectiveRegistry) ([]collectionToken, error) {
	bad := errors.New("Персонаж или количество недоступны")
	if req.Count < 1 || req.Count > 512 || len(req.Placements) > req.Count || req.Enable || len(req.Groups) != 0 {
		return nil, bad
	}
	var roots map[string]string
	out := make([]collectionToken, 0, req.Count)
	pending := map[string]CharacterInstance{}
	for _, op := range req.Placements {
		if len(op.Key) < 3 || op.Count < 1 || op.Count > req.Count-len(out) {
			return nil, bad
		}
		key := op.Key[2:]
		var src CharacterInstance
		var owners []string
		fresh := false
		generate := false
		switch op.Key[:2] {
		case "p:":
			if roots == nil {
				roots = ss.collectionRoots()
			}
			p, ok := r.Presets[key]
			if !ok || (ss.Bestiary.Hidden[key] && roots[key] == "") {
				return nil, bad
			}
			if plan := r.generationPlan(); plan != nil {
				_, generate = plan.presets[key]
			}
			src = ss.CharacterInstances[roots[key]]
			if src.ID == "" {
				src = pending[key]
			}
			if src.ID == "" {
				generate = true
				src = characterBase("", &p)
				if !op.Copy {
					var err error
					src, err = r.newCharacterInstance(nextCharacterID(ss), &p)
					if err != nil {
						return nil, err
					}
					src.Persistent, src.CollectionRoot, src.PlacementMode = true, true, "copy"
					pending[key] = src
					fresh = true
				}
			}
		case "c:":
			src = ss.CharacterInstances[key]
			if src.ID == "" {
				return nil, bad
			}
			if !op.Copy && !src.Persistent {
				return nil, errors.New(saveCharacterBeforeRepeating)
			}
		default:
			return nil, bad
		}
		if !op.Copy && !fresh {
			owners = ss.collectionOwners(src)
		}
		for i := range op.Count {
			ch := src
			if op.Copy && generate {
				var err error
				ch, err = r.GenerateCharacter(nextCharacterID(ss), key, GenerationOverrides{}, id())
				if src.ID != "" {
					ch.CopySource = src.ID
					ch.LocalBlocks = mechanicsBlock | inventoryBlock | effectsBlock | fieldsBlock
				}
				if err != nil {
					return nil, err
				}
			} else if op.Copy {
				ch = r.duplicateCharacter(src, nextCharacterID(ss), ss.Ruleset)
				if op.Key[:2] == "p:" {
					p := r.Presets[key]
					ch.Appearance = r.presetAppearance(&p, id())
					ch.OriginalAppearance = nil
				}
				ch.Persistent, ch.CollectionRoot, ch.PlacementMode = false, false, ""
				ch.CopySource, ch.LocalBlocks = src.ID, 0
				ch.UnplacedOwnerIDs = nil
				// Area and clock effects are owned by the original target.
				ch.TimedEffects = nil
			}
			out = append(out, collectionToken{ch, owners, op.Copy || fresh && i == 0})
		}
	}
	if len(out) != req.Count {
		return nil, bad
	}
	return out, nil
}

func (ss *Session) collectionOwners(c CharacterInstance) []string {
	refs := ss.characterReferences[c.ID]
	owners := c.UnplacedOwnerIDs
	if len(refs) > 0 {
		owners = nil
		for ref := range refs {
			if sc := ss.Scenes[ref.SceneID]; sc != nil {
				owners = append(owners, sc.Tokens[ref.TokenID].OwnerIDs...)
			}
		}
	}
	list := make([]string, 0, len(owners))
	for _, id := range owners {
		if m := ss.Members[id]; m != nil && !m.Revoked && !memberIsGM(m) {
			list = append(list, id)
		}
	}
	slices.Sort(list)
	return slices.Compact(list)
}

func (sc *Scene) collectionPoints(floor string, req *npcSpawnRequest, size float64, at time.Time) ([]geom.ScenePoint, error) {
	center := req.Center
	if !geom.ValidNumber(center.X) || !geom.ValidNumber(center.Y) {
		return nil, errors.New("Точка вне карты")
	}
	// Sample a compact lattice in concentric rings. Index nearby footprints once.
	radius := int(math.Ceil(math.Sqrt(float64(req.Count)))) + 5
	reach := float64(radius+1) * size
	b := SceneRegion{Left: center.X - reach, Right: center.X + reach, Top: center.Y - reach, Bottom: center.Y + reach}
	used := map[[2]int]bool{}
	for _, t := range sc.ensureRuntime().queryAt(b, at) {
		if t.FloorID != floor {
			continue
		}
		half := (size + t.Size) / 2
		x, y := t.X-center.X, t.Y-center.Y
		for j := max(-radius, int(math.Floor((y-half)/size))+1); j <= min(radius, int(math.Ceil((y+half)/size))-1); j++ {
			for i := max(-radius, int(math.Floor((x-half)/size))+1); i <= min(radius, int(math.Ceil((x+half)/size))-1); i++ {
				used[[2]int{i, j}] = true
			}
		}
	}
	points := make([]geom.ScenePoint, 0, req.Count)
	for ring := 0; ring <= radius; ring++ {
		for j := -ring; j <= ring; j++ {
			for i := -ring; i <= ring; i++ {
				if i != -ring && i != ring && j != -ring && j != ring || used[[2]int{i, j}] {
					continue
				}
				p := geom.ScenePoint{X: center.X + float64(i)*size, Y: center.Y + float64(j)*size}
				if geom.ValidNumber(p.X) && geom.ValidNumber(p.Y) && req.fitsFloor(sc, floor, p, size) {
					points = append(points, p)
				}
				if len(points) == req.Count {
					return points, nil
				}
			}
		}
	}
	return points, errors.New("Недостаточно свободного места для размещения")
}

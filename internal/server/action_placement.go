package server

import (
	"errors"
	"fmt"
	"time"

	defs "planar/internal/definition"
	"planar/internal/maptools"
)

// Only a GM option in the compiled rule can request independent copies.
// The client supplies a point and an option ID, never a preset or owner list.
type presetPlacement struct {
	preset       string
	count        int
	actorControl bool
}

var errPlacementUnavailable = errors.New("Размещение недоступно. Проверьте пресет, свободное место и лимит участников")

func parsePresetPlacement(raw any) (*presetPlacement, error) {
	f, ok := raw.(map[string]any)
	if !ok || defs.CheckStepFields(f, "preset count control") != nil {
		return nil, fmt.Errorf("place requires preset, count and control")
	}
	ref, err := callReference(f["preset"], "preset")
	count, _ := f["count"].(int64)
	control, _ := f["control"].(string)
	if err != nil || count < 1 || count > maxNPCRoutesPerScene || control != "actor" && control != "gm" {
		return nil, fmt.Errorf("place requires preset.ID, count 1–%d and control gm or actor", maxNPCRoutesPerScene)
	}
	return &presetPlacement{ref, int(count), control == "actor"}, nil
}

func (p presetPlacement) available(ss *Session, progress *actionProgress) bool {
	sc := ss.Scenes[progress.SceneID]
	point := progress.Request.Point
	return sc != nil && point != nil && CanOccupyTokenPoint(sc, point.FloorID, point.ScenePoint) &&
		!ss.Bestiary.Hidden[p.preset] && len(sc.Tokens)+p.count <= maxSceneTokens &&
		(!progress.InCombat || len(sc.Initiative.Entries)+p.count <= maptools.MaxInitiativeEntries)
}

type actionPlacement struct {
	registry          EffectiveRegistry
	floor, actorToken string
	batch             npcSpawnRequest
	ids               []string
	clock             *effectClockBatch
	rollback          func()
}

func (p presetPlacement) request(req ActionExecutionRequest, registry EffectiveRegistry) *actionPlacement {
	placement := &actionPlacement{registry: registry, floor: req.Point.FloorID}
	if p.actorControl {
		placement.actorToken = req.ActorTokenID
	}
	placement.batch = npcSpawnRequest{Count: p.count, Center: req.Point.ScenePoint,
		Placements: []collectionPlacement{{Key: "p:" + p.preset, Count: p.count, Copy: true}}}
	return placement
}

func (m *actionCommit) placeParticipants(ss *Session) error {
	p := m.plan.placement
	sc := ss.Scenes[m.plan.SceneID]
	now := time.Now()
	clock := &effectClockBatch{ss: ss, clockTime: now}
	oldRevision := sc.Revision
	batch := p.batch
	batch.placement = p
	restore, err := sc.spawnTokenBatch(ss, Command{NPCSpawn: &batch, FloorID: p.floor, at: now}, clock, nil)
	if err != nil {
		return errPlacementUnavailable
	}
	p.clock = clock
	p.rollback = func() {
		restore()
		sc.Revision = oldRevision
	}
	sc.Revision++
	if ss.CombatSceneID == sc.ID {
		if m.turnScene == nil {
			m.turnScene, m.previousInitiative = sc, sc.Initiative
		}
		for _, id := range p.ids {
			next, err := clock.initiative(sc, &maptools.InitiativeCommand{Operation: "add", TokenID: id}, now)
			if err != nil {
				return errPlacementUnavailable
			}
			sc.Initiative = next
		}
	}
	return nil
}

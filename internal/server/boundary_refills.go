package server

import (
	"slices"

	defs "planar/internal/definition"
)

func validRefillPhase(phase string, movement bool) bool {
	switch phase {
	case "turn_start", "turn_end", "never":
		return true
	case "each_turn_start", "other_turn_start", "round_start", "cycle_start":
		return !movement
	}
	return false
}

// Only overrides need restoration. A missing override already denotes the
// natural (possibly derived) maximum, so its owner never enters these sets.
func (ss *Session) configureBoundaryRefills() {
	ss.boundaryRefills = nil
	for _, definitions := range []map[string]defs.StatDefinition{ss.Ruleset.Registry.Stats, ss.CampaignDefinitions.Stats} {
		for stat, d := range definitions {
			switch ss.refillPhase(stat, d) {
			case "each_turn_start", "other_turn_start", "round_start", "cycle_start":
				if ss.boundaryRefills == nil {
					ss.boundaryRefills = map[string]map[string]bool{}
				}
				ss.boundaryRefills[stat] = map[string]bool{}
			}
		}
	}
}

func (ss *Session) rebuildBoundaryRefills() {
	ss.configureBoundaryRefills()
	if len(ss.boundaryRefills) == 0 {
		return
	}
	for id, c := range ss.CharacterInstances {
		ss.indexBoundaryRefills(id, c)
	}
}

func (ss *Session) indexBoundaryRefills(id string, c CharacterInstance) {
	for stat, holders := range ss.boundaryRefills {
		if _, ok := c.ResourceCurrent[stat]; ok {
			holders[id] = true
		} else {
			delete(holders, id)
		}
	}
}

func (b *effectClockBatch) refillAtBoundary(edges initiativeBoundaries, actor string) error {
	ss := b.ss
	if len(ss.boundaryRefills) == 0 || !edges.roundStart && edges.turnStart == "" {
		return nil
	}
	battle := ss.combatants
	if ss.sim != nil {
		battle = func() map[string]bool { return ss.sim.battle }
	}
	var participants map[string]bool
	byCharacter := map[string][]string{}
	for stat, holders := range ss.boundaryRefills {
		d, ok := ss.Ruleset.Registry.Stats[stat]
		if !ok {
			d = ss.CampaignDefinitions.Stats[stat]
		}
		phase := ss.refillPhase(stat, d)
		if phase == "cycle_start" && !edges.cycleStart || phase == "round_start" && !edges.roundStart ||
			(phase == "each_turn_start" || phase == "other_turn_start") && edges.turnStart == "" {
			continue
		}
		collect := func(id string) {
			if participants == nil {
				participants = battle()
			}
			if (id != actor || phase != "other_turn_start") && participants[id] {
				if _, ok := ss.CharacterInstances[id].ResourceCurrent[stat]; ok && !slices.Contains(byCharacter[id], stat) {
					byCharacter[id] = append(byCharacter[id], stat)
				}
			}
		}
		for id := range holders {
			collect(id)
		}
		for id := range b.changed {
			collect(id)
		}
	}
	for _, id := range defs.SortedIDs(byCharacter) {
		if err := b.refillResources(id, byCharacter[id], true); err != nil {
			return err
		}
	}
	return nil
}

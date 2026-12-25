package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
)

// Calculate the closest incompatible operation in each direction. The
// surviving interval must be contiguous and contain the current state.
func (ss *Session) stageCombatBoundary(c Command, scene string, edits []stateChange, all bool) error {
	h := ss.battle
	if h == nil || h.Scene == "" || scene != h.Scene || len(h.Order) == 0 && h.Open == "" {
		return nil
	}
	geometry := map[string]bool{}
	characters := map[string]bool{}
	tokens := map[string]bool{}
	floors := map[string]bool{}
	areas := false
	for _, x := range edits {
		k := x.Key
		switch k.Entity {
		case "editorCharacter":
			characters[k.ID] = true
		case "editorToken":
			tokens[k.ID] = true
		case "editorAreas":
			areas = true
		case "editorFloor":
			if x.After == nil {
				floors[k.ID] = true
			}
		case "layer":
			if x.After == nil {
				all = true
			}
		case "boundary":
			if k.Component != "renderBounds" {
				geometry[k.FloorID] = true
			}
		case "obstacleNode", "obstacleSegment":
			if k.Component == "" || structuralEdge(k) || k.Component == "open" || k.Subkey == "movement" {
				geometry[k.FloorID] = true
			}
		}
	}
	if !all && len(geometry)+len(characters)+len(tokens)+len(floors) == 0 && !areas {
		return nil
	}
	if h.Open != "" && (all || len(edits) != 1 || !characters[c.CharacterID] || !ss.independentSheetCommand(c)) {
		return errors.New("Завершите ожидающее действие перед изменением связанных данных")
	}
	hit := editConflicts(edits)
	conflicts := func(root string) bool {
		if all {
			return true
		}
		for _, x := range h.Steps[root].Changes {
			k := x.Key
			switch k.Entity {
			case "character":
				if characters[k.ID] {
					return true
				}
			case "obstacleSegment":
				if floors[k.FloorID] || hit(k) {
					return true
				}
			case "scene":
				if k.Component == "areas" && (areas || len(floors) > 0 || len(tokens) > 0) || len(tokens) > 0 && (k.Component == "initiative" || k.Component == "preparations") {
					return true
				}
			case "token":
				if tokens[k.ID] {
					return true
				}
				if len(geometry)+len(floors) > 0 {
					for _, raw := range []json.RawMessage{x.Before, x.After} {
						var pose tokenPose
						if json.Unmarshal(raw, &pose) != nil || geometry[pose.FloorID] || floors[pose.FloorID] {
							return true
						}
					}
				}
			}
		}
		return false
	}
	left, right := 0, len(h.Order)
	for i := h.Cursor - 1; i >= 0; i-- {
		if conflicts(h.Order[i]) {
			left = i + 1
			break
		}
	}
	for i := h.Cursor; i < len(h.Order); i++ {
		if conflicts(h.Order[i]) {
			right = i
			break
		}
	}
	if left == 0 && right == len(h.Order) {
		return nil
	}
	if h.Open != "" {
		return errors.New("Завершите ожидающее действие перед изменением связанных данных")
	}
	if c.CombatBoundary == nil || c.CombatBoundary.Epoch != h.Epoch || c.CombatBoundary.Version != h.Version {
		return fmt.Errorf("Граница истории боя изменится. Останется шагов отмены — %d, повтора — %d. Подтвердить правку?", h.Cursor-left, right-h.Cursor)
	}
	next := *h
	next.Steps = maps.Clone(h.Steps)
	next.drop(h.Order[:left])
	next.drop(h.Order[right:])
	next.Order = slices.Clone(h.Order[left:right])
	next.Cursor -= left
	next.Version++
	next.Context = id()
	next.Boundary = "Граница после изменения связанных данных"
	ss.previousBattle, ss.battle, ss.battleDirty = h, &next, true
	return nil
}

func (ss *Session) resetCombatBoundary() {
	h := ss.battle
	next := *h
	next.Order = nil
	next.Steps = map[string]*combatStep{}
	next.Bytes, next.Cursor = 0, 0
	next.Context = id()
	next.Version++
	next.Boundary = "Граница после изменения правил"
	ss.previousBattle, ss.battle, ss.battleDirty = h, &next, true
}

func (s *Server) finishCombatBoundary(ss *Session, ok bool) {
	if !ss.battleDirty {
		return
	}
	changed := ss.previousBattle != nil && ss.previousBattle.Context != ss.combatContext()
	ss.finishBattle(ok)
	if ok {
		s.publishCombatHistory(ss, changed)
	}
}

package server

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	defs "planar/internal/definition"
	"planar/internal/maptools"
	"planar/internal/rulesource"
)

type rulesetCharacterImpact struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	Owners    []string `json:"owners,omitempty"`
	Scenes    []string `json:"scenes,omitempty"`
	Reason    string   `json:"reason"`
	Recreated bool     `json:"recreated,omitempty"`
}

type rulesetReplacementImpact struct {
	CombatSteps   int                      `json:"combatSteps,omitempty"`
	CombatEpoch   string                   `json:"combatEpoch,omitempty"`
	CombatVersion uint64                   `json:"combatVersion,omitempty"`
	Characters    []rulesetCharacterImpact `json:"characters,omitempty"`
	Areas         int                      `json:"areas,omitempty"`
	Overlays      []string                 `json:"overlays,omitempty"`
	Digest        string                   `json:"digest"`
	scenes        map[string]*rulesetSceneCleanup
}

type rulesetSceneCleanup struct {
	Tokens        []string
	UpdatedTokens []string
	Areas         []string
}

func seedRulesetTransitionCharacters(base, next *Session, registry EffectiveRegistry, removed map[string]string, replace bool) (map[string]CharacterInstance, error) {
	previous := base.Ruleset.Characters
	if replace {
		previous = make(map[string]*defs.RulesetFields)
		for id, declaration := range next.Ruleset.Characters {
			if removed[id] == "" && rulesource.EqualRulesetFields(base.Ruleset.Characters[id], declaration) {
				previous[id] = declaration
			}
		}
	}
	created, err := seedRulesetCharacters(next.CharacterInstances, previous, next.Ruleset, registry)
	for id, instance := range created {
		if removed[id] != "" {
			instance.UnplacedOwnerIDs = base.CharacterInstances[id].UnplacedOwnerIDs
			if saved := base.CharacterInstances[id].Appearance; saved != nil {
				instance.Appearance = saved
			}
			created[id] = instance
		}
	}
	return created, err
}

// base is the current campaign snapshot. next already contains the new rules
// and any explicit character saves that the import will install.
func prepareRulesetReplacement(base, next *Session, registry EffectiveRegistry, imported map[string]CharacterTOMLSource, draft *rulesetDraftPlan, removeWithoutScenes bool) (map[string]string, []string, error) {
	current, err := MergeDefinitionRegistries(sessionRegistries(base))
	if err != nil {
		return nil, nil, err
	}
	var removed map[string]string
	for id, original := range base.CharacterInstances {
		_, hasPreset := registry.Presets[original.PresetID]
		missingPreset := original.PresetID != "" && !hasPreset
		if missingPreset && !removeWithoutScenes {
			return nil, nil, fmt.Errorf("Шаблон %q используется персонажем %q", original.PresetID, original.ID)
		}
		if _, replacedBySave := imported[id]; replacedBySave {
			continue
		}
		oldDeclaration, newDeclaration := base.Ruleset.Characters[id], next.Ruleset.Characters[id]
		surgical := draft != nil && draft.current
		var reason string
		switch {
		case missingPreset:
			reason = fmt.Sprintf("Шаблон «%s» удаляется вместе с рулсетом", original.PresetID)
		case draft != nil && draft.removed["character."+id]:
			reason = "Удаление персонажа из черновика"
		case oldDeclaration != nil && newDeclaration == nil:
			reason = "Персонаж задан прежним рулсетом и отсутствует в новом"
		case !surgical && oldDeclaration != nil && !rulesource.EqualRulesetFields(oldDeclaration, newDeclaration):
			reason = "Определение персонажа изменилось"
		default:
			candidate := draft.cleanCharacter(original)
			obsolete := func(effect TimedEffect) bool {
				return !equalAreaEffectMechanics(base.Ruleset.Registry.Effects[effect.EffectID], next.Ruleset.Registry.Effects[effect.EffectID])
			}
			if slices.ContainsFunc(candidate.TimedEffects, obsolete) {
				candidate.TimedEffects = slices.DeleteFunc(slices.Clone(candidate.TimedEffects), obsolete)
			}
			instance, _, err := projectDefinitionCharacter(base, original, candidate, current, registry)
			if err != nil {
				if surgical {
					return nil, nil, fmt.Errorf("персонаж %q (%s): %w", original.Name, id, err)
				}
				reason = "Механики персонажа несовместимы с новым рулсетом"
			} else {
				next.CharacterInstances[id] = instance
			}
		}
		if reason != "" {
			if removed == nil {
				removed = map[string]string{}
			}
			removed[id] = reason
			delete(next.CharacterInstances, id)
			delete(next.CharacterSources, id)
		}
	}
	for cid, c := range next.CharacterInstances {
		nextCharacter := filterTimedEffects(c, func(e TimedEffect) bool {
			return e.trackedLink() && effectLinkBroken(next.CharacterInstances[e.Source.CharacterID], registry, e)
		})
		if len(nextCharacter.TimedEffects) != len(c.TimedEffects) {
			nextCharacter, _, err = preserveResourceCurrents(c, registry, nextCharacter, registry, "")
			if err != nil {
				return nil, nil, err
			}
			next.CharacterInstances[cid] = nextCharacter
		}
	}
	var overlays []string
	next.ResourceOverlays = slices.DeleteFunc(cloneResourceOverlayConfig(base.ResourceOverlays), func(overlay ResourceOverlayConfig) bool {
		if validateResourceOverlayConfig([]ResourceOverlayConfig{overlay}, registry) == nil {
			return false
		}
		overlays = append(overlays, overlay.StatID)
		return true
	})
	next.CombatSettings = pruneCombatSettings(next, registry)
	return removed, overlays, nil
}

// A merge may invalidate history but must never schedule replacement cleanup.
func combatImportImpact(ss *Session) *rulesetReplacementImpact {
	h := ss.battle
	if h == nil || len(h.Order) == 0 {
		return nil
	}
	impact := &rulesetReplacementImpact{CombatSteps: len(h.Order), CombatEpoch: h.Epoch, CombatVersion: h.Version}
	raw, _ := json.Marshal(impact)
	sum := sha256.Sum256(raw)
	impact.Digest = hex.EncodeToString(sum[:])
	return impact
}

// planRulesetImpact binds the confirmation to current placements and areas.
func planRulesetImpact(ss *Session, ruleset RulesetSnapshot, removed map[string]string, overlays []string, draft *rulesetDraftPlan) *rulesetReplacementImpact {
	impact := &rulesetReplacementImpact{Overlays: overlays, scenes: map[string]*rulesetSceneCleanup{}}
	sceneChange := func(id string) *rulesetSceneCleanup {
		change := impact.scenes[id]
		if change == nil {
			change = &rulesetSceneCleanup{}
			impact.scenes[id] = change
		}
		return change
	}
	for id, reason := range removed {
		inst := ss.CharacterInstances[id]
		entry := rulesetCharacterImpact{ID: id, Name: inst.Name, Reason: reason, Recreated: ruleset.Characters[id] != nil}
		owners, scenes := map[string]bool{}, map[string]string{}
		for ref := range ss.characterReferences[id] {
			scene := ss.Scenes[ref.SceneID]
			if scene == nil {
				continue
			}
			token, ok := scene.Tokens[ref.TokenID]
			if !ok || token.CharacterInstanceID != id {
				continue
			}
			change := sceneChange(scene.ID)
			if entry.Recreated {
				change.UpdatedTokens = append(change.UpdatedTokens, token.ID)
			} else {
				change.Tokens = append(change.Tokens, token.ID)
			}
			scenes[scene.ID] = scene.Name
			for _, memberID := range token.OwnerIDs {
				if member := ss.Members[memberID]; member != nil {
					owners[member.Name] = true
				}
			}
		}
		if len(scenes) == 0 {
			for _, memberID := range inst.UnplacedOwnerIDs {
				if member := ss.Members[memberID]; member != nil {
					owners[member.Name] = true
				}
			}
		}
		entry.Owners, entry.Scenes = slices.Sorted(maps.Keys(owners)), slices.Sorted(maps.Values(scenes))
		impact.Characters = append(impact.Characters, entry)
	}
	for id, scene := range ss.Scenes {
		for _, area := range scene.Areas {
			fromDeletedItem := draft != nil && draft.items[area.Source]
			if fromDeletedItem || area.Aura != nil && (removed[area.Aura.CharacterID] != "" || ruleset.validateAuraAction(area.Aura.Action) != nil) || removed[area.Source.CharacterID] != "" || !equalAreaEffectMechanics(ss.Ruleset.Registry.Effects[area.EffectID], ruleset.Registry.Effects[area.EffectID]) {
				change := sceneChange(id)
				change.Areas = append(change.Areas, area.ID)
				impact.Areas++
			}
		}
	}
	if h := ss.battle; h != nil && len(h.Order) > 0 {
		impact.CombatSteps = len(h.Order)
		impact.CombatEpoch, impact.CombatVersion = h.Epoch, h.Version
	}
	if len(impact.Characters) == 0 && impact.Areas == 0 && len(overlays) == 0 && impact.CombatSteps == 0 {
		return nil
	}
	slices.SortFunc(impact.Characters, func(a, b rulesetCharacterImpact) int {
		if cmp := strings.Compare(a.Name, b.Name); cmp != 0 {
			return cmp
		}
		return strings.Compare(a.ID, b.ID)
	})
	for _, change := range impact.scenes {
		slices.Sort(change.Tokens)
		slices.Sort(change.UpdatedTokens)
		slices.Sort(change.Areas)
	}
	data, _ := json.Marshal(struct {
		Impact            *rulesetReplacementImpact
		Scenes            map[string]*rulesetSceneCleanup
		CharacterRevision uint64
	}{impact, impact.scenes, ss.CharacterRevision})
	sum := sha256.Sum256(data)
	impact.Digest = hex.EncodeToString(sum[:])
	return impact
}

func (impact *rulesetReplacementImpact) confirmed(digest string) bool {
	if impact == nil {
		return digest == ""
	}
	return digest == impact.Digest
}

// Stage persistent scene fields before saving. Runtime indexes and broadcasts
// are updated only after the save succeeds.
func (impact *rulesetReplacementImpact) stageSceneCleanup(ss *Session) (rollback func(), commit func(*Server)) {
	type savedScene struct {
		scene      *Scene
		tokens     []Token
		areas      []AreaEffect
		initiative maptools.InitiativeState
		revision   uint64
	}
	if impact != nil && impact.CombatSteps > 0 {
		ss.resetCombatBoundary()
	}
	var saved []savedScene
	removedAreas := map[string]bool{}
	removedParents := map[string]bool{}
	if impact != nil {
		removedCharacters := make(map[string]bool, len(impact.Characters))
		for _, character := range impact.Characters {
			removedCharacters[character.ID] = !character.Recreated
		}
		for sceneID, change := range impact.scenes {
			scene := ss.Scenes[sceneID]
			savedState := savedScene{scene: scene, areas: scene.Areas, initiative: scene.Initiative, revision: scene.Revision}
			for _, tokenID := range change.Tokens {
				savedState.tokens = append(savedState.tokens, scene.Tokens[tokenID])
				delete(scene.Tokens, tokenID)
			}
			if len(change.Tokens) > 0 {
				scene.Initiative = currentInitiative(scene)
				prune := func(ids []string) []string {
					return slices.DeleteFunc(slices.Clone(ids), func(id string) bool { return removedCharacters[id] })
				}
				scene.Initiative.Acted = prune(scene.Initiative.Acted)
				scene.Initiative.MovementReady = prune(scene.Initiative.MovementReady)
				scene.Initiative.MovementUsed = prune(scene.Initiative.MovementUsed)
				scene.Initiative.MovementRound = prune(scene.Initiative.MovementRound)
				if scene.Initiative.Active != savedState.initiative.Active {
					scene.Initiative.MovementTurn = ""
					scene.Initiative.TurnID = id()
					if ss.CombatSceneID == scene.ID {
						scene.Initiative.Active = ""
					}
				}
			}
			if len(change.Areas) > 0 {
				for _, areaID := range change.Areas {
					removedAreas[areaID] = true
				}
				scene.Areas = slices.DeleteFunc(slices.Clone(scene.Areas), func(area AreaEffect) bool {
					_, found := slices.BinarySearch(change.Areas, area.ID)
					if found && area.Aura != nil && area.Aura.ParentID != "" {
						removedParents[area.Aura.ParentID] = true
					}
					return found
				})
			}
			scene.Revision++
			saved = append(saved, savedState)
		}
	}
	for id, inst := range ss.CharacterInstances {
		if len(removedAreas) == 0 {
			break
		}
		removed := func(e TimedEffect) bool {
			return removedAreas[e.AreaID] || removedParents[e.ID] || e.MovementLink != nil && removedAreas[e.MovementLink.AreaID]
		}
		if slices.ContainsFunc(inst.TimedEffects, removed) {
			inst.TimedEffects = slices.DeleteFunc(slices.Clone(inst.TimedEffects), removed)
			ss.CharacterInstances[id] = inst
		}
	}
	return func() {
			if ss.battleDirty {
				ss.finishBattle(false)
			}
			for _, state := range saved {
				for _, token := range state.tokens {
					state.scene.Tokens[token.ID] = token
				}
				state.scene.Areas, state.scene.Initiative, state.scene.Revision = state.areas, state.initiative, state.revision
			}
		}, func(s *Server) {
			s.finishCombatBoundary(ss, true)
			if len(saved) != 0 {
				ss.areaModifiersDirty = true
			}
			for _, state := range saved {
				for _, token := range state.tokens {
					state.scene.applyTokenRuntimeChange(token, true, Token{}, false)
					updateCharacterReference(ss, state.scene.ID, token, true, Token{}, false)
				}
			}
			if impact != nil {
				for peer := range s.peers {
					if peer.session == ss.ID && impact.scenes[peer.sceneID] != nil && ss.Scenes[peer.sceneID].Tokens[peer.activeTokenID].ID == "" {
						peer.activeTokenID = ""
					}
				}
			}
			for _, state := range saved {
				s.publishSceneSnapshot(ss, state.scene.ID)
			}
		}
}

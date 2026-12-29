package server

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	defs "planar/internal/definition"
	"planar/internal/maptools"
	"planar/internal/raster"
)

func characterCommandType(commandType string) bool {
	switch commandType {
	case "wardrobeApply", "brushSave", "brushDelete", "characterResetInheritance", "characterCreateSaved", "characterCreate", "characterLink", "characterSetPersistent", "characterNameSet",
		"characterStatSet", "characterStatReset", "characterResourceCurrentSet", "characterResourceCurrentReset",
		"characterResourceInitialSet", "characterResourceAdd", "characterParameterAdd", "characterParameterRemove", "characterAvatarSet", "characterAvatarReset",
		"characterActionAdd", "characterActionRemove", "characterEdit", "characterHotkeySet", "characterReactionSet", "characterItemEquip", "characterItemMove", "characterItemAdd", "characterItemCreate",
		"characterItemUpdate", "characterItemCopy", "characterItemRemove", "characterTraitAdd", "characterTraitRemove", "characterEffectAdd", "characterEffectRemove", "characterTimedEffectRemove", "characterTraceEdit":
		return true
	default:
		return false
	}
}

type characterInstanceBackup struct {
	instance      CharacterInstance
	existed       bool
	source        CharacterTOMLSource
	sourceExisted bool
}

type characterTokenMutation struct {
	scene       *Scene
	sceneID     string
	oldRevision uint64
	old         Token
	next        Token
}

type characterMutation struct {
	requester            *peer
	object               *objectChange
	oldBrushes           *map[string]campaignBrush
	oldBestiary          *bestiaryFolders
	session              *Session
	oldRuleset           RulesetSnapshot
	oldRegistryRevision  uint64
	oldCharacterRevision uint64
	campaignTouched      bool
	instances            map[string]characterInstanceBackup
	token                *characterTokenMutation
	tokenClock           *effectClockBatch
	oldAreaDirty         bool
	oldAssets            map[string]raster.Asset
	oldItemArtwork       map[string]string
	itemArtworkChanged   bool
	changedCharacters    map[string]bool
	registryChanged      bool
	resultCharacterID    string
	previewID            string
	generation           *generationResult
}

func newCharacterMutation(session *Session) *characterMutation {
	return &characterMutation{
		session: session,
		// Registry edits install a separately compiled candidate. Inventory
		// operations only need the original immutable snapshot for rollback.
		oldRuleset:           session.Ruleset,
		oldRegistryRevision:  session.RegistryRevision,
		oldCharacterRevision: session.CharacterRevision,
		oldAreaDirty:         session.areaModifiersDirty,
		instances:            map[string]characterInstanceBackup{},
		changedCharacters:    map[string]bool{},
	}
}

func (mutation *characterMutation) rememberInstance(characterID string) {
	if _, remembered := mutation.instances[characterID]; remembered {
		return
	}
	instance, existed := mutation.session.CharacterInstances[characterID]
	source, sourceExisted := mutation.session.CharacterSources[characterID]
	mutation.instances[characterID] = characterInstanceBackup{
		instance:      cloneCharacterInstance(instance),
		existed:       existed,
		source:        source,
		sourceExisted: sourceExisted,
	}
}

func (mutation *characterMutation) setInstance(instance CharacterInstance) {
	mutation.rememberInstance(instance.ID)
	mutation.session.CharacterInstances[instance.ID] = cloneCharacterInstance(instance)
	mutation.changedCharacters[instance.ID] = false
}

func (mutation *characterMutation) rememberAssets() {
	if mutation.oldAssets != nil {
		return
	}
	mutation.oldAssets = make(map[string]raster.Asset, len(mutation.session.Assets))
	for assetID, asset := range mutation.session.Assets {
		mutation.oldAssets[assetID] = asset
	}
}

func (mutation *characterMutation) refreshAssets() {
	mutation.rememberAssets()
	refreshAssetOrphans(mutation.session, time.Now())
}

func (mutation *characterMutation) setCampaign(additions CampaignRegistry) error {
	if campaignRegistryEmpty(additions) {
		return nil
	}
	candidate, err := RulesetSnapshotWithSources(mutation.session.Ruleset)
	if err != nil {
		return err
	}
	if err := addGeneratedDefinitions(&candidate, additions); err != nil {
		return err
	}
	if err := ValidateRulesetSnapshot(candidate); err != nil {
		return err
	}
	mutation.campaignTouched = true
	mutation.session.Ruleset = candidate
	mutation.session.RegistryRevision++
	mutation.registryChanged = true
	return nil
}

func (mutation *characterMutation) setToken(sceneID string, scene *Scene, old Token, next Token) {
	if tokensEqual(old, next) {
		return
	}
	if mutation.token == nil {
		mutation.token = &characterTokenMutation{scene: scene, sceneID: sceneID, oldRevision: scene.Revision, old: cloneToken(old)}
	}
	mutation.token.next = cloneToken(next)
	scene.Tokens[next.ID] = cloneToken(next)
	scene.Revision++
	scene.applyTokenRuntimeChange(old, true, next, true)
	updateCharacterReference(mutation.session, sceneID, old, true, next, true)
	if old.CharacterInstanceID != next.CharacterInstanceID && mutation.session.CharacterInstances[old.CharacterInstanceID].Persistent {
		mutation.rememberInstance(old.CharacterInstanceID)
		if _, changed := rememberUnplacedCharacterOwners(mutation.session, old.CharacterInstanceID, old.OwnerIDs); changed {
			mutation.changedCharacters[old.CharacterInstanceID] = false
		}
	}
	if mutation.session.sceneHasAreaModifiers(scene) {
		mutation.session.areaModifiersDirty = true
	}
}

// A binding change, the final debit of the previous clock and the new
// contacts must be one durable edit. The live indexes still own the old
// timers until the command commits.
func (mutation *characterMutation) stageTokenClock(at time.Time) error {
	t := mutation.token
	if t == nil || t.old.CharacterInstanceID == t.next.CharacterInstanceID {
		return nil
	}
	ss := mutation.session
	b := &effectClockBatch{ss: ss, clockTime: at}
	mutation.tokenClock = b
	if sim := ss.sim; sim != nil {
		previous := sim.battle
		next := previous
		if t.sceneID == ss.CombatSceneID && initiativeContains(t.scene, t.next.ID) {
			next = ss.combatants()
		}
		for _, cid := range []string{t.old.CharacterInstanceID, t.next.CharacterInstanceID} {
			if !sim.timers[cid] || ss.CharacterInstances[cid].ID == "" || !next[cid] && ss.characterMode(cid) == realTime {
				continue
			}
			if err := b.advance(cid, at, ss.realInterval(), false, next[cid], true); err != nil {
				return err
			}
			if b.backlog {
				return errClockBacklog
			}
		}
		sim.battle = next
		defer func() { sim.battle = previous }()
		if next[t.next.CharacterInstanceID] != previous[t.next.CharacterInstanceID] || next[t.old.CharacterInstanceID] != previous[t.old.CharacterInstanceID] {
			ss.areaModifiersDirty = true
		}
	}
	if err := b.reconcileMovementLinks(t.scene, t.old, t.next, ""); err != nil {
		return err
	}
	return b.reconcileAreaModifiers(false)
}

func (mutation *characterMutation) rollback() {
	if mutation.tokenClock != nil {
		mutation.tokenClock.rollback()
	}
	mutation.session.areaModifiersDirty = mutation.oldAreaDirty
	if mutation.oldBrushes != nil {
		mutation.session.Brushes = *mutation.oldBrushes
	}
	if mutation.oldBestiary != nil {
		mutation.session.Bestiary = *mutation.oldBestiary
	}
	if mutation.campaignTouched {
		mutation.session.Ruleset = mutation.oldRuleset
	}
	mutation.session.RegistryRevision = mutation.oldRegistryRevision
	mutation.session.CharacterRevision = mutation.oldCharacterRevision
	for characterID, backup := range mutation.instances {
		if backup.existed {
			mutation.session.CharacterInstances[characterID] = cloneCharacterInstance(backup.instance)
		} else {
			delete(mutation.session.CharacterInstances, characterID)
		}
		if backup.sourceExisted {
			mutation.session.CharacterSources[characterID] = backup.source
		} else {
			delete(mutation.session.CharacterSources, characterID)
		}
	}
	if mutation.token != nil {
		mutation.token.scene.Tokens[mutation.token.old.ID] = cloneToken(mutation.token.old)
		mutation.token.scene.Revision = mutation.token.oldRevision
		mutation.token.scene.rebuildRuntime()
		rebuildCharacterReferences(mutation.session)
	}
	if mutation.oldAssets != nil {
		mutation.session.Assets = mutation.oldAssets
	}
	if mutation.itemArtworkChanged {
		mutation.session.ItemArtwork = mutation.oldItemArtwork
	}
}

func gcCharacterIfUnreferenced(session *Session, characterID string) (CharacterInstance, bool) {
	instance, exists := session.CharacterInstances[characterID]
	if !exists || instance.Persistent || len(session.characterReferences[characterID]) != 0 {
		return CharacterInstance{}, false
	}
	delete(session.CharacterInstances, characterID)
	delete(session.CharacterSources, characterID)
	return instance, true
}

func (mutation *characterMutation) gcCharacter(characterID string) {
	if characterID == "" {
		return
	}
	mutation.rememberInstance(characterID)
	instance, deleted := gcCharacterIfUnreferenced(mutation.session, characterID)
	if !deleted {
		return
	}
	mutation.changedCharacters[characterID] = true
	if instance.AvatarAssetID != nil && *instance.AvatarAssetID != "" {
		mutation.refreshAssets()
	}
}

func characterTargetToken(session *Session, sceneID, tokenID string) (*Scene, Token, error) {
	if sceneID == "" || tokenID == "" {
		return nil, Token{}, errors.New("scene and token are required")
	}
	scene := session.Scenes[sceneID]
	if scene == nil {
		return nil, Token{}, errors.New("scene not found")
	}
	token, exists := scene.Tokens[tokenID]
	if !exists {
		return nil, Token{}, errors.New("token not found")
	}
	return scene, cloneToken(token), nil
}

func nextCharacterID(session *Session) string {
	for {
		characterID := id()
		if _, exists := session.CharacterInstances[characterID]; !exists {
			return characterID
		}
	}
}

func applyCharacterCommand(session *Session, member *Member, sceneID string, command Command, mutation *characterMutation) error {
	admin := command.Type == "wardrobeApply" || command.Type == "brushSave" || command.Type == "brushDelete" || command.Type == "characterResetInheritance" || command.Type == "characterCreateSaved" || command.Type == "characterCreate" || command.Type == "characterLink" ||
		command.Type == "characterSetPersistent" || command.Type == "characterResourceInitialSet" || command.Type == "characterResourceAdd" ||
		command.Type == "characterParameterAdd" || command.Type == "characterParameterRemove" || command.Type == "characterEdit" ||
		command.Type == "characterStatSet" || command.Type == "characterStatReset" ||
		command.Type == "characterActionAdd" || command.Type == "characterActionRemove" || command.Type == "characterTraceEdit" ||
		command.Type == "characterTimedEffectRemove" || command.Type == "characterItemAdd" || command.Type == "characterItemCreate" ||
		command.Type == "characterItemUpdate" || command.Type == "characterItemCopy" || command.Type == "characterItemRemove" || command.Type == "characterTraitAdd" || command.Type == "characterTraitRemove" || command.Type == "characterEffectAdd" || command.Type == "characterEffectRemove"
	if admin && !memberIsGM(member) {
		return errors.New("action is available to the GM")
	}

	registry, err := MergeDefinitionRegistries(sessionRegistries(session))
	if err != nil {
		return err
	}
	switch command.Type {
	case "wardrobeApply":
		return mutation.applyWardrobe(member, sceneID, command, registry)
	case "brushSave", "brushDelete":
		return mutation.editBrush(command, registry)
	case "characterReactionSet":
		return applyReactionPolicy(session, member, sceneID, command, registry, mutation)
	case "characterHotkeySet":
		return applyCharacterHotkey(session, member, command, registry, mutation)
	case "characterItemMove":
		if err := mutation.moveItem(command, registry); err != nil {
			return err
		}
	case "characterItemUpdate", "characterItemCopy":
		if err := applyCharacterItemTemplate(session, command, registry, mutation); err != nil {
			return err
		}
	case "characterItemAdd", "characterItemCreate":
		if err := applyCharacterItemAdd(session, command, mutation); err != nil {
			return err
		}
		registry, err = MergeDefinitionRegistries(sessionRegistries(session))
		if err != nil {
			return err
		}
	case "characterTraceEdit":
		if err := applyCharacterTraceEdit(session, command, registry, mutation); err != nil {
			return err
		}
	case "characterEdit":
		if err := applyCharacterEdit(session, command, registry, mutation); err != nil {
			return err
		}
	case "characterResetInheritance":
		if command.ExpectedRegistryRevision == nil || *command.ExpectedRegistryRevision != session.RegistryRevision {
			return errors.New("Ruleset changed; reopen the character sheet")
		}
		instance, exists := session.CharacterInstances[command.CharacterID]
		if !exists {
			return errors.New("character not found")
		}
		instance, err = restoreCollectionBlocks(session, instance, registry, command.InheritanceBlock)
		if err != nil {
			return err
		}
		mutation.setInstance(instance)
		if collectionDiff(mutation.instances[instance.ID].instance, instance)&imagesBlock != 0 {
			mutation.refreshAssets()
		}
		mutation.resultCharacterID = instance.ID
	case "characterCreateSaved":
		if command.CharacterDefinitionID != "" {
			return errors.New("use TOML import for character definitions")
		}
		var instance CharacterInstance
		if command.Generation != nil {
			instance, mutation.previewID, err = session.confirmedCharacter(member.ID, command)
		} else {
			instance, err = createCharacterInstance(session, command, registry)
		}
		if err != nil {
			return err
		}
		if command.Collection != nil {
			if err := mutation.configureCollection(&instance, command, registry, true); err != nil {
				return err
			}
		}
		instance.Persistent = true
		instance.UnplacedOwnerIDs, _ = normalizeOwnerIDs(command.Token.OwnerIDs)
		if !validateTokenOwners(Token{OwnerIDs: instance.UnplacedOwnerIDs}, session.Members) {
			return errors.New("unknown character owner")
		}
		if err := ValidateCharacterInstance(instance, registry); err != nil {
			return err
		}
		if registry.statPlan != nil {
			if _, err := characterStatsForRegistry(instance, registry); err != nil {
				return err
			}
		}
		mutation.setInstance(instance)
		mutation.resultCharacterID = instance.ID
	case "characterCreate":
		scene, token, err := characterTargetToken(session, sceneID, command.TokenID)
		if err != nil {
			return err
		}
		instance, err := createCharacterInstance(session, command, registry)
		if err != nil {
			return err
		}
		characterID := instance.ID
		mutation.setInstance(instance)
		old := cloneToken(token)
		oldCharacterID := token.CharacterInstanceID
		token.CharacterInstanceID = characterID
		mutation.setToken(sceneID, scene, old, token)
		mutation.gcCharacter(oldCharacterID)
		mutation.resultCharacterID = characterID
	case "characterItemRemove":
		c, ok := session.CharacterInstances[command.CharacterID]
		if !ok {
			return errors.New("character not found")
		}
		items := effectiveCharacterConfig(c, registry).Inventory
		index := slices.IndexFunc(items, func(item InventoryItem) bool { return item.ID == command.ItemID })
		if index < 0 {
			return fmt.Errorf("inventory item %q not found", command.ItemID)
		}
		if session.itemBusy(c.ID, command.ItemID, "") {
			return errItemBusy
		}
		c = ownCharacterInventory(c, registry)
		detachItem(&c, index, session.Ruleset, registry)
		mutation.setInstance(c)
		mutation.resultCharacterID = c.ID
	case "characterTraitAdd", "characterTraitRemove":
		if command.ExpectedRegistryRevision == nil || *command.ExpectedRegistryRevision != session.RegistryRevision {
			return problem("revision_conflict", "expectedRegistryRevision", "Правила изменились, откройте лист повторно")
		}
		c, ok := session.CharacterInstances[command.CharacterID]
		if !ok {
			return errors.New("Персонаж не найден")
		}
		next, err := registry.setTrait(c, command.TraitID, command.Type == "characterTraitAdd")
		if err != nil {
			return err
		}
		if next.Generation != c.Generation {
			mutation.setInstance(next)
			mutation.generation = &generationResult{Rewards: map[string][]string{}}
			for k, ids := range next.Generation.Rewards {
				if c.Generation != nil {
					if _, ok := c.Generation.Rewards[k]; ok {
						continue
					}
				}
				mutation.generation.Rewards[k] = ids
			}
		}
		mutation.resultCharacterID = c.ID
	case "characterEffectAdd", "characterEffectRemove":
		c, ok := session.CharacterInstances[command.CharacterID]
		if !ok {
			return errors.New("character not found")
		}
		effect := registry.Effects[command.EffectID]
		if effect == nil || effect.Values()["kind"] == "periodic" {
			return fmt.Errorf("unknown character effect %q", command.EffectID)
		}
		effects := effectiveCharacterConfig(c, registry).EffectIDs
		index := slices.Index(effects, command.EffectID)
		if command.Type == "characterEffectAdd" && index < 0 {
			if !effectAllowsApplication(effect.Values(), "character") {
				return fmt.Errorf("Эффект недоступен для прямого применения")
			}
			c = ownCharacterEffects(c, registry)
			c.EffectIDs = append(c.EffectIDs, command.EffectID)
			mutation.setInstance(c)
		} else if command.Type == "characterEffectRemove" && index >= 0 {
			c = ownCharacterEffects(c, registry)
			c.EffectIDs = slices.Delete(c.EffectIDs, index, index+1)
			mutation.setInstance(c)
		}
		mutation.resultCharacterID = c.ID
	case "characterTimedEffectRemove":
		c := cloneCharacterInstance(session.CharacterInstances[command.CharacterID])
		i := slices.IndexFunc(c.TimedEffects, func(e TimedEffect) bool { return e.ID == command.TimedEffectID })
		if i < 0 {
			return errors.New("временный эффект не найден")
		}
		if c.TimedEffects[i].AreaID != "" {
			return fmt.Errorf("Удалите область на карте")
		}
		c.TimedEffects = slices.Delete(c.TimedEffects, i, i+1)
		mutation.setInstance(c)
		mutation.resultCharacterID = c.ID
	case "characterItemEquip":
		if !memberIsGM(member) && session.inBattle(command.CharacterID) {
			if err := session.characterCombatError(session.Scenes[session.CombatSceneID], member, command.CharacterID); err != nil {
				return err
			}
		}
		if !memberCanAccessCharacter(session, member, command.CharacterID) {
			return errors.New("character access denied")
		}
		if command.Equipped == nil {
			return errors.New("equipped value is required")
		}
		instance := session.CharacterInstances[command.CharacterID]
		items := effectiveCharacterConfig(instance, registry).Inventory
		index := slices.IndexFunc(items, func(item InventoryItem) bool { return item.ID == command.ItemID })
		if index < 0 {
			return fmt.Errorf("inventory item %q not found", command.ItemID)
		}
		if items[index].Equipped != *command.Equipped {
			if session.itemBusy(instance.ID, command.ItemID, "") {
				return errItemBusy
			}
			instance = ownCharacterInventory(instance, registry)
			instance.Inventory[index].Equipped = *command.Equipped
			mutation.setInstance(instance)
		}
		mutation.resultCharacterID = instance.ID
	case "characterLink":
		character := session.CharacterInstances[command.CharacterID]
		if character.ID == "" {
			return errors.New("character not found")
		}
		scene, token, err := characterTargetToken(session, sceneID, command.TokenID)
		if err != nil {
			return err
		}
		old := cloneToken(token)
		oldCharacterID := token.CharacterInstanceID
		if oldCharacterID != character.ID && !character.Persistent && len(session.characterReferences[character.ID]) > 0 {
			return errors.New(saveCharacterBeforeRepeating)
		}
		token.CharacterInstanceID = command.CharacterID
		mutation.setToken(sceneID, scene, old, token)
		mutation.gcCharacter(oldCharacterID)
		mutation.resultCharacterID = command.CharacterID
	case "characterNameSet":
		if !memberCanAccessCharacter(session, member, command.CharacterID) {
			return errors.New("character access denied")
		}
		instance := session.CharacterInstances[command.CharacterID]
		descriptionChanged, err := setCharacterDescription(&instance, command.CharacterDescription, registry)
		if err != nil {
			return err
		}
		if instance.Name != command.CharacterName || descriptionChanged {
			instance.Name = command.CharacterName
			mutation.setInstance(instance)
		}
		mutation.resultCharacterID = command.CharacterID
	case "characterSetPersistent":
		if command.Collection != nil && command.PresetID != "" && command.CharacterID == "" {
			if err := mutation.configurePreset(command, registry); err != nil {
				return err
			}
			break
		}
		if command.Persistent == nil {
			return errors.New("persistent value is required")
		}
		instance, exists := session.CharacterInstances[command.CharacterID]
		if !exists {
			return errors.New("character not found")
		}
		if instance.Persistent && !*command.Persistent && len(session.characterReferences[instance.ID]) > 1 {
			return errors.New("Сначала уберите лишние токены персонажа со сцен")
		}
		before := instance
		if command.Collection != nil {
			if err := mutation.configureCollection(&instance, command, registry, false); err != nil {
				return err
			}
			mutation.setInstance(instance)
		}
		instance.Persistent = *command.Persistent
		if instance.Persistent != before.Persistent || instance.Name != before.Name || instance.PlacementMode != before.PlacementMode ||
			!slices.Equal(instance.UnplacedOwnerIDs, before.UnplacedOwnerIDs) {
			mutation.setInstance(instance)
		}
		if !*command.Persistent {
			mutation.gcCharacter(command.CharacterID)
		}
		mutation.resultCharacterID = command.CharacterID
	case "characterStatSet":
		if command.StatValue == nil {
			return errors.New("stat value is required")
		}
		if !memberCanAccessCharacter(session, member, command.CharacterID) {
			return errors.New("character access denied")
		}
		if definition, exists := registry.Stats[command.StatID]; exists {
			if definition.IsResource() {
				return fmt.Errorf("stat %q is a resource; change current or initial explicitly", command.StatID)
			}
			if err := validateStatBase(definition, *command.StatValue); err != nil {
				return err
			}
		} else {
			campaign, err := WithInferredStatDefinitions(sessionRegistries(session), map[string]defs.StatValue{command.StatID: *command.StatValue})
			if err != nil {
				return err
			}
			if err := mutation.setCampaign(campaign); err != nil {
				return err
			}
			registry, err = MergeDefinitionRegistries(sessionRegistries(session))
			if err != nil {
				return err
			}
		}
		instance := session.CharacterInstances[command.CharacterID]
		var preset *CharacterPresetDefinition
		if instance.PresetID != "" {
			definition, ok := registry.Presets[instance.PresetID]
			if ok {
				preset = &definition
			}
		}
		instance = MaterializeCharacter(instance, preset, registry)
		instance = WithStatOverride(instance, command.StatID, *command.StatValue)
		mutation.setInstance(instance)
		mutation.resultCharacterID = command.CharacterID
	case "characterStatReset":
		if err := defs.ValidateID(command.StatID); err != nil {
			return fmt.Errorf("stat id: %w", err)
		}
		if !memberCanAccessCharacter(session, member, command.CharacterID) {
			return errors.New("character access denied")
		}
		if definition, exists := registry.Stats[command.StatID]; exists && definition.IsResource() {
			return fmt.Errorf("stat %q is a resource", command.StatID)
		}
		instance := session.CharacterInstances[command.CharacterID]
		if instance.Materialized != nil {
			if _, exists := instance.Materialized.Stats[command.StatID]; exists {
				mutation.setInstance(ResetStatOverride(instance, command.StatID))
			}
		}
		mutation.resultCharacterID = command.CharacterID
	case "characterResourceCurrentSet":
		if session.inBattle(command.CharacterID) && (registry.Stats[command.StatID].Budget || registry.Stats[command.StatID].Movement && movementBudgetRequired(session, session.Scenes[session.CombatSceneID])) && !memberIsGM(member) {
			return errors.New("боевой ресурс изменяется игровыми действиями")
		}
		if command.StatValue == nil {
			return errors.New("resource current value is required")
		}
		if !memberCanAccessCharacter(session, member, command.CharacterID) {
			return errors.New("character access denied")
		}
		definition, exists := registry.Stats[command.StatID]
		if !exists || !definition.IsResource() {
			return fmt.Errorf("unknown resource %q", command.StatID)
		}
		if err := defs.ValidateStatValueForDefinition(definition, *command.StatValue); err != nil {
			return err
		}
		instance := session.CharacterInstances[command.CharacterID]
		var preset *CharacterPresetDefinition
		if instance.Materialized == nil && instance.PresetID != "" {
			definition, ok := registry.Presets[instance.PresetID]
			if !ok {
				return fmt.Errorf("unknown preset %q", instance.PresetID)
			}
			preset = &definition
		}
		if definition.V04 == nil {
			if _, exists := characterSourceState(instance, preset, registry).Resources[command.StatID]; !exists {
				return fmt.Errorf("character has no initial value for resource %q", command.StatID)
			}
		}
		if current, exists := instance.ResourceCurrent[command.StatID]; !exists || current != *command.StatValue {
			mutation.setInstance(WithResourceCurrent(instance, command.StatID, *command.StatValue))
		}
		mutation.resultCharacterID = command.CharacterID
	case "characterResourceCurrentReset":
		if session.inBattle(command.CharacterID) && (registry.Stats[command.StatID].Budget || registry.Stats[command.StatID].Movement && movementBudgetRequired(session, session.Scenes[session.CombatSceneID])) && !memberIsGM(member) {
			return errors.New("боевой ресурс изменяется игровыми действиями")
		}
		if err := defs.ValidateID(command.StatID); err != nil {
			return fmt.Errorf("resource id: %w", err)
		}
		if !memberCanAccessCharacter(session, member, command.CharacterID) {
			return errors.New("character access denied")
		}
		definition, exists := registry.Stats[command.StatID]
		if !exists || !definition.IsResource() {
			return fmt.Errorf("unknown resource %q", command.StatID)
		}
		instance := session.CharacterInstances[command.CharacterID]
		if _, exists := instance.ResourceCurrent[command.StatID]; exists {
			mutation.setInstance(ResetResourceCurrent(instance, command.StatID))
		}
		mutation.resultCharacterID = command.CharacterID
	case "characterParameterAdd":
		if command.StatValue == nil {
			return errors.New("parameter value is required")
		}
		instance, exists := session.CharacterInstances[command.CharacterID]
		if !exists {
			return errors.New("character not found")
		}
		if err := defs.ValidateID(command.StatID); err != nil {
			return fmt.Errorf("parameter id: %w", err)
		}
		definition, exists := registry.Stats[command.StatID]
		if command.StatDefinition != nil {
			if exists {
				return errors.New("parameter id is already registered")
			}
			definition = *command.StatDefinition
			if definition.ID != command.StatID {
				return errors.New("parameter definition id mismatch")
			}
			if err := defs.ValidateStatDefinition(definition); err != nil {
				return err
			}
			// Existing float definitions stay readable, but cannot be newly created.
			if definition.Type == defs.StatTypeNumber {
				return errors.New("new parameters must be integer, boolean or string")
			}
			campaign := emptyCampaignRegistry()
			if campaign.Stats == nil {
				campaign.Stats = map[string]defs.StatDefinition{}
			}
			campaign.Stats[command.StatID] = definition
			_, err := MergeDefinitionRegistries(DefinitionRegistries{Ruleset: session.Ruleset.Registry, Campaign: campaign})
			if err != nil {
				return err
			}
			if err := mutation.setCampaign(campaign); err != nil {
				return err
			}
			registry, err = MergeDefinitionRegistries(sessionRegistries(session))
			if err != nil {
				return err
			}
		} else if !exists {
			return errors.New("unknown parameter definition")
		}
		if err := defs.ValidateStatValueForDefinition(definition, *command.StatValue); err != nil {
			return err
		}
		var preset *CharacterPresetDefinition
		if instance.Materialized == nil && instance.PresetID != "" {
			p, exists := registry.Presets[instance.PresetID]
			if !exists {
				return errors.New("character preset is unavailable")
			}
			preset = &p
		}
		effective := characterSourceState(instance, preset, registry)
		if _, exists := effective.Stats[command.StatID]; exists || definition.V04 != nil {
			return errors.New("parameter is already assigned")
		}
		if _, exists := effective.Resources[command.StatID]; exists {
			return errors.New("parameter is already assigned")
		}
		instance = MaterializeCharacter(instance, preset, registry)
		if definition.IsResource() {
			instance = WithResourceInitial(instance, command.StatID, *command.StatValue)
		} else {
			instance = WithStatOverride(instance, command.StatID, *command.StatValue)
		}
		mutation.setInstance(instance)
		mutation.resultCharacterID = command.CharacterID
	case "characterParameterRemove":
		instance, exists := session.CharacterInstances[command.CharacterID]
		if !exists {
			return errors.New("character not found")
		}
		if err := defs.ValidateID(command.StatID); err != nil {
			return fmt.Errorf("parameter id: %w", err)
		}
		var preset *CharacterPresetDefinition
		if instance.Materialized == nil && instance.PresetID != "" {
			p, exists := registry.Presets[instance.PresetID]
			if !exists {
				return errors.New("character preset is unavailable")
			}
			preset = &p
		}
		if registry.Stats[command.StatID].V04 != nil {
			return errors.New("ruleset characteristic cannot be removed from a character")
		}
		effective := characterSourceState(instance, preset, registry)
		if _, isStat := effective.Stats[command.StatID]; !isStat {
			if _, isResource := effective.Resources[command.StatID]; !isResource {
				return errors.New("parameter is not assigned")
			}
		}
		instance = MaterializeCharacter(instance, preset, registry)
		delete(instance.Materialized.Stats, command.StatID)
		delete(instance.Materialized.ResourceInitial, command.StatID)
		delete(instance.ResourceCurrent, command.StatID)
		mutation.setInstance(instance)
		mutation.resultCharacterID = command.CharacterID
	case "characterResourceAdd":
		if command.StatValue == nil {
			return errors.New("initial resource value is required")
		}
		instance, exists := session.CharacterInstances[command.CharacterID]
		if !exists {
			return errors.New("character not found")
		}
		if len(command.StatID) == 0 {
			return errors.New("resource id is required")
		}
		if _, exists := characterSourceState(instance, nil, registry).Resources[command.StatID]; exists || registry.Stats[command.StatID].V04 != nil {
			return errors.New("resource is already assigned")
		}
		definition, exists := registry.Stats[command.StatID]
		if command.StatDefinition != nil {
			if exists {
				return errors.New("stat id is already registered")
			}
			definition = *command.StatDefinition
			if definition.ID != command.StatID || !definition.IsResource() {
				return errors.New("invalid new resource definition")
			}
			if err := defs.ValidateStatDefinition(definition); err != nil {
				return err
			}
			campaign := emptyCampaignRegistry()
			if campaign.Stats == nil {
				campaign.Stats = map[string]defs.StatDefinition{}
			}
			campaign.Stats[definition.ID] = definition
			_, err := MergeDefinitionRegistries(DefinitionRegistries{Ruleset: session.Ruleset.Registry, Campaign: campaign})
			if err != nil {
				return err
			}
			if err := mutation.setCampaign(campaign); err != nil {
				return err
			}
			registry, err = MergeDefinitionRegistries(sessionRegistries(session))
			if err != nil {
				return err
			}
		} else if !exists || !definition.IsResource() {
			return errors.New("unknown resource definition")
		}
		if err := defs.ValidateStatValueForDefinition(definition, *command.StatValue); err != nil {
			return err
		}
		var preset *CharacterPresetDefinition
		if instance.Materialized == nil && instance.PresetID != "" {
			if p, ok := registry.Presets[instance.PresetID]; ok {
				preset = &p
			} else {
				return errors.New("character preset is unavailable")
			}
		}
		instance = MaterializeCharacter(instance, preset, registry)
		if _, exists := instance.Materialized.ResourceInitial[command.StatID]; exists {
			return errors.New("resource is already assigned")
		}
		instance = WithResourceInitial(instance, command.StatID, *command.StatValue)
		mutation.setInstance(instance)
		mutation.resultCharacterID = command.CharacterID
	case "characterResourceInitialSet":
		if command.StatValue == nil {
			return errors.New("resource initial value is required")
		}
		definition, exists := registry.Stats[command.StatID]
		if !exists || !definition.IsResource() {
			return fmt.Errorf("unknown resource %q", command.StatID)
		}
		if err := validateStatBase(definition, *command.StatValue); err != nil {
			return err
		}
		instance, exists := session.CharacterInstances[command.CharacterID]
		if !exists {
			return errors.New("character not found")
		}
		var preset *CharacterPresetDefinition
		if instance.Materialized == nil && instance.PresetID != "" {
			definition, ok := registry.Presets[instance.PresetID]
			if !ok {
				return fmt.Errorf("unknown preset %q", instance.PresetID)
			}
			preset = &definition
		}
		instance = MaterializeCharacter(instance, preset, registry)
		instance = WithResourceInitial(instance, command.StatID, *command.StatValue)
		mutation.setInstance(instance)
		mutation.resultCharacterID = command.CharacterID
	case "characterAvatarSet":
		if command.AvatarAssetID == nil {
			return errors.New("avatar asset id is required")
		}
		if !memberCanAccessCharacter(session, member, command.CharacterID) {
			return errors.New("character access denied")
		}
		if *command.AvatarAssetID != "" && (!raster.IsCharacterArtworkAsset(session.Assets[*command.AvatarAssetID]) || !avatarAssetVisibleTo(session, member, *command.AvatarAssetID)) {
			return errors.New("avatar asset not found")
		}
		instance := session.CharacterInstances[command.CharacterID]
		mutation.setInstance(WithAvatarOverride(instance, *command.AvatarAssetID))
		mutation.refreshAssets()
		mutation.resultCharacterID = command.CharacterID
	case "characterAvatarReset":
		if !memberCanAccessCharacter(session, member, command.CharacterID) {
			return errors.New("character access denied")
		}
		instance := session.CharacterInstances[command.CharacterID]
		if instance.AvatarAssetID != nil || instance.ArtworkPath != "" {
			mutation.setInstance(ResetAvatarOverride(instance))
			mutation.refreshAssets()
		}
		mutation.resultCharacterID = command.CharacterID
	case "characterActionAdd", "characterActionRemove":
		if _, exists := registry.Actions[command.ActionID]; !exists {
			return fmt.Errorf("unknown action %q", command.ActionID)
		}
		instance, exists := session.CharacterInstances[command.CharacterID]
		if !exists {
			return errors.New("character not found")
		}
		if instance.Materialized == nil {
			definition, ok := registry.Presets[instance.PresetID]
			if !ok {
				return fmt.Errorf("unknown preset %q", instance.PresetID)
			}
			instance = MaterializeCharacter(instance, &definition, registry)
		}
		if command.Type == "characterActionAdd" {
			instance = WithActionAdded(instance, command.ActionID)
		} else {
			instance = WithActionRemoved(instance, command.ActionID)
		}
		mutation.setInstance(instance)
		mutation.resultCharacterID = command.CharacterID
	default:
		return errors.New("unknown character command")
	}

	if command.Type != "characterResetInheritance" && command.Type != "characterResourceCurrentSet" && command.Type != "characterResourceCurrentReset" {
		if err := mutation.syncCollection(command.CharacterID, memberIsGM(member) && command.Collection != nil && command.Collection.Propagate); err != nil {
			return err
		}
	}
	switch command.Type {
	case "characterResetInheritance", "characterCreate", "characterEdit", "characterNameSet", "characterStatSet", "characterStatReset", "characterItemEquip", "characterItemMove", "characterItemAdd", "characterItemCreate", "characterItemRemove", "characterTraitAdd", "characterTraitRemove", "characterEffectAdd", "characterEffectRemove", "characterTimedEffectRemove", "characterTraceEdit",
		"characterResourceInitialSet", "characterResourceCurrentSet", "characterResourceCurrentReset":
		if registry.statPlan == nil {
			break
		}
		resetID := ""
		if command.Type == "characterResourceCurrentReset" {
			resetID = command.StatID
		}
		for id, backup := range mutation.instances {
			instance, exists := session.CharacterInstances[id]
			if !exists {
				continue
			}
			instance, changed, err := preserveResourceCurrents(backup.instance, registry, instance, registry, resetID)
			if err != nil {
				return err
			}
			if changed {
				mutation.setInstance(instance)
			}
		}
	}
	if len(session.effectLinks) != 0 {
		err := session.reconcileEffectLinks(defs.SortedIDs(mutation.instances), registry, func(id string) CharacterInstance {
			return session.CharacterInstances[id]
		}, func(c CharacterInstance) error {
			next, _, err := preserveResourceCurrents(session.CharacterInstances[c.ID], registry, c, registry, "")
			if err == nil {
				mutation.setInstance(next)
			}
			return err
		})
		if err != nil {
			return err
		}
	}
	// A move changes only the two inventories and their indexed dependents.
	if command.Type == "characterItemMove" {
		for cid := range mutation.instances {
			if err := ValidateCharacterInstance(session.CharacterInstances[cid], registry); err != nil {
				return err
			}
		}
		return nil
	}
	return validateSessionCharacterState(session)
}

func (s *Server) characterCommand(session *Session, peer *peer, command Command) {
	if command.at.IsZero() {
		command.at = time.Now()
	}
	if session.Receipts == nil {
		session.Receipts = map[string]Receipt{}
	}
	stream := peer.member.ID + ":" + command.Client
	previousReceipt := session.Receipts[stream]
	encoded, _ := json.Marshal(command)
	sum := sha256.Sum256(encoded)
	digest := hex.EncodeToString(sum[:])
	wardrobe := command.Type == "wardrobeApply"
	trait := command.Type == "characterTraitAdd" || command.Type == "characterTraitRemove"
	brush := command.Type == "brushSave" || command.Type == "brushDelete"
	confirm := command.Type == "characterCreateSaved" && command.Generation != nil
	special := wardrobe || brush || confirm || trait
	authorized := generationGM(session, peer, command)
	ack := func(receipt Receipt) {
		reply := map[string]any{"type": "ack", "client": command.Client, "seq": command.Seq, "error": receipt.Error, "characterId": receipt.CharacterID, "registryRevision": session.RegistryRevision}
		if special {
			if authorized {
				reply["generation"] = receipt.Generation
			} else {
				reply["error"] = "Доступно ведущему"
				delete(reply, "characterId")
				reply["generation"] = &generationResult{Problem: problem("forbidden", "generation", "Доступно ведущему")}
			}
		}
		s.send(peer, reply)
	}
	if command.Seq == 0 || command.Client == "" || len(command.Client) > 80 {
		s.send(peer, map[string]string{"type": "fatal", "message": "Некорректный поток команд"})
		return
	}
	if command.Seq == previousReceipt.Seq {
		if previousReceipt.Digest != digest {
			s.send(peer, map[string]string{"type": "fatal", "message": "Номер команды уже занят другой командой. Откройте новую вкладку"})
			return
		}
		ack(previousReceipt)
		return
	}
	if command.Seq < previousReceipt.Seq || command.Seq != previousReceipt.Seq+1 {
		s.send(peer, map[string]string{"type": "fatal", "message": "Нарушена последовательность команд. Откройте новую вкладку"})
		return
	}

	oldDirty := s.dirty
	mutation := newCharacterMutation(session)
	mutation.requester = peer
	sceneID := command.SceneID
	if sceneID == "" {
		sceneID = peer.sceneID
	}
	var changes *changeBuilder
	switch command.Type {
	case "characterItemMove":
		sceneID = peer.sceneID
		changes = newChangeBuilder(session, sceneID, peer.member.ID, command, stream, digest, currentChangeRevisions(session, sceneID))
	case "characterResourceCurrentSet", "characterResourceCurrentReset", "characterItemEquip", "characterItemRemove", "characterItemAdd", "characterTraitAdd", "characterTraitRemove", "characterEffectAdd", "characterEffectRemove", "characterTimedEffectRemove":
		// The same sheet may be open on another scene. Scope gameplay by
		// the affected character, never by a client-supplied scene override.
		if session.CombatSceneID != "" {
			sceneID = peer.sceneID
			for ref := range session.characterReferences[command.CharacterID] {
				if ref.SceneID == session.CombatSceneID {
					sceneID = ref.SceneID
					break
				}
			}
		}
		changes = newChangeBuilder(session, sceneID, peer.member.ID, command, stream, digest, currentChangeRevisions(session, sceneID))
	}
	// Slot assignments are independent of any pending action and its battle revision.
	var issue string
	if why := session.playerTimeIssue(peer, command); why != "" {
		issue = why
	} else if special && !authorized {
		issue = "Доступно ведущему"
	} else if wardrobe && (sceneID != peer.sceneID || session.Scenes[sceneID] == nil) {
		issue = "Сцена недоступна"
	} else if command.Type != "characterHotkeySet" && command.Type != "characterReactionSet" && !wardrobe && !brush {
		if changes != nil && session.CombatSceneID != "" && command.Type != "characterItemMove" {
			command.SceneID = sceneID
		}
		issue = session.combatIssue(command)
	}
	if issue == "" && command.Collection != nil && (!memberIsGM(peer.member) || peer.playerPreview) {
		issue = "Действие доступно ведущему"
	}
	if issue == "" && (command.Type == "characterStatSet" || command.Type == "characterStatReset" || command.Type == "characterResetInheritance" || command.Type == "characterCreateSaved" || command.Type == "characterTimedEffectRemove" || command.Type == "characterTraitAdd" || command.Type == "characterTraitRemove" || command.Type == "characterEffectAdd" || command.Type == "characterEffectRemove" || command.Type == "characterItemRemove" || command.Type == "characterHotkeySet" || command.Type == "characterReactionSet") && peer.playerPreview {
		issue = "Действие доступно ведущему"
	} else if issue == "" {
		err := applyCharacterCommand(session, peer.member, sceneID, command, mutation)
		if err == nil {
			err = mutation.stageTokenClock(command.at)
		}
		if err == nil {
			for cid, old := range mutation.instances {
				if lostGroup(old.instance, session.CharacterInstances[cid]) {
					if mutation.tokenClock == nil {
						mutation.tokenClock = &effectClockBatch{ss: session, clockTime: command.at}
					}
					err = mutation.tokenClock.removeOrphanCenters()
					break
				}
			}
		}
		if err != nil {
			issue = err.Error()
			if special {
				mutation.generation = &generationResult{Problem: generationIssue(err, "characterId")}
			}
			mutation.rollback()
		}
	}
	if mutation.oldBestiary != nil || mutation.registryChanged || mutation.itemArtworkChanged || mutation.token != nil || mutation.oldAssets != nil {
		changes = nil
	}
	editorHistory := wardrobe || (trait || confirm) && session.CombatSceneID == "" && session.Scenes[peer.sceneID] != nil
	if issue == "" && editorHistory && len(mutation.instances) > 0 {
		sc := session.Scenes[peer.sceneID]
		b := session.editBuilder(sc, peer.member.ID, command, stream, digest, sc.Revision)
		for _, key := range defs.SortedIDs(mutation.instances) {
			prev, after := mutation.instances[key], session.CharacterInstances[key]
			if wardrobe {
				b.record(changeKey{SceneID: sc.ID, Entity: "wardrobe", ID: key}, lookOf(prev.instance), true, lookOf(after), true)
			} else {
				b.record(changeKey{SceneID: sc.ID, Entity: "editorCharacter", ID: key}, prev.instance, prev.existed, after, true)
			}
		}
		if err := session.recordEdit(b, ""); err != nil {
			session.finishEdit(false)
			mutation.rollback()
			issue = err.Error()
			mutation.generation = &generationResult{Problem: generationIssue(err, "ids")}
		}
	}
	if issue == "" && !wardrobe && mutation.oldBrushes == nil && session.CombatSceneID != "" && (changes == nil || sceneID != session.CombatSceneID) {
		var edits []stateChange
		if mutation.token != nil {
			edits = append(edits, stateChange{Key: changeKey{Entity: "editorToken", ID: mutation.token.old.ID}})
		}
		switch command.Type {
		case "characterNameSet", "characterAvatarSet", "characterAvatarReset", "characterSetPersistent", "characterHotkeySet", "characterReactionSet":
		default:
			for id := range mutation.instances {
				edits = append(edits, stateChange{Key: changeKey{Entity: "editorCharacter", ID: id}})
			}
		}
		if err := session.stageCombatBoundary(command, session.CombatSceneID, edits, mutation.registryChanged); err != nil {
			mutation.rollback()
			issue = err.Error()
		}
	}
	characterChanged := issue == "" && (len(mutation.changedCharacters) > 0 || mutation.token != nil || mutation.registryChanged || mutation.itemArtworkChanged)
	if characterChanged {
		session.CharacterRevision++
	}
	resultCharacterID := mutation.resultCharacterID
	if issue != "" {
		resultCharacterID = ""
	}
	receipt := Receipt{Seq: command.Seq, Error: issue, Digest: digest, Updated: time.Now().Unix(), CharacterID: resultCharacterID}
	if special {
		if mutation.generation == nil {
			mutation.generation = &generationResult{}
		}
		result := mutation.generation
		if issue != "" && result.Problem == nil {
			result.Problem = problem("invalid_request", "generation", issue)
		}
		if issue == "" {
			result.Revision = session.CharacterRevision
			for key := range mutation.changedCharacters {
				result.Changed = append(result.Changed, key)
			}
			slices.Sort(result.Changed)
		}
		receipt.Generation = result
	}
	session.Receipts[stream] = receipt
	s.dirty = true
	var beforeTurn maptools.InitiativeState
	turnScene := session.Scenes[session.CombatSceneID]
	refreshPrompt := issue == "" && turnScene != nil && (turnScene.Initiative.Window != "" || len(turnScene.Initiative.TurnActions) != 0) &&
		(mutation.registryChanged || hasCharacterChange(mutation.changedCharacters, turnScene.Tokens[turnScene.Initiative.Active].CharacterInstanceID))
	if refreshPrompt {
		beforeTurn = turnScene.Initiative
		session.pruneTurnActions(turnScene)
		if changes != nil {
			changes.record(changeKey{SceneID: turnScene.ID, Entity: "scene", ID: turnScene.ID, Component: "initiative"}, beforeTurn, true, turnScene.Initiative, true)
		}
	}
	var beforePreparations []preparedAction
	var notices []reactionNotice
	if changes != nil && issue == "" {
		if mutation.object != nil {
			mutation.object.apply()
			mutation.object.record(changes)
		}
		if turnScene != nil && turnScene.ID == sceneID && len(turnScene.Preparations) != 0 &&
			(command.Type == "characterItemMove" || command.Type == "characterItemEquip" || command.Type == "characterItemRemove") {
			beforePreparations = turnScene.Preparations
			notices = prunePreparations(session, turnScene)
			if len(notices) != 0 {
				changes.record(changeKey{SceneID: sceneID, Entity: "scene", ID: sceneID, Component: "preparations"}, beforePreparations, true, turnScene.Preparations, turnScene.Preparations != nil)
			}
		}
		for characterID, backup := range mutation.instances {
			changes.game = true
			changes.character(backup.instance, session.CharacterInstances[characterID])
		}
		if mutation.tokenClock != nil {
			before := newActionChangeBefore()
			before.includeClock(mutation.tokenClock)
			before.record(changes, session)
		}
	}
	if err := changes.save(s, session); err != nil {
		if issue == "" && mutation.object != nil {
			mutation.object.rollback()
		}
		if beforePreparations != nil {
			turnScene.Preparations = beforePreparations
		}
		if refreshPrompt {
			turnScene.Initiative = beforeTurn
		}
		if editorHistory {
			session.finishEdit(false)
		}
		s.finishCombatBoundary(session, false)
		if issue == "" {
			mutation.rollback()
		}
		s.dirty = oldDirty
		if previousReceipt.Seq == 0 {
			delete(session.Receipts, stream)
		} else {
			session.Receipts[stream] = previousReceipt
		}
		if errors.Is(err, errCombatCapacity) {
			s.rejectEdit(session, peer, command, stream, digest, previousReceipt, errCombatCapacity)
			return
		}
		s.send(peer, map[string]any{"type": "saveError", "client": command.Client, "seq": command.Seq, "message": "Не удалось сохранить character. Команда не подтверждена; будет повторена"})
		return
	}
	if s.pruneStoredReceipts(session, stream) {
		s.dirty = true
	}
	s.finishCombatBoundary(session, true)
	if issue == "" {
		delete(session.generationDrafts, mutation.previewID)
		if mutation.object != nil {
			mutation.object.publish(s, session)
		}
		publishReactionNotices(s, session, notices)
		if len(session.boundaryRefills) != 0 {
			for id := range mutation.changedCharacters {
				session.indexBoundaryRefills(id, session.CharacterInstances[id])
			}
		}
		if b := mutation.tokenClock; b != nil {
			if session.sim != nil {
				s.syncBattleClocks(session, command.at)
				for cid := range b.changed {
					if session.characterMode(cid) != realTime {
						session.sim.stopTimer(cid)
					}
				}
			}
			b.publish(s, command.at)
			s.refreshNPCsAfterClock(b, command.at)
		}
		if editorHistory && session.editing != nil {
			session.finishEdit(true)
			s.publishEdits(session, peer.sceneID)
		}
		for id, before := range mutation.instances {
			if len(before.instance.TimedEffects) != len(session.CharacterInstances[id].TimedEffects) {
				session.trackTimedCharacter(id, time.Now())
			}
		}
		if mutation.itemArtworkChanged {
			session.sheetArtworkRevision++
		}
		if mutation.registryChanged {
			s.publishRegistryChanged(session)
		}
		if mutation.token != nil {
			s.publish(session, mutation.token.sceneID, "upsert", mutation.token.old, true, mutation.token.next)
			if sc := session.Scenes[mutation.token.sceneID]; sc != nil && session.CombatSceneID == sc.ID && initiativeContains(sc, mutation.token.next.ID) {
				s.publishMapState(session, sc)
			}
		}
		if wardrobe || command.Type == "characterResetInheritance" || command.Type == "characterAvatarSet" || command.Type == "characterAvatarReset" || command.Type == "characterEdit" {
			s.publishCharacterTokens(session, mutation.changedCharacters)
		}
		derivedResourcesChanged := session.Ruleset.Registry.statPlan != nil &&
			(command.Type == "characterResetInheritance" || command.Type == "characterStatSet" || command.Type == "characterStatReset" || command.Type == "characterNameSet" ||
				command.Type == "characterItemEquip" || command.Type == "characterItemMove" || command.Type == "characterTimedEffectRemove" || command.Type == "characterItemAdd" ||
				command.Type == "characterItemCreate" || command.Type == "characterItemCopy" || command.Type == "characterItemRemove" || command.Type == "characterTraitAdd" || command.Type == "characterTraitRemove" || command.Type == "characterEffectAdd" || command.Type == "characterEffectRemove" || command.Type == "characterTraceEdit")
		if derivedResourcesChanged || command.Type == "characterResourceCurrentSet" || command.Type == "characterResourceCurrentReset" || command.Type == "characterResourceInitialSet" || command.Type == "characterResourceAdd" || command.Type == "characterParameterAdd" || command.Type == "characterParameterRemove" || command.Type == "characterEdit" {
			displays := mutation.changedCharacters
			if command.Type == "characterTimedEffectRemove" {
				var sources map[string]bool
				for cid, before := range mutation.instances {
					sources = session.followerSourceChanges(before.instance, session.CharacterInstances[cid], sources)
				}
				if len(sources) != 0 {
					for cid, deleted := range mutation.changedCharacters {
						sources[cid] = deleted
					}
					displays = sources
				}
			}
			s.publishCharacterDisplayChanged(session, displays)
		}
		// Committed equipment and explicit stat changes share the same feedback.
		if !wardrobe && !mutation.registryChanged && len(mutation.instances) > 0 && command.Type != "characterHotkeySet" && command.Type != "characterReactionSet" {
			if registry, err := rollRegistry(session); err == nil {
				changes := map[string][]actionImpact{}
				for cid, before := range mutation.instances {
					if before.existed {
						if v := effectiveStatImpacts(before.instance, session.CharacterInstances[cid], registry); len(v) > 0 {
							changes[cid] = v
						}
					}
				}
				s.publishEffectiveImpacts(session, changes, id(), "", "", nil)
			}
		}
		s.refreshCharacterWatches(session, mutation.changedCharacters, mutation.token != nil || mutation.registryChanged || mutation.itemArtworkChanged)
		if refreshPrompt || len(notices) != 0 || turnScene != nil && turnScene.Initiative.Rolling && (mutation.registryChanged || len(mutation.changedCharacters) != 0) {
			s.publishMapState(session, turnScene)
		}
		if wardrobe && characterChanged || mutation.oldBrushes != nil || mutation.oldBestiary != nil || bestiaryCharacterMetadataChanged(mutation) {
			s.publishBestiaryChanged(session)
		}
	}
	ack(session.Receipts[stream])
}

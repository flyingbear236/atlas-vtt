package main

import (
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// CharacterObjectDraft is a bounded authoring input. References point to
// existing definitions; they cannot introduce executable TOML expressions.
type CharacterObjectDraft struct {
	Name              string            `json:"name"`
	Description       string            `json:"description,omitempty"`
	Properties        map[string]string `json:"properties,omitempty"`
	RemovedProperties []string          `json:"removedProperties,omitempty"`
	Actions           []string          `json:"actions,omitempty"`
	Effects           []string          `json:"effects,omitempty"`
	ArtworkAssetID    *string           `json:"artworkAssetId,omitempty"`
}

var itemPropertyName = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]{0,63}$`)

func editableObjectProperty(key string, value any) bool {
	if !itemPropertyName.MatchString(key) {
		return false
	}
	switch key {
	case "name", "description", "actions", "effects", "id", "equipped", "object", "effect_overrides", "resource_fields":
		return false
	}
	switch value := value.(type) {
	case nil, int64:
		return true
	case string:
		return !strings.ContainsAny(value, "\r\n") && validateText("property value", value, 512, true) == nil
	default:
		return false
	}
}

func objectDraftFields(draft *CharacterObjectDraft, ruleset RulesetSnapshot, original *RulesetFields) (*RulesetFields, error) {
	if draft == nil {
		return nil, errors.New("object draft required")
	}
	if err := validateText("object name", draft.Name, MaxDefinitionNameRunes, false); err != nil {
		return nil, err
	}
	if err := validateText("object description", draft.Description, 4096, true); err != nil {
		return nil, err
	}
	if len(draft.Properties) > 24 || len(draft.RemovedProperties) > 24 {
		return nil, errors.New("too many object properties or grants")
	}
	fields := map[string]any{}
	if original != nil {
		fields = maps.Clone(original.values)
	}
	fields["name"] = strings.TrimSpace(draft.Name)
	if draft.Description != "" {
		fields["description"] = draft.Description
	} else {
		delete(fields, "description")
	}
	for _, grant := range []struct {
		kind string
		ids  []string
	}{{"action", draft.Actions}, {"effect", draft.Effects}} {
		key := grant.kind + "s"
		if slices.Equal(rulesetGrantIDs(fields[key]), grant.ids) {
			continue
		}
		if len(grant.ids) > 48 {
			return nil, errors.New("too many object properties or grants")
		}
		if len(grant.ids) == 0 {
			delete(fields, key)
			continue
		}
		refs := make([]string, 0, len(grant.ids))
		for _, id := range grant.ids {
			ref := grant.kind + "." + id
			if err := ruleset.validateV04Reference(grant.kind, ref); err != nil {
				return nil, err
			}
			if slices.Contains(refs, ref) {
				return nil, fmt.Errorf("duplicate %s %q", grant.kind, id)
			}
			refs = append(refs, ref)
		}
		fields[key] = refs
	}
	for _, key := range draft.RemovedProperties {
		if _, changed := draft.Properties[key]; changed || !editableObjectProperty(key, fields[key]) || fields[key] == nil {
			return nil, fmt.Errorf("cannot remove property %q", key)
		}
		delete(fields, key)
	}
	for key, raw := range draft.Properties {
		if !editableObjectProperty(key, fields[key]) {
			return nil, fmt.Errorf("invalid property %q", key)
		}
		if err := validateText("property value", raw, 512, true); err != nil {
			return nil, err
		}
		_, wasString := fields[key].(string)
		if n, err := strconv.ParseInt(raw, 10, 64); err == nil && !wasString {
			fields[key] = n
		} else {
			fields[key] = raw
		}
	}
	return newRulesetFields(fields)
}

const createdObjectsHeader = "# ATLAS created objects\n"

func appendCreatedObject(sources map[string]string, fields *RulesetFields) (string, error) {
	filename := "atlas-created-objects.toml"
	for i := 1; i <= MaxRulesetFiles; i++ {
		source, exists := sources[filename]
		if !exists || strings.HasPrefix(source, createdObjectsHeader) {
			break
		}
		filename = fmt.Sprintf("atlas-created-objects-%d.toml", i+1)
	}
	if _, exists := sources[filename]; !exists && len(sources) >= MaxRulesetFiles {
		return "", errors.New("ruleset file limit reached")
	}
	objectID := "campaign.item_" + id()
	definition := "[object." + objectID + "]\n" + fields.toml + "\n"
	if source := sources[filename]; source != "" {
		sources[filename] += "\n" + definition
	} else {
		sources[filename] = createdObjectsHeader + definition
	}
	return objectID, nil
}

func compileObjectChange(ruleset RulesetSnapshot, objectID string, fields *RulesetFields) (RulesetSnapshot, string, error) {
	sources := make(map[string]string, len(ruleset.Files)+1)
	for name, manifest := range ruleset.Files {
		if manifest.Source == "" {
			return RulesetSnapshot{}, "", fmt.Errorf("ruleset file %q has no source", name)
		}
		sources[name] = manifest.Source
	}
	var err error
	if objectID == "" {
		objectID, err = appendCreatedObject(sources, fields)
	} else {
		var owner string
		owner, err = definitionFileOwner(ruleset, "object", objectID)
		if err == nil {
			manifest := ruleset.Files[owner]
			doc := ruleset.v04Document(&manifest)
			sources[owner], err = rewriteObjectSource(manifest.Source, doc, objectID, fields)
		}
	}
	if err != nil {
		return RulesetSnapshot{}, "", err
	}
	next, err := CompileRulesetFiles(sources)
	next.Media = ruleset.Media
	return next, objectID, err
}

func (mutation *characterMutation) setObjectRuleset(next RulesetSnapshot) {
	mutation.campaignTouched = true
	mutation.session.Ruleset = next
	mutation.session.RegistryRevision++
	mutation.registryChanged = true
}

func (mutation *characterMutation) setItemArtwork(objectID, assetID string) {
	session := mutation.session
	if session.ItemArtwork[objectID] == assetID {
		return
	}
	mutation.oldItemArtwork = session.ItemArtwork
	mutation.itemArtworkChanged = true
	next := maps.Clone(session.ItemArtwork)
	if next == nil {
		next = map[string]string{}
	}
	if assetID == "" {
		delete(next, objectID)
	} else {
		next[objectID] = assetID
	}
	session.ItemArtwork = next
	mutation.refreshAssets()
}

func applyCharacterItemTemplate(session *Session, command Command, registry EffectiveRegistry, mutation *characterMutation) error {
	if command.ExpectedRegistryRevision == nil || *command.ExpectedRegistryRevision != session.RegistryRevision {
		return errors.New("Каталог предметов изменился. Откройте редактор заново.")
	}
	instance, exists := session.CharacterInstances[command.CharacterID]
	if !exists {
		return errors.New("character not found")
	}
	original := registry.Objects[command.ObjectID]
	if original == nil {
		return fmt.Errorf("unknown object %q", command.ObjectID)
	}
	itemIndex := -1
	if command.ItemID != "" {
		itemIndex = slices.IndexFunc(effectiveCharacterConfig(instance, registry).Inventory, func(item InventoryItem) bool {
			return item.ID == command.ItemID && item.ObjectID == command.ObjectID
		})
		if itemIndex == -1 {
			return errors.New("Связь экземпляра с шаблоном изменилась. Откройте редактор заново.")
		}
	}
	fields, err := objectDraftFields(command.ObjectDraft, session.Ruleset, original)
	if err != nil {
		return err
	}
	artwork := session.ItemArtwork[command.ObjectID]
	if asset := command.ObjectDraft.ArtworkAssetID; asset != nil {
		artwork = *asset
		if artwork != "" && !isCharacterArtworkAsset(session.Assets[artwork]) {
			return errors.New("Изображение недоступно")
		}
	}

	objectID := command.ObjectID
	copyTemplate := command.Type == "characterItemCopy"
	if copyTemplate || !equalRulesetFields(original, fields) {
		if copyTemplate {
			objectID = ""
		}
		next, savedID, err := compileObjectChange(session.Ruleset, objectID, fields)
		if err != nil {
			return err
		}
		objectID = savedID
		if !copyTemplate {
			updates, err := prepareDefinitionCharacters(session, next, emptyCampaignRegistry())
			if err != nil {
				return err
			}
			for _, update := range updates {
				mutation.setInstance(update)
			}
		} else if itemIndex >= 0 {
			nextRegistry, err := MergeDefinitionRegistries(DefinitionRegistries{Ruleset: next.Registry})
			if err != nil {
				return err
			}
			variant := ownCharacterInventory(instance, registry)
			variant.Inventory[itemIndex].ObjectID = objectID
			variant, _, err = preserveResourceCurrents(instance, registry, variant, nextRegistry, "")
			if err != nil {
				return err
			}
			mutation.setInstance(variant)
		}
		mutation.setObjectRuleset(next)
	}
	mutation.setItemArtwork(objectID, artwork)
	mutation.resultCharacterID = instance.ID
	return nil
}

func applyCharacterItemAdd(session *Session, command Command, mutation *characterMutation) error {
	instance, exists := session.CharacterInstances[command.CharacterID]
	if !exists {
		return errors.New("character not found")
	}
	count := command.ItemCount
	if count < 1 || count > 20 {
		return errors.New("item count must be 1–20")
	}
	registry := EffectiveRegistry{Presets: session.Ruleset.Registry.Presets}
	if len(effectiveCharacterConfig(instance, registry).Inventory)+count > 2000 {
		return errors.New("inventory limit reached")
	}
	objectID := command.ObjectID
	if command.Type == "characterItemCreate" {
		if !session.Ruleset.usesV04() {
			return errors.New("creating objects requires a v0.4 ruleset")
		}
		fields, err := objectDraftFields(command.ObjectDraft, session.Ruleset, nil)
		if err != nil {
			return err
		}
		artwork := command.ObjectDraft.ArtworkAssetID
		if artwork != nil && *artwork != "" && !isCharacterArtworkAsset(session.Assets[*artwork]) {
			return errors.New("Изображение недоступно")
		}
		next, createdID, err := compileObjectChange(session.Ruleset, "", fields)
		if err != nil {
			return err
		}
		objectID = createdID
		mutation.setObjectRuleset(next)
		if artwork != nil {
			mutation.setItemArtwork(objectID, *artwork)
		}
	} else if command.ObjectDraft != nil {
		return errors.New("draft only allowed when creating an object")
	}
	if session.Ruleset.Registry.Objects[objectID] == nil {
		return fmt.Errorf("unknown object %q", objectID)
	}
	instance = ownCharacterInventory(instance, registry)
	equipped := command.Equipped != nil && *command.Equipped
	for i := 0; i < count; i++ {
		item := InventoryItem{ID: "item_" + id(), ObjectID: objectID, Equipped: equipped}
		if err := initializeItemResources(&item, session.Ruleset.Registry.Objects[objectID]); err != nil {
			return err
		}
		instance.Inventory = append(instance.Inventory, item)
	}
	mutation.setInstance(instance)
	mutation.resultCharacterID = instance.ID
	return nil
}

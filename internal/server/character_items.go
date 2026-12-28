package server

import (
	"errors"
	"fmt"
	"maps"
	"math/big"
	"slices"
	"strconv"
	"strings"

	defs "planar/internal/definition"
	"planar/internal/raster"
	"planar/internal/rulesource"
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

func objectDraftFields(draft *CharacterObjectDraft, ruleset RulesetSnapshot, original *defs.RulesetFields) (*defs.RulesetFields, error) {
	if draft == nil {
		return nil, errors.New("object draft required")
	}
	if err := defs.ValidateText("object name", draft.Name, defs.MaxDefinitionNameRunes, false); err != nil {
		return nil, err
	}
	if err := defs.ValidateText("object description", draft.Description, 4096, true); err != nil {
		return nil, err
	}
	if len(draft.Properties) > 24 || len(draft.RemovedProperties) > 24 {
		return nil, errors.New("too many object properties or grants")
	}
	fields := map[string]any{}
	if original != nil {
		fields = maps.Clone(original.Values())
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
		if _, changed := draft.Properties[key]; changed || !rulesource.EditableObjectProperty(key, fields[key]) || fields[key] == nil {
			return nil, fmt.Errorf("cannot remove property %q", key)
		}
		delete(fields, key)
	}
	for key, raw := range draft.Properties {
		if !rulesource.EditableObjectProperty(key, fields[key]) {
			return nil, fmt.Errorf("invalid property %q", key)
		}
		if err := defs.ValidateText("property value", raw, 512, true); err != nil {
			return nil, err
		}
		_, wasString := fields[key].(string)
		if n, err := strconv.ParseInt(raw, 10, 64); err == nil && !wasString {
			fields[key] = n
		} else {
			fields[key] = raw
		}
	}
	return defs.NewRulesetFields(fields)
}

const createdObjectsHeader = "# ATLAS created objects\n"

func appendCreatedObject(sources map[string]string, fields *defs.RulesetFields) (string, error) {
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
	definition := "[object." + objectID + "]\n" + fields.TOML() + "\n"
	if source := sources[filename]; source != "" {
		sources[filename] += "\n" + definition
	} else {
		sources[filename] = createdObjectsHeader + definition
	}
	return objectID, nil
}

func compileObjectChange(ruleset RulesetSnapshot, objectID string, fields *defs.RulesetFields) (RulesetSnapshot, string, error) {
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
			sources[owner], err = rulesource.RewriteObjectSource(manifest.Source, doc, objectID, fields)
		}
	}
	if err != nil {
		return RulesetSnapshot{}, "", err
	}
	next, err := ruleset.compileFiles(sources, true)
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
		if artwork != "" && !raster.IsCharacterArtworkAsset(session.Assets[artwork]) {
			return errors.New("Изображение недоступно")
		}
	}

	objectID := command.ObjectID
	copyTemplate := command.Type == "characterItemCopy"
	if copyTemplate || !rulesource.EqualRulesetFields(original, fields) {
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

type characterItemGrant struct {
	ObjectID  string `json:"objectId"`
	ItemCount int    `json:"itemCount"`
}

func applyCharacterItemAdd(session *Session, command Command, mutation *characterMutation) error {
	instance, exists := session.CharacterInstances[command.CharacterID]
	if !exists {
		return errors.New("character not found")
	}
	grants := command.ItemGrants
	if grants == nil {
		grants = []characterItemGrant{{ObjectID: command.ObjectID, ItemCount: command.ItemCount}}
	} else if command.Type != "characterItemAdd" || command.ObjectID != "" || command.ItemCount != 0 || command.ObjectDraft != nil {
		return errors.New("batch grants must use only itemGrants")
	}
	total := 0
	for _, grant := range grants {
		if grant.ItemCount < 1 || grant.ItemCount > 20-total {
			return errors.New("item count must be 1–20")
		}
		total += grant.ItemCount
	}
	if total == 0 {
		return errors.New("item count must be 1–20")
	}
	registry := EffectiveRegistry{Presets: session.Ruleset.Registry.Presets}
	if len(effectiveCharacterConfig(instance, registry).Inventory)+total > 2000 {
		return errors.New("inventory limit reached")
	}
	if command.Type == "characterItemCreate" {
		if !session.Ruleset.usesV04() {
			return errors.New("creating objects requires a v0.4 ruleset")
		}
		fields, err := objectDraftFields(command.ObjectDraft, session.Ruleset, nil)
		if err != nil {
			return err
		}
		artwork := command.ObjectDraft.ArtworkAssetID
		if artwork != nil && *artwork != "" && !raster.IsCharacterArtworkAsset(session.Assets[*artwork]) {
			return errors.New("Изображение недоступно")
		}
		next, createdID, err := compileObjectChange(session.Ruleset, "", fields)
		if err != nil {
			return err
		}
		grants[0].ObjectID = createdID
		mutation.setObjectRuleset(next)
		if artwork != nil {
			mutation.setItemArtwork(createdID, *artwork)
		}
	} else if command.ObjectDraft != nil {
		return errors.New("draft only allowed when creating an object")
	}
	equipped := command.Equipped != nil && *command.Equipped
	items := make([]InventoryItem, 0, total)
	for _, grant := range grants {
		definition := session.Ruleset.Registry.Objects[grant.ObjectID]
		if definition == nil {
			return fmt.Errorf("unknown object %q", grant.ObjectID)
		}
		for i := 0; i < grant.ItemCount; i++ {
			item := InventoryItem{ID: "item_" + id(), ObjectID: grant.ObjectID, Equipped: equipped}
			if err := initializeItemResources(&item, definition); err != nil {
				return err
			}
			items = append(items, item)
		}
	}
	instance = ownCharacterInventory(instance, registry)
	instance.Inventory = append(instance.Inventory, items...)
	mutation.setInstance(instance)
	mutation.resultCharacterID = instance.ID
	return nil
}

// Explicit resource declarations are the only source of resource labels and defaults.
type itemResourceField struct {
	path []string
	name string
}

type itemResourceView struct {
	Path  []string `json:"path"`
	Name  string   `json:"name"`
	Value *string  `json:"value,omitempty"`
}

type itemSpendView struct {
	Name        string `json:"name"`
	Amount      string `json:"amount,omitempty"`
	Conditional bool   `json:"conditional,omitempty"`
}

func itemFieldPath(path []string) bool {
	return len(path) > 0 && len(path) <= 5 && !slices.Contains([]string{"id", "object", "equipped", "name", "description", "tags", "primary_tag", "actions", "action_ui", "effects", "effect_overrides", "resource_fields"}, path[0])
}

// Use the same nested path semantics as customSavedField. In particular a
// literal key containing a dot is not interchangeable with two path segments.
func itemFieldValue(fields map[string]any, path []string) (any, bool) {
	var raw any = fields
	for _, key := range path {
		table, ok := raw.(map[string]any)
		if !ok {
			return nil, false
		}
		raw, ok = table[key]
		if !ok {
			return nil, false
		}
	}
	return raw, true
}

func numericItemField(fields map[string]any, path []string) (defs.StatValue, bool) {
	raw, ok := itemFieldValue(fields, path)
	if !ok {
		return defs.StatValue{}, false
	}
	typ := rulesetStatType(raw)
	if typ != defs.StatTypeInteger && typ != defs.StatTypeNumber {
		return defs.StatValue{}, false
	}
	value, err := tomlStatValue(raw, typ)
	return value, err == nil
}

func declaredItemResources(object *defs.RulesetFields) (map[string]itemResourceField, error) {
	result := map[string]itemResourceField{}
	if object == nil {
		return result, nil
	}
	raw, exists := object.Values()["resource_fields"]
	if !exists {
		return result, nil
	}
	table, ok := raw.(map[string]any)
	if !ok || len(table) > 32 {
		return nil, fmt.Errorf("resource_fields must be a table of up to 32 field labels")
	}
	for key, v := range table {
		path, err := rulesource.ParsePath(key)
		name, ok := v.(string)
		if err != nil || !itemFieldPath(path) || !ok || defs.ValidateText("resource name", name, 120, false) != nil {
			return nil, fmt.Errorf("invalid resource_fields entry %q", key)
		}
		if _, ok := numericItemField(object.Values(), path); !ok {
			return nil, fmt.Errorf("resource_fields %q requires a numeric default on the object", key)
		}
		canonical := rulesource.Path(path)
		if _, exists := result[canonical]; exists {
			return nil, fmt.Errorf("duplicate resource field %q", canonical)
		}
		result[canonical] = itemResourceField{path, strings.TrimSpace(name)}
	}
	return result, nil
}

// A nested resource override must not hide definition-only properties in the
// same table (e.g. stock.capacity). Only resource-bearing roots need a merge.
func mergeItemResourceTables(fields, defaults, saved map[string]any, resources map[string]itemResourceField) {
	if len(resources) == 0 {
		return
	}
	seen := map[string]bool{}
	for _, field := range resources {
		if len(field.path) < 2 {
			continue
		}
		root := field.path[0]
		if seen[root] {
			continue
		}
		seen[root] = true
		base, ok := defaults[root].(map[string]any)
		if !ok {
			continue
		}
		override, ok := saved[root].(map[string]any)
		if !ok {
			continue
		}
		fields[root] = mergeItemResourceTable(base, override)
	}
}

func mergeItemResourceTable(base, override map[string]any) map[string]any {
	merged := maps.Clone(base)
	for key, value := range override {
		if child, ok := value.(map[string]any); ok {
			if prior, ok := base[key].(map[string]any); ok {
				merged[key] = mergeItemResourceTable(prior, child)
				continue
			}
		}
		merged[key] = value
	}
	return merged
}

func sourceWritePath(a compiledAction, write *actionApply) []string {
	if len(write.path) < 2 || (write.path[0] != "source" && !(write.path[0] == "target" && a.selector == "source")) {
		return nil
	}
	path := write.path[1:]
	if !itemFieldPath(path) {
		return nil
	}
	return path
}

func eachItemConsequence(a compiledAction, visit func(actionConsequences, bool)) {
	visit(a.direct, false)
	for _, outcome := range a.outcomes {
		visit(outcome.consequences, true)
	}
	for _, step := range a.steps {
		if step.kind == "apply" {
			visit(step.consequences, true)
		}
	}
}

func itemResourceViews(registry EffectiveRegistry, item InventoryItem) []itemResourceView {
	if registry.mechanics == nil {
		return nil
	}
	fields := registry.mechanics.objects[item.ObjectID].resources
	if len(fields) == 0 {
		return nil
	}
	var saved map[string]any
	if item.Fields != nil {
		saved = item.Fields.Values()
	}
	var result []itemResourceView
	for _, key := range defs.SortedIDs(fields) {
		field := fields[key]
		v, ok := numericItemField(saved, field.path)
		view := itemResourceView{Path: field.path, Name: field.name}
		if ok {
			text := fmt.Sprint(v.Interface())
			view.Value = &text
		}
		result = append(result, view)
	}
	return result
}

// Only explicitly declared defaults are copied. Existing items, including an
// empty magazine, are never refilled by reading or editing their definition.
func initializeItemResources(item *InventoryItem, object *defs.RulesetFields) error {
	fields, err := declaredItemResources(object)
	if err != nil || len(fields) == 0 {
		return err
	}
	var saved map[string]any
	if item.Fields != nil {
		saved = maps.Clone(item.Fields.Values())
	} else {
		saved = map[string]any{}
	}
	for _, key := range defs.SortedIDs(fields) {
		path := fields[key].path
		if _, exists := itemFieldValue(saved, path); exists {
			actual, ok := numericItemField(saved, path)
			expected, _ := numericItemField(object.Values(), path)
			if !ok || actual.Type() != expected.Type() {
				return fmt.Errorf("invalid item resource %q", key)
			}
			continue
		}
		raw, _ := itemFieldValue(object.Values(), path)
		parent := saved
		for _, part := range path[:len(path)-1] {
			child, ok := parent[part].(map[string]any)
			if parent[part] != nil && !ok {
				return fmt.Errorf("resource default conflicts with %q", part)
			}
			if child == nil {
				child = map[string]any{}
			} else {
				child = maps.Clone(child)
			}
			parent[part] = child
			parent = child
		}
		parent[path[len(path)-1]] = raw
	}
	item.Fields, err = defs.NewRulesetFields(saved)
	return err
}

// Quote only unconditional source decreases whose formulas can be evaluated
// without dice or a chosen target. Unknown/conditional writes remain explicit.
// This is an estimate of consequences, not an additional mechanical cost.
func itemSpendPreviews(action compiledAction, frame *ExpressionFrame, registry EffectiveRegistry, item InventoryItem) []itemSpendView {
	if registry.mechanics == nil {
		return nil
	}
	fields := registry.mechanics.objects[item.ObjectID].resources
	var saved map[string]any
	if item.Fields != nil {
		saved = item.Fields.Values()
	}
	staged := map[string]defs.StatValue{}
	unknown := map[string]bool{}
	var bindings map[string]any
	var locals map[string]*Expression
	var result []itemSpendView
	for _, write := range action.direct.apply {
		path := sourceWritePath(action, write)
		if path == nil {
			continue
		}
		key := rulesource.Path(path)
		field, ok := fields[key]
		if !ok || unknown[key] {
			continue
		}
		before, ok := staged[key]
		if !ok {
			before, ok = numericItemField(saved, path)
		}
		if !ok {
			continue
		}
		if bindings == nil {
			bindings = maps.Clone(frame.Bindings)
			locals = maps.Clone(frame.Locals)
			delete(locals, "roll")
		}
		bindings["value"] = before.Interface()
		eval := &ExpressionFrame{Bindings: bindings, Locals: locals, RNG: previewNoDiceRNG{}}
		if write.when != nil {
			enabled, err := eval.Evaluate(write.when)
			if err != nil {
				unknown[key] = true
				result = append(result, itemSpendView{Name: field.name, Conditional: true})
				continue
			}
			if !enabled.flag {
				continue
			}
		}
		after, err := eval.Evaluate(write.formula)
		if err != nil {
			unknown[key] = true
			result = append(result, itemSpendView{Name: field.name, Conditional: true})
			continue
		}
		value, err := tomlStatValue(after.scalar(), before.Type())
		if err != nil {
			unknown[key] = true
			result = append(result, itemSpendView{Name: field.name, Conditional: true})
			continue
		}
		staged[key] = value
		a, errA := exprScalar(before.Interface())
		b, errB := exprScalar(value.Interface())
		if errA != nil || errB != nil {
			continue
		}
		delta := new(big.Rat).Sub(a.num, b.num)
		if delta.Sign() > 0 {
			result = append(result, itemSpendView{Name: field.name, Amount: delta.RatString()})
		}
	}
	if action.direct.consume {
		result = append(result, itemSpendView{Name: inventoryItemName(registry.Objects, item), Amount: "1"})
	}
	// Conditional/step writes cannot be predicted without choosing their path.
	seen := unknown
	eachItemConsequence(action, func(block actionConsequences, conditional bool) {
		if !conditional {
			return
		}
		for _, write := range block.apply {
			if len(fields) == 0 {
				break
			}
			path := sourceWritePath(action, write)
			if path == nil {
				continue
			}
			key := rulesource.Path(path)
			field, ok := fields[key]
			if !ok || seen[key] {
				continue
			}
			if _, numeric := numericItemField(saved, path); !numeric {
				continue
			}
			seen[key] = true
			result = append(result, itemSpendView{Name: field.name, Conditional: true})
		}
		if block.consume && !seen["\x00consume"] {
			seen["\x00consume"] = true
			result = append(result, itemSpendView{Name: inventoryItemName(registry.Objects, item), Amount: "1", Conditional: true})
		}
	})
	return result
}

func initializeInventoryResources(items []InventoryItem, objects map[string]*defs.RulesetFields) error {
	for i := range items {
		if err := initializeItemResources(&items[i], objects[items[i].ObjectID]); err != nil {
			return fmt.Errorf("inventory %q: %w", items[i].ID, err)
		}
	}
	return nil
}

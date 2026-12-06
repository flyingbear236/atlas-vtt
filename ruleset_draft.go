package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

type rulesetDraftRequest struct {
	BaseRevision *uint64              `json:"baseRevision,omitempty"`
	Edits        map[string]string    `json:"edits,omitempty"`
	Delete       []rulesetDraftEntity `json:"delete,omitempty"`
}

type rulesetDraftPlan struct {
	current bool
	removed map[string]bool
	items   map[ActionInstanceRef]bool
	changes []string
}

func decodeRulesetDraft(raw string) (*rulesetDraftRequest, error) {
	if raw == "" {
		return nil, nil
	}
	if len(raw) > 8*MaxRulesetPackageBytes {
		return nil, fmt.Errorf("черновик рулсета превышает лимит")
	}
	var draft rulesetDraftRequest
	if err := json.Unmarshal([]byte(raw), &draft); err != nil {
		return nil, fmt.Errorf("некорректный черновик рулсета")
	}
	total := 0
	for name, source := range draft.Edits {
		if err := validateRulesetFileName(name); err != nil {
			return nil, err
		}
		total += len(source)
	}
	if len(draft.Edits) > MaxRulesetFiles || total > MaxRulesetPackageBytes || len(draft.Delete) > maxPortableImportIssues*4 {
		return nil, fmt.Errorf("черновик рулсета превышает лимит")
	}
	for _, entity := range draft.Delete {
		if !slices.Contains([]string{"character", "object", "effect", "action", "stat", "preset"}, entity.Kind) ||
			entity.ID == "" || len(entity.ID) > 512 {
			return nil, fmt.Errorf("некорректный блок рулсета")
		}
		if entity.File != "" {
			if err := validateRulesetFileName(entity.File); err != nil {
				return nil, err
			}
		} else if entity.Kind != "character" || draft.BaseRevision == nil {
			return nil, fmt.Errorf("укажите TOML для удаляемого блока")
		}
	}
	return &draft, nil
}

func rulesetDraftOptionsDigest(opts portableImportOptions, draft *rulesetDraftRequest) string {
	digest := portableOptionsDigest(opts)
	if draft == nil {
		return digest
	}
	data, _ := json.Marshal(draft)
	sum := sha256.Sum256(append([]byte(digest), data...))
	return hex.EncodeToString(sum[:])
}

func rulesetDraftEntityIDs(snapshot RulesetSnapshot) map[string]bool {
	ids := map[string]bool{}
	for _, file := range snapshot.Files {
		if file.HasSheet {
			ids["sheet"] = true
		}
		for kind, list := range map[string][]string{
			"stat": file.Stats, "action": file.Actions, "preset": file.Presets, "effect": file.Effects,
			"object": file.Objects, "character": file.Characters,
		} {
			for _, id := range list {
				ids[kind+"."+id] = true
			}
		}
	}
	return ids
}

func prepareRulesetDraft(base *Session, archive *portableImportArchive, draft *rulesetDraftRequest) error {
	plan := &rulesetDraftPlan{current: draft.BaseRevision != nil, removed: map[string]bool{}, items: map[ActionInstanceRef]bool{}}
	archive.Draft = plan
	if plan.current {
		if len(archive.DraftSources) != 0 || len(archive.Media) != 0 || len(archive.Unknown) != 0 || len(archive.Directories) != 0 {
			return fmt.Errorf("для изменения установленного рулсета нужен черновик без импорта")
		}
		original, err := RulesetSnapshotWithSources(base.Ruleset)
		if err != nil {
			return err
		}
		for name := range original.Files {
			source, edited := draft.Edits[name]
			if !edited {
				source, err = RenderRulesetFileTOML(original, name)
				if err != nil {
					return err
				}
			}
			archive.Ruleset[name], archive.DraftSources[name] = source, source
			if edited && !draftContainsDefinitions(source) {
				delete(archive.Ruleset, name)
			}
		}
	}
	for name := range draft.Edits {
		if _, exists := archive.DraftSources[name]; !exists {
			return fmt.Errorf("файл %q отсутствует в черновике", name)
		}
	}
	byFile := map[string]map[string]bool{}
	for _, entity := range draft.Delete {
		if entity.File == "" {
			if _, exists := base.CharacterInstances[entity.ID]; !exists {
				return fmt.Errorf("персонаж %q отсутствует в кампании", entity.ID)
			}
		} else {
			if _, exists := archive.DraftSources[entity.File]; !exists {
				return fmt.Errorf("файл %q отсутствует в черновике", entity.File)
			}
			if byFile[entity.File] == nil {
				byFile[entity.File] = map[string]bool{}
			}
			byFile[entity.File][entity.key()] = true
		}
		plan.removed[entity.key()] = true
	}

	documents := map[string]rulesetDraftSource{}
	entities := map[string]bool{}
	names := sortedDefinitionIDs(archive.Ruleset)
	for _, name := range sortedDefinitionIDs(archive.Characters) {
		if isNestedCharacterSave(archive.Characters[name]) {
			names = append(names, name)
		}
	}
	for _, name := range names {
		source, err := indexRulesetDraftSource(name, archive.DraftSources[name])
		if err != nil {
			if plan.current {
				archive.Diagnostics = append(archive.Diagnostics, portableImportIssue{
					File: name, Message: err.Error(), Location: draftSyntaxLocation([]byte(archive.DraftSources[name]), err),
				})
				delete(archive.Ruleset, name)
			}
			continue
		}
		if targets := byFile[name]; len(targets) != 0 {
			updated, err := source.removeBlocks(targets)
			if err != nil {
				archive.Diagnostics = appendImportIssue(archive.Diagnostics, name, err.Error())
				continue
			}
			if updated != source.text {
				empty := !draftContainsDefinitions(updated)
				parsed := rulesetDraftSource{}
				if !empty {
					parsed, err = indexRulesetDraftSource(name, updated)
				}
				if err == nil {
					for path, entity := range source.entities {
						_, retained := parsed.entities[path]
						if retained == targets[entity.key()] {
							err = fmt.Errorf("не удалось безопасно удалить блок: проверьте %s в TOML", entity.key())
							break
						}
					}
				}
				if err != nil {
					archive.Diagnostics = appendImportIssue(archive.Diagnostics, name, err.Error())
					continue
				}
				plan.changes = append(plan.changes, "Удалены блоки в "+name)
				if empty {
					// A file whose last definition was removed no longer belongs to the ruleset.
					delete(archive.Ruleset, name)
					delete(archive.Characters, name)
					archive.DraftSources[name] = updated
					continue
				}
				source = parsed
			}
		}
		documents[name] = source
		if _, isRules := archive.Ruleset[name]; isRules {
			for _, entity := range source.entities {
				entities[entity.key()] = true
			}
		}
	}
	if len(archive.Diagnostics) == 0 {
		for key := range rulesetDraftEntityIDs(base.Ruleset) {
			if !entities[key] {
				plan.removed[key] = true
			}
		}
	}
	for key := range entities {
		delete(plan.removed, key)
	}
	for _, name := range sortedDefinitionIDs(documents) {
		source := documents[name]
		text, changed, err := source.cleanReferences(plan.removed)
		if err != nil {
			return err
		}
		if changed != 0 {
			plan.changes = append(plan.changes, fmt.Sprintf("%s — убрано ссылок или записей инвентаря: %d", name, changed))
		}
		archive.DraftSources[name] = text
		if _, isCharacter := archive.Characters[name]; isCharacter {
			archive.Characters[name] = []byte(text)
		} else {
			archive.Ruleset[name] = text
		}
	}
	plan.findItemSources(base)
	return nil
}

func draftContainsDefinitions(text string) bool {
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line != "" && !strings.HasPrefix(line, "#") {
			return true
		}
	}
	return false
}

func (plan *rulesetDraftPlan) findItemSources(base *Session) {
	for key := range plan.removed {
		if strings.HasPrefix(key, "object.") {
			for id, instance := range base.CharacterInstances {
				for _, item := range effectiveCharacterConfig(instance, EffectiveRegistry{Presets: base.Ruleset.Registry.Presets}).Inventory {
					if plan.removed["object."+item.ObjectID] {
						plan.items[ActionInstanceRef{CharacterID: id, ItemID: item.ID}] = true
					}
				}
			}
			break
		}
	}
	if count := len(plan.items); count != 0 {
		plan.changes = append(plan.changes, fmt.Sprintf("Будут удалены экземпляры предметов из инвентарей: %d", count))
	}
	timed := 0
	for _, instance := range base.CharacterInstances {
		for _, effect := range instance.TimedEffects {
			if plan.removed["effect."+effect.EffectID] || plan.items[effect.Source] {
				timed++
			}
		}
	}
	if timed != 0 {
		plan.changes = append(plan.changes, fmt.Sprintf("Будут сняты временные эффекты: %d", timed))
	}
}

func draftSourcesForIssues(archive portableImportArchive, issues []portableImportIssue) map[string]string {
	if archive.Draft == nil {
		return nil
	}
	out := map[string]string{}
	total := 0
	add := func(name string) {
		source, exists := archive.DraftSources[name]
		if _, included := out[name]; exists && !included && total+len(source) <= MaxRulesetPackageBytes {
			out[name], total = source, total+len(source)
		}
	}
	for _, issue := range issues {
		add(issue.File)
	}
	if len(out) == 0 {
		for _, name := range sortedDefinitionIDs(archive.Ruleset) {
			add(name)
		}
	}
	return out
}

func (plan *rulesetDraftPlan) cleanCharacter(instance CharacterInstance) CharacterInstance {
	if plan == nil || len(plan.removed) == 0 {
		return instance
	}
	removedEffect := func(id string) bool { return plan.removed["effect."+id] }
	removedAction := func(id string) bool { return plan.removed["action."+id] }
	removedItem := func(item InventoryItem) bool { return plan.removed["object."+item.ObjectID] }
	if slices.ContainsFunc(instance.Inventory, removedItem) {
		instance.Inventory = slices.DeleteFunc(slices.Clone(instance.Inventory), removedItem)
	}
	if slices.ContainsFunc(instance.EffectIDs, removedEffect) {
		instance.EffectIDs = slices.DeleteFunc(slices.Clone(instance.EffectIDs), removedEffect)
	}
	if instance.Materialized != nil && slices.ContainsFunc(instance.Materialized.ActionIDs, removedAction) {
		mechanics := *instance.Materialized
		mechanics.ActionIDs = slices.DeleteFunc(slices.Clone(mechanics.ActionIDs), removedAction)
		instance.Materialized = &mechanics
	}
	obsolete := func(effect TimedEffect) bool { return removedEffect(effect.EffectID) || plan.items[effect.Source] }
	if slices.ContainsFunc(instance.TimedEffects, obsolete) {
		instance.TimedEffects = slices.DeleteFunc(slices.Clone(instance.TimedEffects), obsolete)
	}
	return instance
}

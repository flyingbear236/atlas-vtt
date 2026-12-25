package server

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"path"
	"reflect"
	"slices"
	"sort"
	"strings"

	"github.com/pelletier/go-toml/v2"

	defs "planar/internal/definition"
	"planar/internal/library"
	"planar/internal/rulesource"
	"planar/internal/tomledit"
)

// CharacterTOMLSource retains the user's original text for future source-preserving exports.
// It is independent of the game state; only persistent characters are transferable.
type CharacterTOMLSource struct {
	FileName string `json:"fileName"`
	Source   string `json:"source"`
	AutoName bool   `json:"autoName,omitempty"`
}

type characterTOMLDocument struct {
	SchemaVersion int               `toml:"schema_version"`
	Character     characterTOMLBody `toml:"character"`
}

type characterTOMLBody struct {
	AutoAppearance     string           `toml:"auto_appearance_record,omitempty"`
	UseAppearance      bool             `toml:"use_appearance,omitempty"`
	Generation         string           `toml:"generation_record,omitempty"`
	Appearance         string           `toml:"appearance_record,omitempty"`
	TimedEffects       []TimedEffect    `toml:"timed_effects,omitempty"`
	ID                 string           `toml:"id"`
	Name               string           `toml:"name"`
	PresetID           string           `toml:"preset_id,omitempty"`
	Persistent         bool             `toml:"persistent"`
	Materialized       bool             `toml:"materialized"`
	Artwork            string           `toml:"artwork,omitempty"`
	Portrait           string           `toml:"portrait,omitempty"`
	PortraitText       string           `toml:"portrait_text,omitempty"`
	ArtworkMode        string           `toml:"artwork_mode,omitempty"` // "placeholder" is distinct from inheritance.
	Actions            []string         `toml:"actions,omitempty"`
	Hotkeys            map[string]any   `toml:"hotkeys,omitempty"`
	Stats              map[string]any   `toml:"stats,omitempty"`
	ResourceInitial    map[string]any   `toml:"resource_initial,omitempty"`
	ResourceCurrent    map[string]any   `toml:"resource_current,omitempty"`
	StatFieldOverrides map[string]int64 `toml:"stat_field_overrides,omitempty"`
	InheritInventory   bool             `toml:"inherit_inventory,omitempty"`
	InheritEffects     bool             `toml:"inherit_effects,omitempty"`
	InheritFields      bool             `toml:"inherit_fields,omitempty"`
	Inventory          []any            `toml:"inventory,omitempty"`
	EffectIDs          []string         `toml:"effect_ids,omitempty"`
	V04                *map[string]any  `toml:"ruleset_v04,omitempty"`
}

// CharacterTOMLFileName is stable and safe even for Unicode or path-like IDs.
// A hash avoids case-insensitive filename collisions on Windows.
func CharacterTOMLFileName(characterID string) string {
	hash := sha256.Sum256([]byte(characterID))
	return "characters/" + hex.EncodeToString(hash[:12]) + ".toml"
}

func PortableCharacterIDs(instances map[string]CharacterInstance) []string {
	ids := make([]string, 0)
	for id, instance := range instances {
		if instance.Persistent {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	return ids
}

func characterTOMLValues(values map[string]defs.StatValue) map[string]any {
	if len(values) == 0 {
		return nil
	}
	result := make(map[string]any, len(values))
	for id, v := range values {
		result[id] = v.Interface()
	}
	return result
}

func characterTOMLPath(instance CharacterInstance, media map[string]string) (string, string, error) {
	if instance.ArtworkPath != "" {
		if err := validateRulesetMediaPath(instance.ArtworkPath); err != nil {
			return "", "", err
		}
		return instance.ArtworkPath, "", nil
	}
	if instance.AvatarAssetID == nil {
		return "", "", nil
	}
	if *instance.AvatarAssetID == "" {
		return "", "placeholder", nil
	}
	paths := make([]string, 0)
	for name, asset := range media {
		if asset == *instance.AvatarAssetID {
			paths = append(paths, name)
		}
	}
	if len(paths) > 0 {
		sort.Strings(paths)
		return paths[0], "", nil
	}
	// Generated mapping is resolved when the export snapshot is assembled in stage 3.
	return "character-artwork-" + *instance.AvatarAssetID + ".png", "", nil
}

func buildCharacterTOMLDocument(instance CharacterInstance, media map[string]string, registry EffectiveRegistry) (characterTOMLDocument, error) {
	if !instance.Persistent {
		return characterTOMLDocument{}, fmt.Errorf("character %q is not persistent", instance.ID)
	}
	if err := ValidateCharacterInstance(instance, registry); err != nil {
		return characterTOMLDocument{}, err
	}
	artwork, mode, err := characterTOMLPath(instance, media)
	if err != nil {
		return characterTOMLDocument{}, err
	}
	portrait := instance.PortraitPath
	if instance.PortraitAssetID != "" {
		portrait, _, err = characterTOMLPath(CharacterInstance{AvatarAssetID: &instance.PortraitAssetID}, media)
		if err != nil {
			return characterTOMLDocument{}, err
		}
	}
	body := characterTOMLBody{TimedEffects: instance.TimedEffects, Portrait: portrait, PortraitText: instance.PortraitText, ID: instance.ID, Name: instance.Name, PresetID: instance.PresetID, Persistent: true,
		Materialized: instance.Materialized != nil, Artwork: artwork, ArtworkMode: mode,
		Hotkeys:          hotkeysTOML(instance.Hotkeys, false),
		InheritInventory: instance.InheritInventory, InheritEffects: instance.InheritEffects, InheritFields: instance.InheritFields, ResourceCurrent: characterTOMLValues(instance.ResourceCurrent), StatFieldOverrides: maps.Clone(instance.StatFieldOverrides), Inventory: inventoryTOML(instance.Inventory), EffectIDs: instance.EffectIDs}
	body.UseAppearance = instance.UseAppearance
	if instance.AutoAppearance != nil {
		data, err := json.Marshal(instance.AutoAppearance)
		if err != nil {
			return characterTOMLDocument{}, err
		}
		body.AutoAppearance = string(data)
	}
	if instance.Generation != nil {
		data, err := json.Marshal(instance.Generation)
		if err != nil {
			return characterTOMLDocument{}, err
		}
		body.Generation = string(data)
	}
	if instance.Appearance != nil {
		saved := instance.Appearance
		if instance.OriginalAppearance != nil {
			saved = instance.OriginalAppearance
		}
		data, err := json.Marshal(saved)
		if err != nil {
			return characterTOMLDocument{}, err
		}
		body.Appearance = string(data)
	}
	if instance.V04 != nil {
		values := instance.V04.Values()
		body.V04 = &values
	}
	if instance.Materialized != nil {
		body.Stats = characterTOMLValues(instance.Materialized.Stats)
		body.ResourceInitial = characterTOMLValues(instance.Materialized.ResourceInitial)
		body.Actions = append([]string(nil), instance.Materialized.ActionIDs...)
	}
	return characterTOMLDocument{SchemaVersion: 1, Character: body}, nil
}

// EncodeCharacterTOML is intentionally pure: writing a character's current HP does
// not rewrite the originating TOML or mutate the session at runtime.
func EncodeCharacterTOML(instance CharacterInstance, media map[string]string, registry EffectiveRegistry) ([]byte, error) {
	if instance.Generation == nil && instance.Appearance == nil && instance.Persistent && len(instance.TimedEffects) == 0 && canEncodeNestedCharacter(instance, registry) {
		if err := ValidateCharacterInstance(instance, registry); err != nil {
			return nil, err
		}
		return encodeNestedCharacter(instance)
	}
	doc, err := buildCharacterTOMLDocument(instance, media, registry)
	if err != nil {
		return nil, err
	}
	return toml.Marshal(doc)
}

// DecodeCharacterTOML strictly parses an instance without importing it into a session.
// Missing artwork paths are allowed; resolution falls back to a placeholder.
func DecodeCharacterTOML(data []byte, media map[string]string, registry EffectiveRegistry) (CharacterInstance, error) {
	if len(data) > defs.MaxDefinitionDocumentBytes {
		return CharacterInstance{}, fmt.Errorf("character TOML exceeds size limit")
	}
	var root map[string]any
	if err := toml.Unmarshal(data, &root); err != nil {
		return CharacterInstance{}, err
	}
	if !rulesource.IsSavedCharacterTOML(root) && root["character"] != nil && root["schema_version"] == nil {
		id, fields, err := nestedCharacterDocument(data, root)
		if err != nil {
			return CharacterInstance{}, err
		}
		return decodeNestedCharacter(id, fields, registry)
	}
	var doc characterTOMLDocument
	if err := toml.NewDecoder(bytes.NewReader(data)).DisallowUnknownFields().Decode(&doc); err != nil {
		return CharacterInstance{}, err
	}
	if doc.SchemaVersion != 1 {
		return CharacterInstance{}, fmt.Errorf("unsupported character schema_version %d", doc.SchemaVersion)
	}
	b := doc.Character
	if !b.Persistent {
		return CharacterInstance{}, fmt.Errorf("character TOML requires persistent = true")
	}
	if b.ArtworkMode != "" && b.ArtworkMode != "placeholder" {
		return CharacterInstance{}, fmt.Errorf("unknown artwork_mode %q", b.ArtworkMode)
	}
	if b.ArtworkMode == "placeholder" && b.Artwork != "" {
		return CharacterInstance{}, fmt.Errorf("placeholder cannot specify artwork")
	}
	if b.Artwork != "" {
		if err := validateRulesetMediaPath(b.Artwork); err != nil {
			return CharacterInstance{}, err
		}
	}
	if !b.Materialized && (len(b.Stats) > 0 || len(b.ResourceInitial) > 0 || len(b.Actions) > 0) {
		return CharacterInstance{}, fmt.Errorf("inherited character cannot define materialized mechanics")
	}
	instance := CharacterInstance{TimedEffects: b.TimedEffects, ID: b.ID, Name: b.Name, PresetID: b.PresetID, Persistent: true, ArtworkPath: b.Artwork, PortraitPath: b.Portrait, PortraitText: b.PortraitText}
	record, err := decodeAppearance(b.Appearance)
	if err != nil {
		return CharacterInstance{}, err
	}
	instance.Appearance = record
	instance.UseAppearance = b.UseAppearance
	if instance.AutoAppearance, err = decodeAppearance(b.AutoAppearance); err != nil {
		return CharacterInstance{}, err
	}
	if b.Generation != "" {
		if err := json.Unmarshal([]byte(b.Generation), &instance.Generation); err != nil {
			return CharacterInstance{}, err
		}
	}
	if b.ArtworkMode == "placeholder" {
		empty := ""
		instance.AvatarAssetID = &empty
	}
	if b.Materialized {
		stats, err := decodeCharacterTOMLStats(b.Stats, registry, false)
		if err != nil {
			return CharacterInstance{}, err
		}
		initial, err := decodeCharacterTOMLStats(b.ResourceInitial, registry, true)
		if err != nil {
			return CharacterInstance{}, err
		}
		instance.Materialized = &CharacterMechanicalState{Stats: stats, ResourceInitial: initial, ActionIDs: append([]string(nil), b.Actions...)}
	}
	current, err := decodeCharacterTOMLStats(b.ResourceCurrent, registry, true)
	if err != nil {
		return CharacterInstance{}, err
	}
	instance.ResourceCurrent = current
	instance.StatFieldOverrides = maps.Clone(b.StatFieldOverrides)
	instance.Inventory, err = decodeInventory(b.Inventory)
	if err != nil {
		return CharacterInstance{}, err
	}
	instance.EffectIDs = b.EffectIDs
	instance.Hotkeys, err = decodeHotkeys(b.Hotkeys, false)
	if err != nil {
		return CharacterInstance{}, err
	}
	instance.InheritInventory, instance.InheritEffects, instance.InheritFields = b.InheritInventory, b.InheritEffects, b.InheritFields
	if b.V04 != nil {
		instance.V04, err = defs.NewRulesetFields(*b.V04)
		if err != nil {
			return CharacterInstance{}, err
		}
	}
	return validateDecodedCharacter(instance, registry)
}

func validateDecodedCharacter(instance CharacterInstance, registry EffectiveRegistry) (CharacterInstance, error) {
	if err := ValidateCharacterInstance(instance, registry); err != nil {
		return CharacterInstance{}, err
	}
	if registry.statPlan != nil {
		if _, err := characterStatsForRegistry(instance, registry); err != nil {
			return CharacterInstance{}, err
		}
	}
	return instance, nil
}

func decodeCharacterTOMLStats(raw map[string]any, registry EffectiveRegistry, resource bool) (map[string]defs.StatValue, error) {
	result := make(map[string]defs.StatValue, len(raw))
	for id, v := range raw {
		def, ok := registry.Stats[id]
		if !ok {
			return nil, fmt.Errorf("unknown stat %q", id)
		}
		if def.IsResource() != resource {
			return nil, fmt.Errorf("stat %q has wrong resource kind", id)
		}
		expected := def.Type
		if expected == "" && def.V04 != nil {
			expected = rulesetStatType(v)
		}
		value, err := tomlStatValue(v, expected)
		if err != nil {
			return nil, fmt.Errorf("stat %q: %w", id, err)
		}
		if err := defs.ValidateStatValueForDefinition(def, value); err != nil {
			return nil, err
		}
		result[id] = value
	}
	return result, nil
}

// CurrentCharacterTOML preserves imported character source, if available. It is
// called only when the user requests content or export; no background rewriting.
func CurrentCharacterTOML(session *Session, id string) ([]byte, error) {
	instance, ok := session.CharacterInstances[id]
	if !ok {
		return nil, fmt.Errorf("unknown character %q", id)
	}
	registry, err := MergeDefinitionRegistries(sessionRegistries(session))
	if err != nil {
		return nil, err
	}
	canonical, err := EncodeCharacterTOML(instance, session.Ruleset.Media, registry)
	if err != nil {
		return nil, err
	}
	origin, ok := session.CharacterSources[id]
	if !ok || origin.Source == "" {
		return canonical, nil
	}
	if instance.Generation != nil || strings.Contains(origin.Source, "generation_record") || instance.Appearance != nil || instance.InheritInventory || instance.InheritEffects || instance.InheritFields || instance.V04 != nil || len(instance.Inventory) > 0 || len(instance.EffectIDs) > 0 || len(instance.TimedEffects) > 0 || strings.Contains(origin.Source, "timed_effects") || strings.Contains(origin.Source, "inventory") || strings.Contains(origin.Source, "effect_ids") || strings.Contains(origin.Source, "ruleset_v04") || strings.Contains(origin.Source, "stat_field_overrides") || strings.Contains(origin.Source, "inherit_") {
		source := []byte(origin.Source)
		matches := func(data []byte) bool {
			original, err := DecodeCharacterTOML(data, session.Ruleset.Media, registry)
			if err != nil {
				return false
			}
			normalized, err := EncodeCharacterTOML(original, session.Ruleset.Media, registry)
			return err == nil && bytes.Equal(normalized, canonical)
		}
		if matches(source) {
			return source, nil
		}
		if isNestedCharacterSave(source) && isNestedCharacterSave(canonical) {
			if edited := rewriteNestedEquipment(source, instance); edited != nil && matches(edited) {
				return edited, nil
			}
		}
		return canonical, nil
	}
	var original characterTOMLDocument
	if err := toml.NewDecoder(strings.NewReader(origin.Source)).DisallowUnknownFields().Decode(&original); err != nil {
		return nil, fmt.Errorf("character %q original TOML: %w", id, err)
	}
	wanted, err := buildCharacterTOMLDocument(instance, session.Ruleset.Media, registry)
	if err != nil {
		return nil, err
	}
	if sameCharacterDocument(original, wanted) {
		return []byte(origin.Source), nil
	}
	// Reuse the stage-1 token-level source-preserving editor, not a TOML reformatter.
	originalTables, err := tomledit.Tables(origin.Source)
	if err != nil {
		return nil, err
	}
	wantedTables, err := tomledit.Tables(string(canonical))
	if err != nil {
		return nil, err
	}
	desired := make(map[string]tomledit.Table, len(wantedTables))
	order := make([]string, 0, len(wantedTables))
	for _, table := range wantedTables {
		desired[table.Key] = table
		order = append(order, table.Key)
	}
	var result strings.Builder
	seen := map[string]bool{}
	for _, table := range originalTables {
		next, exists := desired[table.Key]
		if !exists { // Preserve comments outside removed tables.
			for _, line := range table.Lines {
				if strings.TrimSpace(line) == "" || strings.HasPrefix(strings.TrimSpace(line), "#") {
					result.WriteString(line)
				}
			}
			continue
		}
		seen[table.Key] = true
		updated, err := tomledit.RewriteTable(table, next)
		if err != nil {
			return nil, fmt.Errorf("character %q table %q: %w", id, table.Key, err)
		}
		result.WriteString(updated)
	}
	for _, key := range order {
		if !seen[key] {
			result.WriteString("\n")
			result.WriteString(strings.Join(desired[key].Lines, ""))
		}
	}
	updated := []byte(result.String())
	var parsed characterTOMLDocument
	if err := toml.NewDecoder(bytes.NewReader(updated)).DisallowUnknownFields().Decode(&parsed); err != nil {
		return nil, fmt.Errorf("character %q edited TOML: %w", id, err)
	}
	if !sameCharacterDocument(parsed, wanted) {
		return nil, fmt.Errorf("character %q source-preserving edit changed semantics", id)
	}
	if _, err := DecodeCharacterTOML(updated, session.Ruleset.Media, registry); err != nil {
		return nil, err
	}
	return updated, nil
}

func sameCharacterDocument(left, right characterTOMLDocument) bool {
	a, b := left.Character, right.Character
	return left.SchemaVersion == right.SchemaVersion && a.ID == b.ID && a.Name == b.Name && a.PresetID == b.PresetID &&
		a.AutoAppearance == b.AutoAppearance && a.UseAppearance == b.UseAppearance && a.Generation == b.Generation && a.Appearance == b.Appearance && a.Persistent == b.Persistent && a.Materialized == b.Materialized && a.InheritInventory == b.InheritInventory && a.InheritEffects == b.InheritEffects && a.InheritFields == b.InheritFields && a.Artwork == b.Artwork && a.ArtworkMode == b.ArtworkMode && a.Portrait == b.Portrait && a.PortraitText == b.PortraitText &&
		slices.Equal(a.Actions, b.Actions) && equalCharacterTOMLMap(a.Hotkeys, b.Hotkeys) && equalCharacterTOMLMap(a.Stats, b.Stats) && equalCharacterTOMLMap(a.ResourceInitial, b.ResourceInitial) && equalCharacterTOMLMap(a.ResourceCurrent, b.ResourceCurrent)
}

func equalCharacterTOMLMap(a, b map[string]any) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if !reflect.DeepEqual(v, b[k]) {
			return false
		}
	}
	return true
}

// CharacterSourceFileName reuses imported names and otherwise generates a safe path.
func CharacterSourceFileName(session *Session, id string) string {
	if source, ok := session.CharacterSources[id]; ok && source.FileName != "" {
		return source.FileName
	}
	return CharacterTOMLFileName(id)
}

func validateCharacterSourceFileName(name string) error {
	if err := library.ValidateFilePath(name); err != nil {
		return err
	}
	if !strings.EqualFold(path.Ext(name), ".toml") {
		return fmt.Errorf("invalid character TOML filename %q", name)
	}
	return nil
}

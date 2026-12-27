package server

import (
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"

	defs "planar/internal/definition"
	"planar/internal/dice"
)

type RollSpec struct {
	ID            string  `json:"id"`
	Name          string  `json:"name"`
	Count         int     `json:"count"`
	Sides         int     `json:"sides"`
	ModifierStat  string  `json:"modifierStat,omitempty"`
	ModifierFixed float64 `json:"modifierFixed,omitempty"`
}

type ActionDefinition struct {
	ID          string              `json:"id"`
	Name        string              `json:"name"`
	ShortName   string              `json:"shortName,omitempty"`
	Description string              `json:"description,omitempty"`
	Group       string              `json:"group,omitempty"`
	Tags        []string            `json:"tags,omitempty"`
	PrimaryTag  string              `json:"primaryTag,omitempty"` // Resolved for the character sheet.
	Rolls       []RollSpec          `json:"rolls,omitempty"`
	V04         *defs.RulesetFields `json:"v04,omitempty"`
}

type CharacterPresetDefinition struct {
	ID                 string                    `json:"id"`
	Name               string                    `json:"name"`
	Kind               string                    `json:"kind,omitempty"`
	AvatarAssetID      string                    `json:"avatarAssetId,omitempty"`
	Artwork            string                    `json:"artwork,omitempty"`
	Stats              map[string]defs.StatValue `json:"stats,omitempty"`
	ActionIDs          []string                  `json:"actionIds,omitempty"`
	Hotkeys            characterHotkeys          `json:"hotkeys,omitempty"`
	Inventory          []InventoryItem           `json:"inventory,omitempty"`
	EffectIDs          []string                  `json:"effectIds,omitempty"`
	V04                *defs.RulesetFields       `json:"v04,omitempty"`
	Source             *defs.RulesetFields       `json:"source,omitempty"` // original modern preset declaration
	StatFieldOverrides map[string]int64          `json:"statFieldOverrides,omitempty"`
}

// CharacterMechanicalState is a complete, independent mechanical snapshot.
// Resource current values stay on CharacterInstance and are intentionally not
// part of materialization.
type CharacterMechanicalState struct {
	Stats           map[string]defs.StatValue `json:"stats,omitempty"`
	ResourceInitial map[string]defs.StatValue `json:"resourceInitial,omitempty"`
	ActionIDs       []string                  `json:"actionIds,omitempty"`
}

type CharacterInstance struct {
	// Per-source owner preferences are independent of preset mechanics.
	ReactionPolicies map[string]reactionPreference `json:"reactionPolicies,omitempty"`

	BrushName          string                    `json:"brushName,omitempty"`
	AutoAppearance     *appearanceRecord         `json:"autoAppearance,omitempty"`
	UseAppearance      bool                      `json:"useAppearance,omitempty"`
	Generation         *GenerationRecord         `json:"generation,omitempty"`
	OriginalAppearance *appearanceRecord         `json:"originalAppearance,omitempty"`
	Appearance         *appearanceRecord         `json:"appearance,omitempty"`
	CopySource         string                    `json:"copySource,omitempty"`
	LocalBlocks        uint8                     `json:"localBlocks,omitempty"`
	CollectionRoot     bool                      `json:"collectionRoot,omitempty"`
	PlacementMode      string                    `json:"placementMode,omitempty"`
	TimedEffects       []TimedEffect             `json:"timedEffects,omitempty"`
	ID                 string                    `json:"id"`
	PresetID           string                    `json:"presetId,omitempty"`
	Hotkeys            characterHotkeys          `json:"hotkeys,omitempty"`
	Name               string                    `json:"name"`
	AvatarAssetID      *string                   `json:"avatarAssetId,omitempty"`
	ArtworkPath        string                    `json:"artworkPath,omitempty"`
	PortraitAssetID    string                    `json:"portraitAssetId,omitempty"`
	PortraitPath       string                    `json:"portraitPath,omitempty"` // portable media reference; independent of the token avatar
	PortraitText       string                    `json:"portraitText,omitempty"`
	Materialized       *CharacterMechanicalState `json:"materialized,omitempty"`
	ResourceCurrent    map[string]defs.StatValue `json:"resourceCurrent,omitempty"`
	StatFieldOverrides map[string]int64          `json:"statFieldOverrides,omitempty"` // per-character v0.4 literal fields
	InheritInventory   bool                      `json:"inheritInventory,omitempty"`
	InheritEffects     bool                      `json:"inheritEffects,omitempty"`
	InheritFields      bool                      `json:"inheritFields,omitempty"`
	Inventory          []InventoryItem           `json:"inventory,omitempty"`
	EffectIDs          []string                  `json:"effectIds,omitempty"`
	V04                *defs.RulesetFields       `json:"v04,omitempty"` // custom fields of a v0.4 instance
	Persistent         bool                      `json:"persistent,omitempty"`
	UnplacedOwnerIDs   []string                  `json:"unplacedOwnerIds,omitempty"`
}

type RulesetRegistry struct {
	appearance *appearanceCatalog
	statPlan   *statPlan
	mechanics  *rulesetMechanics
	Stats      map[string]defs.StatDefinition       `json:"stats,omitempty"`
	Actions    map[string]ActionDefinition          `json:"actions,omitempty"`
	Presets    map[string]CharacterPresetDefinition `json:"presets,omitempty"`
	Effects    map[string]*defs.RulesetFields       `json:"effects,omitempty"`
	Objects    map[string]*defs.RulesetFields       `json:"objects,omitempty"`
}

type CampaignRegistry struct {
	Stats   map[string]defs.StatDefinition       `json:"stats,omitempty"`
	Actions map[string]ActionDefinition          `json:"actions,omitempty"`
	Presets map[string]CharacterPresetDefinition `json:"presets,omitempty"`
}

type DefinitionRegistries struct {
	Ruleset  RulesetRegistry
	Campaign CampaignRegistry
}

type EffectiveRegistry struct {
	appearance *appearanceCatalog
	statPlan   *statPlan
	mechanics  *rulesetMechanics
	Stats      map[string]defs.StatDefinition       `json:"stats"`
	Actions    map[string]ActionDefinition          `json:"actions"`
	Presets    map[string]CharacterPresetDefinition `json:"presets"`
	Effects    map[string]*defs.RulesetFields       `json:"effects,omitempty"`
	Objects    map[string]*defs.RulesetFields       `json:"objects,omitempty"`
}

type EffectiveResource struct {
	Current defs.StatValue `json:"current"`
	Initial defs.StatValue `json:"initial"`
}

type EffectiveCharacter struct {
	Description   string                       `json:"description,omitempty"`
	StatValues    map[string]any               `json:"statValues,omitempty"` // effective v0.4 expression addresses
	ID            string                       `json:"id"`
	PresetID      string                       `json:"presetId,omitempty"`
	Name          string                       `json:"name"`
	AvatarAssetID string                       `json:"avatarAssetId,omitempty"`
	HasAvatar     bool                         `json:"hasAvatar"`
	Artwork       ArtworkResolution            `json:"artwork"`
	Stats         map[string]defs.StatValue    `json:"stats"`
	Resources     map[string]EffectiveResource `json:"resources"`
	ActionIDs     []string                     `json:"actionIds"`
	ActionSources []ActionSource               `json:"actionSources,omitempty"`
	activeEffects *ActiveEffects
	Persistent    bool `json:"persistent"`
}

func NewCharacterInstance(instanceID string, preset *CharacterPresetDefinition) CharacterInstance {
	instance := characterBase(instanceID, preset)
	instance.Appearance = (EffectiveRegistry{}).presetAppearance(preset, id())
	return instance
}

func (r EffectiveRegistry) newCharacterInstance(instanceID string, preset *CharacterPresetDefinition) (CharacterInstance, error) {
	return r.generateCharacter(instanceID, preset, GenerationOverrides{}, id())
}

func characterBase(instanceID string, preset *CharacterPresetDefinition) CharacterInstance {
	instance := CharacterInstance{ID: instanceID, Name: defs.DefaultCharacterName}
	if preset != nil {
		instance.PresetID = preset.ID
		instance.InheritInventory = true
		instance.InheritEffects = true
		instance.InheritFields = true
		instance.Name = preset.Name
	} else {
		instance.Materialized = &CharacterMechanicalState{Stats: map[string]defs.StatValue{}, ResourceInitial: map[string]defs.StatValue{}}
	}
	return instance
}

func MergeDefinitionRegistries(registries DefinitionRegistries) (EffectiveRegistry, error) {
	merged := EffectiveRegistry{
		appearance: registries.Ruleset.appearance,
		statPlan:   registries.Ruleset.statPlan,
		mechanics:  registries.Ruleset.mechanics,
		Stats:      make(map[string]defs.StatDefinition, len(registries.Ruleset.Stats)+len(registries.Campaign.Stats)),
		Actions:    make(map[string]ActionDefinition, len(registries.Ruleset.Actions)+len(registries.Campaign.Actions)),
		Presets:    make(map[string]CharacterPresetDefinition, len(registries.Ruleset.Presets)+len(registries.Campaign.Presets)),
		Effects:    maps.Clone(registries.Ruleset.Effects),
		Objects:    maps.Clone(registries.Ruleset.Objects),
	}
	for id, definition := range registries.Ruleset.Stats {
		if definition.Type == "" && merged.statPlan != nil {
			definition.Type = merged.statPlan.types[id]
		}
		merged.Stats[id] = defs.CloneStatDefinition(definition)
	}
	for id, definition := range registries.Ruleset.Actions {
		merged.Actions[id] = cloneActionDefinition(definition)
	}
	for id, definition := range registries.Ruleset.Presets {
		merged.Presets[id] = clonePresetDefinition(definition)
	}
	for id, definition := range registries.Campaign.Stats {
		if _, exists := merged.Stats[id]; exists {
			return EffectiveRegistry{}, fmt.Errorf("duplicate stat %q across definition registries", id)
		}
		merged.Stats[id] = defs.CloneStatDefinition(definition)
	}
	for id, definition := range registries.Campaign.Actions {
		if _, exists := merged.Actions[id]; exists {
			return EffectiveRegistry{}, fmt.Errorf("duplicate action %q across definition registries", id)
		}
		merged.Actions[id] = cloneActionDefinition(definition)
	}
	for id, definition := range registries.Campaign.Presets {
		if _, exists := merged.Presets[id]; exists {
			return EffectiveRegistry{}, fmt.Errorf("duplicate preset %q across definition registries", id)
		}
		merged.Presets[id] = clonePresetDefinition(definition)
	}
	if err := ValidateEffectiveRegistry(merged); err != nil {
		return EffectiveRegistry{}, err
	}
	return merged, nil
}

// WithInferredStatDefinitions returns an independent campaign registry with
// definitions for unknown values. Existing definitions are never changed, and
// any conflict returns the original registry untouched.
func WithInferredStatDefinitions(registries DefinitionRegistries, values map[string]defs.StatValue) (CampaignRegistry, error) {
	result := cloneCampaignRegistry(registries.Campaign)
	for id, value := range values {
		if err := defs.ValidateStatValue(value); err != nil {
			return CampaignRegistry{}, fmt.Errorf("stat %q: %w", id, err)
		}
		existing, ok := result.Stats[id]
		if !ok {
			existing, ok = registries.Ruleset.Stats[id]
		}
		if ok {
			if existing.Type != value.Type() {
				return CampaignRegistry{}, fmt.Errorf("stat %q requires %q, got %q", id, existing.Type, value.Type())
			}
			continue
		}
		if err := defs.ValidateID(id); err != nil {
			return CampaignRegistry{}, fmt.Errorf("stat id: %w", err)
		}
		if len(result.Stats) >= defs.MaxStatsPerRegistry {
			return CampaignRegistry{}, errors.New("campaign stat registry exceeds domain limit")
		}
		result.Stats[id] = defs.StatDefinition{ID: id, Name: id, Type: value.Type()}
	}
	candidate := registries
	candidate.Campaign = result
	if _, err := MergeDefinitionRegistries(candidate); err != nil {
		return CampaignRegistry{}, err
	}
	return result, nil
}

func (r EffectiveRegistry) LookupStat(id string) (defs.StatDefinition, bool) {
	definition, ok := r.Stats[id]
	return defs.CloneStatDefinition(definition), ok
}

func (r EffectiveRegistry) LookupAction(id string) (ActionDefinition, bool) {
	definition, ok := r.Actions[id]
	return cloneActionDefinition(definition), ok
}

func (r EffectiveRegistry) LookupPreset(id string) (CharacterPresetDefinition, bool) {
	definition, ok := r.Presets[id]
	return clonePresetDefinition(definition), ok
}

// MaterializeCharacter freezes every effective mechanical field at once.
// The preset ID is preserved as provenance; name, artwork and resource current
// stay independent.
func MaterializeCharacter(instance CharacterInstance, preset *CharacterPresetDefinition, registry EffectiveRegistry) CharacterInstance {
	result := cloneCharacterInstance(instance)
	if result.Materialized != nil {
		return result
	}
	snapshot := &CharacterMechanicalState{Stats: map[string]defs.StatValue{}, ResourceInitial: map[string]defs.StatValue{}}
	if preset != nil {
		for statID, value := range preset.Stats {
			if definition, ok := registry.Stats[statID]; ok && definition.IsResource() {
				snapshot.ResourceInitial[statID] = value
			} else {
				snapshot.Stats[statID] = value
			}
		}
		snapshot.ActionIDs = appendUnique(nil, preset.ActionIDs...)
		// Old saves may already have per-character literal overrides. Preserve them.
		overrides := maps.Clone(preset.StatFieldOverrides)
		if overrides == nil && len(result.StatFieldOverrides) != 0 {
			overrides = map[string]int64{}
		}
		maps.Copy(overrides, result.StatFieldOverrides)
		result.StatFieldOverrides = overrides
	}
	result.Materialized = snapshot
	return result
}

func characterSourceState(instance CharacterInstance, preset *CharacterPresetDefinition, registry EffectiveRegistry) EffectiveCharacter {
	effective := EffectiveCharacter{
		ID: instance.ID, PresetID: instance.PresetID, Name: instance.Name, Description: characterDescription(effectiveCharacterConfig(instance, registry)),
		Stats: map[string]defs.StatValue{}, Resources: map[string]EffectiveResource{}, Persistent: instance.Persistent,
	}
	resourceInitial := map[string]defs.StatValue{}
	if instance.Materialized != nil {
		effective.Stats = defs.CloneStatValues(instance.Materialized.Stats)
		resourceInitial = defs.CloneStatValues(instance.Materialized.ResourceInitial)
		effective.ActionIDs = append([]string(nil), instance.Materialized.ActionIDs...)
	} else if preset != nil {
		for statID, value := range preset.Stats {
			if definition, ok := registry.Stats[statID]; ok && definition.IsResource() {
				resourceInitial[statID] = value
			} else {
				effective.Stats[statID] = value
			}
		}
		effective.ActionIDs = appendUnique(nil, preset.ActionIDs...)
	}
	for statID, initial := range resourceInitial {
		current := initial
		if explicit, exists := instance.ResourceCurrent[statID]; exists {
			current = explicit
		}
		effective.Resources[statID] = EffectiveResource{Current: current, Initial: initial}
	}
	// Legacy asset IDs can be presented without a session; ruleset logical
	// artwork is resolved against committed media by the session caller.
	if preset != nil && preset.AvatarAssetID != "" {
		effective.AvatarAssetID = preset.AvatarAssetID
		effective.HasAvatar = true
	}
	if instance.AvatarAssetID != nil {
		effective.AvatarAssetID = *instance.AvatarAssetID
		effective.HasAvatar = *instance.AvatarAssetID != ""
	}
	return effective
}

func WithStatOverride(instance CharacterInstance, id string, value defs.StatValue) CharacterInstance {
	result := cloneCharacterInstance(instance)
	if result.Materialized == nil {
		panic("WithStatOverride requires a materialized character")
	}
	result.Materialized.Stats[id] = value
	return result
}

// Reset removes a value from an already independent snapshot. It never resumes
// inheritance from the preset for just this stat.
func ResetStatOverride(instance CharacterInstance, id string) CharacterInstance {
	result := cloneCharacterInstance(instance)
	if result.Materialized != nil {
		delete(result.Materialized.Stats, id)
	}
	return result
}

func WithResourceInitial(instance CharacterInstance, id string, value defs.StatValue) CharacterInstance {
	result := cloneCharacterInstance(instance)
	if result.Materialized == nil {
		panic("WithResourceInitial requires a materialized character")
	}
	if result.Materialized.ResourceInitial == nil {
		result.Materialized.ResourceInitial = map[string]defs.StatValue{}
	}
	result.Materialized.ResourceInitial[id] = value
	return result
}

func WithResourceCurrent(instance CharacterInstance, id string, value defs.StatValue) CharacterInstance {
	result := cloneCharacterInstance(instance)
	if result.ResourceCurrent == nil {
		result.ResourceCurrent = map[string]defs.StatValue{}
	}
	result.ResourceCurrent[id] = value
	return result
}

func ResetResourceCurrent(instance CharacterInstance, id string) CharacterInstance {
	result := cloneCharacterInstance(instance)
	delete(result.ResourceCurrent, id)
	return result
}

func WithActionAdded(instance CharacterInstance, id string) CharacterInstance {
	result := cloneCharacterInstance(instance)
	if result.Materialized == nil {
		panic("WithActionAdded requires a materialized character")
	}
	result.Materialized.ActionIDs = appendUnique(result.Materialized.ActionIDs, id)
	return result
}

func WithActionRemoved(instance CharacterInstance, id string) CharacterInstance {
	result := cloneCharacterInstance(instance)
	if result.Materialized == nil {
		panic("WithActionRemoved requires a materialized character")
	}
	result.Materialized.ActionIDs = removeString(result.Materialized.ActionIDs, id)
	return result
}

func ResetAvatarOverride(instance CharacterInstance) CharacterInstance {
	result := cloneCharacterInstance(instance)
	result.UseAppearance = false
	result.AvatarAssetID = nil
	result.ArtworkPath = ""
	return result
}

func WithAvatarOverride(instance CharacterInstance, assetID string) CharacterInstance {
	result := cloneCharacterInstance(instance)
	result.UseAppearance = false
	result.AvatarAssetID = new(string)
	*result.AvatarAssetID = assetID
	result.ArtworkPath = ""
	return result
}

func ValidateEffectiveRegistry(registry EffectiveRegistry) error {
	if len(registry.Stats) > defs.MaxStatsPerRegistry || len(registry.Actions) > defs.MaxActionsPerRegistry || len(registry.Presets) > defs.MaxPresetsPerRegistry {
		return errors.New("definition registry exceeds domain limits")
	}
	movementCount := 0
	for id, definition := range registry.Stats {
		if definition.Movement {
			movementCount++
			if movementCount > 1 || definition.V04 == nil || !definition.IsResource() || (definition.Type != "" && definition.Type != defs.StatTypeInteger) {
				return fmt.Errorf("movement requires one integer ruleset resource")
			}
		}
		if id != definition.ID {
			return fmt.Errorf("stat map key %q does not match id %q", id, definition.ID)
		}
		if err := defs.ValidateStatDefinition(definition); err != nil {
			return err
		}
	}
	for id, definition := range registry.Actions {
		if id != definition.ID {
			return fmt.Errorf("action map key %q does not match id %q", id, definition.ID)
		}
		if err := validateActionDefinition(definition, registry.Stats); err != nil {
			return err
		}
	}
	for id, definition := range registry.Presets {
		if id != definition.ID {
			return fmt.Errorf("preset map key %q does not match id %q", id, definition.ID)
		}
		if err := validatePresetDefinition(definition, registry); err != nil {
			return err
		}
	}
	return nil
}

func ValidateCharacterInstance(instance CharacterInstance, registry EffectiveRegistry) error {
	if err := instance.Generation.validate(registry); err != nil {
		return err
	}
	if err := instance.Hotkeys.validate(); err != nil {
		return err
	}
	if err := defs.ValidateID(instance.ID); err != nil {
		return fmt.Errorf("character id: %w", err)
	}
	if err := defs.ValidateText("character name", instance.Name, defs.MaxDefinitionNameRunes, true); err != nil {
		return err
	}
	if (instance.InheritInventory && len(instance.Inventory) != 0) || (instance.InheritEffects && len(instance.EffectIDs) != 0) || (instance.InheritFields && instance.V04 != nil) {
		return errors.New("inherited block cannot contain individual data")
	}
	if instance.InheritInventory || instance.InheritEffects || instance.InheritFields {
		if _, ok := registry.Presets[instance.PresetID]; instance.PresetID == "" || !ok {
			return errors.New("inherited block requires an existing preset")
		}
	}
	if err := validateCharacterGrants(instance, registry); err != nil {
		return err
	}
	var linkedPreset *CharacterPresetDefinition
	if instance.PresetID != "" {
		if err := defs.ValidateID(instance.PresetID); err != nil {
			return fmt.Errorf("preset id: %w", err)
		}
		if instance.Materialized == nil {
			preset, ok := registry.Presets[instance.PresetID]
			if !ok {
				return fmt.Errorf("linked character references unknown preset %q", instance.PresetID)
			}
			linkedPreset = &preset
		}
	} else if instance.Materialized == nil {
		return errors.New("standalone character requires materialized state")
	}
	if instance.ArtworkPath != "" {
		if err := validateRulesetMediaPath(instance.ArtworkPath); err != nil {
			return fmt.Errorf("character artwork: %w", err)
		}
		if instance.AvatarAssetID != nil {
			return errors.New("character artwork cannot have both path and asset override")
		}
	}
	if err := defs.ValidateText("character portrait text", instance.PortraitText, 8192, true); err != nil {
		return err
	}
	if instance.PortraitPath != "" {
		if instance.PortraitAssetID != "" {
			return errors.New("character portrait cannot have both path and asset override")
		}
		if err := validateRulesetMediaPath(instance.PortraitPath); err != nil {
			return err
		}
	}
	if instance.PortraitAssetID != "" {
		if err := defs.ValidateID(instance.PortraitAssetID); err != nil {
			return err
		}
	}
	currentLimit := defs.MaxStatsPerCharacter
	if registry.statPlan != nil {
		currentLimit = defs.MaxStatsPerRegistry
	}
	if len(instance.ResourceCurrent) > currentLimit {
		return errors.New("character resource current values exceed domain limits")
	}
	for id, value := range instance.ResourceCurrent {
		definition, ok := registry.Stats[id]
		if !ok {
			return fmt.Errorf("unknown resource current stat %q", id)
		}
		if !definition.IsResource() {
			return fmt.Errorf("stat %q is not a resource", id)
		}
		if err := defs.ValidateStatValueForDefinition(definition, value); err != nil {
			return err
		}
		if definition.V04 != nil {
			continue // The ruleset supplies the initial value.
		}
		if instance.Materialized != nil {
			if _, exists := instance.Materialized.ResourceInitial[id]; !exists {
				return fmt.Errorf("resource %q current has no materialized initial value", id)
			}
		} else if linkedPreset != nil {
			if _, exists := linkedPreset.Stats[id]; !exists {
				return fmt.Errorf("resource %q current has no preset initial value", id)
			}
		}
	}
	if err := validateStatFieldOverrides(instance.StatFieldOverrides, registry.statPlan); err != nil {
		return err
	}
	if instance.Materialized == nil {
		return nil
	}
	snapshot := instance.Materialized
	if len(snapshot.Stats) > defs.MaxStatsPerRegistry || len(snapshot.ResourceInitial) > defs.MaxStatsPerCharacter || len(snapshot.ActionIDs) > defs.MaxActionsPerRegistry {
		return errors.New("character mechanical snapshot exceeds domain limits")
	}
	for id, value := range snapshot.Stats {
		definition, ok := registry.Stats[id]
		if !ok {
			return fmt.Errorf("unknown stat %q", id)
		}
		if definition.IsResource() {
			return fmt.Errorf("resource stat %q must be stored as resource initial", id)
		}
		if err := validateStatBase(definition, value); err != nil {
			return err
		}
	}
	for id, value := range snapshot.ResourceInitial {
		definition, ok := registry.Stats[id]
		if !ok {
			return fmt.Errorf("unknown resource initial stat %q", id)
		}
		if !definition.IsResource() {
			return fmt.Errorf("stat %q is not a resource", id)
		}
		if err := validateStatBase(definition, value); err != nil {
			return err
		}
	}
	seen := make(map[string]bool, len(snapshot.ActionIDs))
	for _, id := range snapshot.ActionIDs {
		if _, ok := registry.Actions[id]; !ok {
			return fmt.Errorf("unknown action %q", id)
		}
		if seen[id] {
			return fmt.Errorf("duplicate character action %q", id)
		}
		seen[id] = true
	}
	return nil
}

func validateStatBase(definition defs.StatDefinition, value defs.StatValue) error {
	if definition.V04 != nil && definition.Default == nil {
		return fmt.Errorf("computed stat %q cannot override base", definition.ID)
	}
	return defs.ValidateStatValueForDefinition(definition, value)
}

func validateActionDefinition(definition ActionDefinition, stats map[string]defs.StatDefinition) error {
	if definition.V04 != nil {
		return nil
	}
	if err := defs.ValidateID(definition.ID); err != nil {
		return fmt.Errorf("action id: %w", err)
	}
	if err := defs.ValidateText("action name", definition.Name, defs.MaxDefinitionNameRunes, false); err != nil {
		return err
	}
	if err := defs.ValidateText("action short_name", definition.ShortName, defs.MaxDefinitionNameRunes, true); err != nil {
		return err
	}
	if err := defs.ValidateText("action description", definition.Description, defs.MaxDefinitionDescriptionRunes, true); err != nil {
		return err
	}
	if err := defs.ValidateText("action group", definition.Group, defs.MaxDefinitionNameRunes, true); err != nil {
		return err
	}
	if len(definition.Tags) > defs.MaxTagsPerAction || len(definition.Rolls) > defs.MaxRollSpecsPerAction {
		return fmt.Errorf("action %q exceeds domain limits", definition.ID)
	}
	rollIDs := make(map[string]struct{}, len(definition.Rolls))
	for _, roll := range definition.Rolls {
		if err := defs.ValidateID(roll.ID); err != nil {
			return fmt.Errorf("action %q roll id: %w", definition.ID, err)
		}
		if _, duplicate := rollIDs[roll.ID]; duplicate {
			return fmt.Errorf("action %q has duplicate roll %q", definition.ID, roll.ID)
		}
		rollIDs[roll.ID] = struct{}{}
		if err := defs.ValidateText("roll name", roll.Name, defs.MaxDefinitionNameRunes, false); err != nil {
			return err
		}
		if roll.Count < 1 || roll.Count > defs.MaxDicePerRoll || !dice.ValidSides(roll.Sides) || math.IsNaN(roll.ModifierFixed) || math.IsInf(roll.ModifierFixed, 0) {
			return fmt.Errorf("action %q roll %q has invalid numeric fields", definition.ID, roll.ID)
		}
		if roll.ModifierStat != "" {
			stat, ok := stats[roll.ModifierStat]
			if !ok {
				return fmt.Errorf("action %q roll %q references unknown stat %q", definition.ID, roll.ID, roll.ModifierStat)
			}
			if stat.Type != defs.StatTypeNumber && stat.Type != defs.StatTypeInteger {
				return fmt.Errorf("action %q roll %q modifier stat %q is not numeric", definition.ID, roll.ID, roll.ModifierStat)
			}
		}
	}
	return nil
}

func validatePresetDefinition(definition CharacterPresetDefinition, registry EffectiveRegistry) error {
	if err := definition.Hotkeys.validate(); err != nil {
		return err
	}
	if err := defs.ValidateID(definition.ID); err != nil {
		return fmt.Errorf("preset id: %w", err)
	}
	if err := defs.ValidateText("preset name", definition.Name, defs.MaxDefinitionNameRunes, false); err != nil {
		return err
	}
	switch definition.Kind {
	case "", "character", "npc", "monster":
	default:
		return fmt.Errorf("preset %q has invalid kind %q", definition.ID, definition.Kind)
	}
	if definition.Artwork != "" {
		if err := validateRulesetMediaPath(definition.Artwork); err != nil {
			return fmt.Errorf("preset %q artwork: %w", definition.ID, err)
		}
	}
	if registry.statPlan != nil {
		if err := validateStatFieldOverrides(definition.StatFieldOverrides, registry.statPlan); err != nil {
			return err
		}
	}
	if err := validateCharacterGrants(CharacterInstance{Inventory: definition.Inventory, EffectIDs: definition.EffectIDs}, registry); err != nil {
		return fmt.Errorf("preset %q: %w", definition.ID, err)
	}
	if len(definition.Stats) > defs.MaxStatsPerCharacter || len(definition.ActionIDs) > defs.MaxActionsPerCharacter {
		return fmt.Errorf("preset %q exceeds domain limits", definition.ID)
	}
	for id, value := range definition.Stats {
		stat, ok := registry.Stats[id]
		if !ok {
			return fmt.Errorf("preset %q references unknown stat %q", definition.ID, id)
		}
		if err := validateStatBase(stat, value); err != nil {
			return fmt.Errorf("preset %q: %w", definition.ID, err)
		}
	}
	for _, id := range definition.ActionIDs {
		if _, ok := registry.Actions[id]; !ok {
			return fmt.Errorf("preset %q references unknown action %q", definition.ID, id)
		}
	}
	return nil
}

func cloneActionDefinition(definition ActionDefinition) ActionDefinition {
	definition.Tags = slices.Clone(definition.Tags)
	definition.Rolls = slices.Clone(definition.Rolls)
	return definition
}

func clonePresetDefinition(definition CharacterPresetDefinition) CharacterPresetDefinition {
	stats := definition.Stats
	definition.Stats = make(map[string]defs.StatValue, len(stats))
	for id, value := range stats {
		definition.Stats[id] = value
	}
	definition.ActionIDs = append([]string(nil), definition.ActionIDs...)
	definition.Inventory = slices.Clone(definition.Inventory)
	definition.Hotkeys = maps.Clone(definition.Hotkeys)
	definition.EffectIDs = slices.Clone(definition.EffectIDs)
	definition.StatFieldOverrides = maps.Clone(definition.StatFieldOverrides)
	return definition
}

func cloneCharacterInstance(instance CharacterInstance) CharacterInstance {
	instance.TimedEffects = slices.Clone(instance.TimedEffects)
	instance.Inventory = slices.Clone(instance.Inventory)
	instance.Hotkeys = maps.Clone(instance.Hotkeys)
	instance.ReactionPolicies = maps.Clone(instance.ReactionPolicies)
	instance.EffectIDs = slices.Clone(instance.EffectIDs)
	instance.UnplacedOwnerIDs = slices.Clone(instance.UnplacedOwnerIDs)
	if instance.Materialized != nil {
		snapshot := *instance.Materialized
		snapshot.Stats = defs.CloneStatValues(snapshot.Stats)
		snapshot.ResourceInitial = defs.CloneStatValues(snapshot.ResourceInitial)
		snapshot.ActionIDs = slices.Clone(snapshot.ActionIDs)
		instance.Materialized = &snapshot
	}
	instance.ResourceCurrent = defs.CloneStatValues(instance.ResourceCurrent)
	instance.StatFieldOverrides = maps.Clone(instance.StatFieldOverrides)
	if instance.AvatarAssetID != nil {
		avatar := *instance.AvatarAssetID
		instance.AvatarAssetID = &avatar
	}
	return instance
}

func cloneCampaignRegistry(registry CampaignRegistry) CampaignRegistry {
	result := CampaignRegistry{
		Stats:   make(map[string]defs.StatDefinition, len(registry.Stats)),
		Actions: make(map[string]ActionDefinition, len(registry.Actions)),
		Presets: make(map[string]CharacterPresetDefinition, len(registry.Presets)),
	}
	for id, definition := range registry.Stats {
		result.Stats[id] = defs.CloneStatDefinition(definition)
	}
	for id, definition := range registry.Actions {
		result.Actions[id] = cloneActionDefinition(definition)
	}
	for id, definition := range registry.Presets {
		result.Presets[id] = clonePresetDefinition(definition)
	}
	return result
}

func appendUnique(values []string, additions ...string) []string {
	seen := make(map[string]struct{}, len(values)+len(additions))
	result := make([]string, 0, len(values)+len(additions))
	for _, value := range append(append([]string(nil), values...), additions...) {
		if _, exists := seen[value]; exists {
			continue
		}
		seen[value] = struct{}{}
		result = append(result, value)
	}
	return result
}

func removeString(values []string, remove string) []string {
	result := make([]string, 0, len(values))
	for _, value := range values {
		if value != remove {
			result = append(result, value)
		}
	}
	return result
}

func validateStatFieldOverrides(overrides map[string]int64, plan *statPlan) error {
	if len(overrides) > defs.MaxStatsPerRegistry {
		return errors.New("character stat field overrides exceed domain limits")
	}
	for address, value := range overrides {
		if plan == nil {
			return fmt.Errorf("stat field override %q requires a v0.4 ruleset", address)
		}
		_, valid := plan.constants[address].(int64)
		if !valid {
			return fmt.Errorf("stat field %q is not an editable integer constant", address)
		}
		if value < -defs.MaxSafeInteger || value > defs.MaxSafeInteger {
			return fmt.Errorf("stat field %q exceeds integer limits", address)
		}
	}
	return nil
}

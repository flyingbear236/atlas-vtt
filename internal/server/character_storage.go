package server

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"

	"planar/internal/board"
	defs "planar/internal/definition"
	"planar/internal/raster"
)

func loadRulesetSnapshotFile(path string) (RulesetSnapshot, error) {
	file, err := os.Open(path)
	if err != nil {
		return RulesetSnapshot{}, fmt.Errorf("open default ruleset: %w", err)
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, defs.MaxDefinitionDocumentBytes+1))
	if err != nil {
		return RulesetSnapshot{}, fmt.Errorf("read default ruleset: %w", err)
	}
	snapshot, err := CompileRulesetFiles(map[string]string{filepath.Base(path): string(data)})
	if err != nil {
		return RulesetSnapshot{}, fmt.Errorf("parse default ruleset: %w", err)
	}
	return snapshot, nil
}

func rejectDuplicateJSONKeys(data []byte) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if err := validateUniqueJSONValue(decoder); err != nil {
		return err
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		if err == nil {
			return errors.New("multiple JSON values")
		}
		return err
	}
	return nil
}

func validateUniqueJSONValue(decoder *json.Decoder) error {
	token, err := decoder.Token()
	if err != nil {
		return err
	}
	delimiter, structured := token.(json.Delim)
	if !structured {
		return nil
	}
	switch delimiter {
	case '{':
		seen := map[string]struct{}{}
		for decoder.More() {
			keyToken, err := decoder.Token()
			if err != nil {
				return err
			}
			key, ok := keyToken.(string)
			if !ok {
				return errors.New("invalid JSON object key")
			}
			if _, duplicate := seen[key]; duplicate {
				return fmt.Errorf("duplicate JSON key %q", key)
			}
			seen[key] = struct{}{}
			if err := validateUniqueJSONValue(decoder); err != nil {
				return err
			}
		}
	case '[':
		for decoder.More() {
			if err := validateUniqueJSONValue(decoder); err != nil {
				return err
			}
		}
	default:
		return errors.New("invalid JSON delimiter")
	}
	closing, err := decoder.Token()
	if err != nil {
		return err
	}
	expected := json.Delim('}')
	if delimiter == '[' {
		expected = ']'
	}
	if closing != expected {
		return errors.New("mismatched JSON delimiter")
	}
	return nil
}

type RulesetMetadata struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Version string `json:"version"`
}

type RulesetFileManifest struct {
	Digest       string   `json:"digest"`
	Source       string   `json:"source,omitempty"`
	HasMetadata  bool     `json:"hasMetadata,omitempty"`
	HasSheet     bool     `json:"hasSheet,omitempty"`
	Stats        []string `json:"stats,omitempty"`
	Conditions   []string `json:"conditions,omitempty"`
	Events       []string `json:"events,omitempty"`
	Actions      []string `json:"actions,omitempty"`
	Presets      []string `json:"presets,omitempty"`
	V04          bool     `json:"v04,omitempty"`
	Effects      []string `json:"effects,omitempty"`
	Objects      []string `json:"objects,omitempty"`
	SceneObjects []string `json:"sceneObjects,omitempty"`
	Generation   []string `json:"generation,omitempty"`
	Obstacles    []string `json:"obstacles,omitempty"`
	Characters   []string `json:"characters,omitempty"`
}

type RulesetSnapshot struct {
	initiative      *initiativeRule
	hasTurnPrompts  bool
	helpRadius      map[string]float64
	recipientChecks map[string]*reactionRule
	exitRadius      float64

	Metadata RulesetMetadata                `json:"metadata"`
	Registry RulesetRegistry                `json:"registry"`
	Files    map[string]RulesetFileManifest `json:"files,omitempty"`
	Media    map[string]string              `json:"media,omitempty"`
	// Source-owned v0.4 declarations live apart from the live CharacterInstances.
	Conditions      map[string]*defs.RulesetFields `json:"conditions,omitempty"`
	Events          map[string]*defs.RulesetFields `json:"events,omitempty"`
	Characters      map[string]*defs.RulesetFields `json:"characters,omitempty"`
	SceneObjects    map[string]*defs.RulesetFields `json:"sceneObjects,omitempty"`
	Generation      map[string]*defs.RulesetFields `json:"generation,omitempty"`
	ObstaclePresets map[string]*defs.RulesetFields `json:"obstaclePresets,omitempty"`
	obstaclePlan    *board.CompiledObstaclePresets
	vision          rulesetVision
	SheetSource     *defs.RulesetFields `json:"sheetSource,omitempty"`
	sheetPlan       *rulesetSheetPlan
	expressions     map[string]*Expression
	actionPlans     map[string]compiledAction
}

func (s *RulesetSnapshot) UnmarshalJSON(data []byte) error {
	type storedSnapshot RulesetSnapshot
	var stored storedSnapshot
	if err := json.Unmarshal(data, &stored); err != nil {
		return err
	}
	next := RulesetSnapshot(stored)
	if next.usesV04() {
		if err := next.prepareRulesetExpressions(); err != nil {
			return err
		}
	}
	*s = next
	return nil
}

type CharacterTokenReference struct {
	SceneID string
	TokenID string
}

func emptyRulesetRegistry() RulesetRegistry {
	return RulesetRegistry{
		Stats:   map[string]defs.StatDefinition{},
		Actions: map[string]ActionDefinition{},
		Presets: map[string]CharacterPresetDefinition{},
	}
}

func emptyCampaignRegistry() CampaignRegistry {
	return CampaignRegistry{
		Stats:   map[string]defs.StatDefinition{},
		Actions: map[string]ActionDefinition{},
		Presets: map[string]CharacterPresetDefinition{},
	}
}

func cloneRulesetSnapshot(snapshot RulesetSnapshot) RulesetSnapshot {
	result := RulesetSnapshot{Metadata: snapshot.Metadata, Registry: emptyRulesetRegistry(), Characters: maps.Clone(snapshot.Characters)}
	result.SheetSource, result.sheetPlan = snapshot.SheetSource, snapshot.sheetPlan
	result.expressions = snapshot.expressions // immutable after compilation
	result.actionPlans = snapshot.actionPlans
	result.helpRadius = snapshot.helpRadius
	result.hasTurnPrompts = snapshot.hasTurnPrompts
	result.initiative = snapshot.initiative
	result.recipientChecks = snapshot.recipientChecks
	result.Registry.mechanics = snapshot.Registry.mechanics
	result.Registry.statPlan = snapshot.Registry.statPlan
	result.Registry.appearance = snapshot.Registry.appearance
	result.Registry.Effects = maps.Clone(snapshot.Registry.Effects)
	result.Registry.Objects = maps.Clone(snapshot.Registry.Objects)
	result.SceneObjects = maps.Clone(snapshot.SceneObjects)
	result.Generation = maps.Clone(snapshot.Generation)
	result.Conditions = maps.Clone(snapshot.Conditions)
	result.Events = maps.Clone(snapshot.Events)
	result.ObstaclePresets = maps.Clone(snapshot.ObstaclePresets)
	result.obstaclePlan = snapshot.obstaclePlan
	result.vision = snapshot.vision
	for id, definition := range snapshot.Registry.Stats {
		result.Registry.Stats[id] = defs.CloneStatDefinition(definition)
	}
	for id, definition := range snapshot.Registry.Actions {
		result.Registry.Actions[id] = cloneActionDefinition(definition)
	}
	for id, definition := range snapshot.Registry.Presets {
		result.Registry.Presets[id] = clonePresetDefinition(definition)
	}
	if snapshot.Files != nil {
		result.Files = make(map[string]RulesetFileManifest, len(snapshot.Files))
		for name, manifest := range snapshot.Files {
			manifest.Stats = slices.Clone(manifest.Stats)
			manifest.Actions = slices.Clone(manifest.Actions)
			manifest.Presets = slices.Clone(manifest.Presets)
			manifest.Effects = slices.Clone(manifest.Effects)
			manifest.Objects = slices.Clone(manifest.Objects)
			manifest.SceneObjects = slices.Clone(manifest.SceneObjects)
			manifest.Generation = slices.Clone(manifest.Generation)
			manifest.Conditions = slices.Clone(manifest.Conditions)
			manifest.Events = slices.Clone(manifest.Events)
			manifest.Obstacles = slices.Clone(manifest.Obstacles)
			manifest.Characters = slices.Clone(manifest.Characters)
			result.Files[name] = manifest
		}
	}
	if snapshot.Media != nil {
		result.Media = make(map[string]string, len(snapshot.Media))
		for path, assetID := range snapshot.Media {
			result.Media[path] = assetID
		}
	}
	return result
}

func validateRulesetFileManifests(snapshot RulesetSnapshot) error {
	if snapshot.Files == nil {
		if snapshot.SheetSource != nil || len(snapshot.Events)+len(snapshot.Conditions)+len(snapshot.Registry.Effects)+len(snapshot.Registry.Objects)+len(snapshot.Characters)+len(snapshot.SceneObjects)+len(snapshot.Generation)+len(snapshot.ObstaclePresets) != 0 {
			return errors.New("v0.4 definitions require TOML source owners")
		}
		for _, preset := range snapshot.Registry.Presets {
			if preset.Source != nil {
				return errors.New("v0.4 presets require TOML source owners")
			}
		}
		for _, stat := range snapshot.Registry.Stats {
			if stat.V04 != nil {
				return errors.New("v0.4 stats require TOML source owners")
			}
		}
		for _, action := range snapshot.Registry.Actions {
			if action.V04 != nil {
				return errors.New("v0.4 actions require TOML source owners")
			}
		}
		return nil
	}
	if len(snapshot.Files) > MaxRulesetFiles {
		return fmt.Errorf("ruleset file manifest exceeds limit %d", MaxRulesetFiles)
	}
	statOwners, actionOwners, presetOwners := map[string]string{}, map[string]string{}, map[string]string{}
	effectOwners, objectOwners, characterOwners := map[string]string{}, map[string]string{}, map[string]string{}
	sceneObjectOwners := map[string]string{}
	generationOwners := map[string]string{}
	conditionOwners := map[string]string{}
	var eventOwners map[string]string
	if len(snapshot.Events) != 0 {
		eventOwners = map[string]string{}
	}
	obstacleOwners := map[string]string{}
	v04 := snapshot.usesV04()
	sheetOwners := 0
	checkIDs := func(name, kind string, ids []string, registryHas func(string) bool, owners map[string]string) error {
		local := map[string]struct{}{}
		for _, id := range ids {
			if _, duplicate := local[id]; duplicate {
				return fmt.Errorf("ruleset file %q lists duplicate %s %q", name, kind, id)
			}
			local[id] = struct{}{}
			if !registryHas(id) {
				return fmt.Errorf("ruleset file %q owns missing %s %q", name, kind, id)
			}
			if owner := owners[id]; owner != "" {
				return fmt.Errorf("ruleset %s %q is owned by both %q and %q", kind, id, owner, name)
			}
			owners[id] = name
		}
		return nil
	}
	for name, manifest := range snapshot.Files {
		if err := validateRulesetFileName(name); err != nil {
			return err
		}
		if len(manifest.Digest) != 64 {
			return fmt.Errorf("ruleset file %q has invalid digest", name)
		}
		if _, err := hex.DecodeString(manifest.Digest); err != nil {
			return fmt.Errorf("ruleset file %q has invalid digest", name)
		}
		if manifest.Source != "" && rulesetFileDigest(manifest.Source) != manifest.Digest {
			return fmt.Errorf("ruleset file %q source does not match digest", name)
		}
		if manifest.HasSheet {
			sheetOwners++
			if !v04 || snapshot.SheetSource == nil {
				return fmt.Errorf("ruleset file %q has invalid sheet owner", name)
			}
		}
		if manifest.V04 != v04 {
			return fmt.Errorf("ruleset file %q mixes legacy and v0.4 sources", name)
		}
		if v04 && (manifest.Source == "" || manifest.HasMetadata) ||
			!v04 && len(manifest.Events)+len(manifest.Conditions)+len(manifest.Effects)+len(manifest.Objects)+len(manifest.Characters)+len(manifest.SceneObjects)+len(manifest.Generation)+len(manifest.Obstacles) != 0 {
			return fmt.Errorf("ruleset file %q has an invalid manifest for its format", name)
		}
		hasStat := func(id string) bool {
			stat, ok := snapshot.Registry.Stats[id]
			return ok && (stat.V04 != nil) == v04
		}
		hasAction := func(id string) bool {
			action, ok := snapshot.Registry.Actions[id]
			return ok && (action.V04 != nil) == v04
		}
		if err := checkIDs(name, "stat", manifest.Stats, hasStat, statOwners); err != nil {
			return err
		}
		if err := checkIDs(name, "action", manifest.Actions, hasAction, actionOwners); err != nil {
			return err
		}
		if err := checkIDs(name, "preset", manifest.Presets, func(id string) bool { p, ok := snapshot.Registry.Presets[id]; return ok && (p.Source != nil) == v04 }, presetOwners); err != nil {
			return err
		}
		for _, group := range []struct {
			kind   string
			ids    []string
			fields map[string]*defs.RulesetFields
			owners map[string]string
		}{
			{"effect", manifest.Effects, snapshot.Registry.Effects, effectOwners},
			{"object", manifest.Objects, snapshot.Registry.Objects, objectOwners},
			{"scene_object", manifest.SceneObjects, snapshot.SceneObjects, sceneObjectOwners},
			{"generation", manifest.Generation, snapshot.Generation, generationOwners},
			{"condition", manifest.Conditions, snapshot.Conditions, conditionOwners},
			{"event", manifest.Events, snapshot.Events, eventOwners},
			{"obstacle", manifest.Obstacles, snapshot.ObstaclePresets, obstacleOwners},
			{"character", manifest.Characters, snapshot.Characters, characterOwners},
		} {
			if err := checkIDs(name, group.kind, group.ids, func(id string) bool { return group.fields[id] != nil }, group.owners); err != nil {
				return err
			}
		}
	}
	if sheetOwners > 1 || (sheetOwners == 1) != (snapshot.SheetSource != nil) {
		return errors.New("ruleset file manifest must own sheet exactly once")
	}
	if len(eventOwners) != len(snapshot.Events) || len(conditionOwners) != len(snapshot.Conditions) || len(statOwners) != len(snapshot.Registry.Stats) || len(actionOwners) != len(snapshot.Registry.Actions) || len(presetOwners) != len(snapshot.Registry.Presets) ||
		len(effectOwners) != len(snapshot.Registry.Effects) || len(objectOwners) != len(snapshot.Registry.Objects) || len(characterOwners) != len(snapshot.Characters) || len(sceneObjectOwners) != len(snapshot.SceneObjects) || len(generationOwners) != len(snapshot.Generation) || len(obstacleOwners) != len(snapshot.ObstaclePresets) {
		return errors.New("ruleset file manifest does not own every definition")
	}
	return nil
}

func ValidateRulesetSnapshot(snapshot RulesetSnapshot) error {
	if snapshot.usesV04() && snapshot.expressions == nil {
		return snapshot.prepareRulesetExpressions()
	}
	return validateRulesetStructure(snapshot, false)
}

func (s *RulesetSnapshot) prepareRulesetExpressions() error {
	return s.prepareRulesetExpressionsWithCatalog(false)
}

func (s *RulesetSnapshot) prepareRulesetExpressionsWithCatalog(checkCatalog bool) error {
	if err := validateRulesetStructure(*s, checkCatalog); err != nil {
		return err
	}
	plan, err := compileObstaclePresets(*s)
	if err != nil {
		return err
	}
	s.obstaclePlan = plan
	s.vision, err = compileRulesetVision(s.Registry.Stats)
	if err != nil {
		return err
	}
	if err := s.compileExpressions(); err != nil {
		return err
	}
	if m := s.Registry.mechanics; m != nil && len(m.passages) != 0 {
		if s.obstaclePlan == nil {
			s.obstaclePlan = &board.CompiledObstaclePresets{}
		}
		s.obstaclePlan.IndividualPassage = true
	}
	return s.compileGeneration(checkCatalog)
}

func validateRulesetStructure(snapshot RulesetSnapshot, checkCatalog bool) error {
	if len(snapshot.Media) > maxRulesetMediaEntries {
		return errors.New("ruleset media entries exceed limit")
	}
	for path, assetID := range snapshot.Media {
		if err := validateRulesetMediaPath(path); err != nil {
			return err
		}
		if err := defs.ValidateID(assetID); err != nil {
			return fmt.Errorf("ruleset media %q asset id: %w", path, err)
		}
	}
	if err := validateRulesetFileManifests(snapshot); err != nil {
		return err
	}
	if snapshot.Metadata != (RulesetMetadata{}) {
		if snapshot.Metadata.ID == "" || snapshot.Metadata.Name == "" || snapshot.Metadata.Version == "" {
			return errors.New("ruleset metadata id, name, and version must either all be set or all be omitted")
		}
		if err := defs.ValidateID(snapshot.Metadata.ID); err != nil {
			return fmt.Errorf("ruleset metadata id: %w", err)
		}
		if err := defs.ValidateText("ruleset name", snapshot.Metadata.Name, defs.MaxDefinitionNameRunes, false); err != nil {
			return err
		}
		if err := defs.ValidateText("ruleset version", snapshot.Metadata.Version, defs.MaxDefinitionNameRunes, false); err != nil {
			return err
		}
	}
	_, err := MergeDefinitionRegistries(DefinitionRegistries{Ruleset: snapshot.Registry})
	if err != nil {
		return fmt.Errorf("invalid ruleset registry: %w", err)
	}
	if snapshot.usesV04() {
		return visitRulesetV04Problems(snapshot, checkCatalog, nil)
	}
	return nil
}

// initializeSessionCharacterCollections is the legacy JSON migration boundary.
// It initializes absent fields but never creates character instances.
func initializeSessionCharacterCollections(session *Session) bool {
	changed := false
	if session.RegistryRevision == 0 {
		session.RegistryRevision = 1
		changed = true
	}
	if session.CharacterRevision == 0 {
		session.CharacterRevision = 1
		changed = true
	}
	if session.DefinitionOperations == nil {
		session.DefinitionOperations = map[string]DefinitionOperationReceipt{}
		changed = true
	}
	if session.Ruleset.Registry.Stats == nil {
		session.Ruleset.Registry.Stats = map[string]defs.StatDefinition{}
		changed = true
	}
	if session.Ruleset.Registry.Actions == nil {
		session.Ruleset.Registry.Actions = map[string]ActionDefinition{}
		changed = true
	}
	if session.Ruleset.Registry.Presets == nil {
		session.Ruleset.Registry.Presets = map[string]CharacterPresetDefinition{}
		changed = true
	}
	if session.CharacterSources == nil {
		session.CharacterSources = map[string]CharacterTOMLSource{}
		changed = true
	}
	if session.CharacterInstances == nil {
		session.CharacterInstances = map[string]CharacterInstance{}
		changed = true
	}
	return changed
}

// migrateLegacyTokenCharacters converts the old token-owned name/artwork model.
// Stable ordering makes the chosen artwork deterministic when legacy tokens
// sharing one character happened to contain different images.
func migrateLegacyTokenCharacters(session *Session) bool {
	sceneIDs := make([]string, 0, len(session.Scenes))
	for sceneID := range session.Scenes {
		sceneIDs = append(sceneIDs, sceneID)
	}
	sort.Strings(sceneIDs)
	changed := false
	for _, sceneID := range sceneIDs {
		scene := session.Scenes[sceneID]
		tokenIDs := make([]string, 0, len(scene.Tokens))
		for tokenID := range scene.Tokens {
			tokenIDs = append(tokenIDs, tokenID)
		}
		sort.Strings(tokenIDs)
		for _, tokenID := range tokenIDs {
			token := scene.Tokens[tokenID]
			instance, exists := session.CharacterInstances[token.CharacterInstanceID]
			if token.CharacterInstanceID == "" {
				instance = NewCharacterInstance(nextCharacterID(session), nil)
				if token.Name != "" {
					instance.Name = token.Name
				}
				token.CharacterInstanceID = instance.ID
				session.CharacterInstances[instance.ID] = instance
				changed = true
			} else if !exists {
				continue
			}
			if instance.AvatarAssetID == nil && token.Asset != "" && raster.IsCharacterArtworkAsset(session.Assets[token.Asset]) {
				artworkID := token.Asset
				instance.AvatarAssetID = &artworkID
				session.CharacterInstances[instance.ID] = instance
				changed = true
			}
			if token.Name != "" || token.Asset != "" {
				token.Name = ""
				token.Asset = ""
				changed = true
			}
			scene.Tokens[tokenID] = token
		}
	}
	if changed {
		session.CharacterRevision++
	}
	return changed
}

func validateSessionCharacterState(session *Session) error {
	if session == nil {
		return errors.New("session is nil")
	}
	if !session.Simulation.valid() || session.RealIntervalMS != 0 && (session.RealIntervalMS < 1000 || session.RealIntervalMS > 86400000) || session.CombatSceneID != "" && session.Scenes[session.CombatSceneID] == nil {
		return errors.New("invalid campaign effect clock")
	}
	if err := validateAreas(session); err != nil {
		return err
	}
	if err := validateManeuvers(session); err != nil {
		return err
	}
	if err := validateNPCOrders(session); err != nil {
		return err
	}
	if err := validateSessionResourceOverlays(session); err != nil {
		return err
	}
	if err := ValidateRulesetSnapshot(session.Ruleset); err != nil {
		return err
	}
	if session.RegistryRevision == 0 {
		return errors.New("registry revision must be positive")
	}
	if session.CharacterRevision == 0 {
		return errors.New("character revision must be positive")
	}
	if err := validateDefinitionOperationReceipts(session.DefinitionOperations); err != nil {
		return err
	}
	registry, err := MergeDefinitionRegistries(DefinitionRegistries{
		Ruleset: session.Ruleset.Registry,
	})
	if err != nil {
		return fmt.Errorf("invalid definitions: %w", err)
	}
	if err := validateCombatSettingsRegistry(session.Ruleset, session.CombatSettings, registry); err != nil {
		return err
	}
	if len(session.CharacterInstances) > defs.MaxCharacterInstances {
		return fmt.Errorf("character instances exceed limit %d", defs.MaxCharacterInstances)
	}
	for id, source := range session.CharacterSources {
		if err := validateCharacterSourceFileName(source.FileName); err != nil {
			return err
		}
		if _, exists := session.CharacterInstances[id]; !exists {
			return fmt.Errorf("character TOML source %q is orphaned", id)
		}
		if len(source.Source) > defs.MaxDefinitionDocumentBytes {
			return fmt.Errorf("character TOML source %q exceeds size limit", id)
		}
	}
	timedCount := 0
	type effectSlot struct {
		source ActionInstanceRef
		group  string
	}
	var occupiedSlots map[effectSlot]bool
	for id, instance := range session.CharacterInstances {
		timedCount += len(instance.TimedEffects)
		if timedCount > maxCampaignTimedEffects {
			return fmt.Errorf("campaign timed effect limit exceeded")
		}
		for _, effect := range instance.TimedEffects {
			if effect.trackedLink() {
				if effectLinkBroken(session.CharacterInstances[effect.Source.CharacterID], registry, effect) {
					return fmt.Errorf("invalid linked effect %q", effect.ID)
				}
				if effect.Group != "" {
					slot := effectSlot{effect.Source, effect.Group}
					if occupiedSlots[slot] {
						return fmt.Errorf("duplicate effect group %q", effect.Group)
					}
					if occupiedSlots == nil {
						occupiedSlots = map[effectSlot]bool{}
					}
					occupiedSlots[slot] = true
				}
			}
			var def *compiledEffect
			if registry.mechanics != nil {
				def = registry.mechanics.effects[effect.EffectID]
			}
			if !effect.Paused && def != nil && (def.tickIntervalMS > 0 && effect.ProgressMS >= def.tickIntervalMS || def.tickIntervalMS == 0 && effect.ProgressMS >= session.realInterval()) {
				return fmt.Errorf("invalid timed effect phase for %q", id)
			}
		}
		if instance.ID != id {
			return fmt.Errorf("character instance map key %q does not match id %q", id, instance.ID)
		}
		if err := ValidateCharacterInstance(instance, registry); err != nil {
			return fmt.Errorf("character instance %q: %w", id, err)
		}
		if instance.PortraitAssetID != "" && !raster.UniversalMedia(session.Assets[instance.PortraitAssetID]) {
			return fmt.Errorf("character instance %q references unknown portrait asset %q", id, instance.PortraitAssetID)
		}
		if instance.AvatarAssetID != nil && *instance.AvatarAssetID != "" {
			if asset, exists := session.Assets[*instance.AvatarAssetID]; !exists || !raster.IsCharacterArtworkAsset(asset) {
				return fmt.Errorf("character instance %q references unknown avatar asset %q", id, *instance.AvatarAssetID)
			}
		}
	}
	for id, preset := range registry.Presets {
		if preset.AvatarAssetID != "" {
			if asset, exists := session.Assets[preset.AvatarAssetID]; !exists || !raster.IsCharacterArtworkAsset(asset) {
				return fmt.Errorf("preset %q references unknown avatar asset %q", id, preset.AvatarAssetID)
			}
		}
	}
	for sceneID, scene := range session.Scenes {
		for tokenID, token := range scene.Tokens {
			if !validateTokenOwners(token, session.Members) {
				return fmt.Errorf("scene %q token %q has invalid owners", sceneID, tokenID)
			}
			if token.CharacterInstanceID == "" {
				return fmt.Errorf("scene %q token %q has no character instance", sceneID, tokenID)
			}
			if _, exists := session.CharacterInstances[token.CharacterInstanceID]; !exists {
				return fmt.Errorf("scene %q token %q references unknown character instance %q", sceneID, tokenID, token.CharacterInstanceID)
			}
		}
	}
	return nil
}

func rebuildCharacterReferences(session *Session) {
	references := make(map[string]map[CharacterTokenReference]struct{}, len(session.CharacterInstances))
	for sceneID, scene := range session.Scenes {
		for tokenID, token := range scene.Tokens {
			if token.CharacterInstanceID == "" {
				continue
			}
			if references[token.CharacterInstanceID] == nil {
				references[token.CharacterInstanceID] = map[CharacterTokenReference]struct{}{}
			}
			references[token.CharacterInstanceID][CharacterTokenReference{SceneID: sceneID, TokenID: tokenID}] = struct{}{}
		}
	}
	session.characterReferences = references
	if session.sim != nil {
		session.sim.npcRefs = nil
		session.sim.sceneRefs = nil
		for id := range session.timedRecipients {
			session.placementChanged(id)
		}
	}
}

// Region, ownership and vision are checked at delivery time. Only placement
// identities are stable between reference edits.
func (ss *Session) sceneTokensForCharacter(cid, scene string, ids []string) []string {
	refs := ss.characterReferences[cid]
	if sim := ss.sim; sim != nil && len(refs) > 1 {
		if sim.sceneRefs == nil {
			sim.sceneRefs = make(map[string]map[string][]string)
		}
		group := sim.sceneRefs[cid]
		if group == nil {
			group = make(map[string][]string)
			for ref := range refs {
				group[ref.SceneID] = append(group[ref.SceneID], ref.TokenID)
			}
			sim.sceneRefs[cid] = group
		}
		return group[scene]
	}
	for ref := range refs {
		if ref.SceneID == scene {
			ids = append(ids, ref.TokenID)
		}
	}
	return ids
}

// Ownership of a placed character comes from its tokens. Keep the last
// assignment for the library when a persistent character loses its placement.
func rememberUnplacedCharacterOwners(session *Session, id string, owners []string) (CharacterInstance, bool) {
	original, exists := session.CharacterInstances[id]
	if !exists || !original.Persistent || len(session.characterReferences[id]) != 0 {
		return original, false
	}
	owners, _ = normalizeOwnerIDs(owners)
	slices.Sort(owners)
	if slices.Equal(original.UnplacedOwnerIDs, owners) {
		return original, false
	}
	next := original
	next.UnplacedOwnerIDs = owners
	session.CharacterInstances[id] = next
	return original, true
}

func updateCharacterReference(session *Session, sceneID string, old Token, oldExists bool, next Token, nextExists bool) {
	if oldExists && nextExists && old.CharacterInstanceID == next.CharacterInstanceID {
		return
	}
	session.placementChanged(old.CharacterInstanceID)
	session.placementChanged(next.CharacterInstanceID)
	if oldExists && old.CharacterInstanceID != "" {
		references := session.characterReferences[old.CharacterInstanceID]
		delete(references, CharacterTokenReference{SceneID: sceneID, TokenID: old.ID})
		if len(references) == 0 {
			delete(session.characterReferences, old.CharacterInstanceID)
		}
	}
	if nextExists && next.CharacterInstanceID != "" {
		if session.characterReferences == nil {
			session.characterReferences = map[string]map[CharacterTokenReference]struct{}{}
		}
		if session.characterReferences[next.CharacterInstanceID] == nil {
			session.characterReferences[next.CharacterInstanceID] = map[CharacterTokenReference]struct{}{}
		}
		session.characterReferences[next.CharacterInstanceID][CharacterTokenReference{SceneID: sceneID, TokenID: next.ID}] = struct{}{}
	}
}

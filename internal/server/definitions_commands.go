package server

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	defs "planar/internal/definition"
	"planar/internal/raster"
)

const maxDefinitionOperationReceipts = 256

const maxDefinitionOperationKeyRunes = 80

const (
	definitionKindStat   = "stat"
	definitionKindAction = "action"
	definitionKindPreset = "preset"

	definitionOperationRulesetInstall = "rulesetInstall"
)

type DefinitionApplyResult struct {
	Kind                string           `json:"kind"`
	RegistryRevision    uint64           `json:"registryRevision"`
	RulesetMetadata     *RulesetMetadata `json:"rulesetMetadata,omitempty"`
	ExecutionDiagnostic string           `json:"executionDiagnostic,omitempty"`
}

type DefinitionOperationReceipt struct {
	Kind    string                `json:"kind"`
	Digest  string                `json:"digest"`
	Result  DefinitionApplyResult `json:"result"`
	Updated int64                 `json:"updated"`
}

type definitionRegistryResponse struct {
	ObjectCatalog       objectCatalog     `json:"objectCatalog"`
	RegistryRevision    uint64            `json:"registryRevision"`
	Ruleset             RulesetSnapshot   `json:"ruleset"`
	ArtworkWarnings     []ArtworkWarning  `json:"artworkWarnings,omitempty"`
	Campaign            CampaignRegistry  `json:"campaign"`
	Effective           EffectiveRegistry `json:"effective"`
	ExecutionDiagnostic string            `json:"executionDiagnostic,omitempty"`
	RulesetWarnings     []string          `json:"rulesetWarnings,omitempty"`
}

type definitionPreviewResponse struct {
	Digest              string                    `json:"digest"`
	RegistryRevision    uint64                    `json:"registryRevision"`
	RulesetDiff         *RulesetReplacementDiff   `json:"rulesetDiff,omitempty"`
	Ruleset             *RulesetSnapshot          `json:"ruleset,omitempty"`
	ArtworkWarnings     []ArtworkWarning          `json:"artworkWarnings,omitempty"`
	ExecutionDiagnostic string                    `json:"executionDiagnostic,omitempty"`
	RulesetWarnings     []string                  `json:"rulesetWarnings,omitempty"`
	ReplacementImpact   *rulesetReplacementImpact `json:"replacementImpact,omitempty"`
}

func definitionCommandType(commandType string) bool {
	switch commandType {
	case "definitionCreate", "definitionUpdate", "definitionDuplicate", "definitionDelete":
		return true
	default:
		return false
	}
}

func sessionRegistries(session *Session) DefinitionRegistries {
	return DefinitionRegistries{Ruleset: session.Ruleset.Registry}
}

// Detached import candidates do not carry the scene graph. Check the live
// placements at preview and again under the commit lock.
func (session *Session) validateGroundItems(ruleset RulesetSnapshot) error {
	for _, scene := range session.Scenes {
		for _, e := range scene.Elements {
			if item := groundItem(e); item != nil {
				probe := *item
				if obj := ruleset.Registry.Objects[item.ObjectID]; obj == nil || initializeItemResources(&probe, obj) != nil {
					return fmt.Errorf("Сначала подберите «%s» на сцене «%s»", e.Name, scene.Name)
				}
			}
		}
	}
	return nil
}

// prepareDefinitionCharacters validates a prospective registry without changing
// committed session state.
func prepareDefinitionCharacters(session *Session, ruleset RulesetSnapshot, campaign CampaignRegistry) (map[string]CharacterInstance, error) {
	for _, scene := range session.Scenes {
		for _, a := range scene.Areas {
			if a.Aura != nil && a.Aura.Action != "" && ruleset.validateAuraAction(a.Aura.Action) != nil {
				return nil, fmt.Errorf("Сначала удалите ауры действия %s", a.Aura.Action)
			}
			if !equalAreaEffectMechanics(session.Ruleset.Registry.Effects[a.EffectID], ruleset.Registry.Effects[a.EffectID]) {
				return nil, fmt.Errorf("Сначала удалите области воздействия эффекта %s", a.EffectID)
			}
		}
	}
	if err := ValidateRulesetSnapshot(ruleset); err != nil {
		return nil, err
	}
	next, err := MergeDefinitionRegistries(DefinitionRegistries{Ruleset: ruleset.Registry, Campaign: campaign})
	if err != nil {
		return nil, err
	}
	if err := validateResourceOverlayConfig(session.ResourceOverlays, next); err != nil {
		return nil, fmt.Errorf("resource overlay config: %w", err)
	}
	if err := session.validateGroundItems(ruleset); err != nil {
		return nil, err
	}
	current, err := MergeDefinitionRegistries(sessionRegistries(session))
	if err != nil {
		return nil, err
	}
	for id, preset := range ruleset.Registry.Presets {
		if preset.AvatarAssetID != "" {
			if asset, exists := session.Assets[preset.AvatarAssetID]; !exists || !raster.IsCharacterArtworkAsset(asset) {
				return nil, fmt.Errorf("preset %q references unknown avatar asset %q", id, preset.AvatarAssetID)
			}
		}
	}
	if err := validateRulesetMediaAssets(session, ruleset); err != nil {
		return nil, err
	}
	if err := validateCampaignObstacleReferences(session.Scenes, ruleset); err != nil {
		return nil, err
	}
	updates, err := seedRulesetCharacters(session.CharacterInstances, session.Ruleset.Characters, ruleset, next)
	if err != nil {
		return nil, err
	}
	if len(session.CharacterInstances)+len(updates) > defs.MaxCharacterInstances {
		return nil, fmt.Errorf("character instances exceed limit %d", defs.MaxCharacterInstances)
	}
	for id, original := range session.CharacterInstances {
		instance, changed, err := projectDefinitionCharacter(session, original, original, current, next)
		if err != nil {
			return nil, fmt.Errorf("character instance %q: %w", id, err)
		}
		if changed {
			updates[id] = instance
		}
	}
	return updates, nil
}

func projectDefinitionCharacter(session *Session, original, instance CharacterInstance, current, next EffectiveRegistry) (CharacterInstance, bool, error) {
	changed := len(original.TimedEffects) != len(instance.TimedEffects)
	if _, exists := next.Presets[instance.PresetID]; instance.PresetID != "" && !exists {
		return instance, false, fmt.Errorf("Шаблон %q используется персонажем %q", instance.PresetID, instance.ID)
	}
	if current.statPlan != next.statPlan || current.mechanics != next.mechanics {
		projected, preserved, err := preserveResourceCurrents(original, current, instance, next, "")
		if err != nil {
			return instance, false, err
		}
		instance, changed = projected, changed || preserved
	}
	return instance, changed, ValidateCharacterInstance(instance, next)
}

func validateDefinitionState(session *Session, ruleset RulesetSnapshot, campaign CampaignRegistry) error {
	_, err := prepareDefinitionCharacters(session, ruleset, campaign)
	return err
}

func definitionReferences(session *Session, registry EffectiveRegistry, kind, definitionID string) []string {
	const maxReferences = 10
	references := make([]string, 0, maxReferences)
	add := func(reference string) {
		if len(references) < maxReferences && !slices.Contains(references, reference) {
			references = append(references, reference)
		}
	}
	switch kind {
	case definitionKindStat:
		for _, rule := range session.CombatSettings.TokenStates {
			if rule.StatID == definitionID {
				add("token_state:" + rule.ID)
			}
		}
		for actionID, action := range registry.Actions {
			for _, roll := range action.Rolls {
				if roll.ModifierStat == definitionID {
					add("action:" + actionID)
				}
			}
		}
		for presetID, preset := range registry.Presets {
			if _, exists := preset.Stats[definitionID]; exists {
				add("preset:" + presetID)
			}
		}
		for instanceID, instance := range session.CharacterInstances {
			if _, exists := instance.ResourceCurrent[definitionID]; exists {
				add("character:" + instanceID)
			}
			if instance.Materialized != nil {
				if _, exists := instance.Materialized.Stats[definitionID]; exists {
					add("character:" + instanceID)
				}
				if _, exists := instance.Materialized.ResourceInitial[definitionID]; exists {
					add("character:" + instanceID)
				}
			}
		}
	case definitionKindAction:
		for presetID, preset := range registry.Presets {
			if slices.Contains(preset.ActionIDs, definitionID) {
				add("preset:" + presetID)
			}
		}
		for instanceID, instance := range session.CharacterInstances {
			if instance.Materialized != nil && slices.Contains(instance.Materialized.ActionIDs, definitionID) {
				add("character:" + instanceID)
			}
		}
	case definitionKindPreset:
		for instanceID, instance := range session.CharacterInstances {
			if instance.PresetID == definitionID {
				add("character:" + instanceID)
			}
		}
	}
	sort.Strings(references)
	return references
}

func effectiveHasDefinition(registry EffectiveRegistry, kind, definitionID string) bool {
	switch kind {
	case definitionKindStat:
		_, ok := registry.Stats[definitionID]
		return ok
	case definitionKindAction:
		_, ok := registry.Actions[definitionID]
		return ok
	case definitionKindPreset:
		_, ok := registry.Presets[definitionID]
		return ok
	default:
		return false
	}
}

func definitionExistsInCampaign(registry CampaignRegistry, kind, definitionID string) bool {
	switch kind {
	case definitionKindStat:
		_, ok := registry.Stats[definitionID]
		return ok
	case definitionKindAction:
		_, ok := registry.Actions[definitionID]
		return ok
	case definitionKindPreset:
		_, ok := registry.Presets[definitionID]
		return ok
	default:
		return false
	}
}

func cloneEffectiveDefinitionIntoCampaign(candidate *CampaignRegistry, effective EffectiveRegistry, kind, sourceID, targetID string) error {
	switch kind {
	case definitionKindStat:
		definition, exists := effective.Stats[sourceID]
		if !exists {
			return errors.New("definition not found")
		}
		definition = defs.CloneStatDefinition(definition)
		definition.ID = targetID
		candidate.Stats[targetID] = definition
	case definitionKindAction:
		definition, exists := effective.Actions[sourceID]
		if !exists {
			return errors.New("definition not found")
		}
		definition = cloneActionDefinition(definition)
		definition.ID = targetID
		candidate.Actions[targetID] = definition
	case definitionKindPreset:
		definition, exists := effective.Presets[sourceID]
		if !exists {
			return errors.New("definition not found")
		}
		definition = clonePresetDefinition(definition)
		definition.ID = targetID
		candidate.Presets[targetID] = definition
	default:
		return errors.New("unknown definition kind")
	}
	return nil
}

func setCommandDefinition(candidate *CampaignRegistry, registries DefinitionRegistries, command Command) error {
	switch command.DefinitionKind {
	case definitionKindStat:
		if command.StatDefinition == nil || command.StatDefinition.ID != command.DefinitionID {
			return errors.New("stat definition and id are required")
		}
		candidate.Stats[command.DefinitionID] = defs.CloneStatDefinition(*command.StatDefinition)
	case definitionKindAction:
		if command.ActionDefinition == nil || command.ActionDefinition.ID != command.DefinitionID {
			return errors.New("action definition and id are required")
		}
		candidate.Actions[command.DefinitionID] = cloneActionDefinition(*command.ActionDefinition)
	case definitionKindPreset:
		if command.PresetDefinition == nil || command.PresetDefinition.ID != command.DefinitionID {
			return errors.New("preset definition and id are required")
		}
		inferred, err := WithInferredStatDefinitions(DefinitionRegistries{Ruleset: registries.Ruleset, Campaign: *candidate}, command.PresetDefinition.Stats)
		if err != nil {
			return err
		}
		*candidate = inferred
		candidate.Presets[command.DefinitionID] = clonePresetDefinition(*command.PresetDefinition)
	default:
		return errors.New("unknown definition kind")
	}
	return nil
}

func deleteCampaignDefinition(candidate *CampaignRegistry, kind, definitionID string) error {
	switch kind {
	case definitionKindStat:
		delete(candidate.Stats, definitionID)
	case definitionKindAction:
		delete(candidate.Actions, definitionID)
	case definitionKindPreset:
		delete(candidate.Presets, definitionID)
	default:
		return errors.New("unknown definition kind")
	}
	return nil
}

// applyDefinitionCommand is the compatibility entry point for both old UI command
// names. All writes target the single registry and preserve their TOML owner.
func applyDefinitionCommand(session *Session, command Command) (RulesetSnapshot, bool, error) {
	if command.ExpectedRegistryRevision == nil || *command.ExpectedRegistryRevision != session.RegistryRevision {
		return RulesetSnapshot{}, false, fmt.Errorf("stale registry revision: current is %d", session.RegistryRevision)
	}
	original, err := RulesetSnapshotWithSources(session.Ruleset)
	if err != nil {
		return RulesetSnapshot{}, false, err
	}
	if original.usesV04() {
		return RulesetSnapshot{}, false, errors.New("v0.4 definitions must be edited in their source TOML")
	}
	candidate := cloneRulesetSnapshot(original)
	current, err := MergeDefinitionRegistries(sessionRegistries(session))
	if err != nil {
		return RulesetSnapshot{}, false, err
	}
	kind, id := command.DefinitionKind, command.DefinitionID
	currentExists := effectiveHasDefinition(current, kind, id)
	changes := emptyCampaignRegistry()
	switch command.Type {
	case "definitionCreate":
		if currentExists {
			return RulesetSnapshot{}, false, fmt.Errorf("duplicate %s %q: already owned by %s", kind, id, mustDefinitionOwner(original, kind, id))
		}
		if err := setCommandDefinition(&changes, DefinitionRegistries{Ruleset: candidate.Registry}, command); err != nil {
			return RulesetSnapshot{}, false, err
		}
		if err := addGeneratedDefinitions(&candidate, changes); err != nil {
			return RulesetSnapshot{}, false, err
		}
	case "definitionDuplicate":
		targetID := command.DuplicateDefinitionID
		if !currentExists {
			return RulesetSnapshot{}, false, errors.New("source definition not found")
		}
		if targetID == "" || effectiveHasDefinition(current, kind, targetID) {
			return RulesetSnapshot{}, false, errors.New("duplicate target id is missing or already exists")
		}
		if err := cloneEffectiveDefinitionIntoCampaign(&changes, current, kind, id, targetID); err != nil {
			return RulesetSnapshot{}, false, err
		}
		if err := addGeneratedDefinitions(&candidate, changes); err != nil {
			return RulesetSnapshot{}, false, err
		}
	case "definitionUpdate":
		if !currentExists {
			return RulesetSnapshot{}, false, errors.New("definition not found")
		}
		if _, err := definitionFileOwner(candidate, kind, id); err != nil {
			return RulesetSnapshot{}, false, err
		}
		if kind == definitionKindStat && command.StatDefinition != nil {
			if old := current.Stats[id]; old.Type != command.StatDefinition.Type {
				if refs := definitionReferences(session, current, kind, id); len(refs) > 0 {
					return RulesetSnapshot{}, false, fmt.Errorf("cannot change type of referenced stat %q: %s", id, strings.Join(refs, ", "))
				}
			}
		}
		if err := setCommandDefinition(&changes, DefinitionRegistries{Ruleset: candidate.Registry}, command); err != nil {
			return RulesetSnapshot{}, false, err
		}
		// Preset stats not previously defined are generated in their own file.
		additions := emptyCampaignRegistry()
		for statID, stat := range changes.Stats {
			if _, exists := candidate.Registry.Stats[statID]; !exists {
				additions.Stats[statID] = stat
			}
		}
		if err := addGeneratedDefinitions(&candidate, additions); err != nil {
			return RulesetSnapshot{}, false, err
		}
		switch kind {
		case definitionKindStat:
			candidate.Registry.Stats[id] = changes.Stats[id]
		case definitionKindAction:
			candidate.Registry.Actions[id] = changes.Actions[id]
		case definitionKindPreset:
			candidate.Registry.Presets[id] = changes.Presets[id]
		default:
			return RulesetSnapshot{}, false, errors.New("unknown definition kind")
		}
	case "definitionDelete":
		if !currentExists {
			return RulesetSnapshot{}, false, errors.New("definition not found")
		}
		owner, err := definitionFileOwner(candidate, kind, id)
		if err != nil {
			return RulesetSnapshot{}, false, err
		}
		if refs := definitionReferences(session, current, kind, id); len(refs) > 0 {
			return RulesetSnapshot{}, false, fmt.Errorf("definition %q is referenced by %s", id, strings.Join(refs, ", "))
		}
		manifest := candidate.Files[owner]
		remove := func(ids []string) []string {
			next := make([]string, 0, len(ids))
			for _, item := range ids {
				if item != id {
					next = append(next, item)
				}
			}
			return next
		}
		switch kind {
		case definitionKindStat:
			delete(candidate.Registry.Stats, id)
			manifest.Stats = remove(manifest.Stats)
		case definitionKindAction:
			delete(candidate.Registry.Actions, id)
			manifest.Actions = remove(manifest.Actions)
		case definitionKindPreset:
			delete(candidate.Registry.Presets, id)
			manifest.Presets = remove(manifest.Presets)
		default:
			return RulesetSnapshot{}, false, errors.New("unknown definition kind")
		}
		candidate.Files[owner] = manifest
	default:
		return RulesetSnapshot{}, false, errors.New("unknown definition command")
	}
	if err := validateUnifiedDefinitionCandidate(session, candidate); err != nil {
		return RulesetSnapshot{}, false, err
	}
	return candidate, !equalRulesetRegistries(original.Registry, candidate.Registry), nil
}

func validateUnifiedDefinitionCandidate(session *Session, candidate RulesetSnapshot) error {
	if err := validateDefinitionState(session, candidate, emptyCampaignRegistry()); err != nil {
		return err
	}
	files := make(map[string]string, len(candidate.Files))
	for name := range candidate.Files {
		content, err := RenderRulesetFileTOML(candidate, name)
		if err != nil {
			return fmt.Errorf("render %q: %w", name, err)
		}
		files[name] = content
	}
	parsed, err := candidate.compileFiles(files, true)
	if err != nil {
		return err
	}
	if !equalRulesetRegistries(parsed.Registry, candidate.Registry) {
		return errors.New("TOML output differs from updated registry")
	}
	return nil
}

func campaignRegistriesEqual(left, right CampaignRegistry) bool {
	if len(left.Stats) != len(right.Stats) || len(left.Actions) != len(right.Actions) || len(left.Presets) != len(right.Presets) {
		return false
	}
	for id, definition := range left.Stats {
		if other, ok := right.Stats[id]; !ok || !equalStatDefinition(definition, other) {
			return false
		}
	}
	for id, definition := range left.Actions {
		if other, ok := right.Actions[id]; !ok || !equalActionDefinition(definition, other) {
			return false
		}
	}
	for id, definition := range left.Presets {
		if other, ok := right.Presets[id]; !ok || !equalPresetDefinition(definition, other) {
			return false
		}
	}
	return true
}

func (s *Server) definitionCommand(session *Session, peer *peer, command Command) {
	if session.Receipts == nil {
		session.Receipts = map[string]Receipt{}
	}
	stream := peer.member.ID + ":" + command.Client
	previousReceipt := session.Receipts[stream]
	encoded, _ := json.Marshal(command)
	sum := sha256.Sum256(encoded)
	digest := hex.EncodeToString(sum[:])
	ack := func(receipt Receipt) {
		s.send(peer, map[string]any{"type": "ack", "client": command.Client, "seq": command.Seq, "error": receipt.Error, "registryRevision": session.RegistryRevision})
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

	oldRuleset := cloneRulesetSnapshot(session.Ruleset)
	oldRevision, oldCharacterRevision, oldDirty := session.RegistryRevision, session.CharacterRevision, s.dirty
	oldCharacters := map[string]CharacterInstance{}
	var oldAssets map[string]raster.Asset
	issue := ""
	changed := false
	if !memberIsGM(peer.member) {
		issue = "Действие доступно ведущему"
	} else {
		candidate, candidateChanged, err := applyDefinitionCommand(session, command)
		if err != nil {
			issue = err.Error()
		} else if candidateChanged {
			updates, projectionErr := prepareDefinitionCharacters(session, candidate, emptyCampaignRegistry())
			if projectionErr != nil {
				issue = projectionErr.Error()
			} else if err := session.stageCombatBoundary(command, session.CombatSceneID, nil, true); err != nil {
				issue = err.Error()
			} else {
				for characterID, next := range updates {
					oldCharacters[characterID] = cloneCharacterInstance(session.CharacterInstances[characterID])
					session.CharacterInstances[characterID] = next
				}
				oldAssets = cloneAssetRegistry(session.Assets)
				session.Ruleset = candidate
				session.RegistryRevision++
				session.CharacterRevision++
				refreshAssetOrphans(session, time.Now())
				changed = true
			}
		}
	}
	session.Receipts[stream] = Receipt{Seq: command.Seq, Error: issue, Digest: digest, Updated: time.Now().Unix()}
	s.dirty = true
	if err := s.saveCampaignLocked(session); err != nil {
		s.finishCombatBoundary(session, false)
		if changed {
			session.Ruleset = oldRuleset
			for characterID, original := range oldCharacters {
				if original.ID == "" {
					delete(session.CharacterInstances, characterID)
				} else {
					session.CharacterInstances[characterID] = original
				}
			}
		}
		if oldAssets != nil {
			session.Assets = oldAssets
		}
		session.RegistryRevision, session.CharacterRevision, s.dirty = oldRevision, oldCharacterRevision, oldDirty
		if previousReceipt.Seq == 0 {
			delete(session.Receipts, stream)
		} else {
			session.Receipts[stream] = previousReceipt
		}
		s.send(peer, map[string]any{"type": "saveError", "client": command.Client, "seq": command.Seq, "message": "Не удалось сохранить definitions. Команда не подтверждена; будет повторена"})
		return
	}
	if s.pruneStoredReceipts(session, stream) {
		s.dirty = true
	}
	s.finishCombatBoundary(session, true)
	if issue == "" && changed {
		s.publishRegistryChanged(session)
		s.refreshCharacterWatches(session, nil, true)
	}
	ack(session.Receipts[stream])
}

func (s *Server) publishRegistryChanged(session *Session) {
	for _, scene := range session.Scenes {
		if session.sceneHasAreaModifiers(scene) {
			session.areaModifiersDirty = true
			break
		}
	}
	if len(session.PendingActions) != 0 {
		s.expireSessionActions(session, time.Now())
	}
	for peer := range s.peers {
		if peer.session == session.ID {
			msg := map[string]any{"type": "registryChanged", "registryRevision": session.RegistryRevision, "appearanceCatalog": session.appearanceRevision()}
			if !peerUsesPlayerProjection(peer) {
				msg["manualAreaOptions"] = manualAreaOptions(session)
				msg["obstaclePresets"] = obstaclePresetProjection(session.Ruleset)
				msg["obstacleOptions"] = obstacleEditorOptions(session.Ruleset)
			}
			scene := session.Scenes[peer.sceneID]
			if sceneVisible(scene, peer.member) && (!peer.playerPreview || scene.Published) {
				floorID := currentFloorForPeer(peer, scene)
				view := visionForPeer(session, scene, peer, floorID)
				msg["movementWalls"] = projectMovementWalls(session, scene, floorID, peer.region, view, peerUsesPlayerProjection(peer))
				msg["actionHints"] = peer.trackActionHints(projectActionHints(session, scene, floorID, peer.region, view, peerUsesPlayerProjection(peer)))
				msg["obstacleSceneId"] = scene.ID
				if scene.Floors[floorID].Obstacles != nil {
					msg["obstacleCollision"] = projectObstacles(session, scene, floorID, true)
				}
			}
			s.send(peer, msg)
			if sceneVisible(scene, peer.member) && (!peer.playerPreview || scene.Published) {
				s.sendMapState(session, scene, peer)
			}
		}
	}
	for _, scene := range session.Scenes {
		if scene.ObstacleSettings.FieldOfView || len(scene.Areas) > 0 {
			s.publishAreaState(session, scene)
		}
	}
	s.publishResourceOverlayConfig(session)
}

func readDefinitionDocument(w http.ResponseWriter, request *http.Request) ([]byte, bool) {
	request.Body = http.MaxBytesReader(w, request.Body, defs.MaxDefinitionDocumentBytes)
	data, err := io.ReadAll(request.Body)
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			fail(w, http.StatusRequestEntityTooLarge, "TOML превышает лимит 1 МиБ")
			return nil, false
		}
		fail(w, http.StatusBadRequest, "Не удалось прочитать TOML")
		return nil, false
	}
	return data, true
}

type rulesetUploadFile struct {
	Name    string `json:"name"`
	Content string `json:"content"`
}

type rulesetPackage struct {
	Files map[string]string
	Media map[string]string
}

type rulesetUploadPayload struct {
	Files []rulesetUploadFile `json:"files"`
	Media map[string]string   `json:"media,omitempty"`
}

func readRulesetDocuments(w http.ResponseWriter, request *http.Request) (map[string]string, bool) {
	packageData, ok := readRulesetPackage(w, request)
	return packageData.Files, ok
}

func readRulesetPackage(w http.ResponseWriter, request *http.Request) (rulesetPackage, bool) {
	if strings.HasPrefix(strings.ToLower(request.Header.Get("Content-Type")), "application/json") {
		request.Body = http.MaxBytesReader(w, request.Body, 4*MaxRulesetPackageBytes+(1<<20))
		var payload rulesetUploadPayload
		decoder := json.NewDecoder(request.Body)
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&payload); err != nil {
			var tooLarge *http.MaxBytesError
			if errors.As(err, &tooLarge) {
				fail(w, http.StatusRequestEntityTooLarge, "Пакет ruleset превышает лимит")
				return rulesetPackage{}, false
			}
			fail(w, http.StatusBadRequest, "Некорректный пакет ruleset")
			return rulesetPackage{}, false
		}
		if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
			fail(w, http.StatusBadRequest, "Некорректный пакет ruleset")
			return rulesetPackage{}, false
		}
		if len(payload.Files) > MaxRulesetFiles {
			fail(w, http.StatusBadRequest, fmt.Sprintf("Пакет ruleset может содержать не больше %d TOML-файлов", MaxRulesetFiles))
			return rulesetPackage{}, false
		}
		files := make(map[string]string, len(payload.Files))
		totalBytes := 0
		for _, file := range payload.Files {
			if err := validateRulesetFileName(file.Name); err != nil {
				fail(w, http.StatusBadRequest, err.Error())
				return rulesetPackage{}, false
			}
			if _, duplicate := files[file.Name]; duplicate {
				fail(w, http.StatusConflict, fmt.Sprintf("Файл %q передан дважды", file.Name))
				return rulesetPackage{}, false
			}
			totalBytes += len(file.Content)
			if totalBytes > MaxRulesetPackageBytes {
				fail(w, http.StatusRequestEntityTooLarge, "Пакет ruleset превышает лимит 1 МиБ")
				return rulesetPackage{}, false
			}
			files[file.Name] = file.Content
		}
		return rulesetPackage{Files: files, Media: payload.Media}, true
	}

	data, ok := readDefinitionDocument(w, request)
	if !ok {
		return rulesetPackage{}, false
	}
	name := request.URL.Query().Get("filename")
	if name == "" {
		name = "ruleset.toml"
	}
	if err := validateRulesetFileName(name); err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return rulesetPackage{}, false
	}
	return rulesetPackage{Files: map[string]string{name: string(data)}}, true
}

func rulesetDocumentsDigest(files map[string]string) string {
	hash := sha256.New()
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		_, _ = io.WriteString(hash, name)
		_, _ = hash.Write([]byte{0})
		_, _ = io.WriteString(hash, files[name])
		_, _ = hash.Write([]byte{0})
	}
	return hex.EncodeToString(hash.Sum(nil))
}

func definitionOperationKeyValid(key string) bool {
	if key == "" || !utf8.ValidString(key) || utf8.RuneCountInString(key) > maxDefinitionOperationKeyRunes || strings.TrimSpace(key) != key {
		return false
	}
	for _, runeValue := range key {
		if unicode.IsControl(runeValue) {
			return false
		}
	}
	return true
}

func parseDefinitionApplyParameters(request *http.Request) (uint64, string, string, error) {
	revision, err := strconv.ParseUint(request.URL.Query().Get("expectedRevision"), 10, 64)
	if err != nil || revision == 0 {
		return 0, "", "", errors.New("expectedRevision is required")
	}
	digest := request.URL.Query().Get("digest")
	if len(digest) != sha256.Size*2 {
		return 0, "", "", errors.New("preview digest is required")
	}
	if _, err := hex.DecodeString(digest); err != nil {
		return 0, "", "", errors.New("preview digest is invalid")
	}
	key := request.URL.Query().Get("key")
	if !definitionOperationKeyValid(key) {
		return 0, "", "", errors.New("idempotency key is invalid")
	}
	return revision, digest, key, nil
}

func (s *Server) authorizeDefinitionsRequest(w http.ResponseWriter, request *http.Request) bool {
	var allowed, stopping bool
	s.owned(func() {
		_, member := s.auth(request)
		allowed, stopping = memberIsGM(member), s.stopping
	})
	if !allowed {
		fail(w, http.StatusForbidden, "Нужны права ведущего")
		return false
	}
	if stopping {
		fail(w, http.StatusServiceUnavailable, "Сервер останавливается")
		return false
	}
	return true
}

func (s *Server) readDefinitions(w http.ResponseWriter, request *http.Request) {
	s.campaignHTTP(w, request, func(w http.ResponseWriter) {
		session, member := s.auth(request)
		if !memberIsGM(member) {
			fail(w, http.StatusForbidden, "Нужны права ведущего")
			return
		}
		effective, err := MergeDefinitionRegistries(sessionRegistries(session))
		if err != nil {
			fail(w, http.StatusInternalServerError, "Registry повреждён")
			return
		}
		ruleset, err := RulesetSnapshotWithSources(session.Ruleset)
		if err != nil {
			fail(w, http.StatusInternalServerError, "Не удалось подготовить ruleset для редактирования")
			return
		}
		reply(w, definitionRegistryResponse{
			RegistryRevision:    session.RegistryRevision,
			ObjectCatalog:       objectCatalogForEditor(effective, session.ItemArtwork, session.EffectArtwork),
			Ruleset:             ruleset,
			ArtworkWarnings:     rulesetArtworkWarnings(session.Ruleset, session.Assets),
			Campaign:            emptyCampaignRegistry(),
			Effective:           effective,
			ExecutionDiagnostic: ruleset.executionDiagnostic(),
			RulesetWarnings:     ruleset.effectPriorityWarnings(),
		})
	})
}

func writeDefinitionsTOML(w http.ResponseWriter, data []byte, filename string) {
	w.Header().Set("Content-Type", "application/toml; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename=%q`, filename))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func (s *Server) exportRulesetDefinitions(w http.ResponseWriter, request *http.Request) {
	s.campaignHTTP(w, request, func(w http.ResponseWriter) {
		session, member := s.auth(request)
		if !memberIsGM(member) {
			fail(w, http.StatusForbidden, "Нужны права ведущего")
			return
		}
		if !rulesetInstalled(session.Ruleset) {
			fail(w, http.StatusNotFound, "Ruleset не установлен")
			return
		}
		data, err := ExportRulesetSnapshotTOML(session.Ruleset)
		if err != nil {
			fail(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeDefinitionsTOML(w, data, "ruleset.toml")
	})
}

func rulesetInstalled(snapshot RulesetSnapshot) bool {
	return len(snapshot.Files) != 0 || len(snapshot.Media) != 0 || rulesetSnapshotHasContent(snapshot)
}

func prepareRulesetInstall(session *Session, snapshot RulesetSnapshot) (Session, *rulesetReplacementImpact, error) {
	next := *session
	next.Ruleset = snapshot
	next.CharacterInstances = maps.Clone(session.CharacterInstances)
	next.CharacterSources = maps.Clone(session.CharacterSources)
	registry, err := MergeDefinitionRegistries(DefinitionRegistries{Ruleset: snapshot.Registry})
	if err != nil {
		return next, nil, err
	}
	if err = validateRulesetMediaAssets(session, snapshot); err != nil {
		return next, nil, err
	}
	if err = validateCampaignObstacleReferences(session.Scenes, snapshot); err != nil {
		return next, nil, err
	}
	if err = session.validateGroundItems(snapshot); err != nil {
		return next, nil, err
	}
	removeWithoutScenes := len(session.Scenes) == 0 && len(snapshot.Files) == 0 && !rulesetSnapshotHasContent(snapshot)
	removed, overlays, err := prepareRulesetReplacement(session, &next, registry, nil, nil, removeWithoutScenes)
	if err != nil {
		return next, nil, err
	}
	created, err := seedRulesetTransitionCharacters(session, &next, registry, removed, true)
	if err != nil {
		return next, nil, err
	}
	maps.Copy(next.CharacterInstances, created)
	validation := next
	validation.Scenes, validation.CombatSceneID = nil, ""
	if err = validateSessionCharacterState(&validation); err != nil {
		return next, nil, err
	}
	return next, planRulesetImpact(session, snapshot, removed, overlays, nil), nil
}

func (s *Server) previewRulesetInstall(w http.ResponseWriter, request *http.Request) {
	if !s.authorizeDefinitionsRequest(w, request) {
		return
	}
	packageData, ok := readRulesetPackage(w, request)
	if !ok {
		return
	}
	requestDigest := rulesetPackageDigest(packageData)
	s.campaignHTTP(w, request, func(w http.ResponseWriter) {
		session, member := s.auth(request)
		if !memberIsGM(member) {
			fail(w, http.StatusForbidden, "Нужны права ведущего")
			return
		}
		if packageData.Media == nil {
			packageData.Media = session.Ruleset.Media // TOML-only clients preserve ownership.
		}
		snapshot, err := session.Ruleset.compilePackage(packageData)
		var impact *rulesetReplacementImpact
		if err == nil {
			_, impact, err = prepareRulesetInstall(session, snapshot)
		}
		if err != nil {
			var conflict *RulesetDefinitionConflictError
			if errors.As(err, &conflict) {
				fail(w, http.StatusConflict, err.Error())
			} else {
				fail(w, http.StatusBadRequest, err.Error())
			}
			return
		}
		copy := cloneRulesetSnapshot(snapshot)
		diff := diffRulesetSnapshots(session.Ruleset, snapshot)
		reply(w, definitionPreviewResponse{
			Digest:              requestDigest,
			RegistryRevision:    session.RegistryRevision,
			RulesetDiff:         &diff,
			Ruleset:             &copy,
			ArtworkWarnings:     rulesetArtworkWarnings(snapshot, session.Assets),
			ExecutionDiagnostic: snapshot.executionDiagnostic(),
			RulesetWarnings:     snapshot.effectPriorityWarnings(),
			ReplacementImpact:   impact,
		})
	})
}

func cloneDefinitionOperationReceipts(receipts map[string]DefinitionOperationReceipt) map[string]DefinitionOperationReceipt {
	result := make(map[string]DefinitionOperationReceipt, len(receipts))
	for key, receipt := range receipts {
		copy := receipt
		if receipt.Result.RulesetMetadata != nil {
			metadata := *receipt.Result.RulesetMetadata
			copy.Result.RulesetMetadata = &metadata
		}
		result[key] = copy
	}
	return result
}

func pruneDefinitionOperationReceipts(receipts map[string]DefinitionOperationReceipt, keep string) {
	if len(receipts) <= maxDefinitionOperationReceipts {
		return
	}
	type operationAge struct {
		key     string
		updated int64
	}
	items := make([]operationAge, 0, len(receipts))
	for key, receipt := range receipts {
		if key != keep {
			items = append(items, operationAge{key: key, updated: receipt.Updated})
		}
	}
	sort.Slice(items, func(i, j int) bool { return items[i].updated < items[j].updated })
	for index := 0; len(receipts) > maxDefinitionOperationReceipts && index < len(items); index++ {
		delete(receipts, items[index].key)
	}
}

func validateDefinitionOperationReceipts(receipts map[string]DefinitionOperationReceipt) error {
	if len(receipts) > maxDefinitionOperationReceipts {
		return errors.New("definition operation receipts exceed limit")
	}
	for key, receipt := range receipts {
		if !definitionOperationKeyValid(key) || len(receipt.Digest) != sha256.Size*2 || receipt.Result.RegistryRevision == 0 || receipt.Kind != receipt.Result.Kind {
			return errors.New("invalid definition operation receipt")
		}
		if _, err := hex.DecodeString(receipt.Digest); err != nil {
			return errors.New("invalid definition operation digest")
		}
		if receipt.Kind != definitionOperationRulesetInstall {
			return errors.New("invalid definition operation kind")
		}
	}
	return nil
}

func (s *Server) applyRulesetInstall(w http.ResponseWriter, request *http.Request) {
	const kind = definitionOperationRulesetInstall
	if !s.authorizeDefinitionsRequest(w, request) {
		return
	}
	expectedRevision, expectedDigest, clientKey, err := parseDefinitionApplyParameters(request)
	if err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	candidatePackage, ok := readRulesetPackage(w, request)
	if !ok {
		return
	}
	actualDigest := rulesetPackageDigest(candidatePackage)
	if actualDigest != expectedDigest {
		fail(w, http.StatusConflict, "Документ не совпадает с результатом проверки")
		return
	}

	s.campaignHTTP(w, request, func(w http.ResponseWriter) {
		session, member := s.auth(request)
		if !memberIsGM(member) {
			fail(w, http.StatusForbidden, "Нужны права ведущего")
			return
		}
		operationKey := clientKey
		if receipt, exists := session.DefinitionOperations[operationKey]; exists {
			if receipt.Kind != kind || receipt.Digest != actualDigest {
				fail(w, http.StatusConflict, "Ключ операции уже использован с другим документом")
				return
			}
			reply(w, receipt.Result)
			return
		}
		if expectedRevision != session.RegistryRevision {
			fail(w, http.StatusConflict, fmt.Sprintf("Устаревшая registry revision: текущая %d", session.RegistryRevision))
			return
		}

		oldRuleset := session.Ruleset
		oldOperations := cloneDefinitionOperationReceipts(session.DefinitionOperations)
		oldCharacters, oldSources, oldOverlays := session.CharacterInstances, session.CharacterSources, session.ResourceOverlays
		oldCombatSettings := session.CombatSettings
		oldRevision, oldCharacterRevision, oldDirty := session.RegistryRevision, session.CharacterRevision, s.dirty
		result := DefinitionApplyResult{Kind: kind}
		if candidatePackage.Media == nil {
			candidatePackage.Media = session.Ruleset.Media
		}
		snapshot, parseErr := session.Ruleset.compilePackage(candidatePackage)
		var next Session
		var impact *rulesetReplacementImpact
		if parseErr == nil {
			next, impact, parseErr = prepareRulesetInstall(session, snapshot)
		}
		if parseErr != nil {
			var conflict *RulesetDefinitionConflictError
			if errors.As(parseErr, &conflict) {
				fail(w, http.StatusConflict, parseErr.Error())
			} else {
				fail(w, http.StatusBadRequest, parseErr.Error())
			}
			return
		}
		if session.battle != nil && session.battle.Open != "" {
			fail(w, http.StatusConflict, "Сначала завершите ожидающее действие")
			return
		}
		if !impact.confirmed(request.URL.Query().Get("impactDigest")) {
			fail(w, http.StatusConflict, "Последствия замены не подтверждены или изменились: повторите проверку")
			return
		}
		oldAssets := cloneAssetRegistry(session.Assets)
		session.Ruleset = snapshot
		session.CharacterInstances, session.CharacterSources, session.ResourceOverlays = next.CharacterInstances, next.CharacterSources, next.ResourceOverlays
		session.CombatSettings = next.CombatSettings
		rollbackScenes, commitScenes := impact.stageSceneCleanup(session)
		refreshAssetOrphans(session, time.Now())
		if snapshot.Metadata != (RulesetMetadata{}) {
			metadata := snapshot.Metadata
			result.RulesetMetadata = &metadata
		}
		session.RegistryRevision++
		session.CharacterRevision++
		result.RegistryRevision = session.RegistryRevision
		result.ExecutionDiagnostic = session.Ruleset.executionDiagnostic()
		session.DefinitionOperations[operationKey] = DefinitionOperationReceipt{Kind: kind, Digest: actualDigest, Result: result, Updated: time.Now().Unix()}
		pruneDefinitionOperationReceipts(session.DefinitionOperations, operationKey)
		s.dirty = true
		if err := s.saveCampaignLocked(session); err != nil {
			rollbackScenes()
			session.Ruleset = oldRuleset
			session.DefinitionOperations = oldOperations
			session.CharacterInstances, session.CharacterSources, session.ResourceOverlays = oldCharacters, oldSources, oldOverlays
			session.CombatSettings = oldCombatSettings
			session.Assets = oldAssets
			session.RegistryRevision, session.CharacterRevision, s.dirty = oldRevision, oldCharacterRevision, oldDirty
			fail(w, http.StatusInternalServerError, "Ошибка сохранения definitions")
			return
		}
		session.rebuildTimedRecipients(time.Now())
		commitScenes(s)
		s.publishRegistryChanged(session)
		s.refreshCharacterWatches(session, nil, true)
		reply(w, result)
	})
}

// readCurrentRulesetFile renders only the requested TOML file, without
// rewriting persisted originals or serializing all files for the UI list.
func (s *Server) readCurrentRulesetFile(w http.ResponseWriter, r *http.Request) {
	s.campaignHTTP(w, r, func(w http.ResponseWriter) {
		session, member := s.auth(r)
		if !memberIsGM(member) {
			fail(w, http.StatusForbidden, "Нужны права ведущего")
			return
		}
		name := r.URL.Query().Get("name")
		var source string
		var err error
		source, err = RenderRulesetFileTOML(session.Ruleset, name)
		if err != nil {
			fail(w, http.StatusConflict, err.Error())
			return
		}
		w.Header().Set("Content-Type", "application/toml; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = io.WriteString(w, source)
	})
}

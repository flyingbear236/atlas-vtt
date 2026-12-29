package server

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"

	defs "planar/internal/definition"
	"planar/internal/maptools"
	"planar/internal/raster"
)

// CharacterEditPayload replaces the complete mechanical state in one persisted command.
// It is submitted only by the GM. ResourceCurrent remains separate from materialization.
type CharacterEditPayload struct {
	ExpectedCharacterRevision uint64                    `json:"expectedCharacterRevision"`
	ExpectedInstance          *CharacterInstance        `json:"expectedInstance"`
	ExpectedRegistryRevision  uint64                    `json:"expectedRegistryRevision"`
	Name                      string                    `json:"name"`
	Description               *string                   `json:"description,omitempty"`
	Stats                     map[string]defs.StatValue `json:"stats"`
	ResourceInitial           map[string]defs.StatValue `json:"resourceInitial"`
	ResourceCurrent           map[string]defs.StatValue `json:"resourceCurrent"`
	ActionIDs                 []string                  `json:"actionIds"`
	Definitions               []defs.StatDefinition     `json:"definitions,omitempty"`
	ResetAvatar               bool                      `json:"resetAvatar,omitempty"`
	AvatarAssetID             string                    `json:"avatarAssetId,omitempty"`
	ArtworkPath               string                    `json:"artworkPath,omitempty"`
	PlaceholderAvatar         bool                      `json:"placeholderAvatar,omitempty"`
}

// Description already exists as a custom v0.4 character field. Keep a single
// persisted value, preserving all other immutable ruleset fields.
func characterDescription(instance CharacterInstance) string {
	if instance.V04 == nil {
		return ""
	}
	value, _ := instance.V04.Values()["description"].(string)
	return value
}

func setCharacterDescription(instance *CharacterInstance, description *string, registries ...EffectiveRegistry) (bool, error) {
	if description == nil {
		return false, nil
	}
	value := strings.TrimSpace(*description)
	if err := defs.ValidateText("character description", value, defs.MaxDefinitionDescriptionRunes, true); err != nil {
		return false, err
	}
	view := *instance
	if len(registries) != 0 {
		view = effectiveCharacterConfig(view, registries[0])
	}
	if value == characterDescription(view) {
		return false, nil
	}
	fields := map[string]any{}
	if view.V04 != nil {
		maps.Copy(fields, view.V04.Values())
	}
	fields["description"] = value
	next, err := defs.NewRulesetFields(fields)
	if err != nil {
		return false, err
	}
	instance.V04 = next
	instance.InheritFields = false
	return true, nil
}

func applyCharacterEdit(session *Session, command Command, registry EffectiveRegistry, mutation *characterMutation) error {
	draft := command.CharacterEdit
	if draft == nil {
		return errors.New("character edit payload is required")
	}
	if draft.ExpectedRegistryRevision != session.RegistryRevision {
		return errors.New("character or registry changed; reload before saving")
	}
	existing, ok := session.CharacterInstances[command.CharacterID]
	if !ok {
		return errors.New("character not found")
	}
	if draft.ExpectedInstance == nil || draft.ExpectedInstance.ID != command.CharacterID {
		return errors.New("expected character snapshot is required")
	}
	originalJSON, err := json.Marshal(existing)
	if err != nil {
		return err
	}
	// Artwork can be saved independently while the character form is open.
	expected := storedCharacterConfig(*draft.ExpectedInstance)
	expected.PortraitAssetID, expected.PortraitPath, expected.PortraitText = existing.PortraitAssetID, existing.PortraitPath, existing.PortraitText
	if !draft.ResetAvatar && !draft.PlaceholderAvatar && draft.AvatarAssetID == "" && draft.ArtworkPath == "" {
		expected.AvatarAssetID, expected.ArtworkPath = existing.AvatarAssetID, existing.ArtworkPath
	}
	expected.Hotkeys = existing.Hotkeys
	expected.ReactionPolicies = existing.ReactionPolicies
	expectedJSON, err := json.Marshal(expected)
	if err != nil {
		return err
	}
	if !bytes.Equal(originalJSON, expectedJSON) {
		return errors.New("character changed; reload before saving")
	}

	editLimit := defs.MaxStatsPerCharacter
	if registry.statPlan != nil {
		editLimit = defs.MaxStatsPerRegistry // the form may echo every ruleset default
	}
	if len(draft.Definitions) > defs.MaxStatsPerRegistry || len(draft.Stats)+len(draft.ResourceInitial) > editLimit || len(draft.ResourceCurrent) > editLimit || len(draft.ActionIDs) > defs.MaxActionsPerCharacter {
		return errors.New("character edit exceeds limits")
	}
	campaign := emptyCampaignRegistry()
	if campaign.Stats == nil {
		campaign.Stats = map[string]defs.StatDefinition{}
	}
	for _, definition := range draft.Definitions {
		if definition.Type == defs.StatTypeNumber {
			return errors.New("new fractional stats are unsupported")
		}
		if err := defs.ValidateStatDefinition(definition); err != nil {
			return err
		}
		if _, exists := registry.Stats[definition.ID]; exists {
			return fmt.Errorf("stat %q already exists", definition.ID)
		}
		if _, exists := campaign.Stats[definition.ID]; exists {
			return fmt.Errorf("stat %q duplicated", definition.ID)
		}
		campaign.Stats[definition.ID] = definition
	}
	if len(draft.Definitions) > 0 {
		merged, err := MergeDefinitionRegistries(DefinitionRegistries{Ruleset: session.Ruleset.Registry, Campaign: campaign})
		if err != nil {
			return err
		}
		registry = merged
	}
	for id, value := range draft.Stats {
		definition, ok := registry.Stats[id]
		if !ok || definition.IsResource() {
			return fmt.Errorf("unknown characteristic %q", id)
		}
		if err := defs.ValidateStatValueForDefinition(definition, value); err != nil {
			return err
		}
	}
	for id, value := range draft.ResourceInitial {
		definition, ok := registry.Stats[id]
		if !ok || !definition.IsResource() {
			return fmt.Errorf("unknown tracked characteristic %q", id)
		}
		if err := defs.ValidateStatValueForDefinition(definition, value); err != nil {
			return err
		}
	}
	for id, value := range draft.ResourceCurrent {
		definition, ok := registry.Stats[id]
		if !ok || !definition.IsResource() {
			return fmt.Errorf("unknown tracked characteristic %q", id)
		}
		if _, hasInitial := draft.ResourceInitial[id]; !hasInitial && definition.V04 == nil {
			return fmt.Errorf("missing initial value for %q", id)
		}
		if err := defs.ValidateStatValueForDefinition(definition, value); err != nil {
			return err
		}
	}
	seen := make(map[string]bool, len(draft.ActionIDs))
	for _, id := range draft.ActionIDs {
		if _, exists := registry.Actions[id]; !exists || seen[id] {
			return fmt.Errorf("unknown or duplicated action %q", id)
		}
		seen[id] = true
	}
	name := strings.TrimSpace(draft.Name)
	if err := defs.ValidateText("character name", name, defs.MaxDefinitionNameRunes, true); err != nil {
		return err
	}
	instance := cloneCharacterInstance(existing)
	instance.Name = name
	if _, err := setCharacterDescription(&instance, draft.Description, registry); err != nil {
		return err
	}
	var preset *CharacterPresetDefinition
	if instance.Materialized == nil && instance.PresetID != "" {
		p, exists := registry.Presets[instance.PresetID]
		if !exists {
			return fmt.Errorf("unknown preset %q", instance.PresetID)
		}
		preset = &p
	}
	originalState := characterSourceState(existing, preset, registry)
	stats, initial := defs.CloneStatValues(draft.Stats), defs.CloneStatValues(draft.ResourceInitial)
	var displayedResources map[string]EffectiveResource
	if registry.statPlan != nil {
		displayed, err := EffectiveCharacterState(existing, preset, registry)
		if err != nil {
			return err
		}
		displayedResources = displayed.Resources
		for id, def := range registry.Stats {
			if def.V04 == nil {
				continue
			}
			submitted := stats
			shown := displayed.Stats[id]
			source, hasSource := originalState.Stats[id]
			if def.IsResource() {
				submitted = initial
				shown = displayed.Resources[id].Initial
				resource, exists := originalState.Resources[id]
				source, hasSource = resource.Initial, exists
			}
			if v, ok := submitted[id]; ok {
				if v == shown {
					if hasSource {
						submitted[id] = source
					} else {
						delete(submitted, id)
					}
				} else if err := validateStatBase(def, v); err != nil {
					return err
				}
			}
		}
	}
	originalInitial := make(map[string]defs.StatValue, len(originalState.Resources))
	for id, resource := range originalState.Resources {
		originalInitial[id] = resource.Initial
	}
	changedMechanics := len(draft.Definitions) > 0 ||
		!maps.Equal(originalState.Stats, stats) ||
		!maps.Equal(originalInitial, initial) ||
		!slices.Equal(originalState.ActionIDs, draft.ActionIDs)
	if changedMechanics {
		instance = MaterializeCharacter(instance, preset, registry)
		instance.Materialized = &CharacterMechanicalState{
			Stats:           stats,
			ResourceInitial: initial,
			ActionIDs:       append([]string(nil), draft.ActionIDs...),
		}
	}
	instance.ResourceCurrent = make(map[string]defs.StatValue, len(draft.ResourceCurrent))
	for id, current := range existing.ResourceCurrent {
		if registry.Stats[id].V04 != nil {
			instance.ResourceCurrent[id] = current
		}
	}
	for id, current := range draft.ResourceCurrent {
		if previous, ok := displayedResources[id]; ok && registry.Stats[id].V04 != nil && current == previous.Current {
			continue
		}
		if registry.Stats[id].V04 != nil || current != draft.ResourceInitial[id] {
			instance.ResourceCurrent[id] = current
		}
	}
	artworkChanges := 0
	if draft.ResetAvatar {
		artworkChanges++
	}
	if draft.PlaceholderAvatar {
		artworkChanges++
	}
	if draft.ArtworkPath != "" {
		artworkChanges++
	}
	if draft.AvatarAssetID != "" {
		artworkChanges++
	}
	if artworkChanges > 1 {
		return errors.New("only one avatar operation is allowed")
	}
	if draft.ArtworkPath != "" {
		if err := validateRulesetMediaPath(draft.ArtworkPath); err != nil {
			return err
		}
		assetID, exists := session.Ruleset.Media[draft.ArtworkPath]
		if !exists || !raster.IsCharacterArtworkAsset(session.Assets[assetID]) {
			return errors.New("artwork path is not registered in media")
		}
		instance.ArtworkPath = draft.ArtworkPath
		instance.AvatarAssetID = nil
	} else if draft.PlaceholderAvatar {
		instance = WithAvatarOverride(instance, "")
	} else if draft.AvatarAssetID != "" {
		asset, exists := session.Assets[draft.AvatarAssetID]
		if !exists || !raster.IsCharacterArtworkAsset(asset) {
			return errors.New("prepared avatar is not available")
		}
		instance = WithAvatarOverride(instance, draft.AvatarAssetID)
	} else if draft.ResetAvatar {
		instance = ResetAvatarOverride(instance)
	}

	if len(draft.Definitions) > 0 {
		if err := mutation.setCampaign(campaign); err != nil {
			return err
		}
	}
	mutation.setInstance(instance)
	if artworkChanges > 0 {
		mutation.refreshAssets()
	}
	mutation.resultCharacterID = command.CharacterID
	return nil
}

// The returned configuration borrows immutable preset data. Never persist or
// mutate this view: copy only the block being changed on the stored instance.
func effectiveCharacterConfig(instance CharacterInstance, registry EffectiveRegistry) CharacterInstance {
	p := registry.Presets[instance.PresetID]
	if instance.InheritInventory {
		instance.Inventory = p.Inventory
	}
	if instance.InheritEffects {
		instance.EffectIDs = p.EffectIDs
	}
	if instance.InheritFields {
		instance.V04 = p.V04
	}
	return instance
}

func ownCharacterInventory(instance CharacterInstance, registry EffectiveRegistry) CharacterInstance {
	instance.Inventory = slices.Clone(effectiveCharacterConfig(instance, registry).Inventory)
	instance.InheritInventory = false
	return instance
}

func ownCharacterEffects(instance CharacterInstance, registry EffectiveRegistry) CharacterInstance {
	instance.EffectIDs = slices.Clone(effectiveCharacterConfig(instance, registry).EffectIDs)
	instance.InheritEffects = false
	return instance
}

func ownCharacterFields(instance CharacterInstance, registry EffectiveRegistry) CharacterInstance {
	if instance.InheritFields {
		instance.V04 = registry.Presets[instance.PresetID].V04
		instance.InheritFields = false
	}
	return instance
}

// A wire snapshot includes the effective inventory for existing clients. Strip
// derived fields before comparing an optimistic edit against stored state.
func storedCharacterConfig(instance CharacterInstance) CharacterInstance {
	if instance.InheritInventory {
		instance.Inventory = nil
	}
	if instance.InheritEffects {
		instance.EffectIDs = nil
	}
	if instance.InheritFields {
		instance.V04 = nil
	}
	return instance
}

const (
	resourceOverlayTop    = "top"
	resourceOverlayBottom = "bottom"
	resourceOverlayText   = "text"
	resourceOverlayBar    = "bar"
	maxResourceOverlays   = 4
)

var resourceOverlayColorPattern = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

type ResourceOverlayConfig struct {
	StatID   string `json:"statId"`
	Enabled  bool   `json:"enabled"`
	Position string `json:"position"`
	Slot     int    `json:"slot"`
	ShowName bool   `json:"showName"`
	Color    string `json:"color"`
	Mode     string `json:"mode"`
}

type CharacterDisplay struct {
	ID           string                       `json:"id"`
	Resources    map[string]EffectiveResource `json:"resources"`
	CombatStatus *CombatStatus                `json:"combatStatus,omitempty"`
	EffectNames  *tokenEffectNames            `json:"effectNames,omitempty"`

	MovementLinked  bool `json:"movementLinked,omitempty"`
	MovementPassage bool `json:"movementPassage,omitempty"`
}

func cloneResourceOverlayConfig(config []ResourceOverlayConfig) []ResourceOverlayConfig {
	return append([]ResourceOverlayConfig{}, config...)
}

func validateResourceOverlayConfig(config []ResourceOverlayConfig, registry EffectiveRegistry) error {
	if len(config) > maxResourceOverlays {
		return fmt.Errorf("resource overlays exceed limit %d", maxResourceOverlays)
	}
	slots := map[string]string{}
	stats := map[string]bool{}
	enabled := 0
	for _, item := range config {
		if !item.Enabled {
			continue
		}
		enabled++
		definition, exists := registry.Stats[item.StatID]
		if !exists || !definition.IsResource() {
			return fmt.Errorf("stat %q is not a resource", item.StatID)
		}
		if stats[item.StatID] {
			return fmt.Errorf("resource %q is configured more than once", item.StatID)
		}
		stats[item.StatID] = true
		if item.Position != resourceOverlayTop && item.Position != resourceOverlayBottom {
			return fmt.Errorf("resource %q has invalid position", item.StatID)
		}
		if item.Slot != 1 && item.Slot != 2 {
			return fmt.Errorf("resource %q has invalid slot", item.StatID)
		}
		key := fmt.Sprintf("%s/%d", item.Position, item.Slot)
		if prior := slots[key]; prior != "" {
			return fmt.Errorf("resources %q and %q use the same slot", prior, item.StatID)
		}
		slots[key] = item.StatID
		if !resourceOverlayColorPattern.MatchString(item.Color) {
			return fmt.Errorf("resource %q has invalid color", item.StatID)
		}
		switch definition.Type {
		case defs.StatTypeNumber, defs.StatTypeInteger:
			if item.Mode != resourceOverlayText && item.Mode != resourceOverlayBar {
				return fmt.Errorf("resource %q has invalid display mode", item.StatID)
			}
		case defs.StatTypeBoolean, defs.StatTypeString:
			if item.Mode != resourceOverlayText {
				return fmt.Errorf("resource %q supports text mode only", item.StatID)
			}
		default:
			return fmt.Errorf("resource %q has unsupported type", item.StatID)
		}
	}
	if enabled > maxResourceOverlays {
		return fmt.Errorf("resource overlays exceed limit %d", maxResourceOverlays)
	}
	return nil
}

func resourceOverlayDefinitions(registry EffectiveRegistry, config []ResourceOverlayConfig, all bool) map[string]defs.StatDefinition {
	configured := map[string]bool{}
	for _, item := range config {
		if item.Enabled {
			configured[item.StatID] = true
		}
	}
	definitions := map[string]defs.StatDefinition{}
	for statID, definition := range registry.Stats {
		if definition.IsResource() && (all || configured[statID]) {
			definitions[statID] = defs.CloneStatDefinition(definition)
		}
	}
	return definitions
}

func characterDisplayForConfig(session *Session, registry EffectiveRegistry, characterID string, diagnostics ...*Server) (CharacterDisplay, bool) {
	return characterDisplayForCombatRules(session, registry, characterID, session.tokenStateRules(registry), diagnostics...)
}

func characterDisplayForCombatRules(session *Session, registry EffectiveRegistry, characterID string, rules []maptools.TokenStateRule, diagnostics ...*Server) (CharacterDisplay, bool) {
	instance, exists := session.CharacterInstances[characterID]
	if !exists {
		return CharacterDisplay{}, false
	}
	display := CharacterDisplay{ID: characterID, Resources: map[string]EffectiveResource{}}
	var preset CharacterPresetDefinition
	if instance.Materialized == nil && instance.PresetID != "" {
		preset = registry.Presets[instance.PresetID]
	}
	var computed *EffectiveCharacter
	project := func() error {
		if computed != nil {
			return nil
		}
		state, err := tokenStateProjection(instance, &preset, registry, rules)
		if err != nil {
			return err
		}
		computed = &state
		return nil
	}
	for _, item := range session.ResourceOverlays {
		if !item.Enabled {
			continue
		}
		if registry.Stats[item.StatID].V04 != nil {
			if computed == nil {
				if err := project(); err != nil {
					if len(diagnostics) > 0 {
						diagnostics[0].diagnosticProjectionFailure("character.resource_projection_failed", session, characterID, err)
					}
					return CharacterDisplay{}, false
				}
			}
			display.Resources[item.StatID] = computed.Resources[item.StatID]
			continue
		}
		var initial defs.StatValue
		var present bool
		if instance.Materialized != nil {
			initial, present = instance.Materialized.ResourceInitial[item.StatID]
		} else {
			initial, present = preset.Stats[item.StatID]
		}
		if !present {
			continue
		}
		current := initial
		if value, overridden := instance.ResourceCurrent[item.StatID]; overridden {
			current = value
		}
		display.Resources[item.StatID] = EffectiveResource{Current: current, Initial: initial}
	}
	if len(rules) > 0 {
		if err := project(); err != nil {
			if len(diagnostics) > 0 {
				diagnostics[0].diagnosticProjectionFailure("character.token_state_projection_failed", session, characterID, err)
			}
			return CharacterDisplay{}, false
		}
		display.CombatStatus = combatStatusFor(rules, *computed)
	}
	return display, true
}

func characterDisplaysForViewer(session *Session, registry EffectiveRegistry, tokens map[string]Token, member *Member, preview bool) map[string]CharacterDisplay {
	displays := map[string]CharacterDisplay{}
	rules := session.tokenStateRules(registry)
	shared := len(session.ResourceOverlays) > 0 || len(rules) > 0
	if !shared && len(registry.Effects) == 0 {
		return displays
	}
	for _, token := range tokens {
		characterID := token.CharacterInstanceID
		if characterID == "" {
			continue
		}
		if _, exists := displays[characterID]; exists {
			continue
		}
		inspect := len(registry.Effects) > 0 && canInspectTokenEffects(session, member, preview, characterID)
		if !shared && !inspect {
			continue
		}
		if display, exists := characterDisplayForCombatRules(session, registry, characterID, rules); exists {
			if inspect {
				display.EffectNames = tokenEffectNamesForCharacter(registry, session.CharacterInstances[characterID])
				display.MovementLinked = session.movementLinkActive(characterID)
				display.MovementPassage = len(session.movementPassages(characterID, "move")) != 0
			}
			if !shared && display.EffectNames == nil && !display.MovementLinked && !display.MovementPassage {
				continue
			}
			displays[characterID] = display
		}
	}
	return displays
}

func resourceOverlayPayload(session *Session, member *Member, registry EffectiveRegistry) map[string]any {
	return map[string]any{
		"resourceOverlays":           cloneResourceOverlayConfig(session.ResourceOverlays),
		"resourceOverlayDefinitions": resourceOverlayDefinitions(registry, session.ResourceOverlays, memberIsGM(member)),
	}
}

func (s *Server) resourceOverlayCommand(session *Session, peer *peer, command Command) {
	if command.Seq == 0 || command.Client == "" || len(command.Client) > 80 {
		s.send(peer, map[string]string{"type": "fatal", "message": "Некорректный поток команд"})
		return
	}
	if session.Receipts == nil {
		session.Receipts = map[string]Receipt{}
	}
	stream := peer.member.ID + ":" + command.Client
	previous := session.Receipts[stream]
	encoded, _ := json.Marshal(command)
	sum := sha256.Sum256(encoded)
	digest := hex.EncodeToString(sum[:])
	if command.Seq == previous.Seq {
		if previous.Digest != digest {
			s.send(peer, map[string]string{"type": "fatal", "message": "Номер команды уже занят другой командой. Откройте новую вкладку"})
			return
		}
		s.send(peer, map[string]any{"type": "ack", "client": command.Client, "seq": command.Seq, "error": previous.Error, "revision": session.CampaignRevision})
		return
	}
	if command.Seq < previous.Seq || command.Seq != previous.Seq+1 {
		s.send(peer, map[string]string{"type": "fatal", "message": "Нарушена последовательность команд. Откройте новую вкладку"})
		return
	}
	issue := ""
	registry, err := MergeDefinitionRegistries(sessionRegistries(session))
	if !memberIsGM(peer.member) {
		issue = "Действие доступно ведущему"
	} else if err != nil {
		issue = err.Error()
	} else if err := validateResourceOverlayConfig(command.ResourceOverlays, registry); err != nil {
		issue = err.Error()
	}
	oldConfig := cloneResourceOverlayConfig(session.ResourceOverlays)
	oldRevision, oldDirty := session.CampaignRevision, s.dirty
	if issue == "" {
		session.ResourceOverlays = cloneResourceOverlayConfig(command.ResourceOverlays)
		session.CampaignRevision++
	}
	session.Receipts[stream] = Receipt{Seq: command.Seq, Error: issue, Digest: digest, Updated: time.Now().Unix()}
	s.dirty = true
	if err := s.saveCampaignLocked(session); err != nil {
		session.ResourceOverlays = oldConfig
		session.CampaignRevision, s.dirty = oldRevision, oldDirty
		if previous.Seq == 0 {
			delete(session.Receipts, stream)
		} else {
			session.Receipts[stream] = previous
		}
		s.send(peer, map[string]any{"type": "saveError", "client": command.Client, "seq": command.Seq, "message": "Не удалось сохранить настройки ресурсов"})
		return
	}
	if s.pruneStoredReceipts(session, stream) {
		s.dirty = true
	}
	if issue == "" {
		s.publishCampaign(session)
		s.publishResourceOverlayConfig(session)
	}
	s.send(peer, map[string]any{"type": "ack", "client": command.Client, "seq": command.Seq, "error": issue, "revision": session.CampaignRevision})
}

func (s *Server) publishResourceOverlayConfig(session *Session) {
	registry, err := MergeDefinitionRegistries(sessionRegistries(session))
	if err != nil {
		return
	}
	for peer := range s.peers {
		if peer.session != session.ID {
			continue
		}
		message := resourceOverlayPayload(session, peer.member, registry)
		message["type"] = "resourceOverlayConfigChanged"
		message["combatSettings"] = combatSettingsForMember(session, peer.member, peer.playerPreview)
		if scene := session.Scenes[peer.sceneID]; scene != nil && peer.region != nil {
			tokens := map[string]Token{}
			for _, token := range scene.ensureRuntime().query(*peer.region) {
				if tokenLoadedForPeer(session, peer, scene, token) {
					tokens[token.ID] = token
				}
			}
			message["characterDisplays"] = characterDisplaysForViewer(session, registry, tokens, peer.member, peer.playerPreview)
		}
		s.send(peer, message)
	}
}

func (s *Server) publishCharacterDisplayChanged(session *Session, changed map[string]bool, executionID ...string) {
	fallback := ""
	if len(executionID) > 0 {
		fallback = executionID[0]
	}
	s.publishCharacterDisplayChangedWithIDs(session, changed, nil, fallback)
}
func (s *Server) publishCharacterDisplayChangedWithIDs(session *Session, changed map[string]bool, executionIDs map[string]string, fallback string) {
	executionFor := func(cid string) string {
		if v, ok := executionIDs[cid]; ok {
			return v
		}
		return fallback
	}

	if len(changed) > 0 {
		s.publishVisionCharacters(session, changed)
	}
	if len(changed) == 0 || len(session.ResourceOverlays) == 0 && !session.hasTokenStateRules() && session.CombatSceneID == "" && len(session.Ruleset.Registry.Effects) == 0 {
		return
	}
	registry, err := MergeDefinitionRegistries(sessionRegistries(session))
	if err != nil {
		s.diagnosticProjectionFailure("character.resource_registry_failed", session, "", err)
		return
	}
	rules := session.tokenStateRules(registry)
	shared := len(session.ResourceOverlays) > 0 || len(rules) > 0
	displays := map[string]CharacterDisplay{}
	effectNames := map[string]*tokenEffectNames{}
	for peer := range s.peers {
		if peer.session != session.ID || peer.sceneID == "" {
			continue
		}
		scene := session.Scenes[peer.sceneID]
		if scene == nil {
			continue
		}
		if session.CombatSceneID == scene.ID {
			active := activeInitiativeToken(scene)
			token := scene.Tokens[active]
			if _, ok := changed[token.CharacterInstanceID]; ok && token.ID != "" && peerCanControlToken(peer, token) {
				message := map[string]any{"type": "combatHud", "sceneId": scene.ID, "turnId": scene.Initiative.TurnID, "active": active, "round": scene.Initiative.Round, "combatHud": combatHUD(session, scene, peer.member, peer)}
				if v := executionFor(token.CharacterInstanceID); v != "" {
					message["executionId"] = v
				}
				s.send(peer, message)
			}
		}
		if peer.region == nil || !shared && len(registry.Effects) == 0 {
			continue
		}
		for characterID, deleted := range changed {
			if deleted {
				continue
			}
			visible := false
			for _, id := range session.sceneTokensForCharacter(characterID, peer.sceneID, make([]string, 0, 1)) {
				if token, exists := scene.Tokens[id]; exists && tokenLoadedForPeer(session, peer, scene, token) {
					visible = true
					break
				}
			}
			if !visible {
				continue
			}
			inspect := len(registry.Effects) > 0 && canInspectTokenEffects(session, peer.member, peer.playerPreview, characterID)
			if !shared && !inspect {
				continue
			}
			display, exists := displays[characterID]
			if !exists {
				display, exists = characterDisplayForCombatRules(session, registry, characterID, rules, s)
				if exists {
					displays[characterID] = display
				}
			}
			if exists {
				if inspect {
					names, cached := effectNames[characterID]
					if !cached {
						names = tokenEffectNamesForCharacter(registry, session.CharacterInstances[characterID])
						effectNames[characterID] = names
					}
					display.EffectNames = names
					display.MovementLinked = session.movementLinkActive(characterID)
					display.MovementPassage = len(session.movementPassages(characterID, "move")) != 0
				}
				message := map[string]any{"type": "characterDisplayChanged", "sceneId": peer.sceneID, "characterId": characterID, "display": display}
				if v := executionFor(characterID); v != "" {
					message["executionId"] = v
				}
				s.send(peer, message)
			}
		}
	}
}

func validateSessionResourceOverlays(session *Session) error {
	registry, err := MergeDefinitionRegistries(sessionRegistries(session))
	if err != nil {
		return err
	}
	if err := validateResourceOverlayConfig(session.ResourceOverlays, registry); err != nil {
		return fmt.Errorf("resource overlay config: %w", err)
	}
	return nil
}

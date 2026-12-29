package server

import (
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"sort"
	"strings"
	"time"

	defs "planar/internal/definition"
	"planar/internal/rulesource"
	"planar/internal/sheet"
)

type statFieldsView struct {
	Description string          `json:"description,omitempty"`
	Base        any             `json:"base"`
	Derived     []statFieldView `json:"derived,omitempty"`
}

type statFieldView struct {
	Name  string `json:"name"`
	Value any    `json:"value"`
}

func statFieldsForSheet(registry EffectiveRegistry, character EffectiveCharacter) map[string]statFieldsView {
	if registry.statPlan == nil {
		return nil
	}
	fields := make(map[string]statFieldsView)
	for _, address := range defs.SortedIDs(character.StatValues) {
		parts, err := rulesource.ParsePath(address)
		if err != nil {
			continue
		}
		if len(parts) < 3 || registry.Stats[rulesource.Path(parts[1:])].V04 != nil {
			continue
		}
		for end := len(parts) - 1; end > 1; end-- {
			id := rulesource.Path(parts[1:end])
			definition := registry.Stats[id]
			if definition.V04 == nil {
				continue
			}
			field := rulesource.Path(parts[end:])
			view := fields[id]
			switch {
			case field == "base":
				view.Base = character.StatValues[address]
				view.Description, _ = definition.V04.Values()["description"].(string)
			case field != "current" || !definition.IsResource():
				view.Derived = append(view.Derived, statFieldView{Name: field, Value: character.StatValues[address]})
			}
			fields[id] = view
			break
		}
	}
	return fields
}

// Inventory properties are flattened for the sheet. Only the owning character
// receives this snapshot; rule mechanics and source IDs remain unchanged.
type inventorySheetField struct {
	Path  []string `json:"path"`
	Value string   `json:"value"`
}

type inventorySheetEffect struct {
	PrimaryTag     string   `json:"primaryTag,omitempty"`
	ArtworkAssetID string   `json:"artworkAssetId,omitempty"`
	ID             string   `json:"id"`
	Name           string   `json:"name"`
	Description    string   `json:"description,omitempty"`
	Targets        []string `json:"targets,omitempty"`
	Formula        string   `json:"formula,omitempty"`
	Condition      string   `json:"condition,omitempty"`
	Stack          string   `json:"stack,omitempty"`
	Scope          string   `json:"scope,omitempty"`
	Value          *int64   `json:"value,omitempty"`
	Status         string   `json:"status"`
	State          string   `json:"state"` // active, conditional, inactive
	SourceID       string   `json:"sourceId,omitempty"`
	SourceName     string   `json:"sourceName,omitempty"`
	SourceKind     string   `json:"sourceKind,omitempty"` // item or character
}

type inventorySheetDetail struct {
	ActionUI       map[string]itemActionPresentation `json:"actionUI,omitempty"`
	Stackable      bool                              `json:"stackable,omitempty"`
	PrimaryTag     string                            `json:"primaryTag,omitempty"`
	ArtworkAssetID string                            `json:"artworkAssetId,omitempty"`
	Effects        []inventorySheetEffect            `json:"effects,omitempty"`
	Description    string                            `json:"description,omitempty"`
	Fields         []inventorySheetField             `json:"fields,omitempty"`
	Resources      []itemResourceView                `json:"resources,omitempty"`
}

func inventoryDetailsForSheet(registry EffectiveRegistry, items []InventoryItem, directGrants ...EffectGrant) map[string]inventorySheetDetail {
	return inventorySheetDetails(registry, items, false, directGrants...)
}

func inventorySheetDetails(registry EffectiveRegistry, items []InventoryItem, effectsOnly bool, directGrants ...EffectGrant) map[string]inventorySheetDetail {
	if len(items) == 0 {
		return nil
	}
	result := make(map[string]inventorySheetDetail, len(items))
	// Same deterministic order as ActiveEffects for unique stacking.
	firstSource := map[string]string{}
	for _, item := range items {
		if !item.Equipped {
			continue
		}
		if registry.mechanics != nil {
			if object, ok := registry.mechanics.objects[item.ObjectID]; ok {
				for _, id := range object.effects {
					if firstSource[id] == "" || item.ID < firstSource[id] {
						firstSource[id] = item.ID
					}
				}
			}
		}
	}
	for _, grant := range directGrants {
		if grant.EffectID == "" || grant.SourceID == "" {
			continue
		}
		if firstSource[grant.EffectID] == "" || grant.SourceID < firstSource[grant.EffectID] {
			firstSource[grant.EffectID] = grant.SourceID
		}
	}
	for _, item := range items {
		object := registry.Objects[item.ObjectID]
		if object == nil {
			continue
		}
		var detail inventorySheetDetail
		if mechanics := registry.mechanics; mechanics != nil {
			compiled := mechanics.objects[item.ObjectID]
			detail.Stackable = compiled.canStack(item)
			if !effectsOnly {
				detail.ActionUI = compiled.actionUI
			}
			if len(compiled.effects) > 0 && (!effectsOnly || item.Equipped) {
				overrides := map[string]int64{}
				if item.Fields != nil {
					raw, ok := item.Fields.Values()["effect_overrides"].(map[string]any)
					if ok {
						for id, v := range raw {
							if n, ok := v.(int64); ok {
								overrides[id] = n
							}
						}
					}
				}
				for _, id := range compiled.effects {
					effect := mechanics.effects[id]
					if effect == nil {
						continue
					}
					def := registry.Effects[id]
					name := id
					if def != nil {
						if raw, ok := def.Values()["name"].(string); ok && raw != "" {
							name = raw
						}
					}
					entry := inventorySheetEffect{ID: "effect." + id, Name: name, Targets: append([]string(nil), effect.targets...), Formula: effect.formulaSource, Status: "Активен", State: "active", SourceID: item.ID, SourceName: inventoryItemName(registry.Objects, item), SourceKind: "item"}
					if def != nil {
						entry.PrimaryTag = primaryTag(def)
						entry.Condition, _ = def.Values()["when"].(string)
						entry.Description, _ = def.Values()["description"].(string)
					}
					if effect.unique {
						entry.Stack = "unique"
					}
					if effect.sourceScope {
						entry.Scope = "source"
					}
					if !item.Equipped {
						entry.Status, entry.State = "Снят", "inactive"
					} else if effect.unique && !effect.sourceScope && firstSource[id] != item.ID {
						entry.Status, entry.State = "Не складывается (unique)", "inactive"
					} else if entry.Condition != "" || effect.needsSource || effect.needsTarget || effect.sourceScope {
						entry.Status, entry.State = "Условие проверяется при расчёте", "conditional"
					}
					if effect.additiveEditable {
						value := effect.additiveValue
						if override, ok := overrides[id]; ok {
							value = override
						}
						entry.Value = &value
					}
					detail.Effects = append(detail.Effects, entry)
				}
			}
		}
		if effectsOnly {
			if len(detail.Effects) > 0 {
				result[item.ID] = detail
			}
			continue
		}
		detail.PrimaryTag = primaryTag(object)
		detail.Resources = itemResourceViews(registry, item)
		detail.Description, _ = object.Values()["description"].(string)
		if len(detail.Description) > 2048 {
			detail.Description = strings.ToValidUTF8(detail.Description[:2048], "�")
		}
		fields := registry.itemBindings(item)
		for _, key := range []string{"id", "object", "equipped", "name", "description", "actions", "action_ui", "effects", "effect_overrides", "resource_fields"} {
			delete(fields, key)
		}
		var walk func(map[string]any, []string)
		walk = func(m map[string]any, path []string) {
			if len(detail.Fields) >= 96 || len(path) > 5 {
				return
			}
			keys := make([]string, 0, len(m))
			for key := range m {
				keys = append(keys, key)
			}
			sort.Strings(keys)
			for _, key := range keys {
				if len(detail.Fields) >= 96 {
					break
				}
				next := append(append([]string(nil), path...), key)
				if child, ok := m[key].(map[string]any); ok {
					if len(next) <= 5 {
						walk(child, next)
					}
					continue
				}
				value := fmt.Sprint(m[key])
				value = strings.ToValidUTF8(value, "�")
				if len(value) > 240 {
					value = value[:240]
					value = strings.ToValidUTF8(value, "�")
				}
				detail.Fields = append(detail.Fields, inventorySheetField{Path: next, Value: value})
			}
		}
		walk(fields, nil)
		result[item.ID] = detail
	}
	return result
}

// Only directly assigned effects need their own wire entries; item effects
// already travel with itemDetails and are combined client-side.
func directCharacterEffectsForSheet(registry EffectiveRegistry, instance CharacterInstance, details map[string]inventorySheetDetail) []inventorySheetEffect {
	var result []inventorySheetEffect
	if registry.mechanics == nil {
		return result
	}
	// The same sorted first-source rule is used by ActiveEffects for unique.
	firstOtherSource := make(map[string]string)
	for _, item := range instance.Inventory {
		if !item.Equipped {
			continue
		}
		for _, entry := range details[item.ID].Effects {
			if firstOtherSource[entry.ID] == "" || item.ID < firstOtherSource[entry.ID] {
				firstOtherSource[entry.ID] = item.ID
			}
		}
	}
	for _, timed := range instance.TimedEffects {
		if def := registry.mechanics.effects[timed.EffectID]; def != nil && def.periodic == nil {
			key, source := "effect."+timed.EffectID, "timed:"+timed.ID
			if firstOtherSource[key] == "" || source < firstOtherSource[key] {
				firstOtherSource[key] = source
			}
		}
	}
	sources := map[string]string{instance.ID: "У персонажа"}
	grants := instance.Generation.appendEffects(nil)
	if instance.Generation != nil {
		for _, src := range instance.Generation.Sources {
			sources[src.Key] = src.Name
		}
	}
	for _, id := range instance.EffectIDs {
		grants = append(grants, EffectGrant{id, instance.ID, false})
	}
	for _, grant := range grants {
		key := "effect." + grant.EffectID
		if firstOtherSource[key] == "" || grant.SourceID < firstOtherSource[key] {
			firstOtherSource[key] = grant.SourceID
		}
	}
	for _, grant := range grants {
		id := grant.EffectID
		effect := registry.mechanics.effects[id]
		if effect == nil {
			continue
		}
		name := id
		if definition := registry.Effects[id]; definition != nil {
			if title, ok := definition.Values()["name"].(string); ok && title != "" {
				name = title
			}
		}
		entry := inventorySheetEffect{
			ID: "effect." + id, Name: name,
			Targets: append([]string(nil), effect.targets...),
			Formula: effect.formulaSource, Status: "Активен", State: "active",
			SourceID: grant.SourceID, SourceName: sources[grant.SourceID], SourceKind: "character",
		}
		if definition := registry.Effects[id]; definition != nil {
			entry.PrimaryTag = primaryTag(definition)
			entry.Condition, _ = definition.Values()["when"].(string)
			entry.Description, _ = definition.Values()["description"].(string)
		}
		if effect.unique {
			entry.Stack = "unique"
		}
		if effect.sourceScope {
			entry.Scope = "source"
		}
		if effect.additiveEditable {
			value := effect.additiveValue
			entry.Value = &value
		}
		// ActiveEffects selects the lowest source ID for stack=unique,
		// regardless of whether the grant came from an item or directly.
		if effect.unique && !effect.sourceScope && firstOtherSource[entry.ID] != "" && firstOtherSource[entry.ID] < grant.SourceID {
			entry.Status, entry.State = "Не складывается (unique)", "inactive"
		}
		if entry.State == "active" && (entry.Condition != "" || effect.needsSource || effect.needsTarget || effect.sourceScope) {
			entry.Status, entry.State = "Условие проверяется при расчёте", "conditional"
		}
		result = append(result, entry)
	}
	return result
}

type characterPermissions struct {
	Edit   bool `json:"edit"`
	Manage bool `json:"manage"`
}

type timedEffectView struct {
	Frozen bool `json:"frozen,omitempty"`
	inventorySheetEffect
	DefinitionID         string         `json:"definitionId"`
	Mechanic             string         `json:"mechanic,omitempty"`
	Area                 bool           `json:"area,omitempty"`
	AreaRemainingMS      *int64         `json:"areaRemainingMs,omitempty"`
	AreaTimePaused       bool           `json:"areaTimePaused,omitempty"`
	RetainOnExit         bool           `json:"retainOnExit,omitempty"`
	RetainedOnExit       bool           `json:"retainedOnExit,omitempty"`
	Permanent            bool           `json:"permanent,omitempty"`
	TickIntervalMS       int64          `json:"tickIntervalMs,omitempty"`
	CombatTickIntervalMS int64          `json:"combatTickIntervalMs,omitempty"`
	Periodic             bool           `json:"periodic,omitempty"`
	Deadline             string         `json:"deadline,omitempty"`
	Clock                string         `json:"clock,omitempty"`
	Immediate            bool           `json:"immediate,omitempty"`
	TimeDisabled         bool           `json:"timeDisabled,omitempty"`
	Realtime             bool           `json:"realtime,omitempty"`
	TickAtStart          bool           `json:"tickAtStart,omitempty"`
	NextTick             []actionImpact `json:"nextTick,omitempty"`
	RemainingMS          int64          `json:"remainingMs"`
	Paused               bool           `json:"paused,omitempty"`
}

// Source bindings may contain hidden characters or consumed items. Resolve only
// sources the viewer can access; never expose captured fields or hidden area IDs.
func timedEffectSourceName(session *Session, member *Member, registry EffectiveRegistry, instance CharacterInstance, e TimedEffect) string {
	if e.AreaID != "" || e.OriginAreaID != "" || e.MovementLink != nil && e.MovementLink.AreaID != "" {
		return "Область на карте"
	}
	if !memberCanAccessCharacter(session, member, e.Source.CharacterID) {
		return "Другой персонаж"
	}
	if address := e.MovementLink; address != nil && !memberIsGM(member) {
		scene := session.Scenes[address.Scene]
		if scene == nil || !scene.Published {
			return "Другой персонаж"
		}
		source := scene.Tokens[address.Source]
		if source.Hidden || source.CharacterInstanceID != e.Source.CharacterID || !tokenOwnedBy(source, member.ID) {
			return "Другой персонаж"
		}
	}
	source := effectiveCharacterConfig(session.CharacterInstances[e.Source.CharacterID], registry)
	name := source.Name
	if source.ID == instance.ID {
		name = "У персонажа"
	} else if name == "" {
		name = "Другой персонаж"
	}
	if e.Source.ItemID != "" {
		for _, item := range source.Inventory {
			if item.ID == e.Source.ItemID {
				return name + " · " + inventoryItemName(registry.Objects, item)
			}
		}
		return name + " · Предмет израсходован или удалён"
	}
	return name
}

func timedEffectsForSheet(session *Session, member *Member, instance CharacterInstance, registry EffectiveRegistry, realtime bool, active *ActiveEffects) []timedEffectView {
	if len(instance.TimedEffects) == 0 {
		return nil
	}
	now := time.Now()
	combat := session.Scenes[session.CombatSceneID]
	// Zone grants have no personal expiry. Resolve their clock from the
	// authoritative areas on the character's referenced scenes, once per sheet.
	var areas map[string]AreaEffect
	var areaModes map[string]timeMode
	for _, e := range instance.TimedEffects {
		if e.AreaID == "" {
			continue
		}
		areas = make(map[string]AreaEffect)
		areaModes = map[string]timeMode{}
		seen := make(map[string]bool)
		for ref := range session.characterReferences[instance.ID] {
			if seen[ref.SceneID] {
				continue
			}
			seen[ref.SceneID] = true
			if scene := session.Scenes[ref.SceneID]; scene != nil {
				for _, area := range scene.Areas {
					areas[area.ID] = area
					areaModes[area.ID] = session.sceneMode(scene.ID)
				}
			}
		}
		break
	}
	var out []timedEffectView
	personalMode := session.characterMode(instance.ID)
	for _, e := range instance.TimedEffects {
		fields := registry.Effects[e.EffectID]
		if fields == nil {
			continue
		}
		name, _ := fields.Values()["name"].(string)
		description, _ := fields.Values()["description"].(string)
		if name == "" {
			name = e.EffectID
		}
		mode := personalMode
		running := realtime
		if e.hasBoundary() {
			running = false
		}
		if e.AreaID != "" {
			mode = areaModes[e.AreaID]
			running = mode == realTime && !e.dormant && !session.EffectTimeDisabled
		}
		remaining := e.RemainingMS
		if running && remaining > 0 && !e.Paused && !e.anchor.IsZero() {
			remaining = max(int64(0), remaining-max(int64(0), now.Sub(e.anchor).Milliseconds()))
		}
		view := timedEffectView{
			inventorySheetEffect: inventorySheetEffect{
				ID: e.ID, Name: name, Description: description, Status: "Активен", State: "active",
				SourceKind: "timed", SourceName: timedEffectSourceName(session, member, registry, instance, e),
				ArtworkAssetID: session.EffectArtwork[e.EffectID], PrimaryTag: primaryTag(fields),
			},
			DefinitionID: "effect." + e.EffectID, Area: e.AreaID != "", RemainingMS: remaining, Paused: e.Paused, Permanent: e.Permanent, RetainedOnExit: e.OriginAreaID != "" && e.AreaID == "",
		}
		if e.Deadline != nil {
			view.Deadline = e.Deadline.label()
			if session.EffectTimeDisabled && e.Deadline.Key.At != "event" {
				view.Deadline += " · учёт времени отключён"
			}
		}
		if e.Clock != nil {
			view.Clock = e.Clock.label()
		}
		if area, ok := areas[e.AreaID]; ok {
			remaining := area.RemainingMS
			if running && remaining > 0 && !area.Paused && !area.anchor.IsZero() {
				remaining = max(int64(0), remaining-max(int64(0), now.Sub(area.anchor).Milliseconds()))
			}
			view.AreaRemainingMS = &remaining
			view.AreaTimePaused = area.Paused || session.EffectTimeDisabled || mode == frozenTime || e.dormant
			view.RetainOnExit = area.RetainOnExit
		}
		if e.Permanent {
			view.SourceKind = "permanent"
		}
		if e.Paused {
			view.Status, view.State = "Ошибка расчёта, таймер приостановлен", "conditional"
		}
		if registry.mechanics != nil {
			if def := registry.mechanics.effects[e.EffectID]; def != nil && def.periodic != nil {
				view.Periodic, view.Realtime, view.TickAtStart = true, running, e.atStart(def)
				view.Immediate, view.TimeDisabled = e.immediate(def), session.EffectTimeDisabled
				if !e.immediate(def) {
					view.TickIntervalMS = def.interval(session.realInterval())
					if mode == turnTime && combat != nil && combat.Initiative.RoundSpanMS > 0 {
						view.CombatTickIntervalMS = def.interval(combat.Initiative.RoundSpanMS)
					}
				}
				if raw, ok := fields.Values()["apply"].(map[string]any); ok {
					if path, ok := raw["path"].(string); ok {
						formula, _ := raw["formula"].(string)
						view.Targets, view.Formula = []string{path}, formula
						view.Mechanic = fmt.Sprintf("%s: %s", timedEffectTargetName(registry, path), formula)
					}
				}
				if e.MovementLink != nil && def.movementLink != nil {
					view.Mechanic += " · " + def.movementLink.summary()
				}
				if mode != frozenTime && !e.Paused && !view.AreaTimePaused && !e.immediate(def) && !session.EffectTimeDisabled && def.impact == nil && !def.periodic.formula.UsesRandom {
					if _, changes, err := periodicWriteChanges(session, registry, instance, e, def.periodic); err == nil {
						ref := ActionInstanceRef{CharacterID: instance.ID}
						view.NextTick = actionImpacts(&ActionChangePlan{Changes: changes}, &ref, registry.Stats)
					}
				}
			} else if def != nil {
				// Identity effects can be addressed marks. Their technical
				// target is not a changed characteristic.
				markOnly := def.formulaSource == "target"
				if !markOnly {
					view.Targets = append([]string(nil), def.targets...)
					view.Formula = def.formulaSource
				}
				view.Condition, _ = fields.Values()["when"].(string)
				if def.unique {
					view.Stack = "unique"
				}
				if def.sourceScope {
					view.Scope = "source"
				}
				if e.MovementLink == nil && timedEffectIsSuppressed(active, def, e) {
					view.Status, view.State = "Не складывается (unique)", "inactive"
				}
				if !e.Paused && view.State == "active" && (view.Condition != "" || def.needsSource || def.needsTarget || def.sourceScope) {
					view.Status, view.State = "Условие проверяется при расчёте", "conditional"
				}
				names := make([]string, 0, len(def.targets))
				for _, target := range def.targets {
					names = append(names, timedEffectTargetName(registry, target))
				}
				if e.MovementLink != nil && def.movementLink != nil {
					view.Mechanic = def.movementLink.summary()
				} else if def.additiveEditable {
					value := def.additiveValue
					view.Value = &value
					view.Mechanic = fmt.Sprintf("%s: %+d", strings.Join(names, ", "), def.additiveValue)
				} else if formula, ok := fields.Values()["formula"].(string); ok && !markOnly {
					view.Mechanic = strings.Join(names, ", ") + ": " + formula
				}
			}
		}
		view.Frozen = (mode == frozenTime || e.dormant || session.EffectTimeDisabled) && !e.Permanent
		if e.Clock != nil {
			view.Frozen = session.sceneMode(e.Clock.Key.Scene) == frozenTime || session.EffectTimeDisabled
		}
		if e.Deadline != nil {
			view.Frozen = e.Deadline.Key.At != "event" && (session.sceneMode(e.Deadline.Key.Scene) == frozenTime || session.EffectTimeDisabled)
		}
		if e.dormant {
			view.Status, view.State = "Воздействие области приостановлено", "inactive"
		}
		out = append(out, view)
	}
	return out
}

// Use the nearest declared stat name; leave custom addresses readable.
func timedEffectTargetName(registry EffectiveRegistry, raw string) string {
	parts, err := rulesource.ParsePath(raw)
	if err != nil {
		return raw
	}
	if len(parts) > 0 && parts[0] == "target" {
		parts = parts[1:]
	}
	if len(parts) < 2 || parts[0] != "stat" {
		return raw
	}
	for i := len(parts); i >= 2; i-- {
		if def, ok := registry.Stats[rulesource.Path(parts[1:i])]; ok {
			name := def.Name
			if name == "" {
				name = rulesource.Path(parts[1:i])
			}
			if i < len(parts) && parts[i] != "current" && parts[i] != "base" {
				name += " · " + strings.Join(parts[i:], ".")
			}
			return name
		}
	}
	return raw
}

func sameTimedGrants(a, b []timedEffectView) bool {
	return slices.EqualFunc(a, b, func(x, y timedEffectView) bool { return x.ID == y.ID && x.State == y.State })
}

type traitOption struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}
type characterSnapshot struct {
	DefaultHotkeys         characterHotkeys                 `json:"defaultHotkeys,omitempty"`
	HotkeyNames            map[string]string                `json:"hotkeyNames,omitempty"`
	SheetLayout            *sheet.Layout                    `json:"sheetLayout,omitempty"`
	SheetEntries           map[string]sheet.Entry           `json:"sheetEntries,omitempty"`
	SheetVisible           map[string]bool                  `json:"sheetVisible,omitempty"`
	TimedEffects           []timedEffectView                `json:"timedEffects,omitempty"`
	artworkRevision        uint64                           // internal projection cache key, never serialized
	ActionSelectors        map[string]string                `json:"actionSelectors,omitempty"`
	ActionGroups           map[string]string                `json:"actionGroups,omitempty"`
	ActionPreviews         []ActionPreview                  `json:"actionPreviews,omitempty"`
	InactiveActionSources  []ActionSource                   `json:"inactiveActionSources,omitempty"`
	ItemNames              map[string]string                `json:"itemNames,omitempty"`
	ItemDetails            map[string]inventorySheetDetail  `json:"itemDetails,omitempty"`
	CharacterEffects       []inventorySheetEffect           `json:"characterEffects,omitempty"`
	DirectEffects          []inventorySheetEffect           `json:"directEffects,omitempty"`
	StatFields             map[string]statFieldsView        `json:"statFields,omitempty"`
	StatTraces             map[string]*statCalculationTrace `json:"statTraces,omitempty"`
	TraceAvailable         bool                             `json:"traceAvailable,omitempty"`
	CharacterSequence      uint64                           `json:"characterSequence,omitempty"`
	ExecutionID            string                           `json:"executionId,omitempty"`
	Type                   string                           `json:"type"`
	CharacterWatch         uint64                           `json:"characterWatch"`
	CharacterID            string                           `json:"characterId"`
	Revision               uint64                           `json:"revision"`
	RegistryRevision       uint64                           `json:"registryRevision"`
	CombatSettingsRevision uint64                           `json:"combatSettingsRevision"`
	CombatRefills          map[string]string                `json:"combatRefills,omitempty"`
	CombatCostOverrides    map[string]map[string]float64    `json:"combatCostOverrides,omitempty"`
	Instance               CharacterInstance                `json:"instance"`
	Preset                 *CharacterPresetDefinition       `json:"preset,omitempty"`
	PortraitAssetID        string                           `json:"portraitAssetId,omitempty"`
	PresetArtwork          ArtworkResolution                `json:"presetArtwork,omitempty"`
	Effective              EffectiveCharacter               `json:"effective"`
	ReferenceNames         map[string]string                `json:"referenceNames,omitempty"`
	StatDefinitions        map[string]defs.StatDefinition   `json:"statDefinitions"`
	Actions                map[string]ActionDefinition      `json:"actions"`
	Permissions            characterPermissions             `json:"permissions"`
}

func characterSnapshotForMember(session *Session, member *Member, characterID string, watch uint64) (characterSnapshot, error) {
	return buildCharacterSnapshot(session, member, characterID, watch, true, nil)
}

func buildCharacterSnapshot(session *Session, member *Member, characterID string, watch uint64, legacy bool, previous *characterSnapshot, playerPreview ...bool) (characterSnapshot, error) {
	if !memberCanAccessCharacter(session, member, characterID) {
		return characterSnapshot{}, errors.New("character access denied")
	}
	registry, err := MergeDefinitionRegistries(sessionRegistries(session))
	if err != nil {
		return characterSnapshot{}, err
	}
	return buildCharacterSheet(session, member, cloneCharacterInstance(session.CharacterInstances[characterID]), registry, watch, legacy, previous, false, playerPreview...)
}

// A preset sheet uses the identical projection, without a registered character,
// token, subscription, trace request or live command target.
func buildCharacterSheet(session *Session, member *Member, instance CharacterInstance, registry EffectiveRegistry, watch uint64, legacy bool, previous *characterSnapshot, presetMode bool, playerPreview ...bool) (characterSnapshot, error) {
	characterID := instance.ID
	var preset *CharacterPresetDefinition
	if definition, exists := registry.Presets[instance.PresetID]; instance.PresetID != "" && exists {
		copy := clonePresetDefinition(definition)
		preset = &copy
	}
	var traces map[string]*statCalculationTrace
	manageTraits := !presetMode && memberIsGM(member) && (len(playerPreview) == 0 || !playerPreview[0])
	traceAvailable := manageTraits && registry.statPlan != nil
	if legacy && traceAvailable {
		traces = map[string]*statCalculationTrace{}
	}
	effective, err := projectCharacterStatsWithTrace(instance, preset, registry, nil, nil, false, traces)
	if err != nil {
		return characterSnapshot{}, err
	}
	presetArtwork := resolvePresetArtwork(preset, session.Ruleset, session.Assets)
	effective.Artwork = resolveCharacterArtwork(session, instance, preset, session.Ruleset)
	effective.AvatarAssetID = effective.Artwork.AssetID
	effective.HasAvatar = effective.Artwork.AssetID != ""
	var timed []timedEffectView
	if !presetMode {
		timed = timedEffectsForSheet(session, member, instance, registry, session.characterMode(instance.ID) == realTime && !session.EffectTimeDisabled, effective.activeEffects)
	}
	instance = effectiveCharacterConfig(instance, registry)
	wireInstance := instance
	wireInstance.UnplacedOwnerIDs = nil
	wireInstance.ReactionPolicies = sheetReactionPolicies(session, member, instance, effective, registry)
	if !manageTraits {
		wireInstance.Generation = nil
		wireInstance.OriginalAppearance = nil
		wireInstance.AutoAppearance = nil
		if instance.UseAppearance {
			wireInstance.AvatarAssetID = nil
			wireInstance.ArtworkPath = ""
		}
	}
	wireInstance.TimedEffects = nil // hide source bindings, including when delta transport is enabled
	// Definitions and inventory presentation are independent of numeric values.
	// Reuse the immutable previous projection only when all structural inputs agree.
	if previous != nil && previous.RegistryRevision == session.RegistryRevision && previous.CombatSettingsRevision == session.CombatSettings.Revision &&
		previous.artworkRevision == session.sheetArtworkRevision &&
		sameTimedGrants(previous.TimedEffects, timed) && previous.Instance.PresetID == instance.PresetID &&
		reflect.DeepEqual(previous.Instance.Inventory, instance.Inventory) &&
		slices.Equal(previous.Instance.EffectIDs, instance.EffectIDs) &&
		reflect.DeepEqual(previous.Instance.Generation, instance.Generation) && previous.TraceAvailable == traceAvailable &&
		sameSheetKeys(previous.Effective.Stats, effective.Stats) &&
		sameSheetKeys(previous.Effective.Resources, effective.Resources) &&
		slices.Equal(previous.Effective.ActionIDs, effective.ActionIDs) &&
		slices.Equal(previous.Effective.ActionSources, effective.ActionSources) {
		result := *previous
		result.ExecutionID = ""
		result.CharacterWatch, result.Revision = watch, session.CharacterRevision
		result.TimedEffects = timed
		result.Instance, result.Preset, result.PresetArtwork = wireInstance, preset, presetArtwork
		result.HotkeyNames = hotkeyNames(registry, result.Actions, result.DefaultHotkeys, instance.Hotkeys)
		result.PortraitAssetID = characterPortraitAsset(session, instance)
		result.Effective, result.StatTraces, result.TraceAvailable = effective, traces, traceAvailable
		result.Permissions = characterPermissions{Edit: true, Manage: memberIsGM(member)}
		result.StatFields = statFieldsForSheet(registry, effective)
		statValuesChanged := !reflect.DeepEqual(previous.Effective.StatValues, effective.StatValues)
		if statValuesChanged {
			result.SheetVisible = session.Ruleset.sheetVisibility(result.SheetEntries, effective)
		}
		if statValuesChanged ||
			previous.Instance.Appearance != instance.Appearance || !reflect.DeepEqual(previous.Instance.V04, instance.V04) || previous.Instance.Name != instance.Name {
			result.ActionPreviews = actionPreviewsForSheet(session.Ruleset, instance, effective, registry)
		}
		return result, nil
	}
	stats := make(map[string]defs.StatDefinition, len(effective.Stats))
	for statID := range effective.Stats {
		if definition, ok := registry.Stats[statID]; ok {
			stats[statID] = defs.CloneStatDefinition(definition)
		}
	}
	for statID := range effective.Resources {
		if definition, ok := registry.Stats[statID]; ok {
			stats[statID] = defs.CloneStatDefinition(definition)
		}
	}
	actions := make(map[string]ActionDefinition, len(effective.ActionIDs))
	for _, option := range effective.ActionSources {
		actions[option.ActionID] = cloneActionDefinition(registry.Actions[option.ActionID])
	}
	for _, actionID := range effective.ActionIDs {
		if definition, ok := registry.Actions[actionID]; ok {
			actions[actionID] = cloneActionDefinition(definition)
			for _, roll := range definition.Rolls {
				if stat, exists := registry.Stats[roll.ModifierStat]; roll.ModifierStat != "" && exists {
					stats[roll.ModifierStat] = defs.CloneStatDefinition(stat)
				}
			}
		}
	}
	// Expose inactive item actions for the sheet only. They are never inserted
	// into EffectiveCharacter.ActionSources, so the executor still rejects them.
	var inactiveSources []ActionSource
	if mechanics := registry.mechanics; mechanics != nil {
		seen := make(map[ActionSource]bool)
		for _, item := range instance.Inventory {
			if item.Equipped {
				continue
			}
			for _, id := range mechanics.objects[item.ObjectID].actions {
				for _, leaf := range mechanics.actionLeaves[id] {
					if _, executable := session.Ruleset.actionPlans[leaf]; !executable {
						continue
					}
					choice := ActionSource{ActionID: leaf, SourceID: item.ID}
					if seen[choice] {
						continue
					}
					seen[choice] = true
					inactiveSources = append(inactiveSources, choice)
					if def, exists := registry.Actions[leaf]; exists {
						actions[leaf] = cloneActionDefinition(def)
					}
				}
			}
		}
	}
	selectors := map[string]string{}
	groups := map[string]string{}
	for id, definition := range actions {
		if tag := primaryTag(definition.V04); tag != "" {
			definition.PrimaryTag = tag
			actions[id] = definition
		}
		if action, ok := session.Ruleset.actionPlans[id]; ok {
			// A link without an explicit range still needs the exact token
			// selected on the map, even with spatial actions switched off.
			if action.requiresLinkTokens() && action.rangeLimit == nil {
				fields := maps.Clone(definition.V04.Values())
				fields["spatial"] = true
				definition.V04, _ = defs.NewRulesetFields(fields)
				actions[id] = definition
			}
			selectors[id] = action.selector
			parts, _ := rulesource.ParsePath(id)
			for end := len(parts) - 1; end > 0; end-- {
				groupID := rulesource.Path(parts[:end])
				if group, ok := registry.Actions[groupID]; ok {
					groups[id] = group.Name
					break
				}
			}
		}
	}
	itemNames := map[string]string{}
	for _, item := range instance.Inventory {
		itemNames[item.ID] = inventoryItemName(registry.Objects, item)
	}
	itemDetails := inventoryDetailsForSheet(registry, instance.Inventory, characterSheetEffectGrants(registry, instance)...)
	direct := directCharacterEffectsForSheet(registry, instance, itemDetails)
	for _, item := range instance.Inventory {
		d, ok := itemDetails[item.ID]
		if !ok {
			continue
		}
		d.ArtworkAssetID = session.ItemArtwork[item.ObjectID]
		for i := range d.Effects {
			d.Effects[i].ArtworkAssetID = session.EffectArtwork[sheetEffectDefinitionID(d.Effects[i].ID)]
		}
		itemDetails[item.ID] = d
	}
	for i := range direct {
		direct[i].ArtworkAssetID = session.EffectArtwork[sheetEffectDefinitionID(direct[i].ID)]
	}
	referenceNames := sheetReferenceNames(session, registry, actions, itemDetails, direct, timed)
	var combined []inventorySheetEffect
	if legacy {
		// Preserve the full effects list for clients that don't opt into deltas.
		for _, item := range instance.Inventory {
			combined = append(combined, itemDetails[item.ID].Effects...)
		}
		combined = append(combined, direct...)
		direct = nil
	}
	if !memberIsGM(member) || len(playerPreview) != 0 && playerPreview[0] {
		for id, definition := range actions {
			if definition.V04 == nil {
				continue
			}
			values := definition.V04.Values()
			reaction, _ := values["reaction"].(map[string]any)
			if values["target_when"] != nil || reaction["target_when"] != nil {
				fields := maps.Clone(values)
				delete(fields, "target_when")
				if reaction["target_when"] != nil {
					r := maps.Clone(reaction)
					delete(r, "target_when")
					fields["reaction"] = r
				}
				definition.V04, _ = defs.NewRulesetFields(fields)
				actions[id] = definition
			}
		}
	}
	combatRefills, combatCosts := sheetCombatSettings(session, stats, actions)
	sheetLayout, sheetEntries := session.Ruleset.sheetForCharacter(stats, actions)
	defaults := defaultCharacterHotkeys(session.Ruleset, characterID, preset)
	return characterSnapshot{
		DefaultHotkeys: defaults,
		HotkeyNames:    hotkeyNames(registry, actions, defaults, instance.Hotkeys),
		SheetLayout:    sheetLayout, SheetEntries: sheetEntries, SheetVisible: session.Ruleset.sheetVisibility(sheetEntries, effective),
		artworkRevision: session.sheetArtworkRevision,
		PortraitAssetID: characterPortraitAsset(session, instance),
		ActionSelectors: selectors, ActionGroups: groups, ItemNames: itemNames,
		ItemDetails:           itemDetails,
		CharacterEffects:      combined,
		DirectEffects:         direct,
		ActionPreviews:        actionPreviewsForSheet(session.Ruleset, instance, effective, registry),
		InactiveActionSources: inactiveSources,
		StatFields:            statFieldsForSheet(registry, effective),
		StatTraces:            traces,
		TraceAvailable:        traceAvailable,
		Type:                  "characterSnapshot", CharacterWatch: watch, CharacterID: characterID,
		Revision: session.CharacterRevision, RegistryRevision: session.RegistryRevision, TimedEffects: timed, Instance: wireInstance, Preset: preset, PresetArtwork: presetArtwork, Effective: effective,
		StatDefinitions: stats, Actions: actions, ReferenceNames: referenceNames,
		CombatSettingsRevision: session.CombatSettings.Revision, CombatRefills: combatRefills, CombatCostOverrides: combatCosts,
		Permissions: characterPermissions{Edit: true, Manage: memberIsGM(member)},
	}, nil
}

func (s *Server) closeCharacterWatch(peer *peer, revision uint64, reason string) {
	if peer.characterID == "" {
		return
	}
	characterID, watch := peer.characterID, peer.characterWatch
	peer.characterID = ""
	peer.characterBaseline = nil
	s.send(peer, map[string]any{
		"type": "characterWatchClosed", "characterWatch": watch, "characterId": characterID,
		"revision": revision, "reason": reason,
	})
}

func (s *Server) watchCharacter(session *Session, peer *peer, characterID string, watch uint64, delta bool) {
	if watch == 0 || watch < peer.characterWatch {
		return
	}
	peer.characterWatch = watch
	peer.characterID = characterID
	peer.characterDelta = delta
	peer.characterBaseline = nil
	if !peerCanAccessVisionSheet(session, peer, characterID) {
		s.closeCharacterWatch(peer, session.CharacterRevision, "accessRevoked")
		return
	}
	snapshot, err := buildCharacterSnapshot(session, peer.member, characterID, watch, !delta, nil, peer.playerPreview)
	if err != nil {
		s.diagnosticProjectionFailure("character.watch_failed", session, characterID, err)
		s.closeCharacterWatch(peer, session.CharacterRevision, "accessRevoked")
		return
	}
	s.sendCharacterProjection(peer, snapshot)
}

func (s *Server) unwatchCharacter(peer *peer, characterID string, watch uint64) {
	if watch == 0 || watch < peer.characterWatch {
		return
	}
	peer.characterWatch = watch
	if characterID == "" || peer.characterID == characterID {
		peer.characterID = ""
		peer.characterBaseline = nil
	}
}

// refreshCharacterWatches runs only after a successful durable mutation. Each
// peer owns one watch slot, so access revocation and fan-out are bounded by the
// number of connected peers and never depend on viewport delivery.
func (s *Server) refreshCharacterWatches(session *Session, changed map[string]bool, all bool, executionID ...string) {
	for peer := range s.peers {
		if peer.session != session.ID || peer.characterID == "" {
			continue
		}
		characterID := peer.characterID
		if !peerCanAccessVisionSheet(session, peer, characterID) {
			s.closeCharacterWatch(peer, session.CharacterRevision, "accessRevoked")
			continue
		}
		if !all {
			if _, ok := changed[characterID]; !ok {
				continue
			}
		}
		snapshot, err := buildCharacterSnapshot(session, peer.member, characterID, peer.characterWatch, !peer.characterDelta, peer.characterBaseline, peer.playerPreview)
		if err != nil {
			s.diagnosticProjectionFailure("character.projection_failed", session, characterID, err)
			s.closeCharacterWatch(peer, session.CharacterRevision, "unavailable")
			continue
		}
		if len(executionID) > 0 {
			snapshot.ExecutionID = executionID[0]
		}
		s.sendCharacterProjection(peer, snapshot)
	}
}

func peerCanAccessVisionSheet(ss *Session, p *peer, cid string) bool {
	if !memberCanAccessCharacter(ss, p.member, cid) {
		return false
	}
	scene := ss.Scenes[p.sceneID]
	if !p.playerPreview {
		return true
	}
	t, ok := activeTokenForPeer(p, scene, p.activeTokenID)
	return ok && peerCanControlToken(p, t) && t.CharacterInstanceID == cid
}

func (s *Server) refreshCharacterWatchForSelection(ss *Session, p *peer) {
	if p.characterID != "" {
		s.watchCharacter(ss, p, p.characterID, p.characterWatch, p.characterDelta)
	}
}

func (s *Server) publishCharacterTokens(session *Session, characterIDs map[string]bool) {
	for characterID, deleted := range characterIDs {
		if deleted {
			continue
		}
		for reference := range session.characterReferences[characterID] {
			scene := session.Scenes[reference.SceneID]
			if scene == nil {
				continue
			}
			token, exists := scene.Tokens[reference.TokenID]
			if exists {
				if route := scene.npcRoutes[reference.TokenID]; route != nil {
					s.markNPCPlan(route)
				}
				s.publish(session, scene.ID, "upsert", token, true, token)
			}
		}
	}
}

package server

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"sort"
	"strings"

	defs "planar/internal/definition"
	"planar/internal/rulesource"
	"planar/internal/tomledit"
)

func (p CharacterPresetDefinition) brushOnly() bool {
	return p.Source != nil && p.Source.Values()["brush_only"] == true
}

// Native preset declarations have the same stat, inventory and grant syntax
// as character declarations, but no current resource or live identity.
func (s RulesetSnapshot) decodeV04Preset(id string, fields *defs.RulesetFields) (CharacterPresetDefinition, error) {
	p := CharacterPresetDefinition{ID: id, Source: fields, Stats: map[string]defs.StatValue{}}
	f := fields.Values()
	var err error
	if p.Name, err = rulesource.String(f, "name", true); err != nil {
		return p, err
	}
	if folder, err := rulesource.String(f, "folder", false); err != nil || !validBestiaryPath(folder) {
		return p, fmt.Errorf("invalid preset folder")
	}
	if v, exists := f["brush_only"]; exists {
		if _, ok := v.(bool); !ok {
			return p, fmt.Errorf("preset brush_only must be boolean")
		}
	}
	if p.Kind, err = rulesource.String(f, "kind", false); err != nil {
		return p, err
	}
	if p.AvatarAssetID, err = rulesource.String(f, "avatar", false); err != nil {
		return p, err
	}
	if p.Artwork, err = rulesource.String(f, "artwork", false); err != nil {
		return p, err
	}
	if description, err := rulesource.String(f, "description", false); err != nil {
		return p, err
	} else if err := defs.ValidateText("preset description", description, defs.MaxDefinitionDescriptionRunes, true); err != nil {
		return p, err
	}
	if err := s.validateV04Character(f); err != nil {
		return p, err
	}
	p.ActionIDs = rulesetGrantIDs(f["actions"])
	p.Hotkeys, err = decodeHotkeys(f["hotkeys"], true)
	if err != nil {
		return p, err
	}
	p.EffectIDs = rulesetGrantIDs(f["effects"])
	p.Inventory, err = decodeInventory(f["inventory"])
	if err != nil {
		return p, err
	}
	if err := initializeInventoryResources(p.Inventory, s.Registry.Objects); err != nil {
		return p, err
	}
	if table, ok := f["stat"].(map[string]any); ok {
		var current string
		err := s.walkV04CharacterStats(nil, table, func(id, key string, def defs.StatDefinition, value defs.StatValue) {
			if key == "current" {
				current = id
				return
			}
			p.Stats[id] = value
		})
		if err != nil {
			return p, err
		}
		if current != "" {
			return p, fmt.Errorf("preset stat %q cannot define current; use base", current)
		}
	}
	p.StatFieldOverrides, err = decodeNestedStatFieldOverrides(f["stat_field_overrides"])
	if err != nil {
		return p, err
	}
	custom := maps.Clone(f)
	for _, key := range rulesource.ReservedFields["preset"] {
		delete(custom, key)
	}
	if len(custom) != 0 {
		p.V04, err = defs.NewRulesetFields(custom)
	}
	return p, err
}

// Update native artwork references in the original source, not a detached
// projection of the preset. The caller owns the candidate and commits it atomically.
func rewriteNativePresetArtwork(snapshot *RulesetSnapshot, changes map[string]string) error {
	if len(changes) == 0 {
		return nil
	}
	sources := make(map[string]string, len(snapshot.Files))
	for name, manifest := range snapshot.Files {
		sources[name] = manifest.Source
	}
	for _, id := range defs.SortedIDs(changes) {
		p := snapshot.Registry.Presets[id]
		if p.Source == nil {
			return fmt.Errorf("preset %q is not a native preset", id)
		}
		fields := maps.Clone(p.Source.Values())
		delete(fields, "avatar")
		if changes[id] == "" {
			delete(fields, "artwork")
		} else {
			fields["artwork"] = changes[id]
		}
		next, err := defs.NewRulesetFields(fields)
		if err != nil {
			return err
		}
		owner, err := definitionFileOwner(*snapshot, "preset", id)
		if err != nil {
			return err
		}
		sources[owner], err = rewriteMechanicSource(owner, sources[owner], "preset", id, next)
		if err != nil {
			return err
		}
	}
	next, err := snapshot.compileFiles(sources, true)
	if err != nil {
		return err
	}
	next.Media = snapshot.Media
	*snapshot = next
	return nil
}

func sameSourceDefinitionTable(baseline, target rulesource.DefinitionsTOMLDocument, key string) bool {
	parts := strings.Split(key, "\x00")
	if key == "" {
		return baseline.SchemaVersion == target.SchemaVersion && reflect.DeepEqual(baseline.Ruleset, target.Ruleset)
	}
	if len(parts) < 2 {
		return false
	}
	id := parts[1]
	switch parts[0] {
	case "stats":
		a, ok := baseline.Stats[id]
		b, yes := target.Stats[id]
		return ok && yes && reflect.DeepEqual(a, b)
	case "actions":
		a, ok := baseline.Actions[id]
		b, yes := target.Actions[id]
		if !ok || !yes {
			return false
		}
		if len(parts) == 2 {
			a.Rolls = nil
			b.Rolls = nil
			return a.Name == b.Name && a.ShortName == b.ShortName && a.Description == b.Description && a.Group == b.Group && slices.Equal(a.Tags, b.Tags)
		}
		if len(parts) == 4 && parts[2] == "rolls" {
			var old, new *rulesource.RollTOMLSpec
			for i := range a.Rolls {
				if a.Rolls[i].ID == parts[3] {
					old = &a.Rolls[i]
					break
				}
			}
			for i := range b.Rolls {
				if b.Rolls[i].ID == parts[3] {
					new = &b.Rolls[i]
					break
				}
			}
			return old != nil && new != nil && reflect.DeepEqual(*old, *new)
		}
	case "presets":
		a, ok := baseline.Presets[id]
		b, yes := target.Presets[id]
		if !ok || !yes {
			return false
		}
		if len(parts) == 2 {
			a.Stats = nil
			b.Stats = nil
			return reflect.DeepEqual(a, b)
		}
		if len(parts) == 3 && parts[2] == "stats" {
			return maps.EqualFunc(a.Stats, b.Stats, func(x, y any) bool { return reflect.DeepEqual(x, y) })
		}
	}
	return false
}

func equalRulesetRegistries(left, right RulesetRegistry) bool {
	if len(left.Stats) != len(right.Stats) || len(left.Actions) != len(right.Actions) || len(left.Presets) != len(right.Presets) {
		return false
	}
	for id, a := range left.Stats {
		b, ok := right.Stats[id]
		if !ok || !equalStatDefinition(a, b) {
			return false
		}
	}
	for id, a := range left.Actions {
		b, ok := right.Actions[id]
		if !ok || !equalActionDefinition(a, b) {
			return false
		}
	}
	for id, a := range left.Presets {
		b, ok := right.Presets[id]
		if !ok || !equalPresetDefinition(a, b) {
			return false
		}
	}
	return maps.EqualFunc(left.Effects, right.Effects, rulesource.EqualRulesetFields) &&
		maps.EqualFunc(left.Objects, right.Objects, rulesource.EqualRulesetFields)
}

// RenderRulesetFileTOML creates a current source-preserving view on demand.
// Manifest.Source is always the original uploaded file, never the output here.
func RenderRulesetFileTOML(snapshot RulesetSnapshot, name string) (string, error) {
	manifest, ok := snapshot.Files[name]
	if !ok || manifest.Source == "" {
		// Upgrade old saved sessions which predate persisted TOML source.
		upgraded, err := RulesetSnapshotWithSources(snapshot)
		if err != nil {
			return "", err
		}
		manifest, ok = upgraded.Files[name]
		if !ok || manifest.Source == "" {
			return "", fmt.Errorf("unknown ruleset file %q", name)
		}
		snapshot = upgraded
	}
	source := manifest.Source
	if manifest.V04 {
		baseline, v04, err := rulesource.V04Source([]byte(source))
		if err != nil {
			return "", err
		}
		if !v04 || !rulesource.EqualV04Documents(baseline, snapshot.v04Document(&manifest)) {
			return "", fmt.Errorf("v0.4 definitions in %q must be edited in their source TOML", name)
		}
		return source, nil
	}
	// Fast path: the original is already the current state.
	desiredRegistry := rulesetFileRegistry(snapshot, manifest)
	var meta *RulesetMetadata
	if manifest.HasMetadata && snapshot.Metadata != (RulesetMetadata{}) {
		copy := snapshot.Metadata
		meta = &copy
	}
	desired, err := encodeDefinitionsDocumentTOML(desiredRegistry, meta)
	if err != nil {
		return "", err
	}
	// Verify normalized TOML values first. For unchanged documents, preserve
	// the original bytes even when the source uses unusual TOML styling.
	baseline, err := decodeRulesetSourceFile(name, source)
	if err != nil {
		return "", err
	}
	targetDoc, err := decodeDefinitionsTOMLDocument(desired)
	if err != nil {
		return "", err
	}
	if rulesource.SameTOMLDocument(baseline, targetDoc) {
		return source, nil
	}
	oldTables, err := tomledit.Tables(source)
	if err != nil {
		return "", fmt.Errorf("%s: %w", name, err)
	}
	newTables, err := tomledit.Tables(string(desired))
	if err != nil {
		return "", err
	}
	target := map[string]tomledit.Table{}
	for _, table := range newTables {
		if _, ok := target[table.Key]; ok {
			return "", fmt.Errorf("duplicate target table %q", table.Key)
		}
		target[table.Key] = table
	}
	existing := map[string]bool{}
	var out strings.Builder
	for _, table := range oldTables {
		want, ok := target[table.Key]
		if !ok {
			// Retain comments, but remove header/data of deleted definitions.
			for _, line := range table.Lines {
				if strings.HasPrefix(strings.TrimSpace(line), "#") || strings.TrimSpace(line) == "" {
					out.WriteString(line)
				}
			}
			continue
		}
		if existing[table.Key] {
			return "", fmt.Errorf("duplicate source table %q", table.Key)
		}
		existing[table.Key] = true
		if sameSourceDefinitionTable(baseline, targetDoc, table.Key) {
			out.WriteString(strings.Join(table.Lines, ""))
			continue
		}
		merged, err := tomledit.RewriteTable(table, want)
		if err != nil {
			return "", fmt.Errorf("%s %q: %w", name, table.Key, err)
		}
		out.WriteString(merged)
	}
	keys := make([]string, 0, len(target))
	for key, table := range target {
		if existing[key] {
			continue
		}
		// Canonical encoding may emit empty parent tables such as [stats]
		// alongside [stats.hp]. Child tables already define those parents, so
		// adding the empty table only changes source formatting and conflicts
		// with array-of-table forms such as [[stats]].
		hasAssignment := false
		for _, line := range table.Lines {
			if _, _, _, ok := tomledit.ValueRange(line); ok {
				hasAssignment = true
				break
			}
		}
		if hasAssignment {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	for _, key := range keys {
		if key == "" {
			return "", fmt.Errorf("cannot safely add root TOML fields")
		}
		if out.Len() > 0 && !strings.HasSuffix(out.String(), "\n") {
			out.WriteString("\n")
		}
		out.WriteString("\n")
		out.WriteString(strings.Join(target[key].Lines, ""))
	}
	result := out.String()
	if len(result) > defs.MaxDefinitionDocumentBytes {
		return "", fmt.Errorf("%s: TOML exceeds size limit", name)
	}
	check, err := decodeRulesetSourceFile(name, result)
	if err != nil {
		return "", fmt.Errorf("%s: rewritten TOML invalid: %w", name, err)
	}
	if !rulesource.SameTOMLDocument(check, targetDoc) {
		return "", fmt.Errorf("%s: rewritten TOML does not match current definitions", name)
	}
	return result, nil
}

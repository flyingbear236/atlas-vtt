package server

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/pelletier/go-toml/v2"
	"github.com/pelletier/go-toml/v2/unstable"

	defs "planar/internal/definition"
	"planar/internal/portable"
	"planar/internal/rulesource"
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

func rulesetDraftOptionsDigest(opts portable.ImportOptions, draft *rulesetDraftRequest) string {
	digest := portable.OptionsDigest(opts)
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
		if len(archive.DraftSources) != 0 || len(archive.Media) != 0 || len(archive.Unknown) != 0 || len(archive.AppearancePacks) != 0 || len(archive.Directories) != 0 {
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
	names := defs.SortedIDs(archive.Ruleset)
	for _, name := range defs.SortedIDs(archive.Characters) {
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
	for _, name := range defs.SortedIDs(documents) {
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
		for _, name := range defs.SortedIDs(archive.Ruleset) {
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

type rulesetDraftEntity struct {
	File string `json:"file,omitempty"`
	Kind string `json:"kind"`
	ID   string `json:"id"`
}

func (e rulesetDraftEntity) key() string {
	if e.Kind == "sheet" {
		return "sheet"
	}
	return e.Kind + "." + e.ID
}

type rulesetDraftLocation struct {
	Start  int                `json:"start"`
	End    int                `json:"end"`
	Entity rulesetDraftEntity `json:"entity,omitzero"`
}

type rulesetDraftStatement struct {
	path, owner       string
	start, end        int
	valueAt, valueEnd int
	inventoryTable    int
}

type rulesetDraftSource struct {
	name, text string
	entities   map[string]rulesetDraftEntity // source path -> entity
	statements []rulesetDraftStatement
}

func indexRulesetDraftSource(name, text string) (rulesetDraftSource, error) {
	source := rulesetDraftSource{name: name, text: text, entities: map[string]rulesetDraftEntity{}}
	doc, v04, err := rulesource.V04Source([]byte(text))
	if err != nil {
		return source, err
	}
	if v04 {
		for kind, entities := range doc {
			for id := range entities {
				entity := rulesetDraftEntity{name, kind, id}
				source.entities[entity.key()] = entity
			}
		}
	} else {
		legacy, err := decodeRulesetSourceFile(name, text)
		if err != nil {
			return source, err
		}
		add := func(kind, section, id string) {
			source.entities[rulesource.Path([]string{section, id})] = rulesetDraftEntity{name, kind, id}
		}
		for id := range legacy.Stats {
			add("stat", "stats", id)
		}
		for id := range legacy.Actions {
			add("action", "actions", id)
		}
		for id := range legacy.Presets {
			add("preset", "presets", id)
		}
	}
	source.statements, err = scanRulesetDraftStatements(text, source.entities)
	return source, err
}

func scanRulesetDraftStatements(text string, entities map[string]rulesetDraftEntity) ([]rulesetDraftStatement, error) {
	var parser unstable.Parser
	parser.Reset([]byte(text))
	var result []rulesetDraftStatement
	var table, inventory []string
	inventoryTable := -1
	type legacyStatRow struct {
		start, end int
		owner      string
	}
	var legacyRows []legacyStatRow
	legacyRow := -1
	finishLegacyRow := func() {
		if legacyRow >= 0 {
			legacyRows[legacyRow].end = len(result)
			legacyRow = -1
		}
	}
	for parser.NextExpression() {
		node := parser.Expression()
		statement := rulesetDraftStatement{inventoryTable: -1}
		var parts []string
		if node.Kind == unstable.KeyValue {
			keys := rulesource.TOMLKey(node)
			parts = append(slices.Clone(table), keys...)
			if legacyRow >= 0 && slices.Equal(keys, []string{"id"}) && node.Value().Kind == unstable.String {
				legacyRows[legacyRow].owner = rulesource.Path([]string{"stats", string(node.Value().Data)})
			}
			raw := node.Raw
			statement.start, statement.valueEnd = int(raw.Offset), int(raw.Offset+raw.Length)
			for keys := node.Key(); keys.Next(); {
				key := keys.Node().Raw
				statement.valueAt = int(key.Offset + key.Length)
			}
			equals := strings.IndexByte(text[statement.valueAt:statement.valueEnd], '=')
			if equals < 0 {
				return nil, fmt.Errorf("missing TOML assignment")
			}
			statement.valueAt += equals + 1
			for statement.valueAt < statement.valueEnd && (text[statement.valueAt] == ' ' || text[statement.valueAt] == '\t') {
				statement.valueAt++
			}
			statement.end = statement.valueEnd
		} else {
			finishLegacyRow()
			parts = rulesource.TOMLKey(node)
			table = parts
			if node.Kind == unstable.ArrayTable && slices.Equal(parts, []string{"stats"}) {
				legacyRow = len(legacyRows)
				legacyRows = append(legacyRows, legacyStatRow{start: len(result)})
			}
			for keys := node.Key(); keys.Next(); {
				key := keys.Node().Raw
				if statement.end == 0 {
					statement.start = int(key.Offset)
				}
				statement.end = int(key.Offset + key.Length)
			}
			if !slices.Equal(inventory, parts[:min(len(inventory), len(parts))]) {
				inventoryTable = -1
			}
		}
		statement.path = rulesource.Path(parts)
		for n := len(parts); n >= 2; n-- {
			key := rulesource.Path(parts[:n])
			if _, ok := entities[key]; ok {
				statement.owner = key
				break
			}
		}
		if node.Kind == unstable.ArrayTable && statement.owner != "" && statement.path == statement.owner+".inventory" {
			inventoryTable, inventory = len(result), parts
		}
		statement.inventoryTable = inventoryTable
		statement.start = strings.LastIndexByte(text[:statement.start], '\n') + 1
		if i := strings.IndexByte(text[statement.end:], '\n'); i >= 0 {
			statement.end += i + 1
		} else {
			statement.end = len(text)
		}
		result = append(result, statement)
	}
	finishLegacyRow()
	for _, row := range legacyRows {
		if _, exists := entities[row.owner]; exists {
			for i := row.start; i < row.end; i++ {
				result[i].owner = row.owner
			}
		}
	}
	return result, parser.Error()
}

func draftSyntaxLocation(data []byte, err error) rulesetDraftLocation {
	var syntax *toml.DecodeError
	if !errors.As(err, &syntax) {
		return rulesetDraftLocation{}
	}
	line, _ := syntax.Position()
	start := 0
	for i := 1; i < line && start < len(data); i++ {
		index := bytes.IndexByte(data[start:], '\n')
		if index < 0 {
			return rulesetDraftLocation{}
		}
		start += index + 1
	}
	end := len(data)
	if index := bytes.IndexByte(data[start:], '\n'); index >= 0 {
		end = start + index
	}
	return rulesetDraftLocation{Start: start, End: end}
}

func (s rulesetDraftSource) location(entity rulesetDraftEntity, field, ref string) rulesetDraftLocation {
	location := rulesetDraftLocation{Entity: entity}
	best := -1
	for _, item := range s.statements {
		owner := s.entities[item.owner]
		if owner != entity {
			continue
		}
		if best < 0 {
			location.Start, location.End, best = item.start, item.end, 0
		}
		if ref != "" && item.valueEnd > item.valueAt {
			if index := strings.Index(s.text[item.valueAt:item.valueEnd], ref); index >= 0 {
				location.Start = item.valueAt + index
				location.End = location.Start + len(ref)
				return location
			}
		}
		suffix := strings.TrimPrefix(item.path, item.owner+".")
		if field != "" && (suffix == field || strings.HasPrefix(field, suffix+".")) && len(suffix) > best {
			location.Start, location.End, best = item.start, item.end, len(suffix)
		}
	}
	// A dotted/array definition without an individually recognized block can
	// still be edited in the textarea. Never guess a block to delete.
	if best < 0 {
		location.Entity = rulesetDraftEntity{}
	}
	return location
}

func rulesetDraftCompilerIssues(files map[string]string, first error, catalog *appearanceCatalog) []portableImportIssue {
	names := defs.SortedIDs(files)
	documents := map[string]rulesource.V04Document{}
	index := map[string]rulesetDraftSource{}
	for _, name := range names {
		source, err := indexRulesetDraftSource(name, files[name])
		if err == nil {
			index[name] = source
		}
		if doc, v04, err := rulesource.V04Source([]byte(files[name])); v04 && err == nil {
			documents[name] = doc
		}
	}
	var issues []portableImportIssue
	if len(documents) != 0 && len(documents) == len(files) {
		if snapshot, err := assembleRulesetV04(files, names, documents); err == nil {
			snapshot.Registry.appearance = catalog
			_ = visitRulesetV04Problems(snapshot, true, func(problem error) bool {
				issues = append(issues, locateRulesetDraftError(names, index, problem))
				return len(issues) < maxPortableImportIssues
			})
		}
	}
	if len(issues) == 0 {
		issues = append(issues, locateRulesetDraftError(names, index, first))
	}
	return issues
}

func locateRulesetDraftError(names []string, sources map[string]rulesetDraftSource, err error) portableImportIssue {
	message := err.Error()
	issue := portableImportIssue{Message: message}
	var conflict *RulesetDefinitionConflictError
	if errors.As(err, &conflict) {
		issue.File = conflict.SecondFile
		source := sources[issue.File]
		issue.Location = source.location(rulesetDraftEntity{issue.File, conflict.Kind, conflict.ID}, "", "")
		return issue
	}
	message = strings.TrimPrefix(message, "ruleset package: ")
	address, detail, _ := strings.Cut(message, ": ")
	var scopedFile string
	for _, name := range names {
		if strings.HasPrefix(message, name+": ") {
			address, detail, _ = strings.Cut(strings.TrimPrefix(message, name+": "), ": ")
			issue.File = name
			scopedFile = name
			break
		}
	}
	ref := ""
	if start := strings.IndexByte(detail, '"'); start >= 0 {
		if end := strings.IndexByte(detail[start+1:], '"'); end >= 0 {
			ref = detail[start+1 : start+1+end]
		}
	}
	best := 0
	for _, name := range names {
		source, exists := sources[name]
		if !exists || scopedFile != "" && scopedFile != name {
			continue
		}
		for _, entity := range source.entities {
			key := entity.key()
			if len(key) <= best || address != key && !strings.HasPrefix(address, key+".") {
				continue
			}
			best, issue.File = len(key), name
			issue.Location = source.location(entity, strings.TrimPrefix(address, key+"."), ref)
		}
	}
	return issue
}

type rulesetDraftTextEdit struct {
	start, end int
	text       string
}

func applyRulesetDraftTextEdits(text string, edits []rulesetDraftTextEdit) string {
	if len(edits) == 0 {
		return text
	}
	var out strings.Builder
	offset := 0
	for _, edit := range edits {
		out.WriteString(text[offset:edit.start])
		out.WriteString(edit.text)
		offset = edit.end
	}
	out.WriteString(text[offset:])
	return out.String()
}

func (s rulesetDraftSource) removeBlocks(remove map[string]bool) (string, error) {
	var edits []rulesetDraftTextEdit
	found := map[string]bool{}
	for _, statement := range s.statements {
		if entity, ok := s.entities[statement.owner]; ok && remove[entity.key()] {
			edits = append(edits, rulesetDraftTextEdit{start: statement.start, end: statement.end})
			found[entity.key()] = true
		}
	}
	for _, entity := range s.entities {
		if remove[entity.key()] && !found[entity.key()] {
			return "", fmt.Errorf("%s: блок %s нужно удалить из TOML вручную", s.name, entity.key())
		}
	}
	return applyRulesetDraftTextEdits(s.text, edits), nil
}

func draftReferenceRemoved(raw, kind string, removed map[string]bool, legacy bool) bool {
	parts, err := rulesource.ParsePath(raw)
	if err != nil {
		return false
	}
	if legacy {
		return removed[kind+"."+rulesource.Path(parts)]
	}
	return len(parts) > 1 && parts[0] == kind && removed[rulesource.Path(parts)]
}

func (s rulesetDraftSource) draftValue(statement rulesetDraftStatement) any {
	if statement.valueEnd <= statement.valueAt {
		return nil
	}
	var decoded map[string]any
	if toml.Unmarshal([]byte("value = "+s.text[statement.valueAt:statement.valueEnd]), &decoded) != nil {
		return nil
	}
	return decoded["value"]
}

func draftFieldKind(owner, field string) string {
	switch {
	case field == "actions" && (owner == "object" || owner == "character" || owner == "preset"):
		return "action"
	case field == "effects" && (owner == "object" || owner == "character" || owner == "preset"):
		return "effect"
	case field == "inventory" && (owner == "character" || owner == "preset"):
		return "object"
	}
	return ""
}

func cleanRulesetDraftValue(raw any, kind string, removed map[string]bool, legacy bool) (any, int) {
	values, ok := raw.([]any)
	if !ok || kind == "" {
		return raw, 0
	}
	matches := func(entry any) bool {
		if kind == "object" {
			item, _ := entry.(map[string]any)
			entry = item["object"]
		}
		ref, ok := entry.(string)
		return ok && draftReferenceRemoved(ref, kind, removed, legacy)
	}
	if !slices.ContainsFunc(values, matches) {
		return raw, 0
	}
	kept := slices.DeleteFunc(slices.Clone(values), matches)
	return kept, len(values) - len(kept)
}

func (s rulesetDraftSource) cleanReferences(removed map[string]bool) (string, int, error) {
	if len(removed) == 0 {
		return s.text, 0, nil
	}
	removedInventory := map[int]bool{}
	for _, st := range s.statements {
		if st.inventoryTable >= 0 && st.path == st.owner+".inventory.object" {
			if ref, ok := s.draftValue(st).(string); ok && draftReferenceRemoved(ref, "object", removed, false) {
				removedInventory[st.inventoryTable] = true
			}
		}
	}
	count := len(removedInventory)
	var edits []rulesetDraftTextEdit
	for _, st := range s.statements {
		if removedInventory[st.inventoryTable] {
			edits = append(edits, rulesetDraftTextEdit{start: st.start, end: st.end})
			continue
		}
		owner := s.entities[st.owner]
		if owner.Kind == "" || st.valueEnd <= st.valueAt {
			continue
		}
		var kept any
		var cleaned int
		if st.path == st.owner {
			fields, _ := s.draftValue(st).(map[string]any)
			for key, value := range fields {
				next, n := cleanRulesetDraftValue(value, draftFieldKind(owner.Kind, key), removed, owner.Kind == "preset" && strings.HasPrefix(st.owner, "presets."))
				if n != 0 {
					fields[key] = next
					cleaned += n
				}
			}
			kept = fields
		} else {
			field := strings.TrimPrefix(st.path, st.owner+".")
			if kind := draftFieldKind(owner.Kind, field); kind != "" {
				kept, cleaned = cleanRulesetDraftValue(s.draftValue(st), kind, removed, owner.Kind == "preset" && strings.HasPrefix(st.owner, "presets."))
			}
		}
		if cleaned == 0 {
			continue
		}
		var b bytes.Buffer
		if err := toml.NewEncoder(&b).SetTablesInline(true).Encode(map[string]any{"value": kept}); err != nil {
			return "", 0, err
		}
		_, value, ok := strings.Cut(b.String(), " = ")
		if !ok {
			return "", 0, fmt.Errorf("не удалось записать список в %s", s.name)
		}
		edits = append(edits, rulesetDraftTextEdit{start: st.valueAt, end: st.valueEnd, text: strings.TrimRight(value, "\r\n")})
		count += cleaned
	}
	return applyRulesetDraftTextEdits(s.text, edits), count, nil
}

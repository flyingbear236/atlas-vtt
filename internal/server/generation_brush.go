package server

import (
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"

	defs "planar/internal/definition"
)

type brushEntry struct {
	Fixed     bool                 `json:"fixed,omitempty"`
	Part      string               `json:"part,omitempty"`
	Overrides *GenerationOverrides `json:"overrides,omitempty"`
	PresetID  string               `json:"presetId"`
	Count     *int                 `json:"count,omitempty"`
	Weight    *float64             `json:"weight,omitempty"`
}
type brushSimulation struct {
	Enabled bool     `json:"enabled"`
	Groups  []string `json:"groups,omitempty"`
}
type brushRecipe struct {
	Mode       string              `json:"mode"`
	Entries    []brushEntry        `json:"entries"`
	Total      *int                `json:"total,omitempty"`
	Overrides  GenerationOverrides `json:"overrides,omitempty"`
	Simulation brushSimulation     `json:"simulation"`
}
type campaignBrush struct {
	ID       string      `json:"id"`
	Name     string      `json:"name"`
	Revision uint64      `json:"revision"`
	Recipe   brushRecipe `json:"recipe"`
}
type brushIntent struct {
	BrushID  string       `json:"brushId,omitempty"`
	Revision uint64       `json:"revision,omitempty"`
	Recipe   *brushRecipe `json:"recipe,omitempty"`
}
type brushRow struct {
	PresetID   string         `json:"presetId"`
	Count      int            `json:"count"`
	Parameters map[string]any `json:"parameters,omitempty"`
}

// Zero means the author did not specify a ceiling.
func (b brushRecipe) maximum() int {
	if b.Total != nil {
		return *b.Total
	}
	return 0
}

func (b brushRecipe) counts() ([]brushRow, error) {
	return b.portions(0)
}

func (b brushRecipe) portions(amount int) ([]brushRow, error) {
	weighted := b.Mode == "weight"
	if len(b.Entries) == 0 || len(b.Entries) > 512 || !weighted && (b.Mode != "count" || b.Total != nil) {
		return nil, problem("invalid_request", "recipe", "Укажите строки и режим count или weight")
	}
	if len(b.Simulation.Groups) > 32 {
		return nil, problem("limit", "simulation.groups", "Допустимо до 32 групп")
	}
	groups := map[string]bool{}
	for _, g := range b.Simulation.Groups {
		if groups[g] || g != "" && !validNPCGroup(g) {
			return nil, problem("invalid_request", "simulation.groups", "Проверьте названия групп")
		}
		groups[g] = true
	}
	rows := make([]brushRow, len(b.Entries))
	seen := map[string]bool{}
	sum := 0.
	total := 0
	for i, e := range b.Entries {
		path := fmt.Sprintf("entries[%d]", i)
		key := e.PresetID + "\x00" + e.Part
		if seen[key] || defs.ValidateID(e.PresetID) != nil || len(e.Part) > 280 {
			return nil, problem("invalid_request", path, "Проверьте ID и повторы шаблонов")
		}
		seen[key] = true
		rows[i].PresetID = e.PresetID
		if weighted {
			if e.Count != nil || e.Weight == nil || *e.Weight < 0 || math.IsNaN(*e.Weight) {
				return nil, problem("invalid_weight", path+".weight", "Требуется неотрицательный вес без count")
			}
			sum += *e.Weight
		} else {
			if e.Weight != nil || e.Count == nil || *e.Count < 1 || *e.Count > 512 {
				return nil, problem("invalid_request", path+".count", "Требуется количество 1–512 без weight")
			}
			rows[i].Count = *e.Count
			total += *e.Count
		}
	}
	if weighted {
		total = maxNPCRoutesPerScene
		if limit := b.maximum(); limit != 0 {
			total = limit
		}
	} else {
		// Legacy count recipes retain their old default preview size, but a
		// painted amount uses the counts as weights, with no implied cap.
		sum = float64(total)
	}
	if total < 1 || total > maxNPCRoutesPerScene || amount < 0 || amount > maxNPCRoutesPerScene || weighted && amount > total {
		return nil, problem("limit", "total", "Допустимо от 1 до 512 участников")
	}
	if !weighted && (amount == 0 || amount == total) {
		return rows, nil
	}
	if amount > 0 {
		total = amount
	}
	if sum <= 0 || math.IsInf(sum, 0) {
		return nil, problem("invalid_weight", "entries", "Нужна конечная положительная сумма весов")
	}
	order := make([]int, len(rows))
	remainder := make([]float64, len(rows))
	left := total
	for i, e := range b.Entries {
		weight := float64(rows[i].Count)
		if weighted {
			weight = *e.Weight
		}
		exact := weight / sum * float64(total)
		rows[i].Count = int(exact)
		left -= rows[i].Count
		remainder[i] = exact - float64(rows[i].Count)
		order[i] = i
	}
	slices.SortStableFunc(order, func(i, j int) int {
		if remainder[i] > remainder[j] {
			return -1
		}
		if remainder[i] < remainder[j] {
			return 1
		}
		return 0
	})
	for _, i := range order[:left] {
		rows[i].Count++
	}
	return rows, nil
}

func (ss *Session) calculateBrush(r EffectiveRegistry, b brushRecipe, details bool) ([]brushRow, error) {
	catalog, err := activeAppearance(r.appearance)
	if err != nil {
		return nil, err
	}
	r.appearance = catalog.WithOptionalWardrobe()
	return ss.calculatePortions(r, b, details, 0)
}

func (ss *Session) calculatePortions(r EffectiveRegistry, b brushRecipe, details bool, amount int) ([]brushRow, error) {
	rows, err := b.portions(amount)
	if err != nil {
		return nil, err
	}
	for i, row := range rows {
		key := row.PresetID
		info, err := ss.describeGeneration(r, key, b.overridesFor(i), details)
		if err != nil {
			issue := *generationIssue(err, "presetId")
			issue.Path = "entries." + key + "." + issue.Path
			return nil, &issue
		}
		if details {
			rows[i].Parameters = info
		}
	}
	return rows, nil
}

func (ss *Session) brushRecipe(intent brushIntent, local GenerationOverrides) (brushRecipe, error) {
	var recipe brushRecipe
	if intent.BrushID != "" {
		b, ok := ss.Brushes[intent.BrushID]
		if !ok {
			return recipe, problem("missing_definition", "brushId", "Кисть не найдена")
		}
		if b.Revision != intent.Revision {
			return recipe, problem("revision_conflict", "revision", "Кисть изменилась")
		}
		recipe = b.Recipe
	} else if intent.Recipe == nil || intent.Revision != 0 {
		return recipe, problem("invalid_request", "recipe", "Укажите рецепт или ID с ревизией")
	}
	if intent.Recipe != nil {
		recipe = *intent.Recipe
	}
	recipe.Overrides = overlayGeneration(recipe.Overrides, local)
	return recipe, nil
}

func (b brushRecipe) overridesFor(i int) GenerationOverrides {
	common := b.Overrides
	if b.Entries[i].Fixed {
		common.Tags = nil
	}
	if part := b.Entries[i].Overrides; part != nil {
		combined := overlayGeneration(*part, common)
		if len(common.Chance)+len(common.Include)+len(common.Exclude) == 0 {
			return combined
		}
		// Treat each trait independently, including a change from excluded to
		// probabilistic. Leave the other traits of a merged source intact.
		combined.Chance = map[string]float64{}
		maps.Copy(combined.Chance, common.Chance)
		combined.Include = slices.Clone(common.Include)
		combined.Exclude = slices.Clone(common.Exclude)
		inherits := func(key string) bool {
			_, ok := common.Chance[key]
			return !ok && !slices.Contains(common.Include, key) && !slices.Contains(common.Exclude, key)
		}
		for key, v := range part.Chance {
			if inherits(key) {
				combined.Chance[key] = v
			}
		}
		for _, key := range part.Include {
			if inherits(key) {
				combined.Include = append(combined.Include, key)
			}
		}
		for _, key := range part.Exclude {
			if inherits(key) {
				combined.Exclude = append(combined.Exclude, key)
			}
		}
		return combined
	}
	return common
}

func overlayGeneration(base, local GenerationOverrides) GenerationOverrides {
	if len(local.Tags) > 0 {
		tags := map[string]any{}
		maps.Copy(tags, base.Tags)
		maps.Copy(tags, local.Tags)
		base.Tags = tags
	}
	if local.Include != nil {
		base.Include = local.Include
	}
	if local.Exclude != nil {
		base.Exclude = local.Exclude
	}
	if local.Chance != nil {
		base.Chance = local.Chance
	}
	return base
}

func (m *characterMutation) editBrush(c Command, r EffectiveRegistry) error {
	var q struct {
		brushIntent
		Name      string              `json:"name"`
		Folder    *string             `json:"folder"`
		Copy      bool                `json:"copy"`
		Overrides GenerationOverrides `json:"overrides"`
	}
	if err := decodeIntent(c.Generation, &q); err != nil {
		return err
	}
	ss := m.session
	recipe, err := ss.brushRecipe(q.brushIntent, q.Overrides)
	if err != nil {
		return err
	}
	b := ss.Brushes[q.BrushID]
	if c.Type == "brushDelete" {
		if b.ID == "" || q.Copy || q.Recipe != nil {
			return problem("invalid_request", "brushId", "Укажите кисть для удаления")
		}
	} else {
		if b.ID == "" || q.Copy {
			if len(ss.Brushes) >= 512 {
				return problem("limit", "brushId", "До 512 кистей в кампании")
			}
			b.ID, b.Revision = id(), 0
		}
		if q.Name != "" {
			b.Name = strings.TrimSpace(q.Name)
		}
		if b.Name == "" || len(b.Name) > 256 || q.Copy && strings.TrimSpace(q.Name) == "" {
			return problem("invalid_request", "name", "Укажите имя кисти до 256 байт")
		}
		for id, other := range ss.Brushes {
			if id != b.ID && other.Name == b.Name {
				return problem("invalid_request", "name", "Кисть с таким названием уже есть")
			}
		}
		if _, err = ss.calculateBrush(r, recipe, false); err != nil {
			return err
		}
		b.Recipe = recipe
		b.Revision++
	}
	next := map[string]campaignBrush{}
	maps.Copy(next, ss.Brushes)
	if c.Type == "brushDelete" {
		delete(next, b.ID)
		delete(m.folders().Items, "b:"+b.ID)
	} else {
		if q.Folder != nil {
			f := m.folders()
			f.Items["b:"+b.ID] = bestiaryPlacement{*q.Folder}
			if err := f.validate(); err != nil {
				return err
			}
		}
		next[b.ID] = b
	}
	old := ss.Brushes
	m.oldBrushes = &old
	ss.Brushes = next
	m.generation = &generationResult{BrushID: b.ID, BrushRevision: b.Revision}
	return nil
}

func (ss *Session) readBrush(p *peer, c Command, q generationRequest, r EffectiveRegistry) (any, error) {
	if q.Op == "space" {
		return ss.brushSpace(p, c, q.PreviewID)
	}
	catalog, err := activeAppearance(r.appearance)
	if err != nil {
		return nil, err
	}
	r.appearance = catalog.WithOptionalWardrobe()
	switch q.Op {
	case "brushes", "brush":
		ids := defs.SortedIDs(ss.Brushes)
		if q.Op == "brushes" && len(q.IDs) > 0 {
			if len(q.IDs) > 64 {
				return nil, problem("limit", "ids", "До 64 кистей за запрос")
			}
			ids = q.IDs
		}
		if q.Op == "brush" {
			if _, ok := ss.Brushes[q.BrushID]; !ok {
				return nil, problem("missing_definition", "brushId", "Кисть не найдена")
			}
			ids = []string{q.BrushID}
		}
		a, b := q.bounds(len(ids))
		list := make([]any, 0, b-a)
		for _, key := range ids[a:b] {
			brush := ss.Brushes[key]
			if brush.ID == "" {
				return nil, problem("missing_definition", "ids", "Кисть не найдена")
			}
			_, err := ss.calculateBrush(r, brush.Recipe, false)
			item := map[string]any{"brush": brush, "available": err == nil}
			if err != nil {
				item["problem"] = generationIssue(err, "recipe")
			}
			list = append(list, item)
		}
		return map[string]any{"total": len(ids), "items": list}, nil
	}
	recipe, err := ss.brushRecipe(q.brushIntent, q.Overrides)
	if err != nil {
		return nil, err
	}
	rows, err := ss.calculatePortions(r, recipe, q.Op == "calculate", q.Amount)
	if err != nil {
		return nil, err
	}
	if q.Op == "calculate" {
		return rows, nil
	}
	d := &generationDraft{kind: "brush", rows: rows, simulation: recipe.Simulation, brushID: q.BrushID, brushRevision: q.Revision}
	seed := id()
	for i, row := range rows {
		overrides := recipe.overridesFor(i)
		for range row.Count {
			ch, err := r.GenerateCharacter(nextCharacterID(ss), row.PresetID, overrides, fmt.Sprintf("%s:%d", seed, len(d.members)))
			ch.BrushName = ss.Brushes[q.BrushID].Name
			if ch.BrushName == "" {
				ch.BrushName = "Разовая кисть"
			}
			if err == nil {
				err = d.addMember(ch, r)
			}
			if err != nil {
				return nil, generationIssue(err, "entries."+row.PresetID)
			}
		}
	}
	channelRNG(seed, "placement").Shuffle(len(d.members), func(i, j int) { d.members[i], d.members[j] = d.members[j], d.members[i] })
	if q.Op == "samples" {
		return d.page("", r, q)
	}
	key, err := ss.keepDraft(p.member.ID, d, c.at)
	if err != nil {
		return nil, err
	}
	return d.page(key, r, q)
}

// Only resolve visible covers. No inventory, mechanics or retained drafts.
func (ss *Session) brushCovers(r EffectiveRegistry, ids []string) (any, error) {
	if len(ids) > 16 {
		return nil, problem("limit", "ids", "До 16 обложек")
	}
	plan := r.generationPlan()
	if plan == nil {
		plan = &generationPlan{}
	}
	cat, err := activeAppearance(r.appearance)
	if err != nil {
		return nil, err
	}
	cat = cat.WithOptionalWardrobe()
	covers := map[string][]any{}
	for _, key := range ids {
		b := ss.Brushes[key]
		if b.ID == "" || len(b.Recipe.Entries) == 0 {
			continue
		}
		for i := range 3 {
			j := i % len(b.Recipe.Entries)
			preset := r.Presets[b.Recipe.Entries[j].PresetID]
			if preset.ID == "" {
				continue
			}
			asset := resolvePresetArtwork(&preset, ss.Ruleset, ss.Assets).AssetID
			var raw any
			if preset.Source != nil {
				raw = preset.Source.Values()["appearance"]
			}
			o := b.Recipe.overridesFor(j)
			domains, err := plan.presets[preset.ID].overrideTags(o, plan)
			if err != nil {
				continue
			}
			_, record, _, err := cat.ResolveGameTags(raw, domains, plan.domains, fmt.Sprintf("cover:%s:%d", key, i), o.Tags["profession"] != nil)
			if err == nil {
				covers[key] = append(covers[key], map[string]any{"appearance": record, "avatarAssetId": asset})
			}
		}
	}
	return covers, nil
}

func validateBrush(ss *Session, key string) error {
	b := ss.Brushes[key]
	if len(ss.Brushes) > 512 || b.ID != key || defs.ValidateID(key) != nil || b.Revision == 0 || b.Name == "" || len(b.Name) > 256 {
		return fmt.Errorf("invalid brush %q", key)
	}
	_, err := b.Recipe.counts()
	return err
}

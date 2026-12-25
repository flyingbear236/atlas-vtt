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
	PresetID string   `json:"presetId"`
	Count    *int     `json:"count,omitempty"`
	Weight   *float64 `json:"weight,omitempty"`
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

func (b brushRecipe) counts() ([]brushRow, error) {
	weighted := b.Mode == "weight"
	if len(b.Entries) == 0 || len(b.Entries) > 512 || !weighted && b.Mode != "count" || weighted != (b.Total != nil) {
		return nil, problem("invalid_request", "recipe", "Укажите строки и только один режим count или weight с total")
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
		if seen[e.PresetID] || defs.ValidateID(e.PresetID) != nil {
			return nil, problem("invalid_request", path, "Проверьте ID и повторы шаблонов")
		}
		seen[e.PresetID] = true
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
		total = *b.Total
	}
	if total < 1 || total > maxNPCRoutesPerScene {
		return nil, problem("limit", "total", "Допустимо от 1 до 512 участников")
	}
	if !weighted {
		return rows, nil
	}
	if sum <= 0 || math.IsInf(sum, 0) {
		return nil, problem("invalid_weight", "entries", "Нужна конечная положительная сумма весов")
	}
	order := make([]int, len(rows))
	remainder := make([]float64, len(rows))
	left := total
	for i, e := range b.Entries {
		exact := *e.Weight / sum * float64(total)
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
	rows, err := b.counts()
	if err != nil {
		return nil, err
	}
	for i, row := range rows {
		key := row.PresetID
		info, err := ss.describeGeneration(r, key, b.Overrides, details)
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
	if len(local.Tags) > 0 {
		tags := map[string]any{}
		maps.Copy(tags, recipe.Overrides.Tags)
		maps.Copy(tags, local.Tags)
		recipe.Overrides.Tags = tags
	}
	if local.Include != nil {
		recipe.Overrides.Include = local.Include
	}
	if local.Exclude != nil {
		recipe.Overrides.Exclude = local.Exclude
	}
	return recipe, nil
}

func (m *characterMutation) editBrush(c Command, r EffectiveRegistry) error {
	var q struct {
		brushIntent
		Name      string              `json:"name"`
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
	} else {
		next[b.ID] = b
	}
	old := ss.Brushes
	m.oldBrushes = &old
	ss.Brushes = next
	m.generation = &generationResult{BrushID: b.ID, BrushRevision: b.Revision}
	return nil
}

func (ss *Session) readBrush(p *peer, c Command, q generationRequest, r EffectiveRegistry) (any, error) {
	switch q.Op {
	case "brushes", "brush":
		ids := defs.SortedIDs(ss.Brushes)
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
			_, err := ss.calculateBrush(r, brush.Recipe, false)
			item := map[string]any{"brush": brush, "available": err == nil}
			if err != nil {
				item["problem"] = generationIssue(err, "recipe")
			}
			list = append(list, item)
		}
		return map[string]any{"total": len(ids), "items": list}, nil
	case "space":
		return ss.brushSpace(p, c, q.PreviewID)
	}
	recipe, err := ss.brushRecipe(q.brushIntent, q.Overrides)
	if err != nil {
		return nil, err
	}
	rows, err := ss.calculateBrush(r, recipe, q.Op == "calculate")
	if err != nil {
		return nil, err
	}
	if q.Op == "calculate" {
		return rows, nil
	}
	d := &generationDraft{kind: "brush", rows: rows, simulation: recipe.Simulation, brushID: q.BrushID, brushRevision: q.Revision}
	seed := id()
	for _, row := range rows {
		for range row.Count {
			ch, err := r.GenerateCharacter(nextCharacterID(ss), row.PresetID, recipe.Overrides, fmt.Sprintf("%s:%d", seed, len(d.members)))
			if err == nil {
				err = d.addMember(ch, r)
			}
			if err != nil {
				return nil, generationIssue(err, "entries."+row.PresetID)
			}
		}
	}
	channelRNG(seed, "placement").Shuffle(len(d.members), func(i, j int) { d.members[i], d.members[j] = d.members[j], d.members[i] })
	key, err := ss.keepDraft(p.member.ID, d, c.at)
	if err != nil {
		return nil, err
	}
	return d.page(key, r, q)
}

func validateBrush(ss *Session, key string) error {
	b := ss.Brushes[key]
	if len(ss.Brushes) > 512 || b.ID != key || defs.ValidateID(key) != nil || b.Revision == 0 || b.Name == "" || len(b.Name) > 256 {
		return fmt.Errorf("invalid brush %q", key)
	}
	_, err := b.Recipe.counts()
	return err
}

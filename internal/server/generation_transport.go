package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	defs "planar/internal/definition"
)

type generationProblem struct {
	Code     string `json:"code"`
	Path     string `json:"path"`
	Message  string `json:"message"`
	Required int    `json:"required,omitempty"`
	Found    *int   `json:"found,omitempty"`
}

func (e *generationProblem) Error() string { return e.Message }
func problem(code, path, msg string) *generationProblem {
	return &generationProblem{Code: code, Path: path, Message: msg}
}
func generationIssue(err error, path string) *generationProblem {
	var issue *generationProblem
	if errors.As(err, &issue) {
		return issue
	}
	code := "incompatible"
	switch msg := err.Error(); {
	case strings.Contains(msg, "обязательная"):
		code = "required_conflict"
	case strings.Contains(msg, "weight") || strings.Contains(msg, "distribution"):
		code = "invalid_weight"
	case strings.Contains(msg, "unknown") || strings.Contains(msg, "неизвестная"):
		code = "missing_definition"
	}
	return problem(code, path, err.Error())
}

type generationResult struct {
	Looks         []wardrobeChange    `json:"looks,omitempty"`
	BrushID       string              `json:"brushId,omitempty"`
	BrushRevision uint64              `json:"brushRevision,omitempty"`
	Placed        []brushPlacement    `json:"placed,omitempty"`
	Enabled       *bool               `json:"enabled,omitempty"`
	Problem       *generationProblem  `json:"problem,omitempty"`
	Revision      uint64              `json:"characterRevision,omitempty"`
	Changed       []string            `json:"changed,omitempty"`
	Rewards       map[string][]string `json:"rewards,omitempty"`
}
type generationDraft struct {
	looks                          map[string]wardrobeTarget
	rows                           []brushRow
	brushID                        string
	brushRevision                  uint64
	simulation                     brushSimulation
	owner, kind, catalog, campaign string
	registry                       uint64
	expires                        time.Time
	bytes                          int
	members                        []CharacterInstance
	warnings                       []string
}

const draftBudget = 16 << 20

func (d *generationDraft) charge(v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	d.bytes += len(data)
	if d.bytes > draftBudget {
		return problem("limit", "preview", "Слишком большой предпросмотр")
	}
	return nil
}
func (ss *Session) expireGenerationDrafts(now time.Time) {
	for k, d := range ss.generationDrafts {
		if !now.Before(d.expires) {
			delete(ss.generationDrafts, k)
		}
	}
}
func (ss *Session) keepDraft(owner string, d *generationDraft, now time.Time) (string, error) {
	ss.expireGenerationDrafts(now)
	used := d.bytes
	for _, other := range ss.generationDrafts {
		used += other.bytes
	}
	if len(ss.generationDrafts) >= 32 || used > draftBudget {
		return "", problem("limit", "preview", "Закройте предыдущие предпросмотры")
	}
	if ss.generationDrafts == nil {
		ss.generationDrafts = map[string]*generationDraft{}
	}
	key := id()
	d.owner, d.registry, d.catalog, d.expires = owner, ss.RegistryRevision, ss.appearanceRevision(), now.Add(10*time.Minute)
	d.campaign = ss.ID
	ss.generationDrafts[key] = d
	return key, nil
}
func (ss *Session) draft(owner, key, kind string, now time.Time) (*generationDraft, error) {
	ss.expireGenerationDrafts(now)
	d := ss.generationDrafts[key]
	if d == nil || d.campaign != ss.ID || d.owner != owner || kind != "" && d.kind != kind {
		return nil, problem("expired_preview", "previewId", "Предпросмотр недоступен или истёк")
	}
	if d.brushID != "" && ss.Brushes[d.brushID].Revision != d.brushRevision {
		return nil, problem("revision_conflict", "brushId", "Кисть изменилась")
	}
	if d.registry != ss.RegistryRevision || d.catalog != ss.appearanceRevision() {
		return nil, problem("revision_conflict", "previewId", "Изменились правила или каталог. Повторите расчёт")
	}
	return d, nil
}

type generationRequest struct {
	wardrobeIntent
	brushIntent
	Amount    int                 `json:"amount"`
	Op        string              `json:"op"`
	PresetID  string              `json:"presetId"`
	Overrides GenerationOverrides `json:"overrides"`
	PreviewID string              `json:"previewId"`
	Offset    int                 `json:"offset"`
	Limit     int                 `json:"limit"`
}

func decodeIntent(data json.RawMessage, dst any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if len(data) == 0 || rejectDuplicateJSONKeys(data) != nil || dec.Decode(dst) != nil {
		return problem("invalid_request", "generation", "Проверьте поля и типы запроса")
	}
	return nil
}
func (q generationRequest) bounds(total int) (int, int) {
	n := q.Limit
	if n == 0 {
		n = 8
	}
	lo := min(total, q.Offset)
	return lo, min(total, lo+n)
}
func generationGM(ss *Session, p *peer, c Command) bool {
	return p.session == ss.ID && p.member != nil && ss.Members[p.member.ID] == p.member && !p.member.Revoked && memberIsGM(p.member) && !p.playerPreview && previewContextMatches(p, c)
}
func (s *Server) generationQuery(ss *Session, p *peer, c Command) {
	reply := map[string]any{"type": "generationResult", "client": c.Client}
	if !generationGM(ss, p, c) {
		reply["problem"] = problem("forbidden", "generation", "Доступно ведущему")
	} else {
		var q generationRequest
		err := decodeIntent(c.Generation, &q)
		if err == nil && (c.Seq != 0 || q.Offset < 0 || q.Limit < 0 || q.Limit > 64) {
			err = problem("invalid_request", "limit", "Запрос чтения без seq, размер страницы до 64")
		}
		if err == nil {
			reply["registryRevision"], reply["catalogRevision"], reply["characterRevision"] = ss.RegistryRevision, ss.appearanceRevision(), ss.CharacterRevision
			reply["result"], err = ss.readGeneration(p, c, q)
		}
		if err != nil {
			reply["problem"] = generationIssue(err, "generation")
		}
	}
	s.send(p, reply)
}

func (ss *Session) readGeneration(p *peer, c Command, q generationRequest) (any, error) {
	owner := p.member.ID
	if q.Op == "cancel" {
		if d := ss.generationDrafts[q.PreviewID]; d != nil && d.campaign == ss.ID && d.owner == owner {
			delete(ss.generationDrafts, q.PreviewID)
		}
		return true, nil
	}
	if q.Op == "capacity" {
		return ss.brushCapacity(p, c, q.Amount)
	}
	r, err := MergeDefinitionRegistries(sessionRegistries(ss))
	if err != nil {
		return nil, err
	}
	plan := r.generationPlan()
	if plan == nil {
		plan = &generationPlan{}
	}
	cat, err := activeAppearance(r.appearance)
	if err != nil {
		return nil, err
	}
	switch q.Op {
	case "wardrobe", "outfits", "try":
		return ss.readWardrobe(p, c, q, r, cat)
	case "covers":
		return ss.brushCovers(r, q.IDs)
	case "samples":
		if q.Amount < 1 || q.Amount > 6 {
			return nil, problem("limit", "amount", "До шести примеров")
		}
		return ss.readBrush(p, c, q, r)
	case "brush", "brushes", "calculate", "brushPreview", "space":
		return ss.readBrush(p, c, q, r)
	case "catalog":
		var presets []any
		var traits []any
		keys := defs.SortedIDs(r.Presets)
		a, b := q.bounds(len(keys))
		for _, k := range keys[a:b] {
			preset := r.Presets[k]
			var tags any
			if preset.Source != nil {
				tags = preset.Source.Values()["tags"]
			}
			presets = append(presets, map[string]any{"id": k, "name": preset.Name, "brushOnly": preset.brushOnly(), "tags": tags})
		}
		ids := defs.SortedIDs(plan.traits)
		a, b = q.bounds(len(ids))
		for _, k := range ids {
			src := plan.traits[k].source
			traits = append(traits, map[string]any{"id": k, "name": src.Name, "description": src.Description, "definition": ss.Ruleset.Generation[k].Values()})
		}
		fields := map[string]any{}
		names := []string{"Вид", "Пол", "Возраст", "Типаж", "Эпоха", "Вариант"}
		for i, key := range gameTags {
			fields[key] = map[string]any{"name": names[i], "values": cat.GameValues(key, plan.domains[key]), "modes": []string{"inherit", "clear", "any", "fixed", "list", "weight"}}
		}
		return map[string]any{"fields": fields, "traits": traits, "traitCount": len(ids), "presets": presets, "presetCount": len(keys)}, nil
	case "preset", "resolve":
		return ss.describeGeneration(r, q.PresetID, q.Overrides, true)
	case "state":
		sheet, err := characterSnapshotForMember(ss, p.member, c.CharacterID, 1)
		if err != nil {
			return nil, problem("forbidden", "characterId", "Персонаж недоступен")
		}
		return sheet, nil
	case "preview":
		ch, err := r.GenerateCharacter(nextCharacterID(ss), q.PresetID, q.Overrides, id())
		if err != nil {
			return nil, generationIssue(err, "presetId")
		}
		d := &generationDraft{kind: "single"}
		if err = d.addMember(ch, r); err != nil {
			return nil, err
		}
		key, err := ss.keepDraft(owner, d, c.at)
		if err != nil {
			return nil, err
		}
		return d.page(key, r, q)
	case "page":
		d, err := ss.draft(owner, q.PreviewID, "", c.at)
		if err != nil {
			return nil, err
		}
		if d.kind == "wardrobe" {
			for key, t := range d.looks {
				if !memberCanAccessCharacter(ss, p.member, key) {
					return nil, problem("forbidden", "ids", "Цель недоступна")
				}
				if ss.wardrobeTarget(ss.CharacterInstances[key], r).Revision != t.Revision {
					return nil, problem("revision_conflict", key, "Внешность изменилась")
				}
			}
		}
		return d.page(q.PreviewID, r, q)
	}
	return nil, problem("invalid_request", "op", "Неизвестная операция")
}
func (d *generationDraft) addMember(ch CharacterInstance, r EffectiveRegistry) error {
	if err := ValidateCharacterInstance(ch, r); err != nil {
		return err
	}
	if _, err := characterStatsForRegistry(ch, r); err != nil {
		return err
	}
	if err := d.charge(ch); err != nil {
		return err
	}
	if ch.Generation != nil && ch.Generation.Warning != "" {
		d.warnings = append(d.warnings, ch.ID+": "+ch.Generation.Warning)
	}
	d.members = append(d.members, ch)
	return nil
}
func (d *generationDraft) page(key string, r EffectiveRegistry, q generationRequest) (any, error) {
	if d.kind == "wardrobe" {
		return d.wardrobePage(key, q), nil
	}
	a, b := q.bounds(len(d.members))
	var members []any
	for _, ch := range d.members[a:b] {
		state, err := characterStatsForRegistry(ch, r)
		if err != nil {
			return nil, err
		}
		member := map[string]any{"key": ch.ID, "instance": ch, "effective": state}
		if q.Op == "samples" {
			names := map[string]string{}
			for id := range state.Stats {
				names[id] = r.Stats[id].Name
			}
			for id := range state.Resources {
				names[id] = r.Stats[id].Name
			}
			items := map[string]int{}
			for _, item := range effectiveCharacterConfig(ch, r).Inventory {
				items[inventoryItemName(r.Objects, item)]++
			}
			member["statNames"], member["items"] = names, items
		}
		members = append(members, member)
	}
	return map[string]any{"previewId": key, "rows": d.rows, "simulation": d.simulation, "expires": d.expires, "total": len(d.members), "warnings": d.warnings, "members": members}, nil
}

func (ss *Session) describeGeneration(r EffectiveRegistry, key string, o GenerationOverrides, details bool) (map[string]any, error) {
	p, ok := r.Presets[key]
	if !ok {
		return nil, problem("missing_definition", "presetId", "Шаблон не найден")
	}
	plan := r.generationPlan()
	if plan == nil {
		plan = &generationPlan{}
	}
	t := plan.presets[key]
	domains, err := t.overrideTags(o, plan)
	if err != nil {
		return nil, generationIssue(err, "overrides")
	}
	var values map[string]any
	if p.Source != nil {
		values = p.Source.Values()
	}
	tags, _ := genTable(values["tags"])
	cat, err := activeAppearance(r.appearance)
	if err != nil {
		return nil, err
	}
	cat = cat.WithOptionalWardrobe()
	if err = t.checkExclusions(cat, values["appearance"], domains, plan, o); err != nil {
		return nil, err
	}
	if !details {
		return nil, cat.CheckGameTags(values["appearance"], domains, plan.domains, o.Tags["profession"] != nil)
	}
	options, warning, err := cat.GameOptions(values["appearance"], domains, plan.domains, o.Tags["profession"] != nil)
	if err != nil {
		return nil, generationIssue(err, "overrides.tags")
	}
	fields := map[string]any{}
	for _, k := range gameTags {
		v, changed := o.Tags[k]
		origin := "override"
		if !changed {
			v = tags[k]
			origin = "preset"
			if v == nil {
				origin = "absent"
			}
		}
		fields[k] = map[string]any{"original": tags[k], "originalMode": distributionMode(tags[k]), "mode": distributionMode(v), "effective": v, "origin": origin, "options": options[k]}
	}
	rules := map[string]any{}
	for _, rule := range plan.rules {
		possible := true
		for k, v := range rule.when {
			w, exists := domains[k]
			if !exists || w != nil && w[v] == 0 {
				possible = false
				break
			}
		}
		if possible {
			key := strings.TrimPrefix(rule.source.Key, "rule:")
			if f := ss.Ruleset.Generation[key]; f != nil {
				rules[key] = f.Values()
			}
		}
	}
	return map[string]any{"id": key, "name": p.Name, "fields": fields, "appearance": values["appearance"], "generate": values["generate"], "rules": rules, "warning": warning, "stats": p.Stats, "inventory": p.Inventory, "actions": p.ActionIDs, "effects": p.EffectIDs}, nil
}

func (ss *Session) confirmedCharacter(owner string, c Command) (CharacterInstance, string, error) {
	var confirm struct {
		PreviewID string `json:"previewId"`
	}
	if err := decodeIntent(c.Generation, &confirm); err != nil {
		return CharacterInstance{}, "", err
	}
	if c.PresetID != "" || c.Collection != nil || c.CharacterDefinitionID != "" {
		return CharacterInstance{}, "", fmt.Errorf("Подтверждение принимает только previewId")
	}
	d, err := ss.draft(owner, confirm.PreviewID, "single", c.at)
	if err != nil {
		return CharacterInstance{}, "", err
	}
	ch := d.members[0]
	if _, exists := ss.CharacterInstances[ch.ID]; exists {
		return CharacterInstance{}, "", problem("revision_conflict", "previewId", "Персонаж уже существует")
	}
	return ch, confirm.PreviewID, nil
}

func distributionMode(v any) string {
	switch x := v.(type) {
	case nil:
		return "absent"
	case string:
		if x == "any" {
			return "any"
		}
		return "fixed"
	case []any, []string:
		return "list"
	default:
		return "weight"
	}
}

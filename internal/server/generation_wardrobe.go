package server

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"slices"

	"planar/internal/appearance"
	defs "planar/internal/definition"
)

type wardrobeIntent struct {
	IDs           []string                  `json:"ids,omitempty"`
	TokenIDs      []string                  `json:"tokenIds,omitempty"`
	Change        *appearance.Dressing      `json:"change,omitempty"`
	ReplaceManual bool                      `json:"replaceManual,omitempty"`
	Filter        appearance.WardrobeFilter `json:"filter,omitempty"`
}
type wardrobeVisual struct {
	Appearance   *appearanceRecord `json:"appearance,omitempty"`
	FallbackFrom *appearanceRecord `json:"fallbackFrom,omitempty"`
	Auto         *appearanceRecord `json:"auto,omitempty"`
	Generated    bool              `json:"generated,omitempty"`
}

func lookOf(c CharacterInstance) wardrobeVisual {
	return wardrobeVisual{c.Appearance, c.OriginalAppearance, c.AutoAppearance, c.UseAppearance}
}
func (v wardrobeVisual) apply(c CharacterInstance) CharacterInstance {
	c.Appearance, c.OriginalAppearance, c.AutoAppearance, c.UseAppearance = v.Appearance, v.FallbackFrom, v.Auto, v.Generated
	return c
}

type wardrobeChange struct {
	ID       string `json:"characterId"`
	Status   string `json:"status"`
	Revision string `json:"revision"`
}
type wardrobeTarget struct {
	wardrobeChange
	Visual     wardrobeVisual    `json:"visual"`
	Profession string            `json:"gameProfession,omitempty"`
	Manual     ArtworkResolution `json:"manual"`
}

func (ss *Session) wardrobeTarget(c CharacterInstance, r EffectiveRegistry) wardrobeTarget {
	v := lookOf(c)
	c.UseAppearance = false
	preset := r.Presets[c.PresetID]
	art := resolveCharacterArtwork(ss, c, &preset, ss.Ruleset)
	raw, _ := json.Marshal([]any{v, c.AvatarAssetID, c.ArtworkPath, art})
	rev := fmt.Sprintf("%x", sha256.Sum256(raw))
	return wardrobeTarget{wardrobeChange: wardrobeChange{c.ID, "current", rev}, Visual: v, Profession: c.Generation.tag("profession"), Manual: art}
}
func (ss *Session) wardrobeIDs(sceneID string, q wardrobeIntent) ([]string, error) {
	if len(q.IDs)+len(q.TokenIDs) > 512 {
		return nil, problem("limit", "ids", "До 512 целей")
	}
	ids := slices.Clone(q.IDs)
	for _, key := range q.TokenIDs {
		sc := ss.Scenes[sceneID]
		if sc == nil || sc.Tokens[key].CharacterInstanceID == "" {
			return nil, problem("forbidden", "tokenIds", "Цель недоступна")
		}
		ids = append(ids, sc.Tokens[key].CharacterInstanceID)
	}
	for _, key := range ids {
		if ss.CharacterInstances[key].ID == "" {
			return nil, problem("forbidden", "ids", "Цель недоступна")
		}
	}
	slices.Sort(ids)
	return slices.Compact(ids), nil
}
func (d *generationDraft) wardrobePage(key string, q generationRequest) any {
	keys := defs.SortedIDs(d.looks)
	a, b := q.bounds(len(keys))
	items := make([]wardrobeTarget, 0, b-a)
	for _, id := range keys[a:b] {
		items = append(items, d.looks[id])
	}
	return map[string]any{"previewId": key, "total": len(keys), "expires": d.expires, "items": items, "operations": []string{"outfit", "manual", "palette", "accessories", "auto", "restore"}}
}

func (ss *Session) readWardrobe(p *peer, c Command, q generationRequest, r EffectiveRegistry, cat *appearanceCatalog) (any, error) {
	ids, err := ss.wardrobeIDs(p.sceneID, q.wardrobeIntent)
	if err != nil {
		return nil, err
	}
	d := &generationDraft{kind: "wardrobe", looks: map[string]wardrobeTarget{}}
	if q.PreviewID != "" {
		prev, err := ss.draft(p.member.ID, q.PreviewID, "wardrobe", c.at)
		if err != nil {
			return nil, err
		}
		d.looks = maps.Clone(prev.looks)
		if len(ids) == 0 {
			ids = defs.SortedIDs(d.looks)
		}
	}
	if len(ids) == 0 && q.Op != "outfits" {
		return nil, problem("invalid_request", "ids", "Укажите персонажей или токены")
	}
	var records []*appearanceRecord
	for _, key := range ids {
		ch := ss.CharacterInstances[key]
		current := ss.wardrobeTarget(ch, r)
		if previous, ok := d.looks[key]; ok {
			if current.Revision != previous.Revision {
				return nil, problem("revision_conflict", key, "Внешность изменилась")
			}
			current = previous
		}
		if current.Manual.AssetID != "" && !current.Visual.Generated {
			current.Status = "manual_confirmation"
		} else if current.Visual.FallbackFrom != nil || !cat.WardrobeAvailable(current.Visual.Appearance) {
			current.Status = "missing_resource"
		}
		d.looks[key] = current
		if current.Visual.FallbackFrom != nil {
			records = append(records, nil)
		} else {
			records = append(records, current.Visual.Appearance)
		}
	}
	if len(d.looks) > 512 {
		return nil, problem("limit", "ids", "До 512 целей")
	}
	switch q.Op {
	case "outfits":
		limit := q.Limit
		if limit == 0 {
			limit = 8
		}
		return cat.Wardrobe(records, q.Filter, q.Offset, limit), nil
	case "wardrobe":
		return d.wardrobePage(q.PreviewID, q), nil
	}
	if err = d.try(ss, r, cat, ids, q.wardrobeIntent); err != nil {
		return nil, err
	}
	if err = d.charge(d.looks); err != nil {
		return nil, err
	}
	prev := ss.generationDrafts[q.PreviewID]
	delete(ss.generationDrafts, q.PreviewID)
	key, err := ss.keepDraft(p.member.ID, d, c.at)
	if err != nil {
		if prev != nil {
			ss.generationDrafts[q.PreviewID] = prev
		}
		return nil, err
	}
	return d.wardrobePage(key, q), nil
}

func validDressing(change *appearance.Dressing) bool {
	if change == nil {
		return false
	}
	switch change.Mode {
	case "manual":
		return change.Outfit != ""
	case "palette":
		return change.Outfit == "" && len(change.Accessories) == 0
	case "accessories":
		return change.Outfit == "" && change.Palette == ""
	case "outfit", "auto", "restore":
		return change.Outfit == "" && change.Palette == "" && len(change.Accessories) == 0
	}
	return false
}

func (d *generationDraft) try(ss *Session, r EffectiveRegistry, cat *appearanceCatalog, ids []string, q wardrobeIntent) error {
	change := q.Change
	if !validDressing(change) {
		return problem("invalid_request", "change", "Проверьте режим и параметры примерки")
	}
	seed := id()
	for _, key := range ids {
		t := d.looks[key]
		v := t.Visual
		if v.Appearance == nil && v.FallbackFrom == nil && q.ReplaceManual && t.Manual.AssetID != "" && change.Mode != "restore" {
			ch := ss.CharacterInstances[key]
			preset := r.Presets[ch.PresetID]
			v.Appearance = r.presetAppearance(&preset, id())
		}
		status := "ready"
		switch {
		case change.Mode == "restore":
			if !v.Generated || t.Manual.AssetID == "" {
				status = "no_alternative"
			} else {
				v.Generated = false
			}
		case t.Manual.AssetID != "" && !v.Generated && !q.ReplaceManual:
			status = "manual_confirmation"
		case change.Mode == "auto":
			if v.Auto == nil {
				status = "no_alternative"
			} else if !cat.WardrobeAvailable(v.Auto) {
				status = "missing_resource"
			} else {
				v.Appearance, v.Auto, v.FallbackFrom = v.Auto, nil, nil
			}
		case v.FallbackFrom != nil || v.Appearance == nil:
			status = "missing_resource"
		default:
			next, why := cat.Dress(v.Appearance, *change, seed+":"+key)
			status = why
			if status == "ready" {
				if v.Auto == nil {
					v.Auto = v.Appearance
				}
				v.Appearance = next
			}
		}
		if t.Manual.AssetID != "" && !v.Generated && q.ReplaceManual && change.Mode != "restore" && (status == "ready" || status == "no_alternative" && cat.WardrobeAvailable(v.Appearance)) {
			v.Generated = true
			status = "ready"
		}
		if status == "no_alternative" && t.Status == "ready" {
			status = "ready"
		}
		t.Status, t.Visual = status, v
		d.looks[key] = t
	}
	return nil
}

// A quick change uses the same preparation and atomic commit as a fitting.
// Only visual fields are staged. Read live gameplay state again at commit.
func (m *characterMutation) applyWardrobe(member *Member, scene string, c Command, r EffectiveRegistry) error {
	var q struct {
		wardrobeIntent
		PreviewID string `json:"previewId"`
	}
	if err := decodeIntent(c.Generation, &q); err != nil {
		return err
	}
	ss := m.session
	ids, err := ss.wardrobeIDs(scene, q.wardrobeIntent)
	if err != nil {
		return err
	}
	cat, err := activeAppearance(r.appearance)
	if err != nil {
		return err
	}
	d := &generationDraft{kind: "wardrobe", looks: map[string]wardrobeTarget{}}
	if q.PreviewID == "" {
		for _, key := range ids {
			d.looks[key] = ss.wardrobeTarget(ss.CharacterInstances[key], r)
		}
		if err = d.try(ss, r, cat, ids, q.wardrobeIntent); err != nil {
			return err
		}
	} else {
		if q.Change != nil || q.ReplaceManual {
			return problem("invalid_request", "change", "Подтвердите готовый вариант без поправок")
		}
		d, err = ss.draft(member.ID, q.PreviewID, "wardrobe", c.at)
		if err != nil {
			return err
		}
		m.previewID = q.PreviewID
		if len(ids) == 0 {
			ids = defs.SortedIDs(d.looks)
		}
	}
	if len(ids) == 0 {
		return problem("invalid_request", "ids", "Укажите цели")
	}
	m.generation = &generationResult{}
	var ready []string
	for _, key := range ids {
		t, ok := d.looks[key]
		if !ok || !memberCanAccessCharacter(ss, member, key) {
			return problem("forbidden", key, "Цель недоступна")
		}
		current := ss.wardrobeTarget(ss.CharacterInstances[key], r)
		if current.Revision != t.Revision {
			return problem("revision_conflict", key, "Внешность изменилась. Повторите примерку")
		}
		if t.Status != "ready" {
			if t.Status != "no_alternative" {
				return problem(t.Status, key, "Выберите только доступных персонажей")
			}
		} else {
			if (t.Visual.Generated || t.Visual.Appearance != current.Visual.Appearance) && !cat.WardrobeAvailable(t.Visual.Appearance) {
				return problem("missing_resource", key, "Внешность недоступна")
			}
			ready = append(ready, key)
			t.Revision = ss.wardrobeTarget(t.Visual.apply(ss.CharacterInstances[key]), r).Revision
		}
		m.generation.Looks = append(m.generation.Looks, t.wardrobeChange)
	}
	for _, key := range ready {
		ch := ss.CharacterInstances[key]
		src, ok := ss.CharacterSources[key]
		m.instances[key] = characterInstanceBackup{instance: ch, existed: true, source: src, sourceExisted: ok}
		ss.CharacterInstances[key] = d.looks[key].Visual.apply(ch)
		m.changedCharacters[key] = false
	}
	return nil
}

func (ss *Session) restoreWardrobe(actual []stateChange) (func(), error) {
	before := map[string]CharacterInstance{}
	next := map[string]CharacterInstance{}
	cat, err := activeAppearance(ss.Ruleset.Registry.appearance)
	if err != nil {
		return nil, err
	}
	for _, x := range actual {
		ch, exists := ss.CharacterInstances[x.Key.ID]
		v, ok, err := editValue(lookOf(ch), exists, x)
		if x.Key.Entity != "wardrobe" || !exists || !ok || err != nil || cat.ValidateStored(v.Appearance) != nil || cat.ValidateStored(v.Auto) != nil || cat.ValidateStored(v.FallbackFrom) != nil {
			return nil, errEditConflict
		}
		before[ch.ID] = ch
		next[ch.ID] = v.apply(ch)
	}
	rev := ss.CharacterRevision
	maps.Copy(ss.CharacterInstances, next)
	ss.CharacterRevision++
	return func() { maps.Copy(ss.CharacterInstances, before); ss.CharacterRevision = rev }, nil
}

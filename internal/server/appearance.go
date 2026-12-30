package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sync"

	"planar/internal/appearance"
	defs "planar/internal/definition"
)

type appearanceRecord = appearance.Record
type appearanceCatalog = appearance.Catalog

// Configured before loading the default ruleset. Campaign actors share one
// immutable catalog and the renderer receives its compiled assets.
var appearanceDirectory string
var loadAppearance = sync.OnceValues(func() (*appearance.Catalog, error) {
	return appearance.Load(appearanceDirectory)
})

func activeAppearance(catalog *appearanceCatalog) (*appearanceCatalog, error) {
	if catalog != nil {
		return catalog, nil
	}
	return loadAppearance()
}

func (ss *Session) compileAppearancePacks() error {
	if len(ss.AppearancePacks) == 0 && len(ss.LobbyAppearance) == 0 {
		ss.Ruleset.Registry.appearance = nil
		return nil
	}
	base, err := loadAppearance()
	if err != nil {
		return err
	}
	catalog, err := ss.campaignAppearance(base, ss.AppearancePacks)
	if err == nil {
		ss.Ruleset.Registry.appearance = catalog
	}
	return err
}

func (ss *Session) campaignAppearance(base *appearanceCatalog, files map[string]string) (*appearanceCatalog, error) {
	cfg, err := savedStudioConfig(ss.LobbyAppearance)
	if err != nil {
		return nil, err
	}
	return base.Configure(activeProjectPacks(files), cfg.Extra, cfg.Off)
}

// Apply wardrobe changes only to the detached import/library candidate or
// restored session. Shared records are immutable and may still be in use.
func (ss *Session) refreshAppearances() (bool, error) {
	catalog, err := activeAppearance(ss.Ruleset.Registry.appearance)
	if err != nil {
		return false, err
	}
	changed := false
	for id, ch := range ss.CharacterInstances {
		saved := ch.OriginalAppearance
		if saved == nil {
			saved = ch.Appearance
		}
		// A temporary replacement must not erase the pinned outfit. Reinstalling
		// the asset restores the original record, including palette and accessories.
		next := catalog.RefreshSaved(saved)
		if next != ch.Appearance {
			ch.OriginalAppearance = nil
			if saved != nil && saved.Outfit != "" && next != saved {
				ch.OriginalAppearance = saved
			}
			ch.Appearance = next
			ss.CharacterInstances[id] = ch
			changed = true
		}
	}
	return changed, nil
}

func (ss *Session) appearanceRevision() string {
	catalog, err := activeAppearance(ss.Ruleset.Registry.appearance)
	if err != nil {
		return ""
	}
	return catalog.Revision
}

func serveAppearance(w http.ResponseWriter, r *http.Request) {
	catalog, err := loadAppearance()
	if err != nil {
		fail(w, 500, err.Error())
		return
	}
	writeAppearance(w, r, catalog)
}

func (s *Server) readCampaignAppearance(w http.ResponseWriter, r *http.Request) {
	var catalog *appearanceCatalog
	s.mu.Lock()
	ss, member := s.auth(r)
	if ss != nil && member != nil {
		catalog = ss.Ruleset.Registry.appearance
	}
	s.mu.Unlock()
	if ss == nil || member == nil {
		fail(w, http.StatusForbidden, "Кампания недоступна")
		return
	}
	catalog, err := activeAppearance(catalog)
	if err != nil {
		fail(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.Header().Set("Vary", "Authorization, Cookie")
	writeAppearance(w, r, catalog)
}

func writeAppearance(w http.ResponseWriter, r *http.Request, catalog *appearanceCatalog) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "private, no-cache")
	if r.URL.Query().Get("packs") == "1" {
		w.Write(catalog.RawJSON)
		return
	}
	w.Write(catalog.JSON)
}

func newAppearanceSeed() string { return id() }

func (r EffectiveRegistry) generateAppearance(raw any, seed string) (*appearanceRecord, error) {
	catalog, err := activeAppearance(r.appearance)
	if err != nil {
		return nil, err
	}
	return catalog.WithOptionalWardrobe().Generate(raw, seed)
}

func (r RulesetRegistry) checkAppearance(raw any) error {
	catalog, err := activeAppearance(r.appearance)
	if err != nil {
		return err
	}
	return catalog.WithOptionalWardrobe().Check(raw)
}

func (r EffectiveRegistry) presetAppearance(p *CharacterPresetDefinition, seed string) *appearanceRecord {
	var raw any
	if p != nil && p.Source != nil {
		raw = p.Source.Values()["appearance"]
	}
	// Saved rulesets can outlive an installed appearance pack.
	record, err := r.generateAppearance(raw, seed)
	if fields, ok := raw.(map[string]any); err != nil && ok {
		// Keep the biological constraints if a saved wardrobe has changed
		// and its installed assets no longer match the original declaration.
		fallback := map[string]any{"outfit": "none"}
		for key, value := range fields {
			if key != "era" && key != "profession" && key != "outfit" {
				fallback[key] = value
			}
		}
		record, _ = r.generateAppearance(fallback, seed)
	}
	return record
}

func (r EffectiveRegistry) previewAppearance(p *CharacterPresetDefinition) *appearanceRecord {
	if plan := r.generationPlan(); plan != nil {
		if t, ok := plan.presets[p.ID]; ok {
			catalog, err := activeAppearance(r.appearance)
			if err == nil {
				_, record, _, err := catalog.WithOptionalWardrobe().ResolveGameTags(p.Source.Values()["appearance"], t.tags, plan.domains, "preset:"+p.ID, false)
				if err == nil {
					return record
				}
			}
		}
	}
	return r.presetAppearance(p, "preset:"+p.ID)
}

func (r EffectiveRegistry) previewInstance(p *CharacterPresetDefinition) (CharacterInstance, error) {
	return r.generateCharacter(" preset:"+p.ID, p, GenerationOverrides{}, "preset:"+p.ID)
}

func displayedAppearance(c CharacterInstance, asset string) *appearanceRecord {
	if asset != "" {
		return nil
	}
	return c.Appearance
}

func validateAppearance(r *appearanceRecord) error {
	if r == nil {
		return nil
	}
	catalog, err := loadAppearance()
	if err != nil {
		return err
	}
	return catalog.Validate(r)
}

func decodeAppearance(data string) (*appearanceRecord, error) {
	if data == "" {
		return nil, nil
	}
	var record appearanceRecord
	if err := json.Unmarshal([]byte(data), &record); err != nil {
		return nil, err
	}
	return &record, validateAppearance(&record)
}

func appearanceBindings(r *appearanceRecord) map[string]any {
	fields := map[string]any{"outfit": r.Tag("outfit"), "age": r.Tag("age")}
	for key := range r.Tags {
		fields[key] = r.Tag(key)
	}
	return fields
}

func (r EffectiveRegistry) savedAppearance(draft *CharacterInstance, path []string) (defs.StatValue, savedFieldWriter, error) {
	if len(path) != 2 || !appearance.IsTag(path[1]) || draft.Appearance == nil {
		return defs.StatValue{}, nil, fmt.Errorf("unknown or unavailable appearance tag")
	}
	key := path[1]
	before := draft.Appearance.Tag(key)
	return defs.StringStatValue(before), func(v defs.StatValue) error {
		catalog, err := activeAppearance(r.appearance)
		if err != nil {
			return err
		}
		record, err := catalog.Change(draft.Appearance, key, v.String())
		if err == nil {
			draft.Appearance = record
			draft.OriginalAppearance = nil
			if key != "outfit" && key != "profession" && key != "era" {
				draft.AutoAppearance = nil
			}
		}
		return err
	}, nil
}

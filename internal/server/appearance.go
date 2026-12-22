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

// Configured before loading the default ruleset. Campaign actors share one
// immutable catalog and the renderer receives its compiled assets.
var appearanceDirectory string
var loadAppearance = sync.OnceValues(func() (*appearance.Catalog, error) {
	return appearance.Load(appearanceDirectory)
})

func appearanceRevision() string {
	catalog, err := loadAppearance()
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
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-cache")
	if r.URL.Query().Get("packs") == "1" {
		w.Write(catalog.RawJSON)
		return
	}
	w.Write(catalog.JSON)
}

func newAppearanceSeed() string { return id() }

func resolveAppearance(raw any, seed string) (*appearanceRecord, error) {
	catalog, err := loadAppearance()
	if err != nil {
		return nil, err
	}
	return catalog.Generate(raw, seed)
}

func checkAppearance(raw any) error {
	catalog, err := loadAppearance()
	if err != nil {
		return err
	}
	return catalog.Check(raw)
}

func presetAppearance(p *CharacterPresetDefinition, seed string) *appearanceRecord {
	var raw any
	if p != nil && p.Source != nil {
		raw = p.Source.Values()["appearance"]
	}
	// Saved rulesets can outlive an installed appearance pack.
	record, _ := resolveAppearance(raw, seed)
	return record
}

// A detached collection copy has no preset to draw from. Keep its concrete
// tags, including any explicit change of clothes, and give it a fresh seed.
func copyAppearance(source CharacterInstance, registry EffectiveRegistry) (*appearanceRecord, error) {
	if source.PresetID == "" && source.Appearance != nil {
		return resolveAppearance(appearanceBindings(source.Appearance), id())
	}
	p := registry.Presets[source.PresetID]
	return presetAppearance(&p, id()), nil
}

func previewAppearance(p *CharacterPresetDefinition) *appearanceRecord {
	return presetAppearance(p, "preset:"+p.ID)
}

func previewInstance(p *CharacterPresetDefinition) CharacterInstance {
	instance := characterBase(" preset:"+p.ID, p)
	instance.Appearance = previewAppearance(p)
	return instance
}

func displayedAppearance(c CharacterInstance, asset string) *appearanceRecord {
	if asset != "" || c.AvatarAssetID != nil && *c.AvatarAssetID == "" {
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
	fields := map[string]any{"outfit": r.Outfit}
	for key := range r.Tags {
		fields[key] = r.Tag(key)
	}
	return fields
}

func savedAppearance(draft *CharacterInstance, path []string) (defs.StatValue, savedFieldWriter, error) {
	if len(path) != 2 || !appearance.IsTag(path[1]) || draft.Appearance == nil {
		return defs.StatValue{}, nil, fmt.Errorf("unknown or unavailable appearance tag")
	}
	key := path[1]
	before := draft.Appearance.Tag(key)
	return defs.StringStatValue(before), func(v defs.StatValue) error {
		catalog, err := loadAppearance()
		if err != nil {
			return err
		}
		record, err := catalog.Change(draft.Appearance, key, v.String())
		if err == nil {
			draft.Appearance = record
		}
		return err
	}, nil
}

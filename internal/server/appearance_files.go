package server

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"

	"planar/internal/appearance"
	"planar/internal/portable"
)

const appearancePackFormat = "atlas-appearance-pack"
const appearanceReferenceFormat = "atlas-appearance-pack-reference"

type appearanceFileHeader struct {
	Format        string `json:"format"`
	Digest        string `json:"sha256"`
	SchemaVersion int    `json:"schemaVersion"`
}

// Keep archived files available for export and deletion without treating
// unsupported formats as part of the active wardrobe.
func activeProjectPacks(files map[string]string) map[string]string {
	active := make(map[string]string, len(files))
	for name, source := range files {
		var header appearanceFileHeader
		if json.Unmarshal([]byte(source), &header) == nil && header.SchemaVersion == appearance.PackSchemaVersion {
			active[name] = source
		}
	}
	return active
}

func (ss *Session) appearanceDigests() []string {
	base, err := loadAppearance()
	if err != nil {
		return nil
	}
	digests := base.SourceDigests()
	for _, source := range ss.AppearancePacks {
		digests = append(digests, appearance.SourceDigest(source))
	}
	slices.Sort(digests)
	return slices.Compact(digests)
}

// Only the checked files count. An unselected TOML in the ZIP doesn't
// turn a wardrobe update into a ruleset edit.
func (a portableImportArchive) selectsOnlyAppearancePacks(opts portable.ImportOptions) bool {
	if opts.Mode != "selected" || len(opts.SelectedFiles) == 0 || len(a.Characters) != 0 || a.Draft != nil {
		return false
	}
	for _, name := range opts.SelectedFiles {
		if a.AppearancePacks[name] == "" {
			return false
		}
	}
	return true
}

// Resolve references only against common files and files already accessible
// in this campaign. The imported ZIP and saved project contain normal JSON.
func (a *portableImportArchive) prepareAppearance(base *Session, opts portable.ImportOptions) error {
	if a.projectPacks != nil {
		return nil
	}
	packs := make(map[string]string, len(base.AppearancePacks))
	maps.Copy(packs, base.AppearancePacks)
	selected := make(map[string]bool, len(opts.SelectedFiles))
	for _, name := range opts.SelectedFiles {
		selected[name] = true
	}
	catalog := base.Ruleset.Registry.appearance
	if len(a.AppearancePacks) != 0 {
		common, err := loadAppearance()
		if err != nil {
			return err
		}
		var known map[string]string
		for _, name := range slices.Sorted(maps.Keys(a.AppearancePacks)) {
			if opts.Mode != "replace" && !selected[name] {
				continue
			}
			source := a.AppearancePacks[name]
			var header appearanceFileHeader
			if err := json.Unmarshal([]byte(source), &header); err != nil {
				return fmt.Errorf("%s: %w", name, err)
			}
			if header.Format == appearanceReferenceFormat {
				if known == nil {
					known = make(map[string]string, len(base.AppearancePacks))
					for _, value := range base.AppearancePacks {
						known[appearance.SourceDigest(value)] = value
					}
				}
				var ok bool
				source, ok = known[header.Digest]
				if !ok {
					source, ok = common.SourceFile(header.Digest)
				}
				if !ok {
					return fmt.Errorf("%s: исходный пакет больше недоступен. Добавьте исходный JSON заново", name)
				}
				if err := json.Unmarshal([]byte(source), &header); err != nil {
					return err
				}
			}
			if header.SchemaVersion == 2 {
				upgraded, err := appearance.ImportWardrobe([]byte(source))
				if err != nil {
					return fmt.Errorf("%s: %w", name, err)
				}
				source = string(upgraded)
			} else if header.SchemaVersion != appearance.PackSchemaVersion && source != base.AppearancePacks[name] {
				return fmt.Errorf("%s: требуется пакет внешности ATLAS v%d", name, appearance.PackSchemaVersion)
			}
			packs[name] = source
		}
		if !maps.Equal(packs, base.AppearancePacks) {
			catalog, err = base.campaignAppearance(common, packs)
			if err != nil {
				return err
			}
		}
	}
	a.projectPacks, a.appearance = packs, catalog
	return nil
}

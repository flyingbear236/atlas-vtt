package server

import (
	"errors"
	"maps"
	"reflect"
	"slices"
	"strings"

	"planar/internal/definition"
)

type collectionEdit struct {
	Folder    *string   `json:"folder,omitempty"`
	Mode      string    `json:"mode,omitempty"`
	Source    string    `json:"source,omitempty"`
	Propagate bool      `json:"propagate,omitempty"`
	Owners    *[]string `json:"owners,omitempty"`
}

const (
	mechanicsBlock uint8 = 1 << iota
	inventoryBlock
	effectsBlock
	fieldsBlock
	imagesBlock
	allCharacterBlocks = mechanicsBlock | inventoryBlock | effectsBlock | fieldsBlock | imagesBlock
)

var collectionBlocks = map[string]uint8{"mechanics": mechanicsBlock, "inventory": inventoryBlock, "effects": effectsBlock, "fields": fieldsBlock, "images": imagesBlock, "all": allCharacterBlocks}

func (c CharacterInstance) collectionKey() string {
	if c.CollectionRoot && c.PresetID != "" {
		return "p:" + c.PresetID
	}
	return "c:" + c.ID
}
func (c CharacterInstance) sourceKey() string {
	if c.CopySource != "" {
		return "c:" + c.CopySource
	}
	if !c.CollectionRoot && c.PresetID != "" {
		return "p:" + c.PresetID
	}
	return ""
}
func (c CharacterInstance) individualBlocks() uint8 {
	if c.CopySource != "" {
		return c.LocalBlocks
	}
	var b uint8
	if c.Materialized != nil || len(c.StatFieldOverrides) > 0 {
		b |= mechanicsBlock
	}
	if !c.InheritInventory {
		b |= inventoryBlock
	}
	if !c.InheritEffects {
		b |= effectsBlock
	}
	if !c.InheritFields {
		b |= fieldsBlock
	}
	if c.AvatarAssetID != nil || c.ArtworkPath != "" || c.PortraitAssetID != "" || c.PortraitPath != "" {
		b |= imagesBlock
	}
	return b
}
func collectionDiff(a, b CharacterInstance) uint8 {
	var diff uint8
	if !reflect.DeepEqual(a.Materialized, b.Materialized) || !reflect.DeepEqual(a.StatFieldOverrides, b.StatFieldOverrides) {
		diff |= mechanicsBlock
	}
	if a.InheritInventory != b.InheritInventory || !reflect.DeepEqual(a.Inventory, b.Inventory) {
		diff |= inventoryBlock
	}
	if a.InheritEffects != b.InheritEffects || !slices.Equal(a.EffectIDs, b.EffectIDs) {
		diff |= effectsBlock
	}
	if a.InheritFields != b.InheritFields || !reflect.DeepEqual(a.V04, b.V04) {
		diff |= fieldsBlock
	}
	if !reflect.DeepEqual(a.AvatarAssetID, b.AvatarAssetID) || a.ArtworkPath != b.ArtworkPath || a.PortraitAssetID != b.PortraitAssetID || a.PortraitPath != b.PortraitPath {
		diff |= imagesBlock
	}
	return diff
}

// Transfer configuration only. Current resources, temporary effects, identities,
// ownership and the other blocks stay on the receiving character.
func inheritCollectionBlocks(c, src CharacterInstance, mask uint8) CharacterInstance {
	if mask&mechanicsBlock != 0 {
		c.Materialized, c.StatFieldOverrides = src.Materialized, src.StatFieldOverrides
	}
	if mask&inventoryBlock != 0 {
		c.Inventory, c.InheritInventory = src.Inventory, src.InheritInventory
	}
	if mask&effectsBlock != 0 {
		c.EffectIDs, c.InheritEffects = src.EffectIDs, src.InheritEffects
	}
	if mask&fieldsBlock != 0 {
		c.V04, c.InheritFields = src.V04, src.InheritFields
	}
	if mask&imagesBlock != 0 {
		c.AvatarAssetID, c.ArtworkPath, c.PortraitAssetID, c.PortraitPath = src.AvatarAssetID, src.ArtworkPath, src.PortraitAssetID, src.PortraitPath
	}
	c.LocalBlocks &^= mask
	return c
}

func (ss *Session) collectionRoots() map[string]string {
	roots := map[string]string{}
	for id, c := range ss.CharacterInstances {
		if c.CollectionRoot && c.PresetID != "" {
			roots[c.PresetID] = id
		}
	}
	return roots
}

func restoreCollectionBlocks(ss *Session, c CharacterInstance, r EffectiveRegistry, blocks string) (CharacterInstance, error) {
	var mask uint8
	for _, name := range strings.Split(blocks, ",") {
		bit := collectionBlocks[name]
		if bit == 0 {
			return c, errors.New("Неизвестный блок")
		}
		mask |= bit
	}
	id := c.CopySource
	if id == "" && !c.CollectionRoot && c.PresetID != "" {
		id = ss.collectionRoots()[c.PresetID]
	}
	if id != "" {
		src, ok := ss.CharacterInstances[id]
		if !ok || src.PresetID != c.PresetID || id == c.ID {
			return c, errors.New("Источник недоступен")
		}
		c.LocalBlocks = c.individualBlocks()
		c.CopySource = id
		return inheritCollectionBlocks(c, src, mask), nil
	}
	if _, ok := r.Presets[c.PresetID]; !ok {
		return c, errors.New("Источник недоступен")
	}
	for key, bit := range collectionBlocks {
		if bit == allCharacterBlocks || mask&bit == 0 {
			continue
		}
		if bit == imagesBlock {
			c.AvatarAssetID, c.ArtworkPath, c.PortraitAssetID, c.PortraitPath = nil, "", "", ""
			continue
		}
		var err error
		c, err = resetCharacterInheritance(c, r, key)
		if err != nil {
			return c, err
		}
	}
	return c, nil
}

// Build the reverse links only on a confirmed collection edit. No traversal
// during movement, damage, resource ticks or sheet projection.
func (m *characterMutation) syncCollection(id string, propagate bool) error {
	old, ok := m.instances[id]
	if !ok || !old.existed {
		return nil
	}
	ss := m.session
	c, ok := ss.CharacterInstances[id]
	if !ok {
		return nil
	}
	diff := collectionDiff(old.instance, c)
	if diff == 0 {
		return nil
	}
	if c.CopySource != "" {
		c.LocalBlocks |= diff
		m.setInstance(c)
	}
	if !propagate || !c.Persistent {
		return nil
	}
	impact, err := ss.walkCollection(c, diff, m)
	// Avatar commands refresh before propagation. Recheck orphan references
	// once after the last receiver has released its previous image.
	if err == nil && diff&imagesBlock != 0 && impact.Receivers > 0 && m.oldAssets != nil {
		m.refreshAssets()
	}
	return err
}

type collectionImpact struct {
	Receivers int `json:"receivers"`
	Blocked   int `json:"blocked"`
}

// Preview and commit use the same traversal. A virtual preset has no instance ID.
// A blocked branch is counted in the preview but skipped during a write.
func (ss *Session) walkCollection(source CharacterInstance, bits uint8, edit *characterMutation) (collectionImpact, error) {
	var impact collectionImpact
	children := map[string][]string{}
	for child, x := range ss.CharacterInstances {
		parent := x.CopySource
		if parent == "" {
			if !source.CollectionRoot || x.PresetID != source.PresetID || x.CollectionRoot {
				continue
			}
			parent = source.ID
		}
		children[parent] = append(children[parent], child)
	}
	type task struct {
		id   string
		mask uint8
	}
	queue := []task{{source.ID, bits}}
	seen := map[string]bool{source.ID: true}
	for i := 0; i < len(queue); i++ {
		current := queue[i]
		for _, id := range children[current.id] {
			if seen[id] {
				return impact, errors.New("Цикл наследования")
			}
			seen[id] = true
			x := ss.CharacterInstances[id]
			local := x.individualBlocks()
			mask := current.mask &^ local
			if mask != bits {
				impact.Blocked++
			}
			if mask != 0 {
				impact.Receivers++
			}
			if edit != nil {
				if mask == 0 {
					continue
				}
				parent := ss.CharacterInstances[current.id]
				if x.PresetID != parent.PresetID {
					return impact, errors.New("Источник изменился")
				}
				x.CopySource, x.LocalBlocks = current.id, local
				edit.setInstance(inheritCollectionBlocks(x, parent, mask))
			}
			queue = append(queue, task{id, mask})
		}
	}
	return impact, nil
}

func (m *characterMutation) folders() *bestiaryFolders {
	if m.oldBestiary == nil {
		old := m.session.Bestiary
		m.oldBestiary = &old
		m.session.Bestiary = old.clone()
	}
	return &m.session.Bestiary
}

func (m *characterMutation) configurePreset(cmd Command, r EffectiveRegistry) error {
	p, ok := r.Presets[cmd.PresetID]
	if !ok || cmd.Persistent == nil || m.session.collectionRoots()[p.ID] != "" {
		return errors.New("Коллекция изменилась")
	}
	if !*cmd.Persistent {
		f := m.folders()
		if f.Hidden == nil {
			f.Hidden = map[string]bool{}
		}
		f.Hidden[p.ID] = true
		return nil
	}
	c := r.newCharacterInstance(nextCharacterID(m.session), &p)
	c.Persistent, c.CollectionRoot, c.PlacementMode = true, true, "copy"
	if err := m.configureCollection(&c, cmd, r, false); err != nil {
		return err
	}
	m.setInstance(c)
	m.resultCharacterID = c.ID
	return nil
}

func (m *characterMutation) configureCollection(c *CharacterInstance, cmd Command, r EffectiveRegistry, creating bool) error {
	edit := cmd.Collection
	if edit.Mode != "" && edit.Mode != "copy" && edit.Mode != "link" {
		return errors.New("Неизвестный способ размещения")
	}
	if creating && edit.Source != "" {
		src, ok := m.session.CharacterInstances[edit.Source]
		if !ok {
			return errors.New("Источник недоступен")
		}
		key := c.ID
		*c = cloneCharacterInstance(src)
		record, err := copyAppearance(src, r)
		if err != nil {
			return err
		}
		c.Appearance = record
		c.ID, c.CollectionRoot, c.CopySource, c.LocalBlocks = key, false, "", 0
		c.PlacementMode = ""
		c.TimedEffects = nil
	}
	if creating && (edit.Source != "" || cmd.PresetID != "") {
		var preset *CharacterPresetDefinition
		if p, ok := r.Presets[c.PresetID]; ok {
			preset = &p
		}
		if defaults := defaultCharacterHotkeys(m.session.Ruleset, edit.Source, preset); len(defaults) > 0 {
			hotkeys := maps.Clone(defaults)
			maps.Copy(hotkeys, c.Hotkeys)
			c.Hotkeys = hotkeys
		}
	}
	if creating && (edit.Source != "" || cmd.PresetID != "") && c.PresetID != "" {
		// A duplicate in the collection is independent of the original definition.
		p := r.Presets[c.PresetID]
		*c = MaterializeCharacter(effectiveCharacterConfig(*c, r), &p, r)
		if c.AvatarAssetID == nil && c.ArtworkPath == "" {
			if p.AvatarAssetID != "" {
				c.AvatarAssetID = &p.AvatarAssetID
			}
			if p.Artwork != "" {
				c.AvatarAssetID = nil
				c.ArtworkPath = p.Artwork
			}
		}
		c.InheritInventory, c.InheritEffects, c.InheritFields = false, false, false
		c.PresetID = ""
	}
	if cmd.CharacterName != "" {
		name := strings.TrimSpace(cmd.CharacterName)
		if name == "" || definition.ValidateText("character name", name, definition.MaxDefinitionNameRunes, true) != nil {
			return errors.New("Проверьте имя персонажа")
		}
		c.Name = name
	}
	if edit.Mode != "" {
		c.PlacementMode = edit.Mode
	}
	if edit.Owners != nil {
		if len(m.session.characterReferences[c.ID]) != 0 {
			return errors.New("Назначьте владельцев размещённого токена в его свойствах")
		}
		owners, _ := normalizeOwnerIDs(*edit.Owners)
		if !validateTokenOwners(Token{OwnerIDs: owners}, m.session.Members) {
			return errors.New("Неизвестный игрок")
		}
		c.UnplacedOwnerIDs = owners
	}
	if edit.Folder != nil {
		if !validBestiaryPath(*edit.Folder) {
			return errors.New("Проверьте папку")
		}
		f := m.folders()
		f.Items[c.collectionKey()] = bestiaryPlacement{*edit.Folder}
		if err := f.validate(); err != nil {
			return err
		}
	}
	if cmd.Persistent != nil && *cmd.Persistent && c.CollectionRoot && m.session.Bestiary.Hidden[c.PresetID] {
		delete(m.folders().Hidden, c.PresetID)
	}
	if cmd.Persistent != nil && !*cmd.Persistent && c.Persistent {
		f := m.folders()
		if c.CollectionRoot {
			if f.Hidden == nil {
				f.Hidden = map[string]bool{}
			}
			f.Hidden[c.PresetID] = true
		}
		if v, ok := f.Items[c.collectionKey()]; ok && !c.CollectionRoot {
			if v.Path != "" {
				f.Dirs["c:"+v.Path] = true
			}
			delete(f.Items, c.collectionKey())
		}
	}
	return nil
}

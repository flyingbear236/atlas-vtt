package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"maps"
	"reflect"
	"slices"
	"time"

	"planar/internal/board"
	geom "planar/internal/geometry"
	"planar/internal/maptools"
	"planar/internal/raster"
)

// Entries are immutable between commits. Order selects the original stack
// position, Stamp changes on every traversal, including a round trip.
type editorEntry struct {
	ChangeSet
	Endpoints               map[string]geom.ScenePoint `json:"endpoints,omitempty"`
	Order, Stamp, Geometry  uint64
	PreviousGeometry        []uint64 `json:"previousGeometry,omitempty"`
	Redo                    bool
	Floor, Label, BlockedBy string
	Files                   []string
	LastCommand             string
	size                    int
	// Only undone strokes hold batches here. Like the floor canvas they are runtime-only.
	ink []maptools.MapInk
}

type editorRequest struct {
	ID      string `json:"id"`
	Version uint64 `json:"version"`
	Catalog bool   `json:"catalog,omitempty"`
}

type editorHistory map[string]*editorEntry
type editorMutation struct {
	assets   map[string]raster.Asset
	previous editorHistory
	rows     editorHistory
}

func (ss *Session) finishEdit(ok bool) {
	if m := ss.editing; m != nil {
		if !ok {
			ss.edits = m.previous
			if m.assets != nil {
				ss.Assets = m.assets
			}
		}
		ss.editing = nil
	}
}

func (ss *Session) editTops(scene, author string) (undo, redo *editorEntry, version uint64) {
	for _, e := range ss.edits {
		if e.SceneID != scene || e.AuthorID != author {
			continue
		}
		version = max(version, e.Stamp)
		if e.Redo {
			if redo == nil || e.Order < redo.Order {
				redo = e
			}
		} else if undo == nil || e.Order > undo.Order {
			undo = e
		}
	}
	return
}

func editorLabel(kind string) string {
	switch kind {
	case "patchObstacles":
		return "Препятствия"
	case "create", "npcSpawn":
		return "Размещение токенов"
	case "delete":
		return "Удаление токена"
	case "properties":
		return "Параметры токена"
	case "elementCreate":
		return "Размещение элемента"
	case "elementDelete":
		return "Удаление элемента"
	case "elementTransform":
		return "Перемещение элемента"
	case "elementUpdate", "elementFixRotation", "editorElements":
		return "Правка элементов"
	case "layerCreate", "layerDelete", "layerUpdate":
		return "Правка слоя"
	case "floorCreate", "floorDelete", "floorUpdate":
		return "Правка этажа"
	case "characterTraitAdd", "characterTraitRemove":
		return "Черты персонажа"
	case "characterCreateSaved":
		return "Создание персонажа"
	case "wardrobeApply":
		return "Внешность персонажей"
	case bestiaryEdit:
		return "Папки персонажей"
	case "mediaLibrary":
		return "Медиатека"
	case "transitionVisibility":
		return "Видимость переходов"
	case "transitionCreate", "transitionDelete", "transitionUpdate":
		return "Переход"
	case "npcBehavior":
		return "Зона интереса"
	case "sceneDelete":
		return "Удаление сцены"
	case "sceneCreate":
		return "Создание сцены"
	case "sceneUpdate":
		return "Свойства сцены"
	default:
		return "Границы этажа"
	}
}

func (ss *Session) sceneRemovalIssue(id string) string {
	if sc := ss.Scenes[id]; sc != nil {
		if len(sc.Areas) > 0 {
			return "Сначала удалите области воздействия"
		}
		for _, e := range sc.Elements {
			if groundItem(e) != nil {
				return "Сначала подберите предметы на земле через вкладку «Инвентарь»"
			}
		}
	}
	for _, action := range ss.PendingActions {
		if action.SceneID == id {
			return "Сначала завершите или отмените ожидающие действия на сцене"
		}
	}
	return ""
}

func (ss *Session) editIssue(e *editorEntry) string {
	if e.Version != changeSetVersion || e.CampaignID != ss.ID {
		return "Формат истории устарел"
	}
	if e.BlockedBy != "" {
		if m := ss.Members[e.BlockedBy]; m != nil {
			return "Связанную правку выполнил " + m.Name
		}
		return "Связанные данные изменились"
	}
	if e.Kind == "sceneDelete" && e.Redo || e.Kind == "sceneCreate" && !e.Redo {
		if why := ss.sceneRemovalIssue(e.SceneID); why != "" {
			return why
		}
	}
	if e.Before.Rules != ss.RegistryRevision {
		for _, c := range e.Changes {
			switch c.Key.Entity {
			case "obstacleSegment", "editorCharacter", "editorScene", "editorToken", "element", "editorFloor":
				return "Рулсет изменился"
			}
		}
	}
	if ss.CombatSceneID == e.SceneID {
		for _, c := range e.Changes {
			switch c.Key.Entity {
			case "editorScene", "editorToken", "editorCharacter", "editorActor", "editorOrder":
				return "Изменение затрагивает боевую сцену"
			}
		}
	}
	return ""
}

func (ss *Session) editorView(scene, author string) map[string]any {
	undo, redo, v := ss.editTops(scene, author)
	view := map[string]any{"sceneId": scene, "version": v}
	for direction, e := range map[string]*editorEntry{"undo": undo, "redo": redo} {
		if e == nil {
			continue
		}
		name := author
		if m := ss.Members[author]; m != nil {
			name = m.Name
		}
		item := map[string]any{"id": e.ID, "label": e.Label, "author": name, "reason": ss.editIssue(e)}
		switch e.Kind {
		case "sceneCreate", "floorCreate", "layerCreate", "elementCreate", "create", "npcSpawn", "transitionCreate":
			if !e.Redo {
				item["confirm"] = "Удалить созданные объекты? " + e.Label
			}
		case "sceneDelete", "floorDelete", "layerDelete", "elementDelete", "delete", "transitionDelete":
			if e.Redo {
				item["confirm"] = "Повторить удаление? " + e.Label
			}
		}
		view[direction] = item
	}
	return view
}

func (ss *Session) catalogEdits(author string) []map[string]any {
	var result []map[string]any
	for _, e := range ss.edits {
		if e.AuthorID != author || ss.Scenes[e.SceneID] != nil {
			continue
		}
		if e.Kind == "sceneDelete" && !e.Redo || e.Kind == "sceneCreate" && e.Redo {
			result = append(result, ss.editorView(e.SceneID, author))
		}
	}
	return result
}

func (s *Server) publishEdits(ss *Session, scene string) {
	for p := range s.peers {
		if p.session == ss.ID && p.sceneID == scene && memberIsGM(p.member) && !p.playerPreview {
			s.send(p, map[string]any{"type": "editorHistory", "sceneId": scene, "history": ss.editorView(scene, p.member.ID)})
		}
	}
}

// A whole-object change depends on every field. Different fields of the
// same object are independent, except for segment topology and kind.
func editObject(k changeKey) changeKey { k.Component = ""; k.Subkey = ""; return k }
func structuralEdge(k changeKey) bool {
	return k.Entity == "obstacleSegment" && (k.Component == "a" || k.Component == "b" || k.Component == "kind")
}
func editConflicts(changes []stateChange) func(changeKey) bool {
	keys := map[changeKey]bool{}
	anyField := map[changeKey]bool{}
	for _, c := range changes {
		k := c.Key
		keys[k] = true
		anyField[editObject(k)] = true
		if structuralEdge(k) {
			keys[editObject(k)] = true
		}
	}
	return func(k changeKey) bool {
		return keys[k] || keys[editObject(k)] || ((k.Component == "" || structuralEdge(k)) && anyField[editObject(k)])
	}
}

func (ss *Session) blockDoorEdits(set *ChangeSet) {
	hit := editConflicts(set.Changes)
	for id, e := range ss.edits {
		if e.SceneID != set.SceneID || e.BlockedBy != "" || !slices.ContainsFunc(e.Changes, func(c stateChange) bool { return c.Key.Entity == "obstacleSegment" && hit(c.Key) }) {
			continue
		}
		if ss.editing == nil {
			ss.editing = &editorMutation{previous: ss.edits, rows: editorHistory{}}
			ss.edits = maps.Clone(ss.edits)
		}
		blocked := *e
		blocked.BlockedBy = set.AuthorID
		if blocked.BlockedBy == "" {
			blocked.BlockedBy = "gameplay"
		}
		ss.edits[id] = &blocked
		ss.editing.rows[id] = &blocked
	}
}

const maxEditorFileBytes = 512 << 20

func (ss *Session) stageEdit(e *editorEntry, traversal bool, actual []stateChange) error {
	next := maps.Clone(ss.edits)
	if next == nil {
		next = editorHistory{}
	}
	m := &editorMutation{previous: ss.edits, rows: editorHistory{}}
	hit := editConflicts(actual)
	var attached map[string]bool
	checked := false
	var stamp uint64
	for key, other := range ss.edits {
		stamp = max(stamp, other.Stamp)
		if other.SceneID != e.SceneID {
			continue
		}
		if other.Kind == inkEditKind {
			sc := ss.Scenes[other.SceneID]
			if sc == nil || sc.Floors[other.Floor].ID == "" {
				delete(next, key)
				continue
			}
		}
		if other.AuthorID == e.AuthorID {
			if !traversal && other.Redo {
				delete(next, key)
				m.rows[key] = nil
			}
			continue
		}
		if len(actual) > 0 && other.BlockedBy == "" && slices.ContainsFunc(other.Changes, func(c stateChange) bool {
			if hit(c.Key) {
				return true
			}
			if c.Key.Entity != "obstacleNode" || other.Floor != e.Floor || c.Before == nil || c.After == nil {
				return false
			}
			if !checked {
				attached = changedAttachments(actual)
				checked = true
			}
			return attached[c.Key.ID]
		}) {
			blocked := *other
			blocked.BlockedBy = e.AuthorID
			next[key] = &blocked
			m.rows[key] = &blocked
		}
	}
	e.Stamp = stamp + 1
	if !traversal {
		e.Order = e.Stamp
	}
	body, err := json.Marshal(e)
	if err != nil {
		return err
	}
	e.size = len(body) + 256
	for _, batch := range e.ink {
		e.size += 128 + cap(batch.Points)*16
	}
	if e.size > maxChangeBytes {
		return errors.New("Операция превышает лимит истории")
	}
	next[e.ID] = e
	m.rows[e.ID] = e
	ordered := slices.SortedFunc(maps.Values(next), func(a, b *editorEntry) int {
		if a.Order > b.Order {
			return -1
		}
		if a.Order < b.Order {
			return 1
		}
		return 0
	})
	var used int
	var files int64
	pins := map[string]bool{}
	for i, item := range ordered {
		used += item.size
		for _, key := range item.Files {
			for key != "" && !pins[key] {
				pins[key] = true
				files += ss.Assets[key].Size
				key = ss.Assets[key].ProvenanceSourceID()
			}
		}
		if i >= maxChangeGroups || used > maxChangeBytes || files > maxEditorFileBytes {
			for _, old := range ordered[i:] {
				if old.ID == e.ID {
					return errors.New("Недостаточно места для восстановления файлов")
				}
				if old.Redo {
					for _, later := range next {
						if later.Redo && later.SceneID == old.SceneID && later.AuthorID == old.AuthorID {
							if later.ID == e.ID {
								return errors.New("Недостаточно места для ветки повтора")
							}
							delete(next, later.ID)
							m.rows[later.ID] = nil
						}
					}
				}
				delete(next, old.ID)
				m.rows[old.ID] = nil
			}
			break
		}
	}
	// The editor cursor is shared, but never write transient canvas entries to SQLite.
	for key, row := range m.rows {
		if row == nil {
			row = m.previous[key]
		}
		if row != nil && row.Kind == inkEditKind {
			delete(m.rows, key)
		}
	}
	ss.edits, ss.editing = next, m
	// Releasing the last pin can be caused by an unrelated patch on another
	// scene. Persist orphan timestamps along with eviction, including retries.
	for id, row := range m.rows {
		if row == nil && len(m.previous[id].Files) > 0 {
			m.assets = maps.Clone(ss.Assets)
			refreshAssetOrphans(ss, time.Now())
			break
		}
	}
	return nil
}

func (ss *Session) recordEdit(b *changeBuilder, floor string, assets ...string) error {
	if b == nil || b.err != nil {
		if b != nil {
			return b.err
		}
		return nil
	}
	assets = slices.DeleteFunc(assets, func(id string) bool { return id == "" })
	set := b.set
	set.After = currentChangeRevisions(ss, set.SceneID)
	set.Changes = nil
	for _, c := range b.set.Changes {
		if bytes.Equal(c.Before, c.After) || c.Key.Entity == "floor" || c.Key.Entity == "scene" || c.Key.Entity == "character" {
			continue
		}
		set.Changes = append(set.Changes, c)
	}
	if len(set.Changes) == 0 {
		return nil
	}
	e := &editorEntry{ChangeSet: set, Floor: floor, Label: editorLabel(set.Kind), Files: assets}
	if set.Kind == "sceneDelete" {
		for _, x := range set.Changes {
			if x.Key.Entity == "editorScene" {
				var info editorSceneInfo
				json.Unmarshal(x.Before, &info)
				e.Label += " · " + info.Name
			}
		}
	}
	if set.Kind == "floorDelete" {
		for _, x := range set.Changes {
			if x.Key.Entity == "editorFloor" {
				var f board.Floor
				json.Unmarshal(x.Before, &f)
				e.Label += " · " + f.Name
			}
		}
	}
	if sc := ss.Scenes[set.SceneID]; sc != nil {
		if f, ok := sc.Floors[floor]; ok {
			e.Label += " · " + f.Name
			if set.Kind == "patchObstacles" || geometryCommand(set.Kind) {
				e.Geometry = f.GeometryRevision
			}
		}
		if set.Kind == "sceneCreate" || set.Kind == "sceneUpdate" {
			e.Label += " · " + sc.Name
		}
	}
	return ss.stageEdit(e, false, e.Changes)
}

func (ss *Session) editBuilder(sc *Scene, author string, c Command, stream, digest string, revision uint64) *changeBuilder {
	before := currentChangeRevisions(ss, sc.ID)
	before.Scene = revision
	return newChangeBuilder(ss, sc.ID, author, c, stream, digest, before)
}

func editMap[T any](b *changeBuilder, kind string, old, next map[string]T) {
	visit := func(id string) {
		a, was := old[id]
		z, is := next[id]
		if was && is && reflect.DeepEqual(a, z) {
			return
		}
		k := changeKey{SceneID: b.set.SceneID, Entity: kind, ID: id}
		if was && is && kind != "editorCharacter" && kind != "editorActor" && kind != "editorOrder" {
			b.recordObjectFields(k, a, z)
		} else {
			b.record(k, a, was, z, is)
		}
	}
	for id := range old {
		visit(id)
	}
	for id := range next {
		if _, ok := old[id]; !ok {
			visit(id)
		}
	}
}

type editorBefore struct {
	floors           map[string]board.Floor
	layers           map[string]Layer
	elements         map[string]SceneElement
	transitions      map[string]Transition
	behavior         *npcBehavior
	linkedCharacters map[string]bool
	tokens           map[string]Token
}

func captureEditor(sc *Scene, c Command) (v editorBefore) {
	switch c.Type {
	case "floorCreate", "floorUpdate", "floorDelete":
		v.floors = maps.Clone(sc.Floors)
		v.layers = maps.Clone(sc.Layers)
	case "layerCreate", "layerDelete", "layerUpdate":
		v.layers = maps.Clone(sc.Layers)
		if c.LayerProperties.FloorID != nil || c.LayerProperties.Locked != nil {
			v.elements = maps.Clone(sc.Elements)
		}
	case "transitionCreate", "transitionUpdate", "transitionDelete", "transitionVisibility":
		v.transitions = maps.Clone(sc.Transitions)
	case "npcBehavior":
		v.behavior = sc.NPCBehavior
	case "npcSpawn":
		v.behavior = sc.NPCBehavior
		v.tokens = maps.Clone(sc.Tokens)
	}
	return
}

func (v editorBefore) record(ss *Session, b *changeBuilder, sc *Scene, c Command, oldFloor board.Floor, old, next SceneElement, was, is bool, clock *effectClockBatch) error {
	floor := c.FloorID
	var files []string
	switch {
	case c.Type == "patchObstacles":
		if b.err != nil {
			return b.err
		}
		b.editorClock(ss, clock)
	case c.Type == "npcSpawn":
		b.editorClock(ss, clock)
		if c.NPCSpawn != nil && c.NPCSpawn.prepared != nil && sc.NPCBehavior != nil {
			var old []string
			if v.behavior != nil {
				old = v.behavior.groupNames()
			}
			for _, g := range sc.NPCBehavior.Groups {
				if !slices.Contains(old, g) {
					b.record(changeKey{SceneID: sc.ID, Entity: "editorNPCGroup", ID: g}, nil, false, true, true)
				}
			}
		}
		for id, t := range sc.Tokens {
			if _, ok := v.tokens[id]; ok {
				continue
			}
			b.record(changeKey{SceneID: sc.ID, Entity: "editorToken", ID: id}, nil, false, t, true)
			cid := t.CharacterInstanceID
			if v.linkedCharacters[cid] {
				continue
			}
			instance := ss.CharacterInstances[cid]
			files = append(files, t.Asset, characterPortraitAsset(ss, instance))
			if instance.AvatarAssetID != nil {
				files = append(files, *instance.AvatarAssetID)
			}
			k := changeKey{SceneID: sc.ID, Entity: "editorCharacter", ID: cid}
			if i, ok := b.index[k]; ok {
				b.set.Changes[i].Before = nil
			} else {
				b.record(k, nil, false, ss.CharacterInstances[cid], true)
			}
			if a := sc.npcActor(id); a.Character != "" {
				b.record(changeKey{SceneID: sc.ID, Entity: "editorActor", ID: id}, nil, false, a, true)
			}
		}
	case geometryCommand(c.Type) && oldFloor.ID != "":
		f := sc.Floors[oldFloor.ID]
		k := changeKey{SceneID: sc.ID, Entity: "boundary", ID: f.ID, FloorID: f.ID}
		oldFloor.GeometryRevision = f.GeometryRevision
		oldFloor.Obstacles, f.Obstacles = nil, nil
		oldFloor.AreaDrafts, f.AreaDrafts = nil, nil
		oldFloor.ObstacleDraft, f.ObstacleDraft = nil, nil
		oldFloor.EditorDrafts, f.EditorDrafts = nil, nil
		b.recordObjectFields(k, oldFloor, f)
	case was || is:
		floor = next.FloorID
		if floor == "" {
			floor = old.FloorID
		}
		k := changeKey{SceneID: sc.ID, Entity: "element", ID: old.ID}
		if is {
			k.ID = next.ID
		}
		if was && is {
			b.recordObjectFields(k, old, next)
		} else {
			b.record(k, old, was, next, is)
		}
		if old.AssetID != next.AssetID || old.Interaction != next.Interaction {
			files = append(files, old.AssetID, next.AssetID)
			files = append(files, objectMediaIDs(old.Interaction)...)
			files = append(files, objectMediaIDs(next.Interaction)...)
		}
	case v.floors != nil || v.layers != nil || v.transitions != nil:
		if v.transitions != nil {
			t := c.Transition
			if prev, ok := v.transitions[t.ID]; ok {
				t = prev
			}
			floor = t.EndpointA.FloorID
		} else if v.layers != nil {
			floor = c.Layer.FloorID
			if prev, ok := v.layers[c.Layer.ID]; ok {
				floor = prev.FloorID
			}
		}
		if v.floors != nil {
			floor = c.Floor.ID
			if c.Type == "floorCreate" {
				for id := range sc.Floors {
					if _, present := v.floors[id]; !present {
						floor = id
						break
					}
				}
			}
			editMap(b, "editorFloor", v.floors, sc.Floors)
		}
		if v.layers != nil {
			editMap(b, "layer", v.layers, sc.Layers)
		}
		if v.elements != nil {
			editMap(b, "element", v.elements, sc.Elements)
		}
		if v.transitions != nil {
			editMap(b, "transition", v.transitions, sc.Transitions)
		}
	case c.Type == "npcBehavior" && c.NPCEdit != nil && (c.NPCEdit.Operation == "zone" || c.NPCEdit.Operation == "deleteZone"):
		var base npcBehavior
		if v.behavior != nil {
			base = *v.behavior
		}
		editMap(b, "editorZone", base.Zones, sc.NPCBehavior.Zones)
		for _, x := range b.set.Changes {
			if z, ok := sc.NPCBehavior.Zones[x.Key.ID]; ok {
				floor = z.Floor
			} else {
				floor = base.Zones[x.Key.ID].Floor
			}
			break
		}
		for id, a := range base.Actors {
			n := sc.NPCBehavior.Actors[id]
			if !slices.Equal(a.Settings.Places, n.Settings.Places) {
				b.record(changeKey{SceneID: sc.ID, Entity: "zonePlaces", ID: id}, a.Settings.Places, true, n.Settings.Places, true)
			}
		}
	default:
		return nil
	}
	return ss.recordEdit(b, floor, files...)
}

type editorSceneInfo struct {
	Name       string `json:"name"`
	Published  bool   `json:"published"`
	Cover      string `json:"cover,omitempty"`
	Background bool   `json:"background,omitempty"`
}

func (b *changeBuilder) editorClock(ss *Session, clock *effectClockBatch) {
	if clock == nil {
		return
	}
	for id, c := range clock.before {
		current, exists := ss.CharacterInstances[id]
		b.record(changeKey{SceneID: b.set.SceneID, Entity: "editorCharacter", ID: id}, c, true, current, exists)
	}
	for sc, areas := range clock.areaBefore {
		if sc.ID == b.set.SceneID {
			b.record(changeKey{SceneID: sc.ID, Entity: "editorAreas", ID: sc.ID}, areas, true, sc.Areas, true)
		}
	}
}

func (b *changeBuilder) recordUnplacedOwners(before, after CharacterInstance) {
	k := changeKey{SceneID: b.set.SceneID, Entity: "editorCharacter", ID: before.ID, Component: "unplacedOwnerIds"}
	b.record(k, before.UnplacedOwnerIDs, len(before.UnplacedOwnerIDs) > 0, after.UnplacedOwnerIDs, len(after.UnplacedOwnerIDs) > 0)
}

func (ss *Session) recordTokenEdit(b *changeBuilder, sc *Scene, old, next Token, created string, original CharacterInstance, source CharacterTOMLSource, clock *effectClockBatch) error {
	was, is := b.set.Kind != "create", b.set.Kind != "delete"
	floor := next.FloorID
	if !is {
		floor = old.FloorID
	}
	k := changeKey{SceneID: sc.ID, Entity: "editorToken", ID: next.ID}
	if was && is {
		b.recordObjectFields(k, old, next)
	} else {
		b.record(k, old, was, next, is)
	}
	if created != "" {
		b.record(changeKey{SceneID: sc.ID, Entity: "editorCharacter", ID: created}, nil, false, ss.CharacterInstances[created], true)
	}
	if original.ID != "" {
		current, exists := ss.CharacterInstances[original.ID]
		if !is && exists {
			// A contact change below already records the complete character.
			if clock == nil || clock.before[original.ID].ID == "" {
				b.recordUnplacedOwners(original, current)
			}
		} else {
			b.record(changeKey{SceneID: sc.ID, Entity: "editorCharacter", ID: original.ID}, original, true, current, exists)
		}
		if !exists && source.FileName != "" {
			b.record(changeKey{SceneID: sc.ID, Entity: "editorSource", ID: original.ID}, source, true, nil, false)
		}
	}
	if !is {
		if a := sc.npcActor(old.ID); a.Character != "" {
			b.record(changeKey{SceneID: sc.ID, Entity: "editorActor", ID: old.ID}, a, true, nil, false)
		}
		if o, ok := sc.NPCOrders[old.ID]; ok {
			b.record(changeKey{SceneID: sc.ID, Entity: "editorOrder", ID: old.ID}, o, true, nil, false)
		}
	}
	b.editorClock(ss, clock)
	files := []string{old.Asset, next.Asset, characterPortraitAsset(ss, original)}
	if original.AvatarAssetID != nil {
		files = append(files, *original.AvatarAssetID)
	}
	if created != "" {
		instance := ss.CharacterInstances[created]
		files = append(files, characterPortraitAsset(ss, instance))
		if instance.AvatarAssetID != nil {
			files = append(files, *instance.AvatarAssetID)
		}
	}
	return ss.recordEdit(b, floor, files...)
}

func (ss *Session) recordSceneEdit(b *changeBuilder, previous *Scene, info editorSceneInfo, chars map[string]CharacterInstance, sources map[string]CharacterTOMLSource) error {
	sc := ss.Scenes[b.set.SceneID]
	k := changeKey{SceneID: b.set.SceneID, Entity: "editorScene", ID: b.set.SceneID}
	if b.set.Kind == "sceneUpdate" {
		k.Entity = "sceneInfo"
		b.recordObjectFields(k, info, editorSceneInfo{sc.Name, sc.Published, sc.Cover, sc.Background})
	} else {
		b.record(k, previous, previous != nil, sc, sc != nil)
	}
	var files []string
	if ss.Assets[info.Cover].ID != "" {
		files = append(files, info.Cover)
	}
	if sc != nil && ss.Assets[sc.Cover].ID != "" && sc.Cover != info.Cover {
		files = append(files, sc.Cover)
	}
	if sc == nil {
		for _, v := range previous.Elements {
			files = append(files, v.AssetID)
			files = append(files, objectMediaIDs(v.Interaction)...)
		}
		for _, v := range previous.Tokens {
			files = append(files, v.Asset)
		}
	}
	for id, old := range chars {
		next, ok := ss.CharacterInstances[id]
		if ok {
			b.recordUnplacedOwners(old, next)
			continue
		}
		b.record(changeKey{SceneID: k.SceneID, Entity: "editorCharacter", ID: id}, old, true, next, false)
		files = append(files, characterPortraitAsset(ss, old))
		if old.AvatarAssetID != nil {
			files = append(files, *old.AvatarAssetID)
		}
		if src, found := sources[id]; found {
			b.record(changeKey{SceneID: k.SceneID, Entity: "editorSource", ID: id}, src, true, nil, false)
		}
	}
	return ss.recordEdit(b, "", files...)
}

// HTTP uploads, media placement and object authoring commit through the
// same stack as websocket commands. The caller rolls back the live objects.
func (s *Server) saveElementEdit(ss *Session, sc *Scene, author string, old SceneElement, items []SceneElement) error {
	if len(items) == 0 {
		return s.saveCampaignLocked(ss)
	}
	kind := "elementCreate"
	if old.ID != "" {
		kind = "elementUpdate"
	}
	b := ss.editBuilder(sc, author, Command{Type: kind}, "", "", sc.Revision-1)
	files := []string{old.AssetID}
	files = append(files, objectMediaIDs(old.Interaction)...)
	for _, v := range items {
		key := changeKey{SceneID: sc.ID, Entity: "element", ID: v.ID}
		if old.ID == "" {
			b.record(key, nil, false, v, true)
		} else {
			b.recordObjectFields(key, old, v)
		}
		files = append(files, v.AssetID)
		files = append(files, objectMediaIDs(v.Interaction)...)
	}
	if err := ss.recordEdit(b, items[0].FloorID, files...); err != nil {
		return err
	}
	before := ss.Assets
	ss.Assets = maps.Clone(before)
	refreshAssetOrphans(ss, time.Now())
	err := s.saveCampaignLocked(ss)
	ss.finishEdit(err == nil)
	if err != nil {
		ss.Assets = before
		return err
	}
	s.publishEdits(ss, sc.ID)
	return nil
}

func (ss *Session) editorPins(refs map[string]int) {
	for _, e := range ss.edits {
		for _, key := range e.Files {
			if key != "" {
				refs[key]++
			}
		}
	}
}

package server

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"planar/internal/board"
	"planar/internal/dice"
	geom "planar/internal/geometry"
	"planar/internal/maptools"
	"planar/internal/raster"
)

// The primary key is scoped by campaign in SQLite. Ordering the first
// three kinds before the rest lets a single cursor rebuild the object graph.
type rowKey struct{ kind, scene, floor, id string }
type rowDigest = [sha256.Size]byte
type rowIndex map[rowKey]rowDigest

const (
	campaignRow = "0.campaign"
	sceneRow    = "1.scene"
	floorRow    = "2.floor"
)

// Complete scans are used for structural edits, imports and migrations.
// A point update visits just its keys. Both produce the same row format.
type rowBatch struct {
	at      time.Time
	scenes  map[string]bool
	old     rowIndex
	seen    map[rowKey]bool
	changed map[rowKey][]byte // nil means DELETE
	err     error
}

func (b *rowBatch) put(k rowKey, value any) {
	// Multiple changed components may share one row in the final snapshot.
	if b.err != nil || b.changed[k] != nil {
		return
	}
	if b.seen != nil {
		b.seen[k] = true
	}
	data, err := json.Marshal(value)
	if err != nil {
		b.err = fmt.Errorf("encode %s: %w", k.kind, err)
		return
	}
	if sum, ok := b.old[k]; !ok || sum != sha256.Sum256(data) {
		b.changed[k] = data
	}
}
func (b *rowBatch) remove(k rowKey) {
	if _, ok := b.old[k]; ok {
		b.changed[k] = nil
	}
}

func putRows[T any](b *rowBatch, kind, scene, floor string, items map[string]T) {
	for id, item := range items {
		b.put(rowKey{kind, scene, floor, id}, item)
	}
}

func putItem[T any](b *rowBatch, key rowKey, items map[string]T) {
	if item, ok := items[key.id]; ok {
		b.put(key, item)
	} else {
		b.remove(key)
	}
}

func (b *rowBatch) putToken(sc *Scene, id string) {
	key := rowKey{kind: "token", scene: sc.ID, id: id}
	if t, ok := sc.Tokens[id]; ok {
		b.put(key, sc.committedToken(t))
	} else {
		b.remove(key)
	}
}

func (b *rowBatch) header(ss *Session) {
	b.combatRows(ss)
	if m := ss.editing; m != nil {
		if m.assets != nil {
			putRows(b, "asset", "", "", ss.Assets)
		}
		for key, e := range m.rows {
			k := rowKey{kind: "editor", id: key}
			if e == nil {
				b.remove(k)
			} else {
				b.put(k, e)
			}
		}
	}
	h := *ss
	h.Scenes, h.Assets, h.CharacterInstances, h.CharacterSources = nil, nil, nil, nil
	h.Receipts, h.ActionStreams, h.PendingActions, h.DefinitionOperations = nil, nil, nil, nil
	h.RollHistory, h.ActionHistory = nil, nil
	h.Ruleset = RulesetSnapshot{}
	h.Members, h.Keys, h.PlayerInvitations = nil, nil, nil
	h.MemberMedia, h.ItemArtwork, h.EffectArtwork, h.UnknownTOML = nil, nil, nil, nil
	h.Bestiary = bestiaryFolders{}
	h.Brushes = nil
	h.MediaLibrary = CampaignMedia{}
	h.LobbyAppearance = nil
	h.LibraryDirectories = nil
	h.AppearancePacks = nil
	b.put(rowKey{kind: campaignRow}, &h)
}

func (b *rowBatch) instant() time.Time {
	if b.at.IsZero() {
		b.at = time.Now()
	}
	return b.at
}

// Live waits are stored independently from the frequently updated scene
// header. Frozen scenes and portable snapshots have a complete header copy.
type npcWaitRow struct {
	GameMS   int64
	Decision *npcDecisionSave
	Fear     *npcFearSave
}

func (b *rowBatch) npcWait(sc *Scene, id string) {
	k := rowKey{kind: "npcWait", scene: sc.ID, id: id}
	at := b.instant()
	w := npcWaitRow{GameMS: sc.gameMS(at)}
	if !sc.gameAnchor.IsZero() {
		if r := sc.npcPending[id]; r != nil {
			d := r.savedDecision(at)
			w.Decision = &d
		}
		if f := sc.npcActor(id).fear; f != nil && at.Sub(f.start) < f.duration {
			v := f.savedFear(at)
			w.Fear = &v
		}
	}
	if w.Decision == nil && w.Fear == nil {
		b.remove(k)
		return
	}
	b.put(k, w)
}

func (b *rowBatch) sceneHeader(sc *Scene) {
	h := *sc
	h.GameMS = sc.gameMS(b.instant())
	h.Tokens, h.Elements, h.Floors, h.Layers, h.Transitions, h.NPCOrders = nil, nil, nil, nil, nil, nil
	h.NPCBehavior, h.Areas, h.Preparations, h.Maneuver = nil, nil, nil, nil
	h.Initiative = maptools.InitiativeState{}
	b.put(rowKey{kind: sceneRow, scene: sc.ID}, &h)
}

func (b *rowBatch) simulation(sc *Scene) {
	b.put(rowKey{kind: "initiative", scene: sc.ID}, sc.Initiative)
	b.put(rowKey{kind: "preparations", scene: sc.ID}, sc.Preparations)
	b.put(rowKey{kind: "maneuver", scene: sc.ID}, sc.Maneuver)
	b.put(rowKey{kind: "areas", scene: sc.ID}, sc.Areas)
}
func (b *rowBatch) floorHeader(scene string, f board.Floor) {
	if f.Obstacles != nil {
		f.Obstacles = &board.ObstacleGeometry{}
	}
	b.put(rowKey{kind: floorRow, scene: scene, floor: f.ID}, f)
}

func (b *rowBatch) campaign(ss *Session) {
	b.header(ss)
	for id, e := range ss.edits {
		if e.Kind == inkEditKind {
			continue
		}
		k := rowKey{kind: "editor", id: id}
		if _, ok := b.old[k]; ok {
			b.seen[k] = true
		} else {
			b.put(k, e)
		}
	}
	b.put(rowKey{kind: "rules"}, ss.Ruleset)
	if ss.Bestiary.Revision > 0 {
		b.put(rowKey{kind: "bestiary"}, ss.Bestiary)
	}
	b.put(rowKey{kind: "media"}, ss.MediaLibrary)
	if len(ss.LobbyAppearance) != 0 {
		b.put(rowKey{kind: "lobbyAppearance"}, ss.LobbyAppearance)
	}
	b.put(rowKey{kind: "directories"}, ss.LibraryDirectories)
	putRows(b, "member", "", "", ss.Members)
	putRows(b, "key", "", "", ss.Keys)
	putRows(b, "invitation", "", "", ss.PlayerInvitations)
	putRows(b, "asset", "", "", ss.Assets)
	putRows(b, "character", "", "", ss.CharacterInstances)
	putRows(b, "source", "", "", ss.CharacterSources)
	putRows(b, "memberMedia", "", "", ss.MemberMedia)
	putRows(b, "itemArtwork", "", "", ss.ItemArtwork)
	putRows(b, "effectArtwork", "", "", ss.EffectArtwork)
	putRows(b, "toml", "", "", ss.UnknownTOML)
	putRows(b, "appearancePack", "", "", ss.AppearancePacks)
	putRows(b, "brush", "", "", ss.Brushes)
	putRows(b, "receipt", "", "", ss.Receipts)
	putRows(b, "stream", "", "", ss.ActionStreams)
	putRows(b, "progress", "", "", ss.PendingActions)
	putRows(b, "definition", "", "", ss.DefinitionOperations)
	for _, entry := range ss.ActionHistory {
		b.put(actionKey(entry.Revision), entry)
	}
	b.rollOrder(ss)
	for _, event := range ss.RollHistory {
		b.put(rowKey{kind: "roll", id: event.ID}, event)
	}
	for _, sc := range ss.Scenes {
		b.sceneHeader(sc)
		b.simulation(sc)
		for id := range sc.npcPending {
			b.npcWait(sc, id)
		}
		var behavior *npcBehavior
		if src := sc.NPCBehavior; src != nil {
			header := *src
			if src.Actors != nil {
				header.Actors = map[string]npcActor{}
			}
			if src.Zones != nil {
				header.Zones = map[string]npcZone{}
			}
			behavior = &header
			putRows(b, "npcActor", sc.ID, "", src.Actors)
			for id, actor := range src.Actors {
				if actor.fear != nil && sc.npcPending[id] == nil {
					b.npcWait(sc, id)
				}
			}
			putRows(b, "npcZone", sc.ID, "", src.Zones)
		}
		b.put(rowKey{kind: "behavior", scene: sc.ID}, behavior)
		putRows(b, "order", sc.ID, "", sc.NPCOrders)
		putRows(b, "layer", sc.ID, "", sc.Layers)
		putRows(b, "element", sc.ID, "", sc.Elements)
		for id, token := range sc.Tokens {
			b.put(rowKey{kind: "token", scene: sc.ID, id: id}, sc.committedToken(token))
		}
		putRows(b, "transition", sc.ID, "", sc.Transitions)
		for _, f := range sc.Floors {
			b.floorHeader(sc.ID, f)
			if g := f.Obstacles; g != nil {
				putRows(b, "segment", sc.ID, f.ID, g.Segments)
				putRows(b, "node", sc.ID, f.ID, g.Nodes)
			}
		}
	}
}

// Sliding history evicts one row without renumbering all surviving events.
func (b *rowBatch) rollOrder(ss *Session) {
	ids := make([]string, len(ss.RollHistory))
	for i := range ss.RollHistory {
		ids[i] = ss.RollHistory[i].ID
	}
	b.put(rowKey{kind: "rollOrder"}, ids)
}

func actionKey(revision uint64) rowKey {
	return rowKey{kind: "action", id: fmt.Sprintf("%020d", revision)}
}

func (b *rowBatch) global(file campaignFile) {
	b.put(rowKey{kind: "cookie"}, file.Players.CookieKey)
	putRows(b, "account", "", "", file.Players.Accounts)
	putRows(b, "cleanup", "", "", file.PendingAssetRemovals)
}

func readItem[T any](m *map[string]T, id string, data []byte) error {
	var value T
	if err := json.Unmarshal(data, &value); err != nil {
		return err
	}
	if *m == nil {
		*m = make(map[string]T)
	}
	(*m)[id] = value
	return nil
}

func decodeRow(file *campaignFile, cid string, k rowKey, data []byte) error {
	if cid == "" {
		switch k.kind {
		case "cookie":
			return json.Unmarshal(data, &file.Players.CookieKey)
		case "account":
			return readItem(&file.Players.Accounts, k.id, data)
		case "cleanup":
			return readItem(&file.PendingAssetRemovals, k.id, data)
		default:
			return fmt.Errorf("unknown global row %q", k.kind)
		}
	}
	if k.kind == campaignRow {
		ss := new(Session)
		if err := json.Unmarshal(data, ss); err != nil {
			return err
		}
		if ss.ID != cid || file.Sessions[cid] != nil {
			return fmt.Errorf("invalid campaign key")
		}
		ss.Scenes = map[string]*Scene{}
		ss.Assets = map[string]raster.Asset{}
		ss.Keys = map[string]string{}
		ss.Members = map[string]*Member{}
		ss.CharacterInstances = map[string]CharacterInstance{}
		ss.CharacterSources = map[string]CharacterTOMLSource{}
		ss.DefinitionOperations = map[string]DefinitionOperationReceipt{}
		ss.RollHistory = []dice.RollEvent{}
		file.Sessions[cid] = ss
		return nil
	}
	ss := file.Sessions[cid]
	if ss == nil {
		return fmt.Errorf("missing campaign header")
	}
	switch k.kind {
	case "archiveRecord":
		// Inert pre-import history. Never use foreign patches as local Undo.
		return nil
	case "rules":
		return json.Unmarshal(data, &ss.Ruleset)
	case "battle":
		var h combatHistory
		if err := json.Unmarshal(data, &h); err != nil {
			return err
		}
		// Old autonomous encounters could leave the empty header of a
		// completed fight. Check the matching contact after loading the scene.
		empty := h.Scene == "" && len(h.Order) == 0 && h.Bytes == 0 && h.Open == "" && !h.Entrance && h.Deadline.IsZero()
		if len(h.Order) > maxChangeGroups || h.Cursor < 0 || h.Cursor > len(h.Order) || h.Epoch == "" || h.Context == "" || h.Scene != ss.CombatSceneID && !empty || h.Open != "" && !h.Entrance && (h.Cursor == 0 || h.Cursor != len(h.Order) || h.Order[h.Cursor-1] != h.Open) {
			return fmt.Errorf("invalid combat history")
		}
		h.Steps = map[string]*combatStep{}
		ss.battle = &h
		return nil
	case "battleStep":
		var e combatStep
		if err := json.Unmarshal(data, &e); err != nil {
			return err
		}
		if ss.battle == nil || e.RootActionID != k.id || e.CampaignID != cid || e.SceneID != ss.battle.Scene || !slices.Contains(ss.battle.Order, k.id) {
			return fmt.Errorf("invalid combat step")
		}
		ss.battle.Steps[k.id] = &e
		return nil
	case "editor":
		var e editorEntry
		if err := json.Unmarshal(data, &e); err != nil {
			return err
		}
		if e.ID != k.id || e.CampaignID != cid || len(ss.edits) >= maxChangeGroups {
			return fmt.Errorf("invalid editor history")
		}
		if ss.edits == nil {
			ss.edits = editorHistory{}
		}
		e.size = len(data) + 256
		ss.edits[k.id] = &e
		return nil
	case "brush":
		if err := readItem(&ss.Brushes, k.id, data); err != nil {
			return err
		}
		return validateBrush(ss, k.id)
	case "bestiary":
		if err := json.Unmarshal(data, &ss.Bestiary); err != nil {
			return err
		}
		return ss.Bestiary.validate()
	case "media":
		return json.Unmarshal(data, &ss.MediaLibrary)
	case "lobbyAppearance":
		return json.Unmarshal(data, &ss.LobbyAppearance)
	case "directories":
		return json.Unmarshal(data, &ss.LibraryDirectories)
	case "member":
		return readItem(&ss.Members, k.id, data)
	case "key":
		return readItem(&ss.Keys, k.id, data)
	case "invitation":
		return readItem(&ss.PlayerInvitations, k.id, data)
	case "asset":
		return readItem(&ss.Assets, k.id, data)
	case "character":
		return readItem(&ss.CharacterInstances, k.id, data)
	case "source":
		return readItem(&ss.CharacterSources, k.id, data)
	case "memberMedia":
		return readItem(&ss.MemberMedia, k.id, data)
	case "itemArtwork":
		return readItem(&ss.ItemArtwork, k.id, data)
	case "effectArtwork":
		return readItem(&ss.EffectArtwork, k.id, data)
	case "toml":
		return readItem(&ss.UnknownTOML, k.id, data)
	case "appearancePack":
		return readItem(&ss.AppearancePacks, k.id, data)
	case "receipt":
		return readItem(&ss.Receipts, k.id, data)
	case "stream":
		return readItem(&ss.ActionStreams, k.id, data)
	case "progress":
		return readItem(&ss.PendingActions, k.id, data)
	case "definition":
		return readItem(&ss.DefinitionOperations, k.id, data)
	case "action":
		var entry actionJournalEntry
		if err := json.Unmarshal(data, &entry); err != nil {
			return err
		}
		if actionKey(entry.Revision) != k {
			return fmt.Errorf("invalid action revision")
		}
		ss.ActionHistory = append(ss.ActionHistory, entry)
		return nil
	case "roll":
		var event dice.RollEvent
		if err := json.Unmarshal(data, &event); err != nil {
			return err
		}
		if event.ID != k.id {
			return fmt.Errorf("invalid roll key")
		}
		ss.RollHistory = append(ss.RollHistory, event)
		return nil
	case "rollOrder":
		var ids []string
		if err := json.Unmarshal(data, &ids); err != nil {
			return err
		}
		if len(ids) != len(ss.RollHistory) {
			return fmt.Errorf("incomplete roll history")
		}
		byID := make(map[string]dice.RollEvent, len(ids))
		for _, event := range ss.RollHistory {
			byID[event.ID] = event
		}
		for i, id := range ids {
			event, ok := byID[id]
			if !ok {
				return fmt.Errorf("invalid roll order")
			}
			ss.RollHistory[i] = event
			delete(byID, id)
		}
		return nil
	case sceneRow:
		sc := new(Scene)
		if err := json.Unmarshal(data, sc); err != nil {
			return err
		}
		if sc.ID != k.scene || ss.Scenes[k.scene] != nil {
			return fmt.Errorf("invalid scene key")
		}
		sc.Floors = map[string]board.Floor{}
		sc.Layers = map[string]Layer{}
		sc.Elements = map[string]SceneElement{}
		sc.Tokens = map[string]Token{}
		sc.Transitions = map[string]Transition{}
		ss.Scenes[k.scene] = sc
		return nil
	}
	sc := ss.Scenes[k.scene]
	if sc == nil {
		return fmt.Errorf("missing scene header")
	}
	switch k.kind {
	case "behavior":
		return json.Unmarshal(data, &sc.NPCBehavior)
	case "npcWait":
		var w npcWaitRow
		if err := json.Unmarshal(data, &w); err != nil {
			return err
		}
		if w.GameMS < 0 || w.GameMS > sc.GameMS {
			return fmt.Errorf("invalid NPC wait clock")
		}
		elapsed := sc.GameMS - w.GameMS
		if _, saved := sc.SavedDecisions[k.id]; !saved && w.Decision != nil {
			if sc.SavedDecisions == nil {
				sc.SavedDecisions = map[string]npcDecisionSave{}
			}
			d := *w.Decision
			d.RemainingMS = max(0, d.RemainingMS-elapsed)
			sc.SavedDecisions[k.id] = d
		}
		if _, saved := sc.SavedFears[k.id]; !saved && w.Fear != nil && w.Fear.ElapsedMS+elapsed < w.Fear.DurationMS {
			if sc.SavedFears == nil {
				sc.SavedFears = map[string]npcFearSave{}
			}
			f := *w.Fear
			f.ElapsedMS += elapsed
			sc.SavedFears[k.id] = f
		}
		return nil
	case "npcActor", "npcZone":
		if sc.NPCBehavior == nil {
			return fmt.Errorf("missing NPC configuration")
		}
		if k.kind == "npcActor" {
			return readItem(&sc.NPCBehavior.Actors, k.id, data)
		}
		return readItem(&sc.NPCBehavior.Zones, k.id, data)
	case "order":
		return readItem(&sc.NPCOrders, k.id, data)
	case "layer":
		return readItem(&sc.Layers, k.id, data)
	case "element":
		return readItem(&sc.Elements, k.id, data)
	case "token":
		return readItem(&sc.Tokens, k.id, data)
	case "transition":
		return readItem(&sc.Transitions, k.id, data)
	case "initiative":
		return json.Unmarshal(data, &sc.Initiative)
	case "preparations":
		return json.Unmarshal(data, &sc.Preparations)
	case "maneuver":
		return json.Unmarshal(data, &sc.Maneuver)
	case "areas":
		return json.Unmarshal(data, &sc.Areas)
	case floorRow:
		var f board.Floor
		if err := json.Unmarshal(data, &f); err != nil {
			return err
		}
		if f.ID != k.floor {
			return fmt.Errorf("invalid floor key")
		}
		if f.Obstacles != nil {
			f.Obstacles.Nodes = map[string]geom.ScenePoint{}
			f.Obstacles.Segments = map[string]board.ObstacleSegment{}
		}
		sc.Floors[k.floor] = f
		return nil
	case "segment", "node":
		g := sc.Floors[k.floor].Obstacles
		if g == nil {
			return fmt.Errorf("missing obstacle header")
		}
		if k.kind == "segment" {
			return readItem(&g.Segments, k.id, data)
		}
		return readItem(&g.Nodes, k.id, data)
	}
	return fmt.Errorf("unknown row kind %q", k.kind)
}

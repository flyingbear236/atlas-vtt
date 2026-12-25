package server

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	defs "planar/internal/definition"
	geom "planar/internal/geometry"
)

func TestCollectionPlacementLifecycle(t *testing.T) {
	ss, forest, _ := movementFixture(t)
	gm := &Member{ID: "director", Role: "gm"}
	ss.Members[gm.ID] = gm
	castle := newScene("castle", "Castle")
	ss.Scenes[castle.ID] = castle
	spawn := func(scene *Scene, key string, copy bool, count int) func() {
		t.Helper()
		cmd := Command{FloorID: firstFloorID(scene), at: time.Now(), NPCSpawn: &npcSpawnRequest{Center: geom.ScenePoint{X: 2000, Y: 2000}, Count: count, Placements: []collectionPlacement{{Key: key, Copy: copy, Count: count}}}}
		var history editorBefore
		rollback, err := scene.spawnTokenBatch(ss, cmd, &effectClockBatch{ss: ss}, &history)
		if err != nil {
			t.Fatal(err)
		}
		if copy && len(history.linkedCharacters) != 0 || !copy && !history.linkedCharacters[key[2:]] {
			t.Fatal("history incorrectly captured pre-existing characters")
		}
		return rollback
	}
	n := len(ss.CharacterInstances)
	rollback := spawn(forest, "c:runner", true, 512)
	ids := map[string]bool{}
	var a, b Token
	for _, tok := range forest.Tokens {
		if tok.ID == "a" {
			continue
		}
		c := ss.CharacterInstances[tok.CharacterInstanceID]
		if ids[c.ID] || c.CopySource != "runner" || c.Persistent || len(tok.OwnerIDs) != 0 {
			t.Fatal("not an independent temporary character")
		}
		ids[c.ID] = true
		a, b = b, tok
	}
	if len(ids) != 512 {
		t.Fatal(len(ids))
	}
	rollback()
	if len(ss.CharacterInstances) != n || len(forest.Tokens) != 1 {
		t.Fatal("incomplete rollback")
	}
	spawn(forest, "c:runner", true, 2)
	for _, tok := range forest.Tokens {
		if tok.ID != "a" {
			a, b = b, tok
		}
	}
	id := a.CharacterInstanceID
	entries := bestiaryEntries(ss, forest.ID, EffectiveRegistry{})
	modes := make(map[string]string, len(entries))
	for _, entry := range entries {
		modes[entry.ID] = entry.Mode
	}
	// Both default to copies. The explicit link mode is exercised below.
	if modes[id] != "copy" || modes["runner"] != "copy" {
		t.Fatalf("unexpected placement modes: %v", modes)
	}
	folder, persistent := "Герои", true
	cmd := Command{Type: "characterSetPersistent", CharacterID: id, CharacterName: "Ланселот", Persistent: &persistent, Collection: &collectionEdit{Folder: &folder, Mode: "link"}}
	if err := applyCharacterCommand(ss, gm, forest.ID, cmd, newCharacterMutation(ss)); err != nil {
		t.Fatal(err)
	}
	hero := ss.CharacterInstances[id]
	if len(ss.CharacterInstances) != n+2 || !hero.Persistent || hero.CopySource != "runner" || hero.Name != "Ланселот" || ss.Bestiary.Items["c:"+id].Path != folder {
		t.Fatal("saving changed identity or source")
	}
	for _, entry := range bestiaryEntries(ss, forest.ID, EffectiveRegistry{}) {
		if entry.ID == id && entry.Mode != "link" {
			t.Fatalf("saved hero did not honor the explicit link mode: %+v", entry)
		}
	}
	undo := spawn(castle, "c:"+id, false, 2)
	if len(ss.characterReferences[id]) != 3 {
		t.Fatal("links did not reuse character")
	}
	hero.Name = "Шрам"
	ss.CharacterInstances[id] = hero
	for _, tok := range castle.Tokens {
		if ss.CharacterInstances[tok.CharacterInstanceID].Name != "Шрам" {
			t.Fatal("different state")
		}
	}
	undo()
	if ss.CharacterInstances[id].Name != "Шрам" || len(ss.characterReferences[id]) != 1 {
		t.Fatal("undo removed linked character")
	}
	remove := func(sc *Scene, tok Token) bool {
		delete(sc.Tokens, tok.ID)
		updateCharacterReference(ss, sc.ID, tok, true, Token{}, false)
		_, deleted := gcCharacterIfUnreferenced(ss, tok.CharacterInstanceID)
		return deleted
	}
	if remove(forest, a) {
		t.Fatal("saved hero collected")
	}
	req := &npcSpawnRequest{Count: 1, Placements: []collectionPlacement{{Key: "c:" + b.CharacterInstanceID, Count: 1}}}
	if _, err := ss.collectionTokens(req, EffectiveRegistry{}); err == nil || err.Error() != saveCharacterBeforeRepeating {
		t.Fatalf("temporary repeat placement should be rejected, got %v", err)
	}
	if len(ss.characterReferences[b.CharacterInstanceID]) != 1 || !remove(forest, b) {
		t.Fatal("temporary character should be collected with its only token")
	}
}

func TestCollectionBlockPropagationAndRestore(t *testing.T) {
	r := bestiaryStage1Registry(t, bestiaryStage1Rules)
	p := r.Presets["skeleton"]
	src := NewCharacterInstance("hero", &p)
	src.Persistent = true
	ss := &Session{CharacterInstances: map[string]CharacterInstance{src.ID: src}}
	batch, err := ss.collectionTokens(&npcSpawnRequest{Count: 2, Placements: []collectionPlacement{{Key: "c:hero", Copy: true, Count: 2}}}, r)
	if err != nil {
		t.Fatal(err)
	}
	a, b := batch[0].character, batch[1].character
	ss.CharacterInstances[a.ID] = a
	ss.CharacterInstances[b.ID] = b
	a = WithResourceCurrent(a, "ammo", defs.IntegerStatValue(3))
	if len(b.ResourceCurrent) != 0 || len(src.ResourceCurrent) != 0 {
		t.Fatal("damage leaked to source or sibling")
	}
	if collectionDiff(ss.CharacterInstances[a.ID], a) != 0 {
		t.Fatal("damage detached configuration")
	}
	ss.CharacterInstances[a.ID] = a
	edit := func(c CharacterInstance, propagate bool) {
		t.Helper()
		m := newCharacterMutation(ss)
		m.setInstance(c)
		if err := m.syncCollection(c.ID, propagate); err != nil {
			t.Fatal(err)
		}
	}
	a = ownCharacterInventory(a, r)
	a.Inventory = nil
	edit(a, false)
	src = ownCharacterInventory(src, r)
	src.Inventory[0].Equipped = false
	src = ownCharacterEffects(src, r)
	src.EffectIDs = nil
	src.PortraitPath = "media/new.png"
	edit(src, true)
	a, b = ss.CharacterInstances[a.ID], ss.CharacterInstances[b.ID]
	if a.LocalBlocks != inventoryBlock || len(a.Inventory) != 0 || len(b.Inventory) != 1 || b.Inventory[0].Equipped || a.PortraitPath != src.PortraitPath || a.InheritEffects || a.ResourceCurrent["ammo"].Integer() != 3 {
		t.Fatalf("invalid propagation: %+v %+v", a, b)
	}
	a, err = restoreCollectionBlocks(ss, a, r, "inventory,images")
	if err != nil || len(a.Inventory) != 1 || a.LocalBlocks != 0 || a.ResourceCurrent["ammo"].Integer() != 3 {
		t.Fatalf("invalid restore: %v %+v", err, a)
	}
}

func TestCollectionPresetLinkAndMixedFolders(t *testing.T) {
	r := bestiaryStage1Registry(t, bestiaryStage1Rules)
	c := NewCharacterInstance("saved", nil)
	c.Persistent = true
	ss := &Session{CharacterInstances: map[string]CharacterInstance{c.ID: c}}
	batch, err := ss.collectionTokens(&npcSpawnRequest{Count: 3, Placements: []collectionPlacement{{Key: "p:skeleton", Count: 2}, {Key: "p:skeleton", Copy: true, Count: 1}}}, r)
	if err != nil {
		t.Fatal(err)
	}
	root := batch[0].character
	if !root.Persistent || !root.CollectionRoot || root.ID != batch[1].character.ID || batch[2].character.CopySource != root.ID {
		t.Fatal("preset link created duplicates")
	}
	ss.CharacterInstances[root.ID] = root
	if len(bestiaryEntries(ss, "", r)) != 2 {
		t.Fatal("duplicate collection item")
	}
	ss.Bestiary, err = ss.changeBestiary(bestiaryOperation{Tab: "collection", Operation: "create", Target: "Mixed"}, r)
	if err != nil {
		t.Fatal(err)
	}
	ss.Bestiary, err = ss.changeBestiary(bestiaryOperation{Tab: "collection", Operation: "move", Target: "Mixed", IDs: []string{"c:saved", "p:skeleton"}}, r)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range bestiaryEntries(ss, "", r) {
		if e.Folder != "Mixed" {
			t.Fatalf("not moved: %+v", e)
		}
	}
}

func TestCollectionPreviewMatchesNestedOverrides(t *testing.T) {
	src := CharacterInstance{ID: "a", Persistent: true}
	ss := &Session{CharacterInstances: map[string]CharacterInstance{
		"a": src,
		"b": {ID: "b", CopySource: "a", LocalBlocks: inventoryBlock},
		"c": {ID: "c", CopySource: "b"},
		"d": {ID: "d", CopySource: "a", LocalBlocks: mechanicsBlock},
		"e": {ID: "e", CopySource: "other"},
	}}
	for bits, want := range map[uint8]collectionImpact{inventoryBlock: {1, 2}, mechanicsBlock: {2, 1}, imagesBlock: {3, 0}} {
		got, err := ss.walkCollection(src, bits, nil)
		if err != nil || got != want {
			t.Fatalf("mask %d: %+v %v", bits, got, err)
		}
	}
}

func TestCollectionDeleteOnlyOneFolderLevel(t *testing.T) {
	ss := &Session{Bestiary: bestiaryFolders{
		Dirs:  map[string]bool{"p:A/B": true, "c:A/B/C": true, "c:A/B/Empty": true},
		Items: map[string]bestiaryPlacement{"c:hero": {"A/B/C"}, "p:enemy": {"A/B"}},
	}}
	next, err := ss.changeBestiary(bestiaryOperation{Tab: "collection", Operation: "delete", Path: "A/B"}, EffectiveRegistry{})
	if err != nil || next.Items["c:hero"].Path != "A/C" || next.Items["p:enemy"].Path != "A" || !next.Dirs["p:A/Empty"] {
		t.Fatalf("nested folder lost: %+v %v", next, err)
	}
}

func TestCollectionLargeFrameAssembly(t *testing.T) {
	var ops []collectionPlacement
	for i := range 512 {
		ops = append(ops, collectionPlacement{Key: fmt.Sprintf("c:%032d", i), Copy: i%2 == 0, Count: 1})
	}
	cmd := Command{Type: "npcSpawn", Seq: 7, SceneID: "forest", NPCSpawn: &npcSpawnRequest{Count: 512, Placements: ops}}
	data, err := json.Marshal(cmd)
	if err != nil || len(data) <= maxWebSocketMessageBytes {
		t.Fatalf("expected a multi-frame command: %v", err)
	}
	var assembly editorAssembly
	const chunk = 7500
	count := (len(data) + chunk - 1) / chunk
	for part := range count {
		msg := Command{Type: "editorChunk", EditorChunk: &editorChunk{ID: "tab/7", Part: part, Count: count, Data: data[part*chunk : min(len(data), (part+1)*chunk)]}}
		complete, err := assembly.accept(&msg, time.Now())
		if err != nil || complete != (part == count-1) {
			t.Fatalf("part %d: %v", part, err)
		}
		if complete && (!msg.assembled || msg.Type != "npcSpawn" || len(msg.NPCSpawn.Placements) != 512 || msg.NPCSpawn.Placements[511] != ops[511]) {
			t.Fatal("lost placement data")
		}
	}
}

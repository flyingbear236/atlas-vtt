package server

import (
	"bytes"
	"encoding/json"
	"slices"
	"testing"
	"time"

	geom "planar/internal/geometry"
)

func TestNPCGroupEdits(t *testing.T) {
	_, ss, sc, tok := npcTestScene(t)
	ids := []string{tok.ID}
	edit := func(e npcEdit) {
		t.Helper()
		next, _, err := sc.editNPCs(ss, &e)
		if err != nil {
			t.Fatal(err)
		}
		sc.NPCBehavior = next
	}
	edit(npcEdit{Operation: "settings", IDs: ids, Settings: json.RawMessage(`{"group":"Первый"}`)})
	edit(npcEdit{Operation: "createGroup", Name: "Пустая"})
	edit(npcEdit{Operation: "createGroup", Name: "Второй", IDs: ids})
	z := npcTestZone("visit", tok.FloorID, 15)
	z.Groups = []string{"Пустая", "Второй"}
	edit(npcEdit{Operation: "zone", Zone: &z})
	old := sc.NPCBehavior
	edit(npcEdit{Operation: "renameGroup", Group: "Второй", Name: "Стража"})
	if old.Zones["visit"].Groups[1] != "Второй" || old.Actors[tok.ID].Settings.Groups[1] != "Второй" {
		t.Fatal("mutated rollback state")
	}
	a := sc.npcActor(tok.ID)
	if !slices.Equal(a.Settings.Groups, []string{"Первый", "Стража"}) || len(sc.npcChoices(tok, a.Settings, nil)) != 1 || sc.NPCBehavior.Zones["visit"].Groups[1] != "Стража" {
		t.Fatal("rename or any-of match failed")
	}
	edit(npcEdit{Operation: "settings", IDs: ids, Settings: json.RawMessage("{}"), RemoveGroups: []string{"Стража"}})
	a = sc.npcActor(tok.ID)
	if !slices.Equal(a.Settings.Groups, []string{"Первый"}) || len(sc.npcChoices(tok, a.Settings, nil)) != 0 {
		t.Fatal("lost unrelated group or ignored restriction")
	}
	a.Enabled, a.Manual, a.ResumeAt = true, true, time.Now().Add(time.Minute).UnixMilli()
	sc.NPCBehavior.Actors[tok.ID] = a
	for _, pause := range []bool{true, false} {
		edit(npcEdit{Operation: "pauseScene", Value: pause})
		got := sc.npcActor(tok.ID)
		if !got.Enabled || !got.Manual || got.ResumeAt != a.ResumeAt {
			t.Fatal("scene toggle cleared takeover")
		}
	}
	edit(npcEdit{Operation: "configure", SpeedScale: 1.2, Value: true, Temporary: &npcTemporarySettings{2, 0, 10, 20}})
	data, err := json.Marshal(sc.NPCBehavior)
	if err != nil {
		t.Fatal(err)
	}
	var saved npcBehavior
	if json.Unmarshal(data, &saved) != nil || saved.validate() != nil || !slices.Contains(saved.Groups, "Пустая") || saved.Temporary.Count != 2 {
		t.Fatal("group or settings failed round trip")
	}
}
func TestNPCPaintedAreas(t *testing.T) {
	_, ss, sc, npc := npcTestScene(t)
	box := SceneRegion{Left: 100, Top: 100, Right: 3100, Bottom: 3100}
	mask := npcMask(bytes.Repeat([]byte{255}, 2048))
	for y := range 128 {
		mask[y*16+8] = 0
	}
	z := npcTestZone("park", npc.FloorID, 0)
	z.Bounds, z.Mask = box, mask
	if mask.fits(box, geom.ScenePoint{X: 1599, Y: 400}, 10) {
		t.Fatal("token overlaps erased area")
	}
	if !validNPCZone(z) || z.allows(geom.ScenePoint{X: 400, Y: 400}, geom.ScenePoint{X: 2300, Y: 400}) || !z.allows(geom.ScenePoint{X: 400, Y: 400}, geom.ScenePoint{X: 400, Y: 2300}) {
		t.Fatal("erased area was crossed or valid leg blocked")
	}
	c := Command{FloorID: npc.FloorID, at: time.Now(), NPCSpawn: &npcSpawnRequest{Bounds: box, Mask: mask, Count: 5, Groups: []string{"A", "B"}}}
	undo, err := sc.spawnNPCs(ss, c, &effectClockBatch{ss: ss})
	if err != nil {
		t.Fatal(err)
	}
	counts := map[string]int{}
	for id, a := range sc.NPCBehavior.Actors {
		if a.Enabled || !mask.fits(box, auraPoint(sc.Tokens[id]), sc.Tokens[id].Size/2) {
			t.Fatal("spawn outside area or enabled")
		}
		counts[a.Settings.Groups[0]]++
	}
	if counts["A"] != 3 || counts["B"] != 2 {
		t.Fatal(counts)
	}
	undo()
	c.NPCSpawn.Mask = mask[:64]
	if _, err := sc.spawnNPCs(ss, c, &effectClockBatch{ss: ss}); err == nil || len(sc.Tokens) != 1 {
		t.Fatal("accepted truncated mask")
	}
}

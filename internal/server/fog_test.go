package server

import (
	"os"
	"testing"
	"time"
)

func TestFogObservationsRespectDoorAndViewer(t *testing.T) {
	ss, m, scene := spatialFixture(t)
	m.GM, m.Role = false, "player"
	scene.Published = true
	scene.ObstacleSettings.FieldOfView = true
	scene.ObstacleSettings.FogOfWar = true
	scene.Fog = &fogGrid{ID: id(), Step: 1}
	installVisionBarriers(scene, false)
	floor := firstFloorID(scene)
	p := &peer{member: m, session: ss.ID, sceneID: scene.ID, activeTokenID: "a", floorID: floor, region: &SceneRegion{Left: -80, Top: -80, Right: 80, Bottom: 80}}
	s := &Server{}
	v := visionForPeer(ss, scene, p, floor)
	s.observeFog(scene, p, v, true)
	if len(s.fog.pending) != 1 {
		t.Fatal("missing initial observation")
	}
	sheet := fogSheet{}
	if added, changed, limited := sheet.reveal(s.fog.pending[0], 0, 1); added != 0 || changed || !limited || len(sheet) != 0 {
		t.Fatal("allocated beyond quota")
	}
	seen := func(x, y int) bool {
		block := sheet[fogCoord{x >> 6, y >> 6}]
		return block != nil && block.rows[y&63]&(1<<(x&63)) != 0
	}
	sheet.reveal(s.fog.pending[0], fogFloorLimit, 1)
	if !seen(-1, -1) || !seen(10, 0) || seen(40, 0) {
		t.Fatal("invalid visibility near origin or closed door")
	}
	if _, changed, _ := sheet.reveal(s.fog.pending[0], fogFloorLimit, 2); changed {
		t.Fatal("repeated view dirtied exploration")
	}
	s.fog.pending = nil
	s.observeFog(scene, p, v, true)
	if len(s.fog.pending) != 0 {
		t.Fatal("panning recalculated the same eye")
	}
	installVisionBarriers(scene, true)
	s.observeFog(scene, p, visionForPeer(ss, scene, p, floor), false)
	if len(s.fog.pending) != 1 {
		t.Fatal("missing door observation")
	}
	sheet.reveal(s.fog.pending[0], fogFloorLimit, 3)
	if !seen(40, 0) {
		t.Fatal("open passage not recorded")
	}
	s.fog.pending = nil
	scene.ObstacleSettings.FogOfWar = false
	s.observeFog(scene, p, v, true)
	if p.fog != nil || len(s.fog.pending) != 0 {
		t.Fatal("disabled fog still tracking")
	}
}

func TestFogPersistenceAndReset(t *testing.T) {
	grid := fogGrid{id(), 2}
	a := fogAudience{grid, "alice", "lower", false}
	preview := fogAudience{grid, "temporary", "lower", true}
	manifest := map[string]fogManifest{grid.ID: {grid, "campaign", map[string]bool{"lower": true}}}
	dir := t.TempDir()
	store := func() *fogStore {
		fs := &fogStore{dir: dir, loaded: map[string]*fogData{}, version: 1}
		if err := fs.reconcile(manifest); err != nil {
			t.Fatal(err)
		}
		return fs
	}
	fs := store()
	d, err := fs.load(grid.ID, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	b := &fogBlock{}
	b.rows[63] = 1 << 63
	full := &fogBlock{}
	for i := range full.rows {
		full.rows[i] = ^uint64(0)
	}
	d.sheets[a] = fogSheet{{-1, 2}: b, {1, 2}: full}
	d.sheets[preview] = fogSheet{{1, 2}: b}
	d.count = 2
	if err := fs.write(grid.ID, d); err != nil {
		t.Fatal(err)
	}
	fs = store()
	if fs.usage["campaign"] != 2 {
		t.Fatal("cold quota")
	}
	loaded, err := fs.load(grid.ID, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.sheets) != 1 || loaded.sheets[a][fogCoord{-1, 2}].rows != b.rows || loaded.sheets[a][fogCoord{1, 2}].rows != full.rows {
		t.Fatal("corrupt tile or preview persisted")
	}
	if err := fs.reconcile(map[string]fogManifest{}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(fs.path(grid.ID)); !os.IsNotExist(err) || fs.resident != 0 {
		t.Fatal("reset retained data")
	}
}

func TestFogDeliveryIsBoundedAndIsolated(t *testing.T) {
	a := fogAudience{fogGrid{id(), 1}, "player", "ground", false}
	sub := &fogSubscription{audience: a, sent: map[string]map[fogCoord]uint64{}}
	region := SceneRegion{Left: 0, Top: 0, Right: 1200, Bottom: 64}
	p := &peer{fog: sub, member: &Member{}, out: make(chan any, 8), region: &region}
	s := &Server{peers: map[*peer]bool{p: true}}
	r := fogRecipient{p, sub, region}
	sheet := fogSheet{}
	for i := 0; i < 20; i++ {
		sheet[fogCoord{i, 0}] = &fogBlock{version: 1}
	}
	d := &fogData{sheets: map[fogAudience]fogSheet{a: sheet}}
	if !s.sendFog(r, d, a.floor) || len((<-p.out).(map[string]any)["tiles"].([]fogTile)) != 16 {
		t.Fatal("first batch")
	}
	if s.sendFog(r, d, a.floor) || len((<-p.out).(map[string]any)["tiles"].([]fogTile)) != 3 {
		t.Fatal("wrong region")
	}
	s.sendFog(r, d, a.floor)
	if len(p.out) != 0 {
		t.Fatal("unchanged tiles repeated")
	}
	sheet[fogCoord{}].version++
	for range 4 {
		p.out <- "busy"
	}
	if !s.sendFog(r, d, a.floor) || len(p.out) != 4 {
		t.Fatal("fog competed with queued game messages")
	}
	for range 4 {
		<-p.out
	}
	if s.sendFog(r, d, a.floor) || len(p.out) != 1 {
		t.Fatal("deferred tile was not retried")
	}
	<-p.out
	sheet[fogCoord{}].version++
	p.fog = nil
	s.sendFog(r, d, a.floor)
	if len(p.out) != 0 {
		t.Fatal("stale subscription")
	}
}

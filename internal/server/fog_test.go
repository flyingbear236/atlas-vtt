package server

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"os"
	"testing"
	"time"

	geom "planar/internal/geometry"
)

func TestHybridFogDetailValidation(t *testing.T) {
	base := make([]byte, 512)
	detail := []byte{1, 0, 0x10, 0x80, 0, 0x0a, 1, 0x20, 3, 3, 0, 0, 0, 0, 0, 0}
	if err := validateFogDetail(detail, base); err != nil {
		t.Fatal(err)
	}
	if index, cell, size := readFogCell(detail[1:]); index != 0 || cell.chord != 128|640<<10 || size != 5 {
		t.Fatal("wrong vector record")
	}
	for _, invalid := range [][]byte{
		{2, 0, 0x10, 0x80, 0, 0x0a},
		{1, 0, 0x10, 0x80, 0},
		{1, 0, 0x10, 0, 0, 0},
		{1, 0, 0x20, 255, 255, 255, 255, 255, 255, 255, 255},
		{1, 0, 0x10, 0x80, 0, 0x0a, 0, 0x10, 0x80, 0, 0x0a},
	} {
		if validateFogDetail(invalid, base) == nil {
			t.Fatalf("accepted malformed detail %x", invalid)
		}
	}
	if validateFogDetail(detail, nil) == nil {
		t.Fatal("omitted base treated a partial tile as full")
	}
	base[0] = 1
	if validateFogDetail(detail, base) == nil {
		t.Fatal("accepted detail for a full cell")
	}
}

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
	if result := sheet.reveal(s.fog.pending[0], fogRevealBudget{}, 1); result.added != 0 || result.changed || !result.limited || len(sheet) != 0 {
		t.Fatal("allocated beyond quota")
	}
	seen := func(x, y int) bool {
		block := sheet[fogCoord{x >> 6, y >> 6}]
		return block != nil && block.rows[y&63]&(1<<(x&63)) != 0
	}
	budget := fogRevealBudget{fogFloorLimit, fogFloorDetailLimit}
	sheet.reveal(s.fog.pending[0], budget, 1)
	if !seen(-1, -1) || !seen(10, 0) || seen(40, 0) {
		t.Fatal("invalid visibility near origin or closed door")
	}
	if result := sheet.reveal(s.fog.pending[0], budget, 2); result.changed {
		t.Fatal("repeated view dirtied exploration")
	}
	s.fog.pending = nil
	s.observeFog(scene, p, v, true)
	if len(s.fog.pending) != 0 {
		t.Fatal("panning recalculated the same eye")
	}
	renderFloor := scene.Floors[floor]
	renderFloor.RenderBounds = &geom.Polygon{Outer: testFogRectangle(-50, -50, 50, 50)}
	scene.Floors[floor] = renderFloor
	s.observeFog(scene, p, v, false)
	if len(s.fog.pending) != 1 || s.fog.pending[0].bounds.RenderBounds != renderFloor.RenderBounds {
		t.Fatal("render bounds edit did not refresh a stationary observer")
	}
	s.fog.pending = nil
	installVisionBarriers(scene, true)
	s.observeFog(scene, p, visionForPeer(ss, scene, p, floor), false)
	if len(s.fog.pending) != 1 {
		t.Fatal("missing door observation")
	}
	sheet.reveal(s.fog.pending[0], budget, 3)
	if !seen(40, 0) {
		t.Fatal("open passage not recorded")
	}
	installVisionBarriers(scene, false)
	s.fog.pending = nil
	s.observeFog(scene, p, visionForPeer(ss, scene, p, floor), false)
	sheet.reveal(s.fog.pending[0], budget, 4)
	if !seen(40, 0) {
		t.Fatal("closing the door removed earlier exploration")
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

func TestHybridFogStorageAndDeliveryBudget(t *testing.T) {
	grid := fogGrid{id(), 2}
	a := fogAudience{grid, "alice", "ground", false}
	manifest := map[string]fogManifest{grid.ID: {grid, "campaign", map[string]bool{a.floor: true}}}
	dir := t.TempDir()
	store := func() *fogStore {
		fs := &fogStore{dir: dir, loaded: map[string]*fogData{}, version: 1}
		if err := fs.reconcile(manifest); err != nil {
			t.Fatal(err)
		}
		return fs
	}
	detail := make([]byte, 1, fogTileDetailLimit)
	detail[0] = fogDetailVersion
	for index := 0; len(detail)+10 <= fogTileDetailLimit; index++ {
		detail = binary.LittleEndian.AppendUint16(detail, uint16(index)|fogDetailMask<<12)
		detail = binary.LittleEndian.AppendUint64(detail, 1)
	}
	fog := store()
	sheet := fogSheet{
		{0, 0}:  &fogBlock{detail: detail, version: 1},
		{1, 0}:  &fogBlock{detail: detail, version: 1},
		{-1, 0}: &fogBlock{version: 1},
	}
	if err := fog.write(grid.ID, &fogData{sheets: map[fogAudience]fogSheet{a: sheet}, count: 3, detailBytes: 2 * len(detail)}); err != nil {
		t.Fatal(err)
	}
	fog = store()
	if fog.detailUsage["campaign"] != 2*len(detail) || fog.residentDetail != 0 {
		t.Fatal("cold detail quota")
	}
	data, err := fog.load(grid.ID, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	loaded := data.sheets[a]
	if !bytes.Equal(loaded[fogCoord{0, 0}].detail, detail) || fog.residentDetail != 2*len(detail) {
		t.Fatal("detail lost on reload")
	}
	sub := &fogSubscription{audience: a, sent: make(map[string]map[fogCoord]uint64)}
	region := SceneRegion{Left: -128, Top: 0, Right: 256, Bottom: 128}
	p := &peer{fog: sub, member: &Member{}, out: make(chan any, 8), region: &region}
	s := &Server{peers: map[*peer]bool{p: true}}
	r := fogRecipient{p, sub, region}
	for i := 0; i < 3; i++ {
		if more := s.sendFog(r, data, a.floor); more != (i < 2) || len(p.out) != 1 {
			t.Fatal("wrong number of batches")
		}
		message := (<-p.out).(map[string]any)
		if wire, err := json.Marshal(message); err != nil || len(wire) > fogPacketLimit {
			t.Fatalf("invalid packet size %d: %v", len(wire), err)
		}
		for _, tile := range message["tiles"].([]fogTile) {
			if len(tile.Detail) > 0 && len(tile.Bits) != 512 {
				t.Fatal("partial tile lost its base")
			}
		}
		if i == 0 {
			// A new version of the first large tile must wait its turn.
			loaded[fogCoord{0, 0}].version++
		} else if message["tiles"].([]fogTile)[0].X != 2-i {
			t.Fatal("new data overtook an unsent tile")
		}
	}
	if err := fog.reconcile(map[string]fogManifest{}); err != nil || fog.residentDetail != 0 {
		t.Fatalf("reset retained hybrid data: %v", err)
	}
}

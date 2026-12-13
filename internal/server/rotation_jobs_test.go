package server

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"planar/internal/raster"
)

type rotationFixture struct {
	server  *Server
	session *Session
	scene   *Scene
	member  *Member
	peer    *peer
	element SceneElement
	source  raster.Asset
}

func newRotationFixture(t *testing.T, transform raster.Transform) rotationFixture {
	t.Helper()
	s := testServer(t, t.TempDir())
	member := &Member{ID: "gm", Name: "GM", Role: "gm", Secret: "secret"}
	scene := newScene("scene", "Rotation")
	scene.Published = true
	floorID := firstFloorID(scene)
	layerID := firstLayerID(scene, floorID)
	source := raster.Asset{ID: "source", SourceID: "source-bytes", RepresentationVersion: raster.RepresentationVersion, Filename: "source.png", MimeType: "image/png", Width: 120, Height: 60, Kind: raster.AssetKindScene, RenderMode: raster.RenderModeBitmap, RetentionPolicy: raster.AssetReclaimable}
	element := SceneElement{ID: "element", FloorID: floorID, LayerID: layerID, AssetID: source.ID, Name: "Map", Transform: transform, ZOrder: 7, Visible: true, Opacity: .65}
	scene.Elements[element.ID] = element
	scene.rebuildRuntime()
	session := &Session{ID: "campaign", Name: "Campaign", Invite: "invite", Members: map[string]*Member{member.ID: member}, Assets: map[string]raster.Asset{source.ID: source}, Keys: map[string]string{member.Secret: member.ID}, Receipts: map[string]Receipt{}, CampaignRevision: 1, Scenes: map[string]*Scene{scene.ID: scene}}
	s.sessions[session.ID] = session
	s.dirty = true
	if err := s.saveLocked(); err != nil {
		t.Fatal(err)
	}
	p := &peer{member: member, session: session.ID, sceneID: scene.ID, out: make(chan any, 128)}
	return rotationFixture{s, session, scene, member, p, element, source}
}

func fakeRotationAsset(t *testing.T, root string, source raster.Asset, recipe raster.RotationRecipe, recipeHash string) (raster.Asset, error) {
	t.Helper()
	asset := raster.Asset{
		ID: raster.RepresentationID("derived:"+recipeHash, raster.AssetKindScene, raster.RepresentationVersion, raster.RenderModeBitmap), SourceID: "derived:" + recipeHash,
		RepresentationVersion: raster.RepresentationVersion, Filename: "derived.png", MimeType: "image/png", Width: recipe.Plan.OutputWidth, Height: recipe.Plan.OutputHeight,
		Kind: raster.AssetKindScene, RenderMode: raster.RenderModeBitmap, RetentionPolicy: raster.AssetReclaimable,
		Provenance: &raster.AssetProvenance{Operation: "fixRotation", SourceAssetID: source.ID, RecipeHash: recipeHash, RecipeVersion: recipe.Version, Transform: recipe.Transform, PixelDensity: recipe.Plan.PixelDensity},
	}
	dir := filepath.Join(root, "assets", asset.ID)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return raster.Asset{}, err
	}
	data, err := json.Marshal(asset)
	if err == nil {
		err = os.WriteFile(filepath.Join(dir, "meta.json"), data, 0600)
	}
	return asset, err
}

func receiveRotationAck(t *testing.T, p *peer) map[string]any {
	t.Helper()
	timer := time.NewTimer(3 * time.Second)
	defer timer.Stop()
	for {
		select {
		case raw := <-p.out:
			message, ok := raw.(map[string]any)
			if ok && message["type"] == "ack" {
				return message
			}
		case <-timer.C:
			t.Fatal("rotation ack timeout")
		}
	}
}

func runRotationCommand(t *testing.T, fixture rotationFixture, p *peer, command Command) {
	t.Helper()
	fixture.server.mu.Lock()
	fixture.server.rotationCommand(fixture.session, p, command)
	fixture.server.mu.Unlock()
}

func TestRotationReliableCommitRestartAndRetry(t *testing.T) {
	fixture := newRotationFixture(t, raster.Transform{X: -100, Y: -20, Width: 240, Height: 60, Rotation: 90})
	originalPreparer := raster.FixedRotationPreparer
	raster.FixedRotationPreparer = func(ctx context.Context, root string, source raster.Asset, recipe raster.RotationRecipe, hash string) (raster.Asset, error) {
		return fakeRotationAsset(t, root, source, recipe, hash)
	}
	defer func() { raster.FixedRotationPreparer = originalPreparer }()
	command := Command{Type: "elementFixRotation", Client: "editor", Seq: 1, SceneID: fixture.scene.ID, Element: SceneElement{ID: fixture.element.ID}}
	beforeRevision := fixture.scene.Revision
	runRotationCommand(t, fixture, fixture.peer, command)
	ack := receiveRotationAck(t, fixture.peer)
	if issue, _ := ack["error"].(string); issue != "" {
		t.Fatal(issue)
	}
	got := fixture.scene.Elements[fixture.element.ID]
	if got.Transform.Rotation != 0 || got.AssetID == fixture.source.ID || got.Name != fixture.element.Name || got.Opacity != fixture.element.Opacity || got.ZOrder != fixture.element.ZOrder || got.FloorID != fixture.element.FloorID || got.LayerID != fixture.element.LayerID {
		t.Fatalf("rotation commit damaged element state: %#v", got)
	}
	if fixture.scene.Revision != beforeRevision+1 || fixture.session.Receipts["gm:editor"].Seq != 1 {
		t.Fatalf("revision/receipt not committed: revision=%d receipt=%#v", fixture.scene.Revision, fixture.session.Receipts["gm:editor"])
	}
	derived := fixture.session.Assets[got.AssetID]
	if derived.Provenance == nil || derived.Provenance.SourceAssetID != fixture.source.ID || fixture.session.Assets[fixture.source.ID].ID == "" {
		t.Fatalf("derived provenance/source retention missing: %#v", derived)
	}
	writes := fixture.server.writes
	runRotationCommand(t, fixture, fixture.peer, command)
	if duplicate := receiveRotationAck(t, fixture.peer); duplicate["error"] != "" || fixture.server.writes != writes {
		t.Fatalf("completed command was not deduplicated: %#v writes=%d/%d", duplicate, fixture.server.writes, writes)
	}

	restarted := testServer(t, fixture.server.root)
	restartedSession := restarted.sessions[fixture.session.ID]
	restartedScene := restartedSession.Scenes[fixture.scene.ID]
	restartedPeer := &peer{member: restartedSession.Members[fixture.member.ID], session: restartedSession.ID, sceneID: restartedScene.ID, out: make(chan any, 128)}
	restarted.mu.Lock()
	restarted.rotationCommand(restartedSession, restartedPeer, command)
	restarted.mu.Unlock()
	if retry := receiveRotationAck(t, restartedPeer); retry["error"] != "" {
		t.Fatalf("restart forgot receipt: %#v", retry)
	}
	name := "Renamed after restart"
	restarted.mu.Lock()
	restarted.contentCommand(restartedSession, restartedPeer, Command{Type: "elementUpdate", Client: "editor", Seq: 2, SceneID: restartedScene.ID, Element: SceneElement{ID: got.ID}, ElementProperties: ElementProperties{Name: &name}})
	restarted.mu.Unlock()
	if next := receiveRotationAck(t, restartedPeer); next["error"] != "" || restartedScene.Elements[got.ID].Name != name {
		t.Fatalf("next reliable seq rejected after restart: %#v", next)
	}
}

func TestRotationJobRevalidatesRelevantStateAndAllowsUnrelatedEdit(t *testing.T) {
	for _, test := range []struct {
		name       string
		mutate     func(*rotationFixture)
		wantCommit bool
	}{
		{"rename", func(f *rotationFixture) {
			e := f.scene.Elements[f.element.ID]
			e.Name = "Concurrent rename"
			f.scene.Elements[e.ID] = e
			f.scene.Revision++
		}, true},
		{"transform", func(f *rotationFixture) {
			e := f.scene.Elements[f.element.ID]
			e.Transform.X++
			f.scene.Elements[e.ID] = e
			f.scene.Revision++
		}, false},
		{"delete", func(f *rotationFixture) { delete(f.scene.Elements, f.element.ID); f.scene.Revision++ }, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			fixture := newRotationFixture(t, raster.Transform{X: 10, Y: 20, Width: 120, Height: 60, Rotation: 37})
			started, release := make(chan struct{}), make(chan struct{})
			originalPreparer := raster.FixedRotationPreparer
			raster.FixedRotationPreparer = func(ctx context.Context, root string, source raster.Asset, recipe raster.RotationRecipe, hash string) (raster.Asset, error) {
				close(started)
				select {
				case <-release:
					return fakeRotationAsset(t, root, source, recipe, hash)
				case <-ctx.Done():
					return raster.Asset{}, ctx.Err()
				}
			}
			defer func() { raster.FixedRotationPreparer = originalPreparer }()
			command := Command{Type: "elementFixRotation", Client: "race", Seq: 1, SceneID: fixture.scene.ID, Element: SceneElement{ID: fixture.element.ID}}
			runRotationCommand(t, fixture, fixture.peer, command)
			<-started
			fixture.server.mu.Lock()
			test.mutate(&fixture)
			fixture.server.mu.Unlock()
			close(release)
			ack := receiveRotationAck(t, fixture.peer)
			issue, _ := ack["error"].(string)
			if test.wantCommit && issue != "" {
				t.Fatalf("unrelated edit invalidated job: %s", issue)
			}
			if !test.wantCommit && issue == "" {
				t.Fatal("stale job committed")
			}
			if !test.wantCommit {
				tracked := false
				for assetID, asset := range fixture.session.Assets {
					if assetID != fixture.source.ID && asset.Provenance != nil && asset.OrphanSince != nil {
						tracked = true
					}
				}
				if !tracked {
					t.Fatal("unused completed result was not tracked as reclaimable")
				}
			}
			if test.name == "rename" {
				got := fixture.scene.Elements[fixture.element.ID]
				if got.Name != "Concurrent rename" || got.Transform.Rotation != 0 {
					t.Fatalf("concurrent rename lost: %#v", got)
				}
			}
		})
	}
}

func TestRotationPendingDuplicateAndGracefulShutdown(t *testing.T) {
	fixture := newRotationFixture(t, raster.Transform{Width: 120, Height: 60, Rotation: 15})
	started := make(chan struct{})
	originalPreparer := raster.FixedRotationPreparer
	raster.FixedRotationPreparer = func(ctx context.Context, _ string, _ raster.Asset, _ raster.RotationRecipe, _ string) (raster.Asset, error) {
		close(started)
		<-ctx.Done()
		return raster.Asset{}, ctx.Err()
	}
	defer func() { raster.FixedRotationPreparer = originalPreparer }()
	command := Command{Type: "elementFixRotation", Client: "shutdown", Seq: 1, SceneID: fixture.scene.ID, Element: SceneElement{ID: fixture.element.ID}}
	runRotationCommand(t, fixture, fixture.peer, command)
	<-started
	second := &peer{member: fixture.member, session: fixture.session.ID, sceneID: fixture.scene.ID, out: make(chan any, 128)}
	runRotationCommand(t, fixture, second, command)
	stopped := make(chan error, 1)
	go func() { stopped <- fixture.server.stop() }()
	select {
	case err := <-stopped:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("graceful shutdown did not cancel and join image job")
	}
	if fixture.session.Receipts["gm:shutdown"].Seq != 0 || fixture.scene.Elements[fixture.element.ID].AssetID != fixture.source.ID || len(fixture.server.rotationJobs) != 0 {
		t.Fatal("cancelled job was committed or left pending")
	}
	select {
	case fixture.server.imageJobs <- struct{}{}:
		<-fixture.server.imageJobs
	default:
		t.Fatal("image worker slot leaked")
	}
}

func TestRotationFailureAndNoOpLeaveElementUntouched(t *testing.T) {
	for _, test := range []struct {
		name      string
		rotation  float64
		prepare   func(context.Context, string, raster.Asset, raster.RotationRecipe, string) (raster.Asset, error)
		wantCalls int
	}{
		{"failure", 20, func(context.Context, string, raster.Asset, raster.RotationRecipe, string) (raster.Asset, error) {
			return raster.Asset{}, errors.New("worker failed")
		}, 1},
		{"no-op", 0, func(context.Context, string, raster.Asset, raster.RotationRecipe, string) (raster.Asset, error) {
			return raster.Asset{}, errors.New("must not run")
		}, 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			fixture := newRotationFixture(t, raster.Transform{Width: 120, Height: 60, Rotation: test.rotation})
			calls := 0
			originalPreparer := raster.FixedRotationPreparer
			raster.FixedRotationPreparer = func(ctx context.Context, root string, source raster.Asset, recipe raster.RotationRecipe, hash string) (raster.Asset, error) {
				calls++
				return test.prepare(ctx, root, source, recipe, hash)
			}
			defer func() { raster.FixedRotationPreparer = originalPreparer }()
			revision := fixture.scene.Revision
			runRotationCommand(t, fixture, fixture.peer, Command{Type: "elementFixRotation", Client: "failure", Seq: 1, SceneID: fixture.scene.ID, Element: SceneElement{ID: fixture.element.ID}})
			ack := receiveRotationAck(t, fixture.peer)
			if calls != test.wantCalls || fixture.scene.Revision != revision || fixture.scene.Elements[fixture.element.ID] != fixture.element || len(fixture.session.Assets) != 1 {
				t.Fatalf("failed/no-op job changed state: calls=%d ack=%#v element=%#v", calls, ack, fixture.scene.Elements[fixture.element.ID])
			}
			if test.rotation != 0 && ack["error"] == "" {
				t.Fatal("processing failure was acknowledged as success")
			}
		})
	}
}

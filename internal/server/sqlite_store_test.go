package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	defs "planar/internal/definition"
	"planar/internal/raster"
)

func openTestServer(t testing.TB, root string, rules ...RulesetSnapshot) (*Server, error) {
	t.Helper()
	s, err := newServer(root, rules...)
	if err == nil {
		t.Cleanup(func() { s.database.db.Close(); s.jobCancel() })
	}
	return s, err
}

// Abort from inside the real transaction after its generation has changed.
// A successful retry also proves the version check rolled back.
func setWriteFailure(root string, fail bool) error {
	st, err := openSQLite(filepath.Join(root, dbName), false)
	if err != nil {
		return err
	}
	defer st.db.Close()
	statement := "DROP TRIGGER fail_write"
	if fail {
		statement = "CREATE TRIGGER fail_write AFTER UPDATE ON storage BEGIN SELECT RAISE(ABORT,'disk error'); END"
	}
	_, err = st.db.Exec(statement)
	return err
}

// Read through a separate connection so pending RAM changes cannot satisfy
// persistence assertions. Preserve the two legacy test document shapes.
func readTestSnapshot(root string) ([]byte, error) {
	st, err := openSQLite(filepath.Join(root, dbName), false)
	if err != nil {
		return nil, err
	}
	defer st.db.Close()
	file, err := st.Load()
	if err != nil {
		return nil, err
	}
	if len(file.Players.Accounts) == 0 && len(file.PendingAssetRemovals) == 0 {
		return json.Marshal(file.Sessions)
	}
	return json.Marshal(file)
}

func legacyTestSource(t testing.TB, root string) string {
	t.Helper()
	data, err := readTestSnapshot(root)
	if err != nil {
		t.Fatal(err)
	}
	dest := t.TempDir()
	if err := os.WriteFile(filepath.Join(dest, "sessions.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
	return dest
}

func TestSQLiteActivationAndRecovery(t *testing.T) {
	f := newActionFixture(t)
	for _, format := range []string{"map", "version1"} {
		t.Run(format, func(t *testing.T) {
			root := legacyTestSource(t, f.root)
			path := filepath.Join(root, "sessions.json")
			if format == "version1" {
				data, err := json.Marshal(f.server.currentFile())
				if err != nil {
					t.Fatal(err)
				}
				if err = os.WriteFile(path, data, 0600); err != nil {
					t.Fatal(err)
				}
			}
			original, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			s := testServer(t, root)
			ss := s.sessions[f.session.ID]
			if ss == nil || ss.CharacterInstances["goblin"].ResourceCurrent["hp"].Integer() != 27 {
				t.Fatal("missing migrated state")
			}
			if err := checkLegacyBackup(path, filepath.Join(root, "pre-sqlite", "sessions.json")); err != nil {
				t.Fatal(err)
			}
			// Change only HP and its receipt. A write to another campaign or to
			// static rows in this one aborts the transaction.
			other := createSessionForStorageTest(t, s, "Untouched")
			if _, err := s.database.db.Exec(`CREATE TRIGGER forbid_rewrites BEFORE UPDATE ON objects
     WHEN NEW.kind NOT IN ('0.campaign','character','receipt')
     BEGIN SELECT RAISE(ABORT,'unexpected update'); END`); err != nil {
				t.Fatal(err)
			}
			other.RegistryRevision = 0
			p := &peer{session: ss.ID, member: ss.Members["gm"], sceneID: f.sceneA.ID, out: make(chan any, 16)}
			hp := defs.IntegerStatValue(12)
			cmd := Command{Type: "characterResourceCurrentSet", Client: "sqlite", Seq: 1, CharacterID: "goblin", StatID: "hp", StatValue: &hp}
			s.command(ss, p, cmd)
			other.RegistryRevision = 1
			if ss.Receipts["gm:sqlite"].Seq != 1 || ss.Receipts["gm:sqlite"].Error != "" {
				t.Fatal("unrelated campaign blocked HP update")
			}
			if err := s.stop(); err != nil {
				t.Fatal(err)
			}
			if after, err := os.ReadFile(path); err != nil || !bytes.Equal(original, after) {
				t.Fatal("legacy source changed")
			}
			if err := os.WriteFile(path, []byte("stale"), 0600); err != nil {
				t.Fatal(err)
			}
			next := testServer(t, root)
			if got := next.sessions[ss.ID].CharacterInstances["goblin"].ResourceCurrent["hp"]; got != hp {
				t.Fatal("missing committed HP")
			}
			if err := next.stop(); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(filepath.Join(root, dbName), filepath.Join(root, "offline.db")); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, original, 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := openTestServer(t, root); err == nil {
				t.Fatal("reactivated a stale JSON snapshot")
			}
		})
	}
}

func TestSQLiteNewerSchemaAndDeployGate(t *testing.T) {
	root := t.TempDir()
	s := testServer(t, root)
	gate := filepath.Join(root, deployGate)
	if err := os.WriteFile(gate, nil, 0600); err != nil {
		t.Fatal(err)
	}
	handler := s.routes()
	check := func(path string, status int) {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != status {
			t.Fatalf("%s returned %d", path, rec.Code)
		}
	}
	check("/_atlas/ready", 204)
	check("/ws", 503)
	if err := os.Remove(gate); err != nil {
		t.Fatal(err)
	}
	check("/", 200)
	if _, err := s.database.db.Exec("PRAGMA user_version=999"); err != nil {
		t.Fatal(err)
	}
	if err := s.stop(); err != nil {
		t.Fatal(err)
	}
	if _, err := openTestServer(t, root); err == nil {
		t.Fatal("opened unknown schema")
	}
}

func TestSQLitePoseWindowAndFailedCommit(t *testing.T) {
	f := newDiceCommandFixture(t)
	s, ss, sc := f.server, f.session, f.sceneA
	ids := make([]string, 8)
	for i := range ids {
		tok := sc.Tokens["token-a"]
		tok.ID = fmt.Sprintf("moving-%d", i)
		ids[i] = tok.ID
		sc.Tokens[tok.ID] = tok
	}
	sc.rebuildRuntime()
	rebuildCharacterReferences(ss)
	s.dirty = true
	if err := s.save(); err != nil {
		t.Fatal(err)
	}
	generation := s.database.generation
	for tick := range 100 {
		for i, id := range ids {
			tok := sc.Tokens[id]
			tok.X = float64(100 + tick + i)
			sc.Tokens[id] = tok
			sc.Revision++
			s.dirty = true
			s.markTokenPose(ss, sc, id)
		}
	}
	if len(s.dirtyPoses) != 8 || s.database.generation != generation {
		t.Fatal("intermediate poses accumulated or committed")
	}
	// Fail late, after at least one of the token writes has succeeded.
	if _, err := s.database.db.Exec(`CREATE TABLE updates(id TEXT);
	CREATE TRIGGER track AFTER UPDATE ON objects WHEN NEW.kind='token'
	BEGIN INSERT INTO updates VALUES(NEW.id); END;
	CREATE TRIGGER interrupt BEFORE UPDATE ON objects WHEN (SELECT count(*) FROM updates)>=2
	BEGIN SELECT RAISE(ABORT,'disk error'); END;`); err != nil {
		t.Fatal(err)
	}
	if err := s.flushPersistence(); err == nil || !s.dirty || len(s.dirtyPoses) != 8 {
		t.Fatal("failed flush lost pending state")
	}
	if _, err := s.database.db.Exec("DROP TRIGGER interrupt"); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := s.flushPersistence(); err != nil {
			t.Fatal(err)
		}
	}
	var updates, parts int
	if err := s.database.db.QueryRow("SELECT count(*),(SELECT count(*) FROM change_parts) FROM updates").Scan(&updates, &parts); err != nil {
		t.Fatal(err)
	}
	if updates != 8 || parts != 0 || s.database.generation != generation+1 || s.dirty {
		t.Fatalf("updates=%d parts=%d generation=%d", updates, parts, s.database.generation)
	}
	raw, err := readTestSnapshot(f.root)
	if err != nil {
		t.Fatal(err)
	}
	var restored map[string]*Session
	if err = json.Unmarshal(raw, &restored); err != nil {
		t.Fatal(err)
	}
	if err = compareStored(ss, restored[ss.ID]); err != nil {
		t.Fatal(err)
	}
}

func TestSQLiteInterruptedMigration(t *testing.T) {
	f := newDiceCommandFixture(t)
	root := legacyTestSource(t, f.root)
	stage, err := os.MkdirTemp(root, ".atlas-migration-")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(stage, dbName+"-wal"), []byte("partial"), 0600); err != nil {
		t.Fatal(err)
	}
	s := testServer(t, root)
	if len(s.sessions) != 1 || s.sessions[f.session.ID] == nil {
		t.Fatal("interrupted migration damaged the source")
	}
	for _, name := range []string{"a", "b", "c"} {
		asset := strings.Repeat(name, 64)
		if err := os.Mkdir(filepath.Join(root, "assets", asset), 0700); err != nil {
			t.Fatal(err)
		}
		if name != "c" {
			if err := os.WriteFile(filepath.Join(root, "assets", raster.PendingPublication+asset), nil, 0600); err != nil {
				t.Fatal(err)
			}
		}
		if name == "a" {
			s.sessions[f.session.ID].Assets[asset] = raster.Asset{ID: asset}
		}
	}
	s.recoverPreparedFiles()
	s.recoverPreparedFiles()
	if _, err := os.Stat(stage); !os.IsNotExist(err) {
		t.Fatal("abandoned migration not cleaned up")
	}
	for _, name := range []string{"a", "b", "c"} {
		_, err := os.Stat(filepath.Join(root, "assets", strings.Repeat(name, 64)))
		if (name == "b" && !os.IsNotExist(err)) || (name != "b" && err != nil) {
			t.Fatalf("incorrect recovery of %s: %v", name, err)
		}
	}
	delete(s.sessions[f.session.ID].Assets, strings.Repeat("a", 64))
	if err = s.stop(); err != nil {
		t.Fatal(err)
	}
	if err = os.Remove(filepath.Join(root, activeMarker)); err != nil {
		t.Fatal(err)
	}
	// Simulate a crash between database publication and marker creation.
	if err = os.WriteFile(filepath.Join(root, "sessions.json"), []byte("invalid"), 0600); err != nil {
		t.Fatal(err)
	}
	reopened := testServer(t, root)
	if reopened.sessions[f.session.ID] == nil {
		t.Fatal("published database ignored")
	}
	if _, err = os.Stat(filepath.Join(root, activeMarker)); err != nil {
		t.Fatal(err)
	}
}

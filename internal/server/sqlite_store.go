package server

import (
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	_ "modernc.org/sqlite"
	"planar/internal/identity"
	"planar/internal/raster"
)

const schemaVersion = 1
const dataVersion = 1
const dbName = "atlas.db"

const createSchema = `
CREATE TABLE storage (
 singleton INTEGER PRIMARY KEY CHECK(singleton=1),
 data_version INTEGER NOT NULL,
 generation INTEGER NOT NULL,
 last_commit TEXT NOT NULL,
 ready INTEGER NOT NULL
);
INSERT INTO storage VALUES(1,1,0,'',0);
CREATE TABLE owners (
 campaign TEXT PRIMARY KEY,
 entries INTEGER NOT NULL
) WITHOUT ROWID;
CREATE TABLE objects (
 campaign TEXT NOT NULL REFERENCES owners(campaign) ON DELETE CASCADE,
 kind TEXT NOT NULL,
 scene TEXT NOT NULL,
 floor TEXT NOT NULL,
 id TEXT NOT NULL,
 body BLOB NOT NULL,
 PRIMARY KEY(campaign,kind,scene,floor,id)
) WITHOUT ROWID;
CREATE INDEX scene_objects ON objects(campaign,scene,kind) WHERE scene<>'';
CREATE INDEX media_owners ON objects(id,campaign) WHERE kind='asset';
CREATE TABLE change_parts (
 campaign TEXT NOT NULL REFERENCES owners(campaign) ON DELETE CASCADE,
 commit_no INTEGER NOT NULL,
 root TEXT NOT NULL,
 author TEXT NOT NULL,
 scene TEXT NOT NULL,
 format INTEGER NOT NULL,
 bytes INTEGER NOT NULL,
 body BLOB NOT NULL,
 PRIMARY KEY(campaign,commit_no)
) WITHOUT ROWID;
CREATE INDEX group_parts ON change_parts(campaign,root,commit_no,bytes);
CREATE INDEX author_parts ON change_parts(campaign,author,scene,commit_no);
PRAGMA user_version=1;`

type sqliteStore struct {
	indexMu   sync.Mutex // directory only; individual indexes belong to their campaigns
	writer    *sqliteWriter
	readerURI string
	reader    *sql.DB
	uncertain atomic.Bool

	db         *sql.DB
	path       string
	generation int64
	index      map[string]rowIndex
	blocked    error
	lastCheck  time.Time
}

// One physical writer. Connection-local settings also apply after a reconnect.
// Never create a missing active database implicitly.
func openSQLite(path string, create bool) (*sqliteStore, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	if create {
		f, err := os.OpenFile(abs, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return nil, err
		}
		if err = f.Close(); err != nil {
			return nil, err
		}
	}
	p := filepath.ToSlash(abs)
	if runtime.GOOS == "windows" {
		p = "/" + p
	}
	u := url.URL{Scheme: "file", Path: p}
	q := url.Values{"mode": {"rw"}, "_txlock": {"immediate"}, "_pragma": {"busy_timeout(3000)", "foreign_keys(1)", "synchronous(FULL)", "wal_autocheckpoint(1000)", "journal_size_limit(16777216)"}}
	u.RawQuery = q.Encode()
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	st := &sqliteStore{db: db, path: abs, index: make(map[string]rowIndex)}
	u.RawQuery = "mode=ro&_pragma=busy_timeout(3000)"
	st.readerURI = u.String()
	if err = st.configure(create); err != nil {
		db.Close()
		return nil, err
	}
	return st, nil
}

func (st *sqliteStore) configure(create bool) error {
	var version string
	if err := st.db.QueryRow("SELECT sqlite_version()").Scan(&version); err != nil {
		return err
	}
	var major, minor, patch int
	if _, err := fmt.Sscanf(version, "%d.%d.%d", &major, &minor, &patch); err != nil || major != 3 || minor < 51 || minor == 51 && patch < 3 {
		return fmt.Errorf("unsupported SQLite version %s", version)
	}
	if !create {
		var schema int
		if err := st.db.QueryRow("PRAGMA user_version").Scan(&schema); err != nil {
			return err
		}
		if schema != schemaVersion {
			return fmt.Errorf("unsupported Atlas database schema %d", schema)
		}
		var format, ready int
		if err := st.db.QueryRow("SELECT data_version,generation,ready FROM storage WHERE singleton=1").Scan(&format, &st.generation, &ready); err != nil {
			return err
		}
		if format != dataVersion || ready != 1 {
			return fmt.Errorf("unsupported or incomplete database (format %d, ready %d)", format, ready)
		}
	}
	var mode string
	if err := st.db.QueryRow("PRAGMA journal_mode=WAL").Scan(&mode); err != nil {
		return err
	}
	if mode != "wal" {
		return fmt.Errorf("SQLite WAL unavailable: %s", mode)
	}
	var syncMode, keys int
	var busyTimeout int
	if err := st.db.QueryRow("SELECT * FROM pragma_synchronous, pragma_foreign_keys, pragma_busy_timeout").Scan(&syncMode, &keys, &busyTimeout); err != nil {
		return err
	}
	if syncMode != 2 || keys != 1 || busyTimeout != 3000 {
		return errors.New("SQLite durability settings unavailable")
	}
	if create {
		_, err := st.db.Exec(createSchema)
		return err
	}
	return nil
}

func (st *sqliteStore) Load() (campaignFile, error) { return st.loadValidated(nil) }

// The service validates the database in campaign order. Compact each complete
// campaign immediately so startup does not retain every scene and row digest.
func (st *sqliteStore) loadValidated(compact func(*Session) (*Session, error)) (campaignFile, error) {
	file := campaignFile{Version: 1, Sessions: map[string]*Session{}, Players: &playerAuthData{Accounts: map[string]*playerAccount{}}}
	counts := map[string]int{}
	rows, err := st.db.Query("SELECT campaign,entries FROM owners")
	if err != nil {
		return file, err
	}
	for rows.Next() {
		var cid string
		var n int
		if err := rows.Scan(&cid, &n); err != nil {
			rows.Close()
			return file, err
		}
		counts[cid] = n
	}
	if err := rows.Err(); err != nil {
		return file, err
	}
	rows, err = st.db.Query("SELECT campaign,kind,scene,floor,id,body FROM objects ORDER BY campaign,kind,scene,floor,id")
	if err != nil {
		return file, err
	}
	defer rows.Close()
	index := map[string]rowIndex{}
	var previous string
	finish := func(cid string) error {
		if cid == "" || compact == nil {
			return nil
		}
		ss := file.Sessions[cid]
		if ss == nil || len(index[cid]) != counts[cid] {
			return fmt.Errorf("incomplete campaign %s", cid)
		}
		head, err := compact(ss)
		if err != nil {
			return err
		}
		if head != ss {
			file.Sessions[cid] = head
			delete(index, cid)
			delete(counts, cid)
		}
		return nil
	}
	for rows.Next() {
		var cid string
		var k rowKey
		var data []byte
		if err := rows.Scan(&cid, &k.kind, &k.scene, &k.floor, &k.id, &data); err != nil {
			return file, err
		}
		if previous != cid {
			if err := finish(previous); err != nil {
				return file, err
			}
			previous = cid
		}
		if err := decodeRow(&file, cid, k, data); err != nil {
			return file, fmt.Errorf("read campaign %s, %s: %w", cid, k.kind, err)
		}
		if index[cid] == nil {
			index[cid] = rowIndex{}
		}
		index[cid][k] = sha256.Sum256(data)
	}
	if err := rows.Err(); err != nil {
		return file, err
	}
	if err := finish(previous); err != nil {
		return file, err
	}
	if len(index) != len(counts) || len(index[""]) == 0 {
		return file, errors.New("incomplete Atlas database")
	}
	for cid, n := range counts {
		if len(index[cid]) != n || n == 0 || cid != "" && file.Sessions[cid] == nil {
			return file, fmt.Errorf("incomplete campaign %s", cid)
		}
	}
	if err := validateCampaignFile(file); err != nil {
		return file, err
	}
	st.index = index
	return file, nil
}

func (st *sqliteStore) Commit(w campaignWrite) error {
	if st.uncertain.Load() {
		return st.blocked
	}
	batches, err := st.plan(w)
	if err != nil {
		return err
	}
	if len(batches) == 0 {
		return nil
	}
	part, err := st.preparePart(w)
	if err != nil {
		return err
	}
	if st.writer != nil {
		return st.writer.submit(batches, part, w.All)
	}
	return st.commitPrepared(batches, part, w.All)
}

func (st *sqliteStore) commitPrepared(batches map[string]*rowBatch, part *storedPart, all bool) error {
	if st.uncertain.Load() {
		return st.blocked
	}
	commitID := id()
	tx, err := st.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.Exec("UPDATE storage SET generation=generation+1,last_commit=?,ready=1 WHERE singleton=1 AND generation=?", commitID, st.generation)
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil || n != 1 {
		return errors.New("database changed outside this server, reload required")
	}
	if err := writeBatches(tx, batches); err != nil {
		return err
	}
	if part != nil {
		if err := part.write(tx, st.generation+1); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		// Resolve a lost commit response by its durable ID before publishing.
		// Discard the failed connection so the read cannot see its own writes.
		st.db.SetMaxIdleConns(0)
		st.db.SetMaxIdleConns(1)
		var actual string
		var generation int64
		if check := st.db.QueryRow("SELECT last_commit,generation FROM storage WHERE singleton=1").Scan(&actual, &generation); check != nil || (generation != st.generation && actual != commitID) {
			st.blocked = fmt.Errorf("uncertain SQLite commit, restart required: %w", err)
			st.uncertain.Store(true)
			return st.blocked
		}
		if actual != commitID {
			return err
		}
	}
	st.generation++
	for cid, b := range batches {
		if b == nil {
			st.replaceIndex(cid, nil)
			continue
		}
		idx := b.old
		if idx == nil {
			idx = rowIndex{}
			st.replaceIndex(cid, idx)
		}
		for k, data := range b.changed {
			if data == nil {
				delete(idx, k)
			} else {
				if _, exists := idx[k]; !exists && k.kind == "asset" && !all && identity.ValidHex(k.id, sha256.Size) {
					_ = os.Remove(filepath.Join(filepath.Dir(st.path), "assets", raster.PendingPublication+k.id))
				}
				idx[k] = sha256.Sum256(data)
			}
		}
	}
	st.maintainWAL()
	return nil
}

func writeBatches(tx *sql.Tx, batches map[string]*rowBatch) error {
	put, err := tx.Prepare(`INSERT INTO objects(campaign,kind,scene,floor,id,body) VALUES(?,?,?,?,?,?)
 ON CONFLICT(campaign,kind,scene,floor,id) DO UPDATE SET body=excluded.body`)
	if err != nil {
		return err
	}
	defer put.Close()
	remove, err := tx.Prepare("DELETE FROM objects WHERE campaign=? AND kind=? AND scene=? AND floor=? AND id=?")
	if err != nil {
		return err
	}
	defer remove.Close()
	for cid, b := range batches {
		if b == nil {
			if _, err := tx.Exec("DELETE FROM owners WHERE campaign=?", cid); err != nil {
				return err
			}
			continue
		}
		count := len(b.old)
		for k, data := range b.changed {
			if data == nil {
				count--
			} else if _, ok := b.old[k]; !ok {
				count++
			}
		}
		if count != len(b.old) {
			if _, err := tx.Exec("INSERT INTO owners VALUES(?,?) ON CONFLICT(campaign) DO UPDATE SET entries=excluded.entries", cid, count); err != nil {
				return err
			}
		}
		for k, data := range b.changed {
			if data == nil {
				_, err = remove.Exec(cid, k.kind, k.scene, k.floor, k.id)
			} else {
				_, err = put.Exec(cid, k.kind, k.scene, k.floor, k.id, data)
			}
			if err != nil {
				return err
			}
		}
	}
	return nil
}

func (st *sqliteStore) maintainWAL() {
	if time.Since(st.lastCheck) < 30*time.Second {
		return
	}
	st.lastCheck = time.Now()
	if stat, err := os.Stat(st.path + "-wal"); err == nil && stat.Size() > 32<<20 {
		var busy, frames, written int
		if err := st.db.QueryRow("PRAGMA wal_checkpoint(PASSIVE)").Scan(&busy, &frames, &written); err != nil || busy != 0 || written < frames {
			log.Printf("Atlas WAL checkpoint: bytes=%d busy=%d frames=%d written=%d err=%v", stat.Size(), busy, frames, written, err)
		}
	}
}

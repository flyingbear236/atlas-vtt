package server

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"planar/internal/identity"
	"planar/internal/raster"
)

const activeMarker = "atlas.db.active"
const deployGate = ".atlas-deploy-pending"

// Run once before starting workers or accepting requests, only after the
// complete catalog has been restored. Never sweep unknown asset directories.
func (s *Server) recoverPreparedFiles() {
	root, err := os.OpenRoot(s.root)
	if err != nil {
		log.Printf("Atlas recovery: %v", err)
		return
	}
	defer root.Close()
	var referenced map[string]bool
	sweep := func(dir string, prefixes ...string) error {
		f, err := root.Open(dir)
		if err != nil {
			return err
		}
		defer f.Close()
		for {
			entries, err := f.ReadDir(256)
			if err == io.EOF {
				return nil
			}
			if err != nil {
				return err
			}
			for _, entry := range entries {
				name := entry.Name()
				path := filepath.Join(dir, name)
				if asset, ok := strings.CutPrefix(name, raster.PendingPublication); dir == "assets" && ok && identity.ValidHex(asset, sha256.Size) && entry.Type().IsRegular() {
					if referenced == nil {
						referenced = map[string]bool{}
						for _, slot := range s.cold {
							for id := range *slot.assets.Load() {
								referenced[id] = true
							}
						}
						for _, ss := range s.sessions {
							for id := range ss.Assets {
								referenced[strings.ToLower(id)] = true
							}
						}
					}
					if !referenced[strings.ToLower(asset)] {
						if err := root.RemoveAll(filepath.Join(dir, asset)); err != nil {
							return err
						}
					}
					if err := root.Remove(path); err != nil {
						return err
					}
					continue
				}
				for _, prefix := range prefixes {
					suffix, ok := strings.CutPrefix(name, prefix)
					if !ok {
						continue
					}
					if _, err := strconv.ParseUint(suffix, 10, 32); err == nil {
						if err := root.RemoveAll(path); err != nil {
							return err
						}
					}
				}
			}
		}
	}
	if err := errors.Join(sweep(".", ".atlas-migration-", ".atlas-backup-"), sweep("assets", ".prepare-", ".derived-", ".upload-")); err != nil {
		log.Printf("Atlas staging recovery: %v", err)
	}
}

func (s *Server) currentFile() campaignFile {
	return campaignFile{Version: 1, Sessions: s.sessions, Players: &s.players.playerAuthData, PendingAssetRemovals: s.pendingAssetRemovals}
}

func openCampaignStorage(root string) (campaignStore, error) {
	path := filepath.Join(root, dbName)
	info, err := os.Lstat(path)
	if err == nil {
		if !info.Mode().IsRegular() || info.Size() == 0 {
			return nil, errors.New("invalid atlas.db")
		}
		return openSQLite(path, false)
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	for _, name := range []string{activeMarker, dbName + "-wal", dbName + "-shm", dbName + "-journal"} {
		if _, err := os.Lstat(filepath.Join(root, name)); !errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("atlas.db missing while %s exists, restore the complete data directory", name)
		}
	}
	return jsonCampaignStore{root}, nil
}

func syncDirectory(path string) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}

func ensureActiveMarker(root string) error {
	path := filepath.Join(root, activeMarker)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if errors.Is(err, os.ErrExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if _, err = f.WriteString("atlas.db\n"); err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	return syncDirectory(root)
}

func (s *Server) migrateDatabase() error {
	root := s.root
	if err := s.backupLegacy(); err != nil {
		return err
	}
	// Only the private staging directory belongs to this attempt. A crash
	// before publication leaves the source usable, even with a partial WAL.
	stage, err := os.MkdirTemp(root, ".atlas-migration-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	path := filepath.Join(stage, dbName)
	db, err := openSQLite(path, true)
	if err != nil {
		return err
	}
	file := s.currentFile()
	err = db.Commit(campaignWrite{All: true, Full: file.Sessions, Snapshot: file})
	if err == nil {
		err = db.checkpoint()
	}
	if err = errors.Join(err, db.db.Close()); err != nil {
		return err
	}
	verified, err := openSQLite(path, false)
	if err != nil {
		return err
	}
	err = verified.verifyMigration(s)
	if err == nil {
		err = verified.checkpoint()
	}
	if err = errors.Join(err, verified.db.Close()); err != nil {
		return err
	}
	// Link without replacement. A second launcher must never overwrite
	// a database already published by the first.
	target := filepath.Join(root, dbName)
	if err = os.Link(path, target); err != nil {
		return err
	}
	if err = os.Remove(path); err != nil {
		return err
	}
	if err = syncDirectory(root); err != nil {
		return err
	}
	active, err := openSQLite(target, false)
	if err != nil {
		return err
	}
	active.index = verified.index
	s.database, s.store = active, active
	return nil
}

func (st *sqliteStore) checkpoint() error {
	var busy, frames, written int
	if err := st.db.QueryRow("PRAGMA wal_checkpoint(TRUNCATE)").Scan(&busy, &frames, &written); err != nil {
		return err
	}
	if busy != 0 || frames != 0 {
		return fmt.Errorf("incomplete WAL checkpoint (%d/%d)", written, frames)
	}
	return nil
}

func (st *sqliteStore) verifyMigration(s *Server) error {
	var status string
	if err := st.db.QueryRow("PRAGMA integrity_check").Scan(&status); err != nil {
		return err
	}
	if status != "ok" {
		return fmt.Errorf("database integrity: %s", status)
	}
	var violations int
	if err := st.db.QueryRow("SELECT count(*) FROM pragma_foreign_key_check").Scan(&violations); err != nil {
		return err
	}
	if violations != 0 {
		return errors.New("invalid database foreign keys")
	}
	file, err := st.Load()
	if err != nil {
		return err
	}
	if len(file.Sessions) != len(s.sessions) {
		return errors.New("campaign count changed during migration")
	}
	if err = compareStored(&s.players.playerAuthData, file.Players); err != nil {
		return fmt.Errorf("accounts: %w", err)
	}
	if len(file.PendingAssetRemovals) != len(s.pendingAssetRemovals) {
		return errors.New("pending cleanup count changed")
	}
	for id := range s.pendingAssetRemovals {
		if !file.PendingAssetRemovals[id] {
			return errors.New("missing asset cleanup")
		}
	}
	for cid, ss := range s.sessions {
		restored := file.Sessions[cid]
		if restored == nil {
			return fmt.Errorf("missing migrated campaign %s", cid)
		}
		if err := compareStored(ss, restored); err != nil {
			return fmt.Errorf("campaign %s: %w", cid, err)
		}
		initializeSessionCharacterCollections(restored)
		initializeSessionDiceState(restored)
		rebuildCharacterReferences(restored)
		// Same serialized world, same per-role campaign projection. Runtime
		// timestamps, network delivery state and caches are deliberately absent.
		for _, gm := range []bool{false, true} {
			for mid, m := range ss.Members {
				if memberIsGM(m) != gm || m.Revoked {
					continue
				}
				if err := compareStored(s.snapshotCampaign(ss, m), s.snapshotCampaign(restored, restored.Members[mid])); err != nil {
					return fmt.Errorf("campaign %s projection: %w", cid, err)
				}
				break
			}
		}
	}
	return nil
}

func compareStored(a, b any) error {
	digest := func(v any) (string, error) {
		h := sha256.New()
		err := json.NewEncoder(h).Encode(v)
		return string(h.Sum(nil)), err
	}
	left, err := digest(a)
	if err != nil {
		return err
	}
	right, err := digest(b)
	if err != nil {
		return err
	}
	if left != right {
		return errors.New("persistent values differ after SQLite round trip")
	}
	return nil
}

// The deployed service already has an offline backup including its executable.
// Standalone upgrades retain a private copy of JSON, source assets and fog.
func (s *Server) backupLegacy() error {
	root := s.root
	source := filepath.Join(root, "sessions.json")
	info, err := os.Stat(source)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, ss := range s.sessions {
		for id, asset := range ss.Assets {
			if !identity.ValidHex(id, sha256.Size) {
				log.Printf("Atlas migration: legacy asset ID in campaign %s", ss.ID)
				continue
			}
			requiredFile := "original"
			if asset.Kind == raster.AssetKindAvatar {
				requiredFile = "avatar.png"
			}
			if f, err := os.Stat(filepath.Join(root, "assets", id, requiredFile)); err != nil || !f.Mode().IsRegular() {
				log.Printf("Atlas migration: missing %s for asset %s in %s", requiredFile, id, ss.ID)
			}
		}
	}
	backup := filepath.Join(root, "pre-sqlite")
	_, gateErr := os.Stat(filepath.Join(root, deployGate))
	_, backupErr := os.Stat(backup)
	copyNeeded := errors.Is(gateErr, os.ErrNotExist) && errors.Is(backupErr, os.ErrNotExist)
	if gateErr != nil && !errors.Is(gateErr, os.ErrNotExist) {
		return gateErr
	}
	if backupErr != nil && !errors.Is(backupErr, os.ErrNotExist) {
		return backupErr
	}
	required := uint64(info.Size())*4 + 8<<20
	if copyNeeded {
		for _, name := range []string{"assets", "fog"} {
			dir := filepath.Join(root, name)
			err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
				if err != nil {
					return err
				}
				if d.IsDir() {
					return nil
				}
				f, err := d.Info()
				if err != nil {
					return err
				}
				if !f.Mode().IsRegular() {
					return fmt.Errorf("unsupported backup entry %s", path)
				}
				required += uint64(f.Size()) + 4096
				return nil
			})
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
	}
	if free, err := storageFree(root); err != nil {
		return err
	} else if free < required {
		return fmt.Errorf("insufficient disk space for migration: need approximately %d bytes", required)
	}
	if !copyNeeded {
		if gateErr == nil {
			return nil
		}
		return checkLegacyBackup(source, filepath.Join(backup, "sessions.json"))
	}
	stage, err := os.MkdirTemp(root, ".atlas-backup-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	for _, name := range []string{"sessions.json", "assets", "fog"} {
		src := filepath.Join(root, name)
		if _, err := os.Stat(src); errors.Is(err, os.ErrNotExist) && name == "fog" {
			continue
		}
		err := filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			dest := filepath.Join(stage, rel)
			if d.IsDir() {
				return os.Mkdir(dest, 0700)
			}
			if !d.Type().IsRegular() {
				return fmt.Errorf("unsupported backup entry %s", path)
			}
			input, err := os.Open(path)
			if err != nil {
				return err
			}
			defer input.Close()
			out, err := os.OpenFile(dest, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
			if err != nil {
				return err
			}
			if _, err = io.Copy(out, input); err == nil {
				err = out.Sync()
			}
			return errors.Join(err, out.Close())
		})
		if err != nil {
			return err
		}
	}
	if err := os.Rename(stage, backup); err != nil {
		return err
	}
	return syncDirectory(root)
}

func checkLegacyBackup(source, backup string) error {
	hash := func(path string) (string, error) {
		f, err := os.Open(path)
		if err != nil {
			return "", err
		}
		defer f.Close()
		h := sha256.New()
		_, err = io.Copy(h, f)
		return string(h.Sum(nil)), err
	}
	a, err := hash(source)
	if err != nil {
		return err
	}
	b, err := hash(backup)
	if err != nil {
		return err
	}
	if a != b {
		return errors.New("pre-sqlite backup belongs to a different source")
	}
	return nil
}

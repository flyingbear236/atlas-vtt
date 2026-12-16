package server

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"planar/internal/identity"
)

type campaignFile struct {
	Version              int                 `json:"version"`
	Sessions             map[string]*Session `json:"sessions"`
	Players              *playerAuthData     `json:"players"`
	PendingAssetRemovals map[string]bool     `json:"pendingAssetRemovals,omitempty"`
}

// The snapshot includes revisions, receipts and journals in the same commit
// as the state. Store calls are synchronous under Server.mu in this stage.
// Implementations must not retain references into Snapshot after Commit.
// The incremental inputs only cover the commands migrated so far. The
// snapshot also includes every pending change from legacy paths.
type campaignWrite struct {
	Snapshot      campaignFile
	ChangeSet     *ChangeSet
	Poses         []savedTokenPose
	PosesOverflow bool
}

type campaignStore interface {
	Load() (campaignFile, error)
	Commit(campaignWrite) error
}

type jsonCampaignStore struct{ root string }

func (store jsonCampaignStore) Load() (campaignFile, error) {
	path := filepath.Join(store.root, "sessions.json")
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		if _, tmpErr := os.Stat(path + ".tmp"); tmpErr == nil {
			return campaignFile{}, errors.New("sessions.json is missing but a temporary save exists; restore it explicitly before starting")
		}
		return campaignFile{Sessions: map[string]*Session{}}, nil
	}
	if err != nil {
		return campaignFile{}, fmt.Errorf("read sessions: %w", err)
	}
	file, err := decodeCampaignFile(data)
	if err != nil {
		return campaignFile{}, fmt.Errorf("invalid saved sessions: %w", err)
	}
	return file, nil
}

func decodeCampaignFile(data []byte) (campaignFile, error) {
	var file campaignFile
	if err := rejectDuplicateJSONKeys(data); err != nil {
		return file, err
	}
	var root struct{ Version json.RawMessage }
	if err := json.Unmarshal(data, &root); err != nil {
		return file, err
	}
	if root.Version == nil {
		err := json.Unmarshal(data, &file.Sessions)
		return file, err
	}
	if err := json.Unmarshal(data, &file); err != nil {
		return file, err
	}
	if file.Version != 1 || file.Sessions == nil || file.Players == nil || file.Players.Accounts == nil || !identity.ValidHex(file.Players.CookieKey, 32) {
		return file, errors.New("invalid campaign file version or player data")
	}
	for assetID := range file.PendingAssetRemovals {
		if !identity.ValidHex(assetID, sha256.Size) {
			return file, errors.New("invalid pending asset removal")
		}
	}
	return file, nil
}

func (store jsonCampaignStore) Commit(write campaignWrite) error {
	// Preserve both legacy encodings. ChangeSet and Poses are incremental
	// inputs for the next backend. JSON already contains their resulting state.
	file := write.Snapshot
	var value any = file
	if len(file.Players.Accounts) == 0 && len(file.PendingAssetRemovals) == 0 {
		value = file.Sessions
	}
	data, err := json.Marshal(value)
	if err != nil {
		return fmt.Errorf("serialize sessions: %w", err)
	}
	path := filepath.Join(store.root, "sessions.json")
	f, err := os.OpenFile(path+".tmp", os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0600)
	if err != nil {
		return fmt.Errorf("open temporary sessions: %w", err)
	}
	if _, err = f.Write(data); err != nil {
		err = fmt.Errorf("write temporary sessions: %w", err)
	} else if err = f.Sync(); err != nil {
		err = fmt.Errorf("sync temporary sessions: %w", err)
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return fmt.Errorf("close temporary sessions: %w", closeErr)
	}
	if err := os.Rename(path+".tmp", path); err != nil {
		return fmt.Errorf("replace sessions: %w", err)
	}
	return nil
}

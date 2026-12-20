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
// as the state. The owner waits for the writer to confirm the batch.
// Implementations must not retain references into Snapshot after Commit.
type campaignWrite struct {
	All           bool
	Global        bool
	Deleted       string
	EvictedRoll   string
	Full          map[string]*Session
	Pending       pendingWrites
	PoseKeys      map[tokenPoseKey]struct{}
	Clocks        []*effectClockBatch
	Snapshot      campaignFile
	ChangeSet     *ChangeSet
	ImportHistory map[string]map[string]json.RawMessage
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
	return file, validateCampaignFile(file)
}

func validateCampaignFile(file campaignFile) error {
	if file.Version != 1 || file.Sessions == nil || file.Players == nil || file.Players.Accounts == nil || !identity.ValidHex(file.Players.CookieKey, 32) {
		return errors.New("invalid campaign file version or player data")
	}
	for assetID := range file.PendingAssetRemovals {
		if !identity.ValidHex(assetID, sha256.Size) {
			return errors.New("invalid pending asset removal")
		}
	}
	return nil
}

func (jsonCampaignStore) Commit(campaignWrite) error {
	return errors.New("legacy JSON storage is read-only")
}

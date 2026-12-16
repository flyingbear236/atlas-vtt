package server

import (
	"crypto/sha256"
	"log/slog"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"planar/internal/identity"
)

func (s *Server) deleteCampaign(w http.ResponseWriter, r *http.Request) {
	campaignID := r.URL.Query().Get("session")
	s.mu.Lock()
	ss := s.sessions[campaignID]
	if ss == nil {
		s.mu.Unlock()
		fail(w, http.StatusNotFound, "Кампания уже удалена или не существует")
		return
	}
	account := s.playerFromCookie(r)
	canDelete := account != nil && (account.Admin || memberIsGM(account.member(ss, account.Members[campaignID])))
	if !canDelete {
		_, member := s.auth(r)
		canDelete = memberIsGM(member)
	}
	if !canDelete {
		s.mu.Unlock()
		fail(w, http.StatusForbidden, "Удалять кампанию может ведущий или администратор сервера")
		return
	}
	if s.stopping {
		s.mu.Unlock()
		fail(w, http.StatusServiceUnavailable, "Сервер останавливается")
		return
	}

	deletedMemberships := make(map[*playerAccount]string)
	for _, account := range s.players.Accounts {
		if memberID, ok := account.Members[campaignID]; ok {
			deletedMemberships[account] = memberID
			delete(account.Members, campaignID)
		}
	}
	delete(s.sessions, campaignID)

	// Assets are content-addressed and can be registered in several campaigns.
	assets := make(map[string]bool, len(ss.Assets))
	for assetID := range ss.Assets {
		if identity.ValidHex(assetID, sha256.Size) {
			assets[assetID] = true
		}
	}
	if s.hub != nil {
		s.hub.excludeAssets(assets, campaignID)
	} else {
		s.excludeRegisteredCampaignAssets(assets)
	}
	oldPending := s.pendingAssetRemovals
	if len(assets) != 0 {
		s.pendingAssetRemovals = make(map[string]bool, len(oldPending)+len(assets))
		maps.Copy(s.pendingAssetRemovals, oldPending)
		maps.Copy(s.pendingAssetRemovals, assets)
	}
	// Persist the cleanup list with the campaign deletion, before touching files.
	if !s.commitAccountChange(w, func() {
		s.sessions[campaignID] = ss
		s.pendingAssetRemovals = oldPending
		for account, memberID := range deletedMemberships {
			account.Members[campaignID] = memberID
		}
	}, ss) {
		s.mu.Unlock()
		return
	}
	if s.hub != nil {
		s.hub.slots[campaignID].assets.Store(&map[string]bool{})
	} else {
		for _, scene := range ss.Scenes {
			if scene.Fog != nil {
				s.fog.cleanup = true
			}
			for _, decision := range scene.npcPending {
				s.unscheduleNPC(decision)
			}
			for _, route := range scene.npcRoutes {
				s.unscheduleNPC(route)
			}
		}
	}
	for p := range s.peers {
		if p.session == campaignID {
			delete(s.previewPeers, p.previewAssetKey)
			p.member.Revoked = true
			p.invalidate()
		}
	}
	s.mu.Unlock()

	cleanupPending := false
	if len(assets) != 0 {
		s.tryCleanCampaignAssets()
		s.mu.Lock()
		for assetID := range assets {
			if s.pendingAssetRemovals[assetID] {
				cleanupPending = true
				break
			}
		}
		s.mu.Unlock()
	}
	s.diagnostic(slog.LevelInfo, "campaign.deleted", "campaign", campaignID, "cleanup_pending", cleanupPending)
	reply(w, map[string]bool{"cleanupPending": cleanupPending})
}

// Caller holds s.mu. Compare hashes case-insensitively for Windows storage.
func (s *Server) excludeRegisteredCampaignAssets(assets map[string]bool) {
	if len(assets) == 0 {
		return
	}
	names := make(map[string]bool, len(assets))
	for assetID := range assets {
		names[strings.ToLower(assetID)] = false
	}
	for _, ss := range s.sessions {
		for assetID := range ss.Assets {
			name := strings.ToLower(assetID)
			if _, pending := names[name]; pending {
				names[name] = true
			}
		}
	}
	for assetID := range assets {
		if names[strings.ToLower(assetID)] {
			delete(assets, assetID)
		}
	}
}

func (s *Server) tryCleanCampaignAssets() {
	if s.hub != nil {
		if !s.hub.exports.TryLock() {
			return
		}
		defer s.hub.exports.Unlock()
		if len(s.pendingAssetRemovals) == 0 || s.database.uncertain.Load() {
			return
		}
	}
	// Image jobs can publish or reuse an asset before they register it.
	select {
	case s.imageJobs <- struct{}{}:
		defer func() { <-s.imageJobs }()
	default:
		return
	}

	s.mu.Lock()
	before := len(s.pendingAssetRemovals)
	if s.hub != nil {
		s.hub.excludeAssets(s.pendingAssetRemovals, "")
	} else {
		s.excludeRegisteredCampaignAssets(s.pendingAssetRemovals)
	}
	s.dirty = s.dirty || len(s.pendingAssetRemovals) != before
	s.pending.global = s.pending.global || len(s.pendingAssetRemovals) != before
	assets := maps.Clone(s.pendingAssetRemovals)
	s.mu.Unlock()
	if len(assets) == 0 {
		return
	}

	root, err := os.OpenRoot(s.root)
	if err != nil {
		s.diagnostic(slog.LevelWarn, "campaign.asset_cleanup_failed")
		return
	}
	defer root.Close()
	info, err := root.Lstat("assets")
	if err != nil || !info.IsDir() {
		s.diagnostic(slog.LevelWarn, "campaign.asset_cleanup_failed")
		return
	}
	failed := 0
	for assetID := range assets {
		if err := root.RemoveAll(filepath.Join("assets", assetID)); err != nil {
			delete(assets, assetID)
			failed++
		}
	}
	s.mu.Lock()
	for assetID := range assets {
		delete(s.pendingAssetRemovals, assetID)
	}
	s.dirty = s.dirty || len(assets) != 0
	s.pending.global = s.pending.global || len(assets) != 0
	s.mu.Unlock()
	if failed != 0 {
		s.diagnostic(slog.LevelWarn, "campaign.asset_cleanup_failed", "count", failed)
	}
}

package server

import (
	"errors"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"time"

	defs "planar/internal/definition"
	"planar/internal/raster"
)

type avatarUploadTarget struct {
	characterID string
	presetID    string
}

func avatarTargetFromRequest(request *http.Request) (avatarUploadTarget, error) {
	target := avatarUploadTarget{
		characterID: request.URL.Query().Get("characterId"),
		presetID:    request.URL.Query().Get("presetId"),
	}
	if (target.characterID == "") == (target.presetID == "") {
		return avatarUploadTarget{}, errors.New("Укажите ровно один characterId или presetId")
	}
	if target.characterID != "" {
		if err := defs.ValidateID(target.characterID); err != nil {
			return avatarUploadTarget{}, errors.New("Некорректный characterId")
		}
	} else if err := defs.ValidateID(target.presetID); err != nil {
		return avatarUploadTarget{}, errors.New("Некорректный presetId")
	}
	return target, nil
}

func avatarTargetAllowed(session *Session, member *Member, target avatarUploadTarget) bool {
	if session == nil || member == nil {
		return false
	}
	if target.characterID != "" {
		return memberCanAccessCharacter(session, member, target.characterID)
	}
	if !memberIsGM(member) {
		return false
	}
	_, exists := session.Ruleset.Registry.Presets[target.presetID]
	return exists
}

func cloneAssetRegistry(assets map[string]raster.Asset) map[string]raster.Asset {
	result := make(map[string]raster.Asset, len(assets))
	for assetID, asset := range assets {
		result[assetID] = asset
	}
	return result
}

// discardPreparedAssetLocked removes an immutable representation only when no
// campaign registered it. The upload limiter serializes preparation, while the
// scan protects content shared by another Session.
func (s *Server) discardPreparedAssetLocked(assetID string) {
	if assetID == "" || s.database != nil && s.database.uncertain.Load() {
		return
	}
	if s.hub != nil {
		if !s.hub.exports.TryLock() {
			return
		}
		defer s.hub.exports.Unlock()
		unused := map[string]bool{assetID: true}
		s.hub.excludeAssets(unused, "")
		if !unused[assetID] {
			return
		}
	}
	for _, session := range s.sessions {
		if _, exists := session.Assets[assetID]; exists {
			return
		}
	}
	if os.RemoveAll(filepath.Join(s.root, "assets", assetID)) == nil {
		_ = os.Remove(filepath.Join(s.root, "assets", raster.PendingPublication+assetID))
	}
}

func (s *Server) uploadAvatar(w http.ResponseWriter, request *http.Request) {
	target, err := avatarTargetFromRequest(request)
	if err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	s.mu.Lock()
	session, member := s.auth(request)
	staged := request.URL.Query().Get("stage") == "1"
	allowed := avatarTargetAllowed(session, member, target) && (!staged || target.characterID != "")
	s.mu.Unlock()
	if !allowed {
		fail(w, http.StatusForbidden, "Avatar недоступен")
		return
	}

	select {
	case s.imageJobs <- struct{}{}:
		defer func() { <-s.imageJobs }()
	default:
		fail(w, http.StatusTooManyRequests, "Другое изображение уже обрабатывается")
		return
	}
	request.Body = http.MaxBytesReader(w, request.Body, raster.UploadLimit)
	asset, err := raster.PrepareCampaignMediaReader(request.Context(), s.root, request.Body)
	if err == nil {
		err = ensureUniversalPartLocked(request.Context(), s.root, asset, "avatar.png")
	}
	if err != nil {
		s.mu.Lock()
		s.discardPreparedAssetLocked(asset.ID)
		s.mu.Unlock()
		status := http.StatusBadRequest
		var maxBytes *http.MaxBytesError
		if errors.Is(err, raster.ErrUploadSize) || errors.As(err, &maxBytes) {
			status = http.StatusRequestEntityTooLarge
		}
		if errors.Is(err, raster.ErrVipsMissing) {
			status = http.StatusServiceUnavailable
		}
		fail(w, status, err.Error())
		return
	}

	s.preparedHTTP(w, request, asset.ID, func(w http.ResponseWriter) {
		if request.Context().Err() != nil {
			s.discardPreparedAssetLocked(asset.ID)
			return
		}
		currentSession, currentMember := s.auth(request)
		if s.stopping || currentSession != session || !avatarTargetAllowed(session, currentMember, target) {
			s.discardPreparedAssetLocked(asset.ID)
			fail(w, http.StatusConflict, "Права на avatar изменились во время загрузки")
			return
		}

		asset.Filename = mediaUploadFilename(request.URL.Query().Get("filename"), asset.Filename)
		oldAssets := cloneAssetRegistry(session.Assets)
		oldMedia := session.MediaLibrary
		oldMemberMedia := session.MemberMedia
		oldRuleset := cloneRulesetSnapshot(session.Ruleset)
		oldRegistryRevision := session.RegistryRevision
		oldCharacterRevision := session.CharacterRevision
		oldDirty := s.dirty
		var oldInstance CharacterInstance
		if target.characterID != "" {
			oldInstance = cloneCharacterInstance(session.CharacterInstances[target.characterID])
		}
		if previous, exists := session.Assets[asset.ID]; exists {
			asset.RetentionPolicy = previous.RetentionPolicy
			asset.CreatedAt = previous.CreatedAt
			asset.OrphanSince = previous.OrphanSince
		}
		session.Assets[asset.ID] = asset
		if err = addUnsortedMedia(session, asset, request.URL.Query().Get("filename")); err != nil {
			session.Assets = oldAssets
			s.discardPreparedAssetLocked(asset.ID)
			fail(w, 400, err.Error())
			return
		}

		// A player's upload is available to that player before an assignment is
		// committed. It does not expose any other GM catalog entries.
		if !memberIsGM(currentMember) {
			owned := maps.Clone(session.MemberMedia)
			if owned == nil {
				owned = map[string]map[string]bool{}
			}
			mine := maps.Clone(owned[currentMember.ID])
			if mine == nil {
				mine = map[string]bool{}
			}
			mine[asset.ID] = true
			owned[currentMember.ID] = mine
			session.MemberMedia = owned
		}
		if staged {
			// Store an unattached immutable asset. The character edit commit will attach it.
		} else if target.characterID != "" {
			instance := cloneCharacterInstance(session.CharacterInstances[target.characterID])
			instance = WithAvatarOverride(instance, asset.ID)
			session.CharacterInstances[target.characterID] = instance
		} else {
			registry, mergeErr := MergeDefinitionRegistries(sessionRegistries(session))
			if mergeErr != nil {
				session.Assets = oldAssets
				session.MediaLibrary = oldMedia
				session.MemberMedia = oldMemberMedia
				s.discardPreparedAssetLocked(asset.ID)
				fail(w, http.StatusConflict, mergeErr.Error())
				return
			}
			candidate, sourceErr := RulesetSnapshotWithSources(session.Ruleset)
			if sourceErr != nil {
				session.Assets = oldAssets
				session.MediaLibrary = oldMedia
				session.MemberMedia = oldMemberMedia
				s.discardPreparedAssetLocked(asset.ID)
				fail(w, http.StatusConflict, sourceErr.Error())
				return
			}
			preset := clonePresetDefinition(registry.Presets[target.presetID])
			if candidate.Media == nil {
				candidate.Media = map[string]string{}
			}
			path := suggestMediaPath("preset-"+target.presetID+".png", candidate.Media)
			candidate.Media[path] = asset.ID
			preset.Artwork = path
			preset.AvatarAssetID = ""
			if preset.Source != nil {
				sourceErr = rewriteNativePresetArtwork(&candidate, map[string]string{target.presetID: path})
			} else {
				candidate.Registry.Presets[target.presetID] = preset
			}
			if sourceErr == nil {
				sourceErr = validateUnifiedDefinitionCandidate(session, candidate)
			}
			if sourceErr != nil {
				session.Assets = oldAssets
				session.MediaLibrary = oldMedia
				session.MemberMedia = oldMemberMedia
				s.discardPreparedAssetLocked(asset.ID)
				fail(w, http.StatusConflict, sourceErr.Error())
				return
			}
			session.Ruleset = candidate
			session.RegistryRevision++
		}
		if !staged {
			session.CharacterRevision++
		}
		refreshAssetOrphans(session, time.Now())
		if err = validateSessionCharacterState(session); err != nil {
			session.Assets = oldAssets
			session.MediaLibrary = oldMedia
			session.MemberMedia = oldMemberMedia
			session.Ruleset = oldRuleset
			if target.characterID != "" {
				session.CharacterInstances[target.characterID] = oldInstance
			}
			session.RegistryRevision = oldRegistryRevision
			session.CharacterRevision = oldCharacterRevision
			s.discardPreparedAssetLocked(asset.ID)
			fail(w, http.StatusConflict, err.Error())
			return
		}
		s.dirty = true
		if err = s.saveCampaignLocked(session); err != nil {
			session.Assets = oldAssets
			session.MediaLibrary = oldMedia
			session.MemberMedia = oldMemberMedia
			session.Ruleset = oldRuleset
			if target.characterID != "" {
				session.CharacterInstances[target.characterID] = oldInstance
			}
			session.RegistryRevision = oldRegistryRevision
			session.CharacterRevision = oldCharacterRevision
			s.dirty = oldDirty
			s.discardPreparedAssetLocked(asset.ID)
			fail(w, http.StatusInternalServerError, "Ошибка сохранения avatar")
			return
		}
		if staged {
			// Do not broadcast or modify any character before the atomic edit.
		} else if target.presetID != "" {
			s.publishRegistryChanged(session)
			s.refreshCharacterWatches(session, nil, true)
		} else {
			s.publishBestiaryChanged(session)
			s.publishCharacterTokens(session, map[string]bool{target.characterID: false})
			s.refreshCharacterWatches(session, map[string]bool{target.characterID: false}, false)
		}
		if session.MediaLibrary.Revision != oldMedia.Revision {
			s.publishMediaRevision(session)
		}

		reply(w, asset)
	})
}

func avatarAssetVisibleTo(session *Session, member *Member, assetID string) bool {
	asset, exists := session.Assets[assetID]
	if !exists || !raster.IsCharacterArtworkAsset(asset) {
		return false
	}
	if memberIsGM(member) || (member != nil && session.MemberMedia[member.ID][assetID]) {
		return true
	}
	registry, err := MergeDefinitionRegistries(sessionRegistries(session))
	if err != nil {
		return false
	}
	for characterID, instance := range session.CharacterInstances {
		if memberCanAccessCharacter(session, member, characterID) && (characterPortraitAsset(session, instance) == assetID || effectiveCharacterAvatar(session, instance, registry) == assetID) {
			return true
		}
	}
	return false
}

func effectiveCharacterAvatar(session *Session, instance CharacterInstance, registry EffectiveRegistry) string {
	var preset *CharacterPresetDefinition
	if p, ok := registry.Presets[instance.PresetID]; ok {
		preset = &p
	}
	return resolveCharacterArtwork(session, instance, preset, session.Ruleset).AssetID
}

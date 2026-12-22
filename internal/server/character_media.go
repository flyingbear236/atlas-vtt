package server

import (
	"encoding/json"
	"maps"
	"net/http"
	"strings"
	"time"

	defs "planar/internal/definition"
	"planar/internal/raster"
)

// Resolve dedicated character artwork from its asset ID or imported path.
func characterPortraitAsset(ss *Session, c CharacterInstance) string {
	id := c.PortraitAssetID
	if id == "" && c.PortraitPath != "" {
		id = ss.Ruleset.Media[c.PortraitPath]
	}
	if id != "" && raster.UniversalMedia(ss.Assets[id]) {
		return id
	}
	return ""
}

func (s *Server) setCharacterPortrait(w http.ResponseWriter, r *http.Request) {
	var req struct {
		CharacterID string  `json:"characterId"`
		AssetID     string  `json:"assetId"`
		Text        *string `json:"text"`
		// Preserve the current artwork, including unresolved portable paths.
		KeepImage     bool    `json:"keepImage"`
		AvatarAssetID *string `json:"avatarAssetId,omitempty"`
		ResetAvatar   bool    `json:"resetAvatar,omitempty"`
		Propagate     bool    `json:"propagate,omitempty"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil ||
		req.Text != nil && defs.ValidateText("portrait text", *req.Text, 8192, true) != nil ||
		req.ResetAvatar && req.AvatarAssetID != nil {
		fail(w, 400, "Некорректный артворк или слишком длинное описание")
		return
	}
	s.campaignHTTP(w, r, func(w http.ResponseWriter) {
		ss, m := s.auth(r)
		if !memberCanAccessCharacter(ss, m, req.CharacterID) {
			fail(w, 403, "Персонаж недоступен")
			return
		}
		old := ss.CharacterInstances[req.CharacterID]
		next := old
		if req.Text != nil {
			next.PortraitText = strings.TrimSpace(*req.Text)
		}
		if !req.KeepImage {
			if req.AssetID != "" && (!raster.UniversalMedia(ss.Assets[req.AssetID]) || !(req.AssetID == characterPortraitAsset(ss, old) || avatarAssetVisibleTo(ss, m, req.AssetID))) {
				fail(w, 403, "Изображение недоступно")
				return
			}
			next.PortraitAssetID, next.PortraitPath = req.AssetID, ""
		}
		if req.ResetAvatar && (old.AvatarAssetID != nil || old.ArtworkPath != "") {
			next = ResetAvatarOverride(next)
		}
		if avatar := req.AvatarAssetID; avatar != nil && (old.AvatarAssetID == nil || *old.AvatarAssetID != *avatar || old.ArtworkPath != "") {
			if *avatar != "" && (!raster.IsCharacterArtworkAsset(ss.Assets[*avatar]) || !avatarAssetVisibleTo(ss, m, *avatar)) {
				fail(w, 403, "Аватар недоступен")
				return
			}
			next = WithAvatarOverride(next, *avatar)
		}
		imageChanged := next.PortraitAssetID != old.PortraitAssetID || next.PortraitPath != old.PortraitPath ||
			next.AvatarAssetID != old.AvatarAssetID || next.ArtworkPath != old.ArtworkPath
		if !imageChanged && next.PortraitText == old.PortraitText {
			reply(w, map[string]any{"assetId": characterPortraitAsset(ss, old), "text": old.PortraitText})
			return
		}
		assets, rev, dirty := cloneAssetRegistry(ss.Assets), ss.CharacterRevision, s.dirty
		mutation := newCharacterMutation(ss)
		mutation.setInstance(next)
		if err := mutation.syncCollection(req.CharacterID, req.Propagate && memberIsGM(m)); err != nil {
			mutation.rollback()
			fail(w, 400, err.Error())
			return
		}
		ss.CharacterRevision++
		refreshAssetOrphans(ss, time.Now())
		s.dirty = true
		if err := s.saveCampaignLocked(ss); err != nil {
			mutation.rollback()
			ss.Assets, ss.CharacterRevision, s.dirty = assets, rev, dirty
			fail(w, 500, "Ошибка сохранения артворка")
			return
		}
		if imageChanged {
			s.publishCharacterTokens(ss, mutation.changedCharacters)
		}
		s.refreshCharacterWatches(ss, mutation.changedCharacters, false)
		s.publishBestiaryChanged(ss)
		reply(w, map[string]any{"assetId": characterPortraitAsset(ss, next), "text": next.PortraitText})
	})
}

// Only the specific loaded, visible token can expose its public handout.
// A character ID supplied by the client is never sufficient authorization.
func visibleCharacterHover(ss *Session, p *peer, tokenID string) (CharacterInstance, bool) {
	scene := ss.Scenes[p.sceneID]
	if !sceneVisible(scene, p.member) || p.playerPreview && !scene.Published {
		return CharacterInstance{}, false
	}
	token := scene.tokenAt(tokenID, time.Now())
	if token.ID == "" || !tokenLoadedForPeer(ss, p, scene, token) {
		return CharacterInstance{}, false
	}
	if visibleFloorSet(scene, currentFloorForPeer(p, scene))[tokenFloorID(scene, token)] <= 0 {
		return CharacterInstance{}, false
	}
	c, ok := ss.CharacterInstances[token.CharacterInstanceID]
	return c, ok
}

func (s *Server) sendCharacterHover(ss *Session, p *peer, c Command) {
	response := map[string]any{"type": "objectHover", "sceneId": p.sceneID, "seq": c.Seq, "id": "character:" + c.TokenID}
	if c.TokenEffects != "" {
		response["id"] = "effects:" + c.TokenID + ":" + c.TokenEffects
	}
	defer func() { s.send(p, response) }()
	if c.SceneID != p.sceneID {
		return
	}
	instance, ok := visibleCharacterHover(ss, p, c.TokenID)
	if !ok {
		return
	}
	if c.TokenEffects != "" {
		if (c.TokenEffects == "temporary" || c.TokenEffects == "all") && canInspectTokenEffects(ss, p.member, p.playerPreview, instance.ID) {
			if registry, err := MergeDefinitionRegistries(sessionRegistries(ss)); err == nil {
				viewer := *p.member
				if p.playerPreview {
					viewer.Role, viewer.GM = "player", false
				}
				response["effects"] = tokenEffectsForHover(ss, &viewer, registry, instance, c.TokenEffects)
			}
		}
		return
	}
	text := strings.TrimSpace(instance.PortraitText)
	token := ss.Scenes[p.sceneID].Tokens[c.TokenID]
	// NPC descriptions are public. Player character descriptions follow sheet access.
	if ss.auraNPC(token) || !peerUsesPlayerProjection(p) || memberOwnsPublishedCharacter(ss, p.member, instance.ID) {
		if description := strings.TrimSpace(characterDescription(effectiveCharacterConfig(instance, EffectiveRegistry{Presets: ss.Ruleset.Registry.Presets}))); description != "" && description != text {
			if text != "" {
				description += "\n\n" + text
			}
			text = description
		}
	}
	response["text"] = text
	if id := characterPortraitAsset(ss, instance); id != "" {
		response["media"] = visionHoverMedia(ss, p, id, "character", token.ID)
	} else {
		response["avatarFallback"] = true
	}
}

// Artwork is presentation metadata of the ruleset item/effect definition, not
// part of an inventory instance or its executable expressions. No binary copies.
func sheetEffectDefinitionID(id string) string { return strings.TrimPrefix(id, "effect.") }

func (s *Server) setSheetArtwork(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Kind    string `json:"kind"`
		ID      string `json:"id"`
		AssetID string `json:"assetId"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&req); err != nil {
		fail(w, 400, "Некорректный артворк")
		return
	}
	s.campaignHTTP(w, r, func(w http.ResponseWriter) {
		ss, m := s.auth(r)
		if !memberIsGM(m) {
			fail(w, 403, "Нужны права ведущего")
			return
		}
		if req.AssetID != "" && !raster.IsCharacterArtworkAsset(ss.Assets[req.AssetID]) {
			fail(w, 400, "Изображение недоступно")
			return
		}
		var dest *map[string]string
		switch req.Kind {
		case "item":
			if ss.Ruleset.Registry.Objects[req.ID] == nil {
				fail(w, 404, "Предмет не найден")
				return
			}
			dest = &ss.ItemArtwork
		case "effect":
			req.ID = sheetEffectDefinitionID(req.ID)
			if ss.Ruleset.Registry.Effects[req.ID] == nil {
				fail(w, 404, "Эффект не найден")
				return
			}
			dest = &ss.EffectArtwork
		default:
			fail(w, 400, "Неизвестный вид артворка")
			return
		}
		if (*dest)[req.ID] == req.AssetID {
			reply(w, map[string]any{"assetId": req.AssetID})
			return
		}
		old, assets, rev, dirty := *dest, cloneAssetRegistry(ss.Assets), ss.CharacterRevision, s.dirty
		next := maps.Clone(old)
		if next == nil {
			next = map[string]string{}
		}
		if req.AssetID == "" {
			delete(next, req.ID)
		} else {
			next[req.ID] = req.AssetID
		}
		*dest = next
		ss.CharacterRevision++
		refreshAssetOrphans(ss, time.Now())
		s.dirty = true
		if err := s.saveCampaignLocked(ss); err != nil {
			*dest, ss.Assets, ss.CharacterRevision, s.dirty = old, assets, rev, dirty
			fail(w, 500, "Ошибка сохранения артворка")
			return
		}
		ss.sheetArtworkRevision++
		if req.Kind == "effect" {
			for p := range s.peers {
				if p.session != ss.ID {
					continue
				}
				scene := ss.Scenes[p.sceneID]
				if !sceneVisible(scene, p.member) || p.playerPreview && !scene.Published {
					continue
				}
				floor := currentFloorForPeer(p, scene)
				hints := projectActionHints(ss, scene, floor, p.region, visionForPeer(ss, scene, p, floor), peerUsesPlayerProjection(p))
				s.send(p, map[string]any{"type": "spatialHints", "sceneId": scene.ID, "floorId": floor, "actionHints": p.trackActionHints(hints)})
			}
			for _, scene := range ss.Scenes {
				if len(scene.Areas) > 0 {
					s.publishAreaState(ss, scene)
				}
			}
		}
		s.refreshCharacterWatches(ss, nil, true)
		reply(w, map[string]any{"assetId": req.AssetID})
	})
}

// Resolve only media referenced by an accessible character. No catalog paths or
// unassigned GM resources are included in player responses.
func sheetArtworkVisibleTo(ss *Session, m *Member, assetID string) bool {
	if memberIsGM(m) {
		return true
	}
	if ss == nil || m == nil {
		return false
	}
	if len(ss.ItemArtwork) == 0 && len(ss.EffectArtwork) == 0 {
		return false
	}
	registry, err := MergeDefinitionRegistries(sessionRegistries(ss))
	if err != nil {
		return false
	}
	for cid, c := range ss.CharacterInstances {
		if !memberCanAccessCharacter(ss, m, cid) {
			continue
		}
		c = effectiveCharacterConfig(c, registry)
		for _, item := range c.Inventory {
			if ss.ItemArtwork[item.ObjectID] == assetID {
				return true
			}
			if registry.mechanics != nil {
				for _, eid := range registry.mechanics.objects[item.ObjectID].effects {
					if ss.EffectArtwork[eid] == assetID {
						return true
					}
				}
			}
		}
		for _, effect := range c.TimedEffects {
			if ss.EffectArtwork[effect.EffectID] == assetID {
				return true
			}
		}
		for _, eid := range c.EffectIDs {
			if ss.EffectArtwork[eid] == assetID {
				return true
			}
		}
	}
	return false
}

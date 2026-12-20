package server

import (
	"errors"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"planar/internal/board"
	geom "planar/internal/geometry"
	"planar/internal/raster"
)

func (s *Server) uploadAsset(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("kind") == raster.AssetKindAvatar {
		s.uploadAvatar(w, r)
		return
	}
	s.mu.Lock()
	ss, m := s.auth(r)
	sceneID := r.URL.Query().Get("scene")
	scene := ssScene(ss, sceneID)
	allowed := memberIsGM(m) && scene != nil
	var mode string
	var epoch uint64
	if allowed {
		mode, epoch = ss.CombatSceneID, scene.RealtimeMoveEpoch
	}
	s.mu.Unlock()
	if !allowed {
		fail(w, 403, "Нужны права ведущего")
		return
	}
	select {
	case s.imageJobs <- struct{}{}:
		defer func() { <-s.imageJobs }()
	default:
		fail(w, 429, "Другая карта уже обрабатывается")
		return
	}
	kind, validKind := raster.CanonicalAssetKind(r.URL.Query().Get("kind"))
	if !validKind {
		fail(w, 400, "Неизвестный тип")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, raster.UploadLimit)
	a, e := raster.PrepareCampaignMediaReader(r.Context(), s.root, r.Body)
	if e == nil {
		variant := "scene"
		if kind == raster.AssetKindToken {
			variant = "avatar.png"
		} else if r.URL.Query().Get("objectMedia") == "1" {
			variant = "artwork.png"
		}
		e = ensureUniversalPartLocked(r.Context(), s.root, a, variant)
	}
	if e != nil {
		s.mu.Lock()
		s.discardPreparedAssetLocked(a.ID)
		s.mu.Unlock()
		status := http.StatusBadRequest
		var maxBytes *http.MaxBytesError
		if errors.Is(e, raster.ErrUploadSize) || errors.As(e, &maxBytes) {
			status = http.StatusRequestEntityTooLarge
		}
		if errors.Is(e, raster.ErrVipsMissing) {
			status = http.StatusServiceUnavailable
		}
		fail(w, status, e.Error())
		return
	}
	if r.Context().Err() != nil {
		s.mu.Lock()
		s.discardPreparedAssetLocked(a.ID)
		s.mu.Unlock()
		return
	}
	a.Filename = mediaUploadFilename(r.URL.Query().Get("name"), a.Filename)
	s.preparedHTTP(w, r, a.ID, func(w http.ResponseWriter) {
		if s.stopping {
			s.discardPreparedAssetLocked(a.ID)
			fail(w, 503, "Сервер останавливается")
			return
		}
		if r.Context().Err() != nil {
			s.discardPreparedAssetLocked(a.ID)
			return
		}
		currentSession, currentMember := s.auth(r)
		if currentSession != ss || !memberIsGM(currentMember) || ss.Scenes[sceneID] != scene || ss.CombatSceneID != mode || scene.RealtimeMoveEpoch != epoch {
			s.discardPreparedAssetLocked(a.ID)
			fail(w, http.StatusConflict, "Сцена была закрыта во время загрузки")
			return
		}
		oldAsset, hadAsset := ss.Assets[a.ID]
		oldMedia := ss.MediaLibrary
		oldAssets := cloneAssetRegistry(ss.Assets)
		oldRevision, oldDirty := scene.Revision, s.dirty
		oldElements := make(map[string]SceneElement, len(scene.Elements))
		for elementID, element := range scene.Elements {
			oldElements[elementID] = element
		}
		oldFloors := make(map[string]board.Floor, len(scene.Floors))
		for floorID, floor := range scene.Floors {
			oldFloors[floorID] = floor
		}
		if hadAsset {
			a.RetentionPolicy = oldAsset.RetentionPolicy
			a.CreatedAt = oldAsset.CreatedAt
			a.OrphanSince = oldAsset.OrphanSince
		}
		ss.Assets[a.ID] = a
		if err := addUnsortedMedia(ss, a, a.Filename); err != nil {
			ss.Assets = oldAssets
			s.discardPreparedAssetLocked(a.ID)
			fail(w, 400, err.Error())
			return
		}
		var placed []SceneElement
		if kind == raster.AssetKindScene && r.URL.Query().Get("objectMedia") != "1" {
			floorID := r.URL.Query().Get("floor")
			layerID := r.URL.Query().Get("layer")
			if scene.Floors[floorID].ID == "" {
				floorID = firstFloorID(scene)
			}
			if layer := scene.Layers[layerID]; layer.ID == "" || layer.Kind != layerKindVisual || layer.FloorID != floorID {
				layerID = firstLayerID(scene, floorID)
			}
			elementID := id()
			name := strings.TrimSuffix(a.Filename, filepath.Ext(a.Filename))
			if name == "" {
				name = "Изображение"
			}
			transform := raster.Transform{Width: float64(a.Width), Height: float64(a.Height)}
			if sx, sy := r.URL.Query().Get("x"), r.URL.Query().Get("y"); sx != "" && sy != "" {
				x, xerr := strconv.ParseFloat(sx, 64)
				y, yerr := strconv.ParseFloat(sy, 64)
				if xerr == nil && yerr == nil && geom.ValidNumber(x) && geom.ValidNumber(y) {
					transform.X, transform.Y = x-transform.Width/2, y-transform.Height/2
				}
			}
			scene.Elements[elementID] = SceneElement{ID: elementID, FloorID: floorID, LayerID: layerID, AssetID: a.ID, Name: name, Transform: transform, Visible: true, Opacity: 1, Locked: scene.Layers[layerID].Locked}
			placed = append(placed, scene.Elements[elementID])
			scene.Revision++
			scene.rebuildRuntime()
		}
		refreshAssetOrphans(ss, time.Now())
		s.dirty = true
		if err := s.saveElementEdit(ss, scene, currentMember.ID, SceneElement{}, placed); err != nil {
			ss.Assets, ss.MediaLibrary = oldAssets, oldMedia
			s.discardPreparedAssetLocked(a.ID)
			scene.Elements, scene.Revision, s.dirty = oldElements, oldRevision, oldDirty
			scene.Floors = oldFloors
			scene.rebuildRuntime()

			fail(w, 500, "Ошибка сохранения")
			return
		}
		if kind == raster.AssetKindScene && r.URL.Query().Get("objectMedia") != "1" {
			s.publishSceneSnapshot(ss, sceneID)
		}
		if ss.MediaLibrary.Revision != oldMedia.Revision {
			s.publishMediaRevision(ss)
		}

		reply(w, a)
	})
}

func (s *Server) asset(w http.ResponseWriter, r *http.Request) {
	w.Header().Add("Vary", "Authorization, Cookie")
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/api/asset/"), "/")
	if len(parts) != 2 {
		http.NotFound(w, r)
		return
	}
	var asset raster.Asset
	allowed := false
	s.owned(func() {

		ss, m := s.auth(r)

		if ss != nil && m != nil {
			previewKey := r.URL.Query().Get("previewKey")
			viewKey := r.URL.Query().Get("visionKey")
			if parts[1] == "media-thumb.png" && r.URL.Query().Get("spatial") == "1" {
				scene := ss.Scenes[r.URL.Query().Get("scene")]
				if sceneVisible(scene, m) && raster.IsCharacterArtworkAsset(ss.Assets[parts[0]]) {
					for p := range s.peers {
						if p.session != ss.ID || p.member.ID != m.ID || p.sceneID != scene.ID || p.playerPreview && !scene.Published {
							continue
						}
						if scene.ObstacleSettings.FieldOfView && peerUsesPlayerProjection(p) && (viewKey == "" || p.visionAssetKey != viewKey) {
							continue
						}
						if p.areaArtwork[parts[0]] || p.wallArtwork[parts[0]] {
							allowed = true
							break
						}
					}
				}
			} else if viewKey != "" {
				for p := range s.peers {
					if p.visionAssetKey == viewKey && p.session == ss.ID && p.member.ID == m.ID &&
						p.sceneID == r.URL.Query().Get("scene") && peerUsesPlayerProjection(p) {
						allowed = rasterVisibleToPeer(ss, p, parts[0], !raster.UniversalMedia(ss.Assets[parts[0]]) || mediaPartSide(parts[1]) > 0 || parts[1] == "token.png")
						if !allowed && parts[1] == "token.png" && raster.IsCharacterArtworkAsset(ss.Assets[parts[0]]) {
							scene := ss.Scenes[p.sceneID]
							allowed = p.allowsSightAvatar(scene, parts[0]) || npcPrefetchedAsset(p, scene, parts[0])
						}
						break
					}
				}
			} else if previewKey == "" {
				a := ss.Assets[parts[0]]
				if raster.UniversalMedia(a) && mediaPartSide(parts[1]) == 0 && parts[1] != "token.png" {
					allowed = sceneRasterVisibleToAtToken(ss, m, r.URL.Query().Get("scene"), parts[0], r.URL.Query().Get("activeTokenId"))
				} else {
					allowed = assetVisibleToAtToken(ss, m, r.URL.Query().Get("scene"), parts[0], r.URL.Query().Get("activeTokenId"))
					if !allowed && (parts[1] == "media-thumb.png" || parts[1] == "artwork.png") {
						allowed = sheetArtworkVisibleTo(ss, m, parts[0])
					}
				}
			} else {
				peer := s.previewPeers[previewKey]
				if peer != nil && peer.session == ss.ID && peer.member.ID == m.ID && peer.sceneID == r.URL.Query().Get("scene") && peer.playerPreview {
					allowed = rasterVisibleToPeer(ss, peer, parts[0], !raster.UniversalMedia(ss.Assets[parts[0]]) || mediaPartSide(parts[1]) > 0 || parts[1] == "token.png")
				}
			}
		}
		if ss != nil && m != nil {
			if r.URL.Query().Get("objectEditor") == "1" && memberIsGM(m) {
				allowed = true
			}
			if !raster.UniversalMedia(ss.Assets[parts[0]]) || mediaPartSide(parts[1]) > 0 {
				grant := r.URL.Query().Get("objectGrant")
				if validObjectMediaGrant(ss, m, parts[0], grant) || s.validVisionHoverMedia(ss, m, r.URL.Query().Get("scene"), parts[0], grant) {
					allowed = true
				}
			}
		}

		if ss != nil {
			asset = ss.Assets[parts[0]]
		}
	})
	if !allowed || asset.ID == "" {
		fail(w, 403, "Ассет недоступен")
		return
	}
	name := parts[1]
	if strings.ContainsAny(name, "/\\:") || (!strings.HasSuffix(name, ".png")) {
		http.NotFound(w, r)
		return
	}
	if raster.UniversalMedia(asset) {
		requested := name
		name = universalPartName(asset, name)
		if requested == "image.png" {
			// Only the scene placement path may build a scene representation.
			if !mediaReady(s.root, asset, "scene") {
				fail(w, 404, "Представление сцены не подготовлено")
				return
			}
		} else if mediaPartSide(name) > 0 {
			if err := s.ensureUniversalPart(r.Context(), asset, name); err != nil {
				fail(w, 400, err.Error())
				return
			}
		}
	}
	if name == "avatar.png" && asset.Kind == raster.AssetKindToken {
		name = "token.png"
	} else if name == "token.png" && asset.Kind == raster.AssetKindAvatar {
		name = "avatar.png"
	}
	if r.URL.Query().Get("spatial") == "1" || r.URL.Query().Get("objectGrant") != "" || r.URL.Query().Get("objectEditor") != "" || r.URL.Query().Get("visionKey") != "" {
		w.Header().Set("Cache-Control", "private, no-store")
	} else {
		w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	}
	http.ServeFile(w, r, filepath.Join(s.root, "assets", parts[0], name))
}

package server

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	defs "planar/internal/definition"
	geom "planar/internal/geometry"
	"planar/internal/raster"
	"planar/internal/rulesource"
)

// Scene objects reuse the visual element identity and raster representation.
// The interaction payload is immutable after publication; edits replace it.
type ObjectMessage struct {
	Text         string `json:"text,omitempty"`
	ImageAssetID string `json:"imageAssetId,omitempty"`
}

type ObjectReaction struct {
	Any        ObjectMessage            `json:"any,omitempty"`
	Outcomes   map[string]ObjectMessage `json:"outcomes,omitempty"`
	Conditions map[string]string        `json:"conditions,omitempty"`
}

type ObjectInteraction struct {
	Item             *InventoryItem            `json:"item,omitempty"`
	Pickup           bool                      `json:"pickup,omitempty"`
	AvailableActions []string                  `json:"availableActions,omitempty"`
	Attributes       map[string]any            `json:"attributes,omitempty"`
	Disabled         bool                      `json:"disabled,omitempty"`
	Hover            ObjectMessage             `json:"hover,omitempty"`
	Reactions        map[string]ObjectReaction `json:"reactions,omitempty"`
}

type ObjectGlowSettings struct {
	Mode               string `json:"mode"`
	Color              string `json:"color"`
	OcclusionThreshold int    `json:"occlusionThreshold"`
}

func normalizedObjectGlow(g ObjectGlowSettings) ObjectGlowSettings {
	if g.Mode == "" {
		g.Mode, g.Color = "hover", "#ffbc93"
	}
	if g.OcclusionThreshold == 0 {
		g.OcclusionThreshold = 85
	}
	return g
}

func validObjectGlow(g ObjectGlowSettings) bool {
	if g.OcclusionThreshold < 1 || g.OcclusionThreshold > 100 {
		return false
	}
	if g.Mode != "always" && g.Mode != "hover" && g.Mode != "never" {
		return false
	}
	if len(g.Color) != 7 || g.Color[0] != '#' {
		return false
	}
	_, err := hex.DecodeString(g.Color[1:])
	return err == nil
}

func activeObject(e SceneElement) bool { return e.Interaction != nil && !e.Interaction.Disabled }

func objectName(e SceneElement) string {
	if name := strings.TrimSpace(e.Name); name != "" {
		return name
	}
	return "Объект"
}

func projectObjectElement(e SceneElement) SceneElement {
	// Neither snapshots nor incremental scene deltas carry unrevealed messages.
	if e.Interaction != nil {
		e.Interaction = &ObjectInteraction{Disabled: e.Interaction.Disabled, Pickup: e.Interaction.Item != nil, AvailableActions: objectActionIDs(e.Interaction)}
	}
	return e
}

func objectMediaIDs(i *ObjectInteraction) []string {
	if i == nil {
		return nil
	}
	ids := []string{}
	add := func(m ObjectMessage) {
		if m.ImageAssetID != "" {
			ids = append(ids, m.ImageAssetID)
		}
	}
	add(i.Hover)
	for _, r := range i.Reactions {
		add(r.Any)
		for _, m := range r.Outcomes {
			add(m)
		}
	}
	return ids
}

func validateObjectInteraction(ss *Session, i *ObjectInteraction) error {
	if i == nil {
		return nil
	}
	if i.Item != nil || i.Pickup {
		return errGroundEdit
	}
	if len(i.AvailableActions) > 0 {
		return fmt.Errorf("Список доступных действий вычисляется сервером")
	}
	if len(i.Reactions) > 512 {
		return fmt.Errorf("Слишком много реакций объекта")
	}
	total, slots := 0, 0
	validate := func(m ObjectMessage) error {
		total += len(m.Text) + len(m.ImageAssetID)
		if utf8.RuneCountInString(m.Text) > 8192 || !utf8.ValidString(m.Text) || total > 256<<10 {
			return fmt.Errorf("Слишком длинное описание объекта")
		}
		if m.ImageAssetID != "" {
			a, ok := ss.Assets[m.ImageAssetID]
			if !ok || !raster.IsSceneRasterKind(a.Kind) {
				return fmt.Errorf("Изображение реакции не найдено")
			}
		}
		return nil
	}
	if err := validate(i.Hover); err != nil {
		return err
	}
	for key, r := range i.Reactions {
		total += len(key)
		slots += 1 + len(r.Outcomes) + len(r.Conditions)
		if slots > 2048 {
			return fmt.Errorf("Слишком много настроек исходов объекта")
		}
		if key == "" || len(key) > 512 {
			return fmt.Errorf("Некорректный ID действия")
		}
		if len(r.Outcomes) > maxActionSteps*maxBranchOutcomes || len(r.Conditions) > maxActionSteps*maxBranchOutcomes {
			return fmt.Errorf("Слишком много исходов объекта")
		}
		if err := validate(r.Any); err != nil {
			return err
		}
		for id, m := range r.Outcomes {
			total += len(id)
			if !validObjectOutcomeKey(id) {
				return fmt.Errorf("Некорректный исход объекта")
			}
			if err := validate(m); err != nil {
				return err
			}
		}
		for id, formula := range r.Conditions {
			if !validObjectOutcomeKey(id) || len(formula) > 4096 {
				return fmt.Errorf("Некорректная формула исхода")
			}
			total += len(id) + len(formula)
			if total > 256<<10 {
				return fmt.Errorf("Слишком большой объём настроек объекта")
			}
			root, err := parseExpression(formula)
			if err != nil {
				return err
			}
			program, err := checkExpression(root, func(path []string) (exprType, error) {
				if path[0] == "target" {
					if len(path) == 2 && (path[1] == "name" || path[1] == "id") {
						return exprText, nil
					}
					if len(path) == 3 && path[1] == "object" {
						if raw, ok := i.Attributes[path[2]]; ok {
							v, err := exprScalar(raw)
							return v.typ, err
						}
						return "", fmt.Errorf("Неизвестная характеристика объекта %q", path[2])
					}
					return "", fmt.Errorf("Некорректное поле объекта")
				}
				switch path[0] {
				case "roll", "var", "result", "stat", "actor", "source":
					return exprDynamic, nil
				}
				return "", fmt.Errorf("Неизвестная ссылка в формуле: %s", rulesource.Path(path))
			}, false)
			if err != nil {
				return err
			}
			if !exprFits(program.Type, exprBool) {
				return fmt.Errorf("Условие исхода должно быть логическим")
			}
			if plan, ok := ss.Ruleset.actionPlans[key]; ok {
				found := false
				for _, option := range plan.objectOutcomeOptions() {
					if outcomeKey(option.StepID, option.ID) == id && option.Conditional {
						found = true
						break
					}
				}
				if !found {
					return fmt.Errorf("Исход %q не имеет изменяемого условия", id)
				}
			}
		}
	}
	if total > 256<<10 {
		return fmt.Errorf("Слишком большой объём настроек объекта")
	}
	return validateObjectAttributes(i.Attributes)
}

func nonemptyObjectMessage(m ObjectMessage) bool {
	return strings.TrimSpace(m.Text) != "" || m.ImageAssetID != ""
}

func validObjectOutcomeKey(key string) bool {
	step, id, ok := strings.Cut(key, "/")
	return ok && !strings.Contains(id, "/") && defs.ValidateID(step) == nil && defs.ValidateID(id) == nil
}

func validateObjectAttributes(attributes map[string]any) error {
	if len(attributes) > 128 {
		return fmt.Errorf("Слишком много характеристик объекта")
	}
	for key, raw := range attributes {
		if defs.ValidateID(key) != nil {
			return fmt.Errorf("Некорректная характеристика объекта")
		}
		if text, ok := raw.(string); ok && len(text) > 4096 {
			return fmt.Errorf("Слишком длинная характеристика объекта")
		}
		if n, ok := raw.(float64); ok && math.Abs(n) > 9007199254740991 {
			return fmt.Errorf("Число превышает безопасный диапазон JSON")
		}
		if _, err := exprScalar(raw); err != nil {
			return err
		}
	}
	return nil
}

func objectReaction(e SceneElement, action string, outcomes []ActionOutcome) ObjectMessage {
	if e.Interaction != nil {
		r := e.Interaction.Reactions[action]
		// Prefer the last published matching outcome; Any is a fallback, as before.
		for i := len(outcomes) - 1; i >= 0; i-- {
			o := outcomes[i]
			m := r.Outcomes[outcomeKey(o.StepID, o.ID)]
			if nonemptyObjectMessage(m) {
				m.Text = strings.TrimSpace(m.Text)
				return m
			}
		}
		if nonemptyObjectMessage(r.Any) {
			m := r.Any
			m.Text = strings.TrimSpace(m.Text)
			return m
		}
	}
	return ObjectMessage{Text: objectName(e) + " молчит."}
}

func (a actionAudience) seesObjectOnFloor(id string) bool {
	if a.scene == nil || !sceneVisible(a.scene, a.peer.member) || a.peer.playerPreview && !a.scene.Published {
		return false
	}
	e, ok := a.scene.Elements[id]
	if !ok || !activeObject(e) || !a.scene.ensureRuntime().elementPublic(e) {
		return false
	}
	// The selected floor and its composed floors are shared with the renderer.
	if alpha, ok := visibleFloorSet(a.scene, currentFloorForPeer(a.peer, a.scene))[e.FloorID]; !ok || alpha <= 0 {
		return false
	}
	return a.vision.seesElement(e)
}

func (a actionAudience) seesObject(id string) bool {
	return a.seesObjectOnFloor(id) && a.peer.region != nil && elementIntersectsRegion(a.scene.Elements[id], *a.peer.region)
}

func (a actionAudience) seesHistoricalTarget(ref ActionInstanceRef) bool {
	if ref.DoorID != "" {
		return a.seesDoor(ref, false)
	}
	if ref.ElementID != "" {
		return a.seesObjectOnFloor(ref.ElementID)
	}
	return a.seesCharacter(ref.CharacterID, ref.ItemID != "")
}

// Target visibility uses the same floor composition as the map. Render bounds
// are tested against the entire token circle, so a partially clipped token
// remains targetable. Raster occlusion is checked by the client at the click.
func tokenIntersectsTargetBounds(token Token, bounds *geom.Polygon) bool {
	if bounds == nil || geom.PointInPolygon(*bounds, geom.ScenePoint{X: token.X, Y: token.Y}) {
		return true
	}
	for _, ring := range append([][]geom.ScenePoint{bounds.Outer}, bounds.Holes...) {
		for i, a := range ring {
			b := ring[(i+1)%len(ring)]
			dx, dy := b.X-a.X, b.Y-a.Y
			length := dx*dx + dy*dy
			if length == 0 {
				continue
			}
			u := math.Max(0, math.Min(1, ((token.X-a.X)*dx+(token.Y-a.Y)*dy)/length))
			if math.Hypot(token.X-a.X-u*dx, token.Y-a.Y-u*dy) < token.Size/2 {
				return true
			}
		}
	}
	return false
}

func (a actionAudience) seesActionTarget(ref ActionInstanceRef) bool {
	if ref.DoorID != "" {
		return a.seesDoor(ref, true)
	}
	if ref.ElementID != "" {
		return ref.CharacterID == "" && ref.ItemID == "" && a.seesObject(ref.ElementID)
	}
	if !a.seesCharacter(ref.CharacterID, ref.ItemID != "") {
		return false
	}
	floors := visibleFloorSet(a.scene, currentFloorForPeer(a.peer, a.scene))
	for link := range a.session.characterReferences[ref.CharacterID] {
		if link.SceneID != a.scene.ID {
			continue
		}
		t := a.scene.tokenAt(link.TokenID, a.at)
		if t.ID == "" || t.CharacterInstanceID != ref.CharacterID || !tokenVisibleToPeer(a.peer, t) || t.Opacity <= 0 {
			continue
		}
		if !a.seesActionToken(t, false) {
			continue
		}
		floorID := tokenFloorID(a.scene, t)
		if floors[floorID] <= 0 {
			continue
		}
		if ref.ItemID != "" && !peerCanControlToken(a.peer, t) {
			continue
		}
		if peerUsesPlayerProjection(a.peer) && !renderAllowsToken(a.scene.Floors[floorID], t) {
			continue
		}
		return true
	}
	return false
}

// Short-lived capabilities are signed by a process-local secret unknown to all
// campaign members. They are scoped to one authenticated member and one asset.
var objectMediaSecret = func() [32]byte {
	var key [32]byte
	if _, err := rand.Read(key[:]); err != nil {
		panic(err)
	}
	return key
}()

func objectGrantMAC(ss *Session, m *Member, assetID, expiry string) []byte {
	h := hmac.New(sha256.New, objectMediaSecret[:])
	fmt.Fprintf(h, "%s\x00%s\x00%s\x00%s", ss.ID, m.ID, assetID, expiry)
	return h.Sum(nil)
}

func objectMediaPayload(ss *Session, m *Member, assetID string) map[string]any {
	a, ok := ss.Assets[assetID]
	if !ok {
		return nil
	}
	expiry := strconv.FormatInt(time.Now().Add(5*time.Minute).Unix(), 10)
	return map[string]any{"asset": raster.PublicAsset(a), "grant": expiry + "." + hex.EncodeToString(objectGrantMAC(ss, m, assetID, expiry))}
}

func validObjectMediaGrant(ss *Session, m *Member, assetID, grant string) bool {
	expiry, signature, ok := strings.Cut(grant, ".")
	if !ok || len(signature) != 64 {
		return false
	}
	until, err := strconv.ParseInt(expiry, 10, 64)
	if err != nil || until < time.Now().Unix() {
		return false
	}
	raw, err := hex.DecodeString(signature)
	return err == nil && hmac.Equal(raw, objectGrantMAC(ss, m, assetID, expiry))
}

func visionHoverMedia(ss *Session, p *peer, assetID, kind, targetID string) map[string]any {
	scene := ss.Scenes[p.sceneID]
	if scene == nil || !scene.ObstacleSettings.FieldOfView || !peerUsesPlayerProjection(p) {
		return objectMediaPayload(ss, p.member, assetID)
	}
	a, ok := ss.Assets[assetID]
	if !ok {
		return nil
	}
	if p.visionAssetKey == "" {
		p.visionAssetKey = id()
	}
	expiry := strconv.FormatInt(time.Now().Add(5*time.Minute).Unix(), 10)
	scope := strings.Join([]string{"vision", p.visionAssetKey, kind, base64.RawURLEncoding.EncodeToString([]byte(targetID)), expiry}, ".")
	return map[string]any{"asset": raster.PublicAsset(a), "grant": scope + "." + hex.EncodeToString(objectGrantMAC(ss, p.member, assetID, scope))}
}

func (s *Server) validVisionHoverMedia(ss *Session, m *Member, sceneID, assetID, grant string) bool {
	parts := strings.Split(grant, ".")
	if len(parts) != 6 || parts[0] != "vision" || len(parts[5]) != 64 {
		return false
	}
	until, err := strconv.ParseInt(parts[4], 10, 64)
	if err != nil || until < time.Now().Unix() {
		return false
	}
	signature, err := hex.DecodeString(parts[5])
	if err != nil || !hmac.Equal(signature, objectGrantMAC(ss, m, assetID, strings.Join(parts[:5], "."))) {
		return false
	}
	target, err := base64.RawURLEncoding.DecodeString(parts[3])
	if err != nil {
		return false
	}
	for p := range s.peers {
		if p.visionAssetKey != parts[1] || p.session != ss.ID || p.member.ID != m.ID || p.sceneID != sceneID {
			continue
		}
		switch parts[2] {
		case "character":
			c, ok := visibleCharacterHover(ss, p, string(target))
			return ok && characterPortraitAsset(ss, c) == assetID
		case "object":
			if !audienceForAction(ss, p).seesObject(string(target)) {
				return false
			}
			return ss.Scenes[sceneID].Elements[string(target)].Interaction.Hover.ImageAssetID == assetID
		}
	}
	return false
}

func (s *Server) sendObjectHover(ss *Session, p *peer, c Command) {
	response := map[string]any{"type": "objectHover", "sceneId": p.sceneID, "seq": c.Seq, "id": c.Element.ID}
	defer func() { s.send(p, response) }()
	if c.SceneID != p.sceneID || !audienceForAction(ss, p).seesObject(c.Element.ID) {
		return
	}
	e := ss.Scenes[p.sceneID].Elements[c.Element.ID]
	response["text"] = e.Interaction.Hover.Text
	if assetID := e.Interaction.Hover.ImageAssetID; assetID != "" {
		response["media"] = visionHoverMedia(ss, p, assetID, "object", e.ID)
	}
}

func (s *Server) readSceneObject(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	s.campaignHTTP(w, r, func(w http.ResponseWriter) {
		ss, m := s.auth(r)
		if ss == nil || !memberIsGM(m) {
			fail(w, 403, "Нужны права ведущего")
			return
		}
		scene := ss.Scenes[r.URL.Query().Get("scene")]
		if scene == nil {
			fail(w, 404, "Сцена не найдена")
			return
		}
		e, ok := scene.Elements[r.URL.Query().Get("id")]
		if !ok {
			fail(w, 404, "Элемент не найден")
			return
		}
		actions := sceneObjectActionOptions(ss.Ruleset)
		assets := map[string]raster.Asset{}
		for _, id := range append(objectMediaIDs(e.Interaction), e.AssetID) {
			if a, ok := ss.Assets[id]; ok {
				assets[id] = raster.PublicAsset(a)
			}
		}
		reply(w, map[string]any{"element": e, "actions": actions, "assets": assets})
	})
}

func (s *Server) setObjectGlow(w http.ResponseWriter, r *http.Request) {
	var g ObjectGlowSettings
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&g) != nil || !validObjectGlow(g) {
		fail(w, 400, "Некорректные настройки подсветки")
		return
	}
	s.campaignHTTP(w, r, func(w http.ResponseWriter) {
		ss, m := s.auth(r)
		if ss == nil || !memberIsGM(m) {
			fail(w, 403, "Нужны права ведущего")
			return
		}
		old, rev, dirty := ss.ObjectGlow, ss.CampaignRevision, s.dirty
		ss.ObjectGlow = g
		ss.CampaignRevision++
		s.dirty = true
		if err := s.saveCampaignLocked(ss); err != nil {
			ss.ObjectGlow, ss.CampaignRevision, s.dirty = old, rev, dirty
			fail(w, 500, "Ошибка сохранения")
			return
		}
		for p := range s.peers {
			if p.session == ss.ID {
				s.send(p, map[string]any{"type": "objectGlowChanged", "objectGlow": g, "campaignRevision": ss.CampaignRevision})
			}
		}
		reply(w, g)
	})
}

// Matrix edits use HTTP because a full set of reactions can exceed the WS
// command limit. Geometry and interaction toggles keep the normal scene path.
func (s *Server) saveSceneObject(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name        string             `json:"name"`
		AssetID     string             `json:"assetId"`
		Interaction *ObjectInteraction `json:"interaction"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2<<20))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&req); err != nil || req.Interaction == nil || utf8.RuneCountInString(req.Name) > 120 {
		fail(w, 400, "Некорректные настройки объекта")
		return
	}
	s.campaignHTTP(w, r, func(w http.ResponseWriter) {
		ss, m := s.auth(r)
		if ss == nil || !memberIsGM(m) {
			fail(w, 403, "Нужны права ведущего")
			return
		}
		scene := ss.Scenes[r.URL.Query().Get("scene")]
		if scene == nil {
			fail(w, 404, "Сцена не найдена")
			return
		}
		old, ok := scene.Elements[r.URL.Query().Get("id")]
		if !ok {
			fail(w, 404, "Элемент не найден")
			return
		}
		a, ok := ss.Assets[req.AssetID]
		if req.AssetID != "" && (!ok || !raster.IsSceneRasterKind(a.Kind)) {
			fail(w, 400, "Изображение не найдено")
			return
		}
		if raster.UniversalMedia(a) && !mediaReady(s.root, a, "scene") {
			fail(w, 400, "Представление сцены не подготовлено")
			return
		}
		if groundItem(old) != nil {
			fail(w, 400, errGroundEdit.Error())
			return
		}
		if err := validateObjectInteraction(ss, req.Interaction); err != nil {
			fail(w, 400, err.Error())
			return
		}
		next := old
		next.Name = strings.TrimSpace(req.Name)
		if next.Name == "" {
			next.Name = objectName(old)
		}
		next.AssetID = req.AssetID
		next.Interaction = req.Interaction
		if !ss.validAnchorEdit(scene, old.ID, next) {
			fail(w, 400, errAnchorEdit.Error())
			return
		}
		oldAssets := make(map[string]raster.Asset, len(ss.Assets))
		for k, v := range ss.Assets {
			oldAssets[k] = v
		}
		oldRevision, oldDirty := scene.Revision, s.dirty
		scene.Elements[next.ID] = next
		scene.Revision++
		refreshAssetOrphans(ss, time.Now())
		scene.applyElementRuntimeChange(old, true, next, true)
		s.dirty = true
		if err := s.saveElementEdit(ss, scene, m.ID, old, []SceneElement{next}); err != nil {
			scene.Elements[old.ID] = old
			scene.Revision = oldRevision
			ss.Assets = oldAssets
			s.dirty = oldDirty
			scene.rebuildRuntime()
			fail(w, 500, "Ошибка сохранения объекта")
			return
		}
		s.publishElement(ss, scene.ID, old, true, next, true, false)
		reply(w, map[string]any{"element": projectObjectElement(next), "revision": scene.Revision})
	})
}

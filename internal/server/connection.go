package server

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"runtime"
	"strings"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"

	"planar/internal/diagnostics"
	geom "planar/internal/geometry"
	"planar/internal/maptools"
	"planar/internal/raster"
	"planar/internal/vision"
)

type peer struct {
	npcRecording                 *npcRecording
	wallScene                    *Scene
	wallEditorSession            string
	invalidated                  bool
	queuedBytes                  *atomic.Int64
	owner                        *Server
	sightArtwork                 sightArtwork
	npcPlans                     map[string]npcSentPlan
	npcPlanDelta                 bool
	npcClockAt                   time.Time
	npcDiagnosticAt              time.Time
	wsIn, wsOut, npcOut          uint64
	motionSource                 string
	conn                         *websocket.Conn
	member                       *Member
	session                      string
	out                          chan any
	sceneID                      string
	floorID                      string
	activeTokenID                string
	region                       *SceneRegion
	delivery                     uint64
	playerPreview                bool
	previewFogDisabled           bool
	playerDetails                bool
	previewRevision              uint64
	previewAssetKey              string
	visionMode                   string
	visionAssetKey               string
	previewChoicesSent           bool
	vision                       *peerVision
	visionSent                   *peerVision
	cones                        *coneSubscription
	fog                          *fogSubscription
	memorySent                   map[string]memoryMark
	predictionGeometrySent       *visionPredictionGeometry
	predictionGeometryPublicSent bool
	visionTokens                 map[string]Token
	visionElements               map[string]SceneElement
	areaContours                 map[string]*geom.ScenePoint
	wallArtwork, areaArtwork     previewArtwork
	characterID                  string
	characterWatch               uint64
	characterDelta               bool
	characterBaseline            *characterSnapshot
	movementPreviewAt            time.Time
	mapEventAt                   time.Time
	mapSyncAt                    time.Time
	mapEventBudget               float64
	mapSender                    string
	inkGesture, inkEntry         string
}

func reply(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, code int, msg string) {
	if b, ok := w.(*campaignResponse); ok {
		b.reason = msg
	}
	if d, ok := w.(*diagnosticHTTPWriter); ok {
		d.failureReason = msg
	}
	http.Error(w, msg, code)
}

func (s *Server) auth(r *http.Request) (*Session, *Member) {
	return s.authorizeSession(r, s.sessions[r.URL.Query().Get("session")])
}
func (s *Server) authorizeSession(r *http.Request, ss *Session) (*Session, *Member) {
	if ss == nil {
		return nil, nil
	}
	authorization := r.Header.Get("Authorization")
	if memberID, ok := strings.CutPrefix(authorization, "Atlas-Member "); ok {
		if m := s.playerMember(r, ss, memberID); m != nil {
			return ss, m
		}
		return nil, nil
	}
	if key := strings.TrimPrefix(authorization, "Bearer "); key != "" {
		if m := ss.Members[ss.Keys[key]]; m != nil && !m.Revoked {
			return ss, m
		}
	}
	return nil, nil
}

// Low-priority map gestures can be dropped. Reliable messages instead
// disconnect a saturated subscriber so it can recover with a fresh view.
func (p *peer) enqueue(v any) bool {
	message := v
	var size int64
	if p.conn != nil {
		data, err := json.Marshal(v)
		if err != nil {
			return false
		}
		size = int64(len(data))
		if p.queuedBytes.Add(size) > 16<<20 {
			p.queuedBytes.Add(-size)
			return false
		}
		v = data
	}
	select {
	case p.out <- v:
		p.wsOut += uint64(size)
		if recording := p.npcRecording; recording != nil {
			recording.sent(message)
		}
		// A periodic tick can publish many damage updates in one actor call.
		// On one P let the socket writer run before the next burst fills the
		// bounded channel. A slow subscriber still hits the ordinary limits.
		if queued := len(p.out); p.conn != nil && queued >= cap(p.out)/2 && queued%16 == 0 {
			runtime.Gosched()
		}
		return true
	default:
		if size != 0 {
			p.queuedBytes.Add(-size)
		}
		return false
	}
}

func (s *Server) send(p *peer, v any) {
	if p.invalidated {
		return
	}
	v = diagnosticWire(v)
	if p.enqueue(v) {
		s.diagnosticOutgoing(p, v)
		return
	}
	s.diagnostic(slog.LevelError, "websocket.queue_full", "campaign", p.session)
	if p.conn != nil {
		p.conn.Close()
	}
}

func (p *peer) invalidate() {
	p.invalidated = true
	p.fog = nil
	p.conn.Close()
}

func (s *Server) publishPresence(ss *Session, changed *Member, online bool, except *peer) {
	for p := range s.peers {
		if p == except || p.session != ss.ID {
			continue
		}
		s.send(p, map[string]any{"type": "presence", "member": *changed, "online": online})
	}
}

func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 16384)
	if json.NewDecoder(r.Body).Decode(v) != nil {
		fail(w, 400, "Некорректный запрос")
		return false
	}
	return true
}

func (s *Server) create(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name       string
		UseAccount bool
		Cover      string
	}
	if !decode(w, r, &req) {
		return
	}
	if req.UseAccount && !allowPlayerRequest(w, r) {
		return
	}
	if !coverPreset(req.Cover, false) {
		fail(w, 400, "Неизвестный пресет обложки")
		return
	}
	if len([]rune(req.Name)) > 120 {
		fail(w, 400, "Слишком длинное название")
		return
	}
	s.mu.Lock()
	if s.stopping {
		s.mu.Unlock()
		fail(w, 503, "Сервер останавливается")
		return
	}
	var owner *playerAccount
	m := &Member{ID: id(), Name: "Ведущий", Role: "gm", GM: true}
	keys := make(map[string]string)
	if req.UseAccount {
		owner = s.playerFromCookie(r)
		if owner == nil {
			s.mu.Unlock()
			fail(w, http.StatusUnauthorized, "Войдите снова, чтобы создать кампанию")
			return
		}
		if !owner.canCreateCampaigns() {
			s.mu.Unlock()
			fail(w, http.StatusForbidden, "Вашему аккаунту не разрешено создавать кампании")
			return
		}
		m.Name = owner.Name
	} else {
		if len(s.players.Accounts) != 0 {
			s.mu.Unlock()
			fail(w, http.StatusUnauthorized, "Войдите, чтобы создать кампанию")
			return
		}
		m.Secret = id()
		keys[m.Secret] = m.ID
	}
	sceneID := id()
	scene := newScene(sceneID, "Сцена 1")
	scene.Published = true
	ss := &Session{
		ID: id(), Name: req.Name, Cover: req.Cover, Invite: id(), Members: map[string]*Member{m.ID: m}, Keys: keys,
		Assets: map[string]raster.Asset{}, CampaignRevision: 1, RegistryRevision: 1, CharacterRevision: 1, LibraryRevision: 1, DefinitionOperations: map[string]DefinitionOperationReceipt{}, Scenes: map[string]*Scene{sceneID: scene},
		Ruleset:            cloneRulesetSnapshot(s.defaultRuleset),
		CombatSettings:     maptools.CombatSettings{ActionRollMode: "manual", TurnIndicator: "arrow"},
		VisionVisual:       &vision.VisionVisualSettings{SoftEdges: true, EntityFade: true, ShapeMode: 3, NearRadius: 1.4, ShapeOffset: .3, RevealMS: 0, CombatMoveMS: 180},
		CharacterInstances: map[string]CharacterInstance{}, characterReferences: map[string]map[CharacterTokenReference]struct{}{},
	}
	if len(ss.Ruleset.Characters) != 0 {
		registry, err := MergeDefinitionRegistries(sessionRegistries(ss))
		if err == nil {
			ss.CharacterInstances, err = seedRulesetCharacters(nil, nil, ss.Ruleset, registry)
		}
		if err != nil {
			s.mu.Unlock()
			fail(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	if ss.Name == "" {
		ss.Name = "Новая история"
	}
	oldDirty := s.dirty
	s.sessions[ss.ID] = ss
	if owner != nil {
		owner.Members[ss.ID] = m.ID
	}
	s.dirty = true
	if s.saveAccessLocked(ss) != nil {
		delete(s.sessions, ss.ID)
		if owner != nil {
			delete(owner.Members, ss.ID)
		}
		s.dirty = oldDirty
		s.mu.Unlock()
		fail(w, 500, "Ошибка сохранения")
		return
	}
	s.mu.Unlock()
	s.diagnostic(slog.LevelInfo, "campaign.created", "campaign", ss.ID, "scenes", 1)
	w.Header().Set("Cache-Control", "no-store")
	if owner != nil {
		card := ss.lobbyCard(m)
		card.Member, card.CanDelete = m.ID, true
		reply(w, card)
		return
	}
	reply(w, map[string]any{"session": ss.ID, "key": m.Secret, "invite": ss.Invite})
}

func (s *Server) join(w http.ResponseWriter, r *http.Request) {
	var req struct{ Session, Invite, Name string }
	if !decode(w, r, &req) {
		return
	}
	s.mu.Lock()
	if s.stopping {
		s.mu.Unlock()
		fail(w, 503, "Сервер останавливается")
		return
	}
	ss := s.sessions[req.Session]
	if ss == nil || ss.Invite != req.Invite {
		s.mu.Unlock()
		fail(w, 403, "Приглашение недействительно")
		return
	}
	if len(req.Name) > 80 || strings.TrimSpace(req.Name) == "" {
		s.mu.Unlock()
		fail(w, 400, "Укажите имя до 80 символов")
		return
	}
	m := &Member{ID: id(), Name: req.Name, Role: "player", Secret: id()}
	oldRevision, oldDirty := ss.CampaignRevision, s.dirty
	ss.Members[m.ID] = m
	ss.Keys[m.Secret] = m.ID
	ss.CampaignRevision++
	s.dirty = true
	if s.saveCampaignLocked(ss) != nil {
		delete(ss.Members, m.ID)
		delete(ss.Keys, m.Secret)
		ss.CampaignRevision, s.dirty = oldRevision, oldDirty
		s.mu.Unlock()
		fail(w, 500, "Ошибка сохранения")
		return
	}
	s.mu.Unlock()
	reply(w, map[string]string{"session": ss.ID, "key": m.Secret})
}

var upgrader = websocket.Upgrader{ReadBufferSize: 4096, WriteBufferSize: 4096, CheckOrigin: webSocketOriginAllowed}

const maxWebSocketMessageBytes = 16 << 10

func (s *Server) ws(w http.ResponseWriter, r *http.Request) {
	c, e := upgrader.Upgrade(w, r, nil)
	if e != nil {
		return
	}
	defer c.Close()
	c.SetReadLimit(maxWebSocketMessageBytes)
	c.SetReadDeadline(time.Now().Add(10 * time.Second))
	var hello struct {
		Session      string
		Key          string
		Member       string
		NPCPlanDelta string
	}
	if c.ReadJSON(&hello) != nil {
		s.diagnostic(slog.LevelWarn, "websocket.handshake_failed")
		return
	}
	if s.hub != nil {
		if head := s.hub.accessHead(hello.Session); head != nil {
			var member *Member
			if hello.Key != "" {
				member = head.Members[head.Keys[hello.Key]]
			} else {
				member = s.hub.accessServer().playerMember(r, head, hello.Member)
			}
			if member == nil || member.Revoked {
				s.diagnostic(slog.LevelWarn, "websocket.auth_failed")
				c.WriteJSON(map[string]string{"type": "fatal", "message": "Нет доступа к кампании"})
				return
			}
		}
		a, err := s.hub.acquire(hello.Session)
		if err != nil {
			if err == errUnknownCampaign {
				s.diagnostic(slog.LevelWarn, "websocket.unknown_campaign")
				c.WriteJSON(map[string]string{"type": "fatal", "message": "Сессия удалена или не существует"})
			} else {
				s.noteLoadError(err)
				busySocket(c)
			}
			return
		}
		defer a.release()
		s = a.local
	}
	var ss *Session
	var m *Member
	var p *peer
	var player *playerAccount
	var playerVersion string
	var playerExpiry int64
	var reason string
	s.owned(func() {
		ss = s.sessions[hello.Session]
		if ss == nil {
			reason = "Сессия удалена или не существует"
			return
		}
		if hello.Key != "" {
			m = ss.Members[ss.Keys[hello.Key]]
		} else if hello.Member != "" {
			player, _, playerExpiry = s.playerSession(r)
			m = player.member(ss, hello.Member)
			if m != nil {
				playerVersion = player.Version
			}
		}

		if m == nil || m.Revoked {
			s.diagnostic(slog.LevelWarn, "websocket.auth_failed")
			reason = "Нет доступа к кампании. Вернитесь к списку кампаний и войдите снова"
			return
		}
		if s.stopping {
			return
		}
		p = &peer{wallEditorSession: id(), queuedBytes: new(atomic.Int64), owner: s, conn: c, member: m, session: ss.ID, out: make(chan any, 128), previewRevision: 1}
		p.npcPlanDelta = hello.NPCPlanDelta == "v1"
		s.peerWG.Add(1)
		s.peers[p] = true
		if ss.sim == nil {
			s.startSimulation(ss, time.Now())
		} else {
			s.refreshSimulation(ss, time.Now())
		}
		s.diagnostic(slog.LevelInfo, "websocket.connected", "campaign", p.session)
		s.send(p, s.snapshotCampaign(ss, p.member))
		if s.storageDegraded {
			s.send(p, map[string]string{"type": "storageError", "message": storageDegradedMessage})
		}
		s.publishPresence(ss, m, true, p)
	})
	if p == nil {
		if reason != "" {
			c.WriteJSON(map[string]string{"type": "fatal", "message": reason})
		}
		return
	}
	defer s.peerWG.Done()
	defer s.owned(func() {
		delete(s.previewPeers, p.previewAssetKey)
		delete(s.peers, p)
		if !s.stopping && s.sessions[ss.ID] == ss {
			s.refreshSimulation(ss, time.Now())
		}
		if p.npcRecording != nil {
			s.finishNPCRecording(ss, p, "disconnect")
		}
		s.leaveWallEditor(ss, p)
		s.diagnostic(slog.LevelInfo, "websocket.disconnected", "campaign", p.session)
		if s.sessions[ss.ID] != ss {
			return
		}
		stillOnline := false
		for other := range s.peers {
			if other.session == ss.ID && other.member.ID == m.ID {
				stillOnline = true
				break
			}
		}
		s.publishPresence(ss, m, stillOnline, nil)
	})
	done := make(chan struct{})
	defer close(done)
	go func() {
		ticker := time.NewTicker(20 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case v := <-p.out:
				c.SetWriteDeadline(time.Now().Add(10 * time.Second))
				data := v.([]byte)
				p.queuedBytes.Add(-int64(len(data)))
				if c.WriteMessage(websocket.TextMessage, data) != nil {
					s.diagnostic(slog.LevelWarn, "websocket.write_failed", "campaign", p.session)
					c.Close()
					return
				}
			case <-ticker.C:
				if playerExpiry != 0 && time.Now().Unix() >= playerExpiry {
					c.Close()
					return
				}
				if c.WriteControl(websocket.PingMessage, nil, time.Now().Add(10*time.Second)) != nil {
					c.Close()
					return
				}
			case <-done:
				return
			}
		}
	}()
	var gesture editorAssembly
	c.SetReadDeadline(time.Now().Add(60 * time.Second))
	c.SetPongHandler(func(string) error {
		if gesture.id != "" {
			return c.SetReadDeadline(gesture.until)
		}
		return c.SetReadDeadline(time.Now().Add(60 * time.Second))
	})
	for {
		var msg Command
		if err := c.ReadJSON(&msg); err != nil {
			if !websocket.IsCloseError(err, websocket.CloseNormalClosure, websocket.CloseGoingAway) {
				s.diagnostic(slog.LevelWarn, "websocket.read_failed", "campaign", p.session, "error_type", fmt.Sprintf("%T", err))
			}
			return
		}
		if msg.Type == "editorChunk" {
			complete, err := gesture.accept(&msg, time.Now())
			if err != nil {
				return
			}
			if !complete {
				if gesture.next == 1 {
					c.SetReadDeadline(gesture.until)
				}
				continue
			}
			c.SetReadDeadline(time.Now().Add(60 * time.Second))
		}
		var receivedAt time.Time
		if msg.Seq > 0 && s.diag.Enabled(slog.LevelWarn) {
			receivedAt = time.Now()
		}
		disconnected := false
		execute := func() {
			if s.stopping || p.invalidated || s.sessions[p.session] != ss || m.Revoked {
				disconnected = true
				return
			}
			if player != nil {
				current, _, _ := s.playerSession(r)
				if current == nil || current.Version != playerVersion || current.member(ss, m.ID) != m {
					disconnected = true
					return
				}
			}
			p.wsIn += uint64(msg.wireBytes)
			if msg.Type == "npcRecordingStart" {
				account := s.playerFromCookie(r)
				s.startNPCRecording(ss, p, msg, account != nil && account.Admin)
				return
			}
			s.handleMessage(ss, p, msg, receivedAt)
		}
		if s.actor != nil {
			var checkpoint *Command
			if msg.Seq != 0 || npcPoseCommand(msg.Type) || npcGeometryOrRuleCommand(msg) || msg.Type == "npcBehavior" {
				checkpoint = &msg
			}
			if err := s.actor.submit(int64(msg.wireBytes)+1024, checkpoint, execute); err != nil {
				busySocket(c)
				return
			}
		} else {
			s.owned(execute)
		}
		if disconnected {
			return
		}
	}
}

func busySocket(c *websocket.Conn) {
	_ = c.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseTryAgainLater, "campaign busy"), time.Now().Add(time.Second))
}

func (s *Server) handleMessage(ss *Session, p *peer, msg Command, receivedAt time.Time) {
	m := p.member
	if msg.Type == "npcRecordingStop" {
		s.finishNPCRecording(ss, p, "manual")
		return
	}
	if p.npcRecording != nil && msg.Type == "subscribe" && msg.SceneID != p.sceneID {
		s.finishNPCRecording(ss, p, "sceneChange")
	}
	switch msg.Type {
	case "sync", "view", "visionMode", "previewFog", "playerPreview", "activeToken", "subscribe":
		if scene := ss.Scenes[p.sceneID]; scene != nil && (len(scene.npcRoutes) != 0 || len(scene.npcPending) != 0) {
			_ = s.settleNPCEvents(time.Now())
		}
	}
	if msg.Type == "npcDiagnostics" {
		s.sendNPCDiagnostics(ss, p, msg)
	} else if msg.Type == "diagnosticPing" {
		s.send(p, map[string]any{"type": "diagnosticPong", "diagnosticNonce": msg.DiagnosticNonce})
	} else if msg.Type == "npcClock" {
		now := time.Now()
		if now.Sub(p.npcClockAt) >= time.Second {
			p.npcClockAt = now
			s.send(p, map[string]any{"type": "npcClock", "diagnosticNonce": msg.DiagnosticNonce, "serverTime": now.UnixMilli()})
		}
	} else if msg.Type == "mapEvent" || msg.Type == "mapSync" {
		s.mapEventCommand(ss, p, msg)
	} else if msg.Type == "sync" {
		if s.diag.Enabled(slog.LevelDebug) {
			s.diagnostic(slog.LevelDebug, "sync.requested", "campaign", p.session, "scene", diagnostics.ID(p.sceneID))
		}
		p.previewChoicesSent = false
		s.send(p, s.snapshotSceneForPeer(ss, p))
		s.sendRollHistory(ss, p)
	} else if msg.Type == "view" {
		if p.sceneID == "" || msg.SceneID != p.sceneID || msg.Region == nil || !msg.Region.valid() {
			s.send(p, map[string]string{"type": "error", "message": "Некорректная область сцены"})
		} else {
			scene := ss.Scenes[p.sceneID]
			// Preview changes the projection, not the GM's access to a draft scene.
			if !sceneVisible(scene, m) {
				s.send(p, map[string]string{"type": "error", "operation": "view", "message": "Сцена недоступна"})
				return
			}
			previousFloor, previousActive, previousRegion := p.floorID, p.activeTokenID, p.region
			if memberIsGM(m) && !p.playerPreview && msg.ViewFloorID != "" {
				if scene.Floors[msg.ViewFloorID].ID == "" {
					s.send(p, map[string]string{"type": "error", "message": "Этаж не найден"})
					return
				}
				p.floorID = msg.ViewFloorID
			}
			p.floorID = currentFloorForPeer(p, scene)
			region := *msg.Region
			p.region = &region
			if previousRegion == nil || previousFloor != p.floorID || previousActive != p.activeTokenID {
				s.send(p, s.snapshotSceneForPeer(ss, p))
			} else {
				s.refreshSceneProjection(ss, scene, p, "", true, true, previousRegion)
			}
		}
	} else if msg.Type == "previewFog" {
		scene := ss.Scenes[p.sceneID]
		if memberIsGM(m) && p.playerPreview && previewContextMatches(p, msg) && scene != nil && msg.SceneID == p.sceneID &&
			scene.ObstacleSettings.FieldOfView && scene.ObstacleSettings.FogOfWar && msg.PreviewEnabled != nil {
			disabled := !*msg.PreviewEnabled
			if disabled != p.previewFogDisabled {
				p.previewFogDisabled = disabled
				s.refreshVisionProjection(ss, scene, p, "", true)
			}
		}
	} else if msg.Type == "visionMode" {
		s.setVisionMode(ss, p, msg)
	} else if msg.Type == "visionAngle" {
		s.sendVisionAngle(ss, p, msg)
	} else if msg.Type == "visionCones" {
		if scene := ss.Scenes[p.sceneID]; msg.SceneID == p.sceneID && sceneVisible(scene, m) && msg.PreviewEnabled != nil {
			if !*msg.PreviewEnabled || !conesAllowed(ss, p) {
				p.cones = nil
			} else if p.cones == nil && scene.ObstacleSettings.FieldOfView {
				p.cones = &coneSubscription{}
				s.sendConeUpdate(ss, scene, p, true)
			}
		}
	} else if msg.Type == "playerPreview" {
		if !memberIsGM(m) || msg.PreviewEnabled == nil {
			s.send(p, map[string]string{"type": "error", "operation": "playerPreview", "message": "Player View доступен только ведущему"})
		} else if p.sceneID == "" || (msg.SceneID != "" && msg.SceneID != p.sceneID) {
			s.send(p, map[string]string{"type": "error", "operation": "playerPreview", "message": "Сначала откройте сцену"})
		} else {
			changed := p.playerPreview != *msg.PreviewEnabled
			s.setPeerPlayerPreview(p, *msg.PreviewEnabled)
			if msg.ActiveTokenID != "" {
				if token, ok := activeTokenForPeer(p, ss.Scenes[p.sceneID], msg.ActiveTokenID); ok {
					p.activeTokenID = token.ID
				}
			}
			if changed {
				s.diagnostic(slog.LevelInfo, "scene.preview_changed", "campaign", p.session, "scene", diagnostics.ID(p.sceneID), "preview", p.playerPreview)
				p.region = nil
			}
			scene := ss.Scenes[p.sceneID]
			if token, ok := activeTokenForPeer(p, scene, p.activeTokenID); ok {
				p.floorID = tokenFloorID(scene, token)
			}
			s.send(p, s.snapshotSceneForPeer(ss, p))
			if changed {
				s.refreshCharacterWatchForSelection(ss, p)
				s.sendRollHistory(ss, p)
			}
		}
	} else if msg.Type == "activeToken" {
		if scene := ss.Scenes[p.sceneID]; !sceneVisible(scene, m) || msg.SceneID != p.sceneID {
			s.send(p, map[string]string{"type": "error", "operation": "activeToken", "message": "Токен нельзя сделать активным"})
		} else if !previewContextMatches(p, msg) {
			s.send(p, map[string]any{"type": "error", "operation": "activeToken", "errorCode": previewContextChangedErrorCode, "message": previewContextChangedIssue, "previewRevision": p.previewRevision})
			s.send(p, s.snapshotSceneForPeer(ss, p))
		} else if token, ok := activeTokenForPeer(p, scene, msg.ActiveTokenID); !ok && !(memberIsGM(m) && msg.ActiveTokenID == "") {
			s.send(p, map[string]string{"type": "error", "operation": "activeToken", "message": "Токен не принадлежит игроку"})
		} else if msg.Region != nil && !msg.Region.valid() {
			s.send(p, map[string]string{"type": "error", "operation": "activeToken", "message": "Некорректная область сцены"})
		} else {
			previousID, previousFloor := p.activeTokenID, p.floorID
			p.activeTokenID = token.ID
			if token.ID != "" {
				p.floorID = tokenFloorID(scene, token)
			}
			if msg.Region != nil {
				region := *msg.Region
				if msg.Focus && token.ID != "" {
					width, height := region.Right-region.Left, region.Bottom-region.Top
					region = SceneRegion{Left: token.X - width/2, Top: token.Y - height/2, Right: token.X + width/2, Bottom: token.Y + height/2}
				}
				p.region = &region
			}
			if memberIsGM(m) && !p.playerPreview && previousFloor == p.floorID && msg.Region == nil {
				s.send(p, map[string]any{"type": "activeToken", "sceneId": scene.ID, "activeTokenId": token.ID})
				if previousID != token.ID {
					s.refreshVisionProjection(ss, scene, p, "", true)
				}
			} else {
				s.send(p, s.snapshotSceneForPeer(ss, p))
			}
			if p.playerPreview && previousID != p.activeTokenID {
				s.refreshCharacterWatchForSelection(ss, p)
				s.send(p, map[string]any{"type": "actionProgressSync", "sceneId": scene.ID, "pendingActions": pendingActionViews(ss, p)})
			}
		}
	} else if msg.Type == "subscribe" {
		if p.wallScene != nil && p.wallScene.ID != msg.SceneID {
			s.leaveWallEditor(ss, p)
		}
		if msg.SceneID == "" {
			p.fog = nil
			if p.sceneID != "" {
				s.diagnostic(slog.LevelInfo, "scene.closed", "campaign", p.session, "scene", diagnostics.ID(p.sceneID))
			}
			p.sceneID = ""
			s.refreshSimulation(ss, time.Now())
			p.npcPlans = nil
			p.floorID = ""
			p.activeTokenID = ""
			p.region = nil
			p.delivery = 0
			p.visionMode, p.previewChoicesSent, p.previewFogDisabled = "", false, false
			p.vision, p.visionSent, p.visionTokens, p.visionElements = nil, nil, nil, nil
			p.cones = nil
			p.predictionGeometrySent, p.predictionGeometryPublicSent = nil, false
			s.send(p, s.snapshotCampaign(ss, m))
		} else if msg.PreviewEnabled != nil && *msg.PreviewEnabled && !memberIsGM(m) {
			s.send(p, map[string]string{"type": "error", "operation": "playerPreview", "message": "Player View доступен только ведущему"})
		} else if scene := ss.Scenes[msg.SceneID]; scene == nil || (!memberIsGM(m) && !scene.Published) {
			s.send(p, map[string]string{"type": "error", "operation": "subscribe", "message": "Сцена недоступна"})
		} else {
			if p.sceneID != msg.SceneID {
				p.visionMode, p.previewChoicesSent, p.previewFogDisabled = "", false, false
				p.vision, p.visionSent, p.visionTokens, p.visionElements = nil, nil, nil, nil
				p.cones = nil
				p.predictionGeometrySent, p.predictionGeometryPublicSent = nil, false
			}
			if msg.PreviewEnabled != nil {
				s.setPeerPlayerPreview(p, *msg.PreviewEnabled)
			}
			if !memberIsGM(m) {
				p.playerDetails = msg.PlayerDetails
			}
			p.sceneID = msg.SceneID
			s.refreshSimulation(ss, time.Now())
			s.diagnostic(slog.LevelInfo, "scene.opened", "campaign", p.session, "scene", diagnostics.ID(p.sceneID), "preview", p.playerPreview)
			p.activeTokenID = msg.ActiveTokenID
			if tok, ok := activeTokenForPeer(p, scene, p.activeTokenID); ok && memberIsGM(m) && !p.playerPreview && msg.ViewFloorID == "" {
				p.floorID = tokenFloorID(scene, tok)
			}
			if memberIsGM(m) && !p.playerPreview && scene.Floors[msg.ViewFloorID].ID != "" {
				p.floorID = msg.ViewFloorID
			}
			p.floorID = currentFloorForPeer(p, scene)
			p.region = nil
			p.delivery = 0
			s.send(p, s.snapshotSceneForPeer(ss, p))
			s.sendRollHistory(ss, p)
		}
	} else if msg.Type == "playerDetails" {
		if !memberIsGM(m) && p.sceneID != "" && msg.SceneID == p.sceneID && p.playerDetails != msg.PlayerDetails {
			p.playerDetails = msg.PlayerDetails
			if p.playerDetails {
				s.sendActionTraceHistory(ss, p)
			}
		}
	} else if msg.Type == "actionHistoryPage" {
		if msg.SceneID == p.sceneID && p.sceneID != "" {
			s.sendActionHistoryPage(ss, p, msg.BeforeActionRevision)
		}
	} else if msg.Type == "characterHover" {
		s.sendCharacterHover(ss, p, msg)
	} else if msg.Type == "objectHover" {
		s.sendObjectHover(ss, p, msg)
	} else if msg.Type == "actionTargets" {
		s.sendActionTargets(ss, p, msg)
	} else if msg.Type == "characterWatch" {
		if !memberIsGM(m) {
			p.playerDetails = msg.PlayerDetails
		}
		s.watchCharacter(ss, p, msg.CharacterID, msg.CharacterWatch, msg.CharacterDelta)
	} else if msg.Type == "characterStatTrace" {
		s.sendCharacterStatTrace(ss, p, msg)
	} else if msg.Type == "characterUnwatch" {
		s.unwatchCharacter(p, msg.CharacterID, msg.CharacterWatch)
	} else {
		var startedAt time.Time
		if !receivedAt.IsZero() {
			startedAt = time.Now()
		}
		if s.diag.Enabled(slog.LevelDebug) && commandPersistence(msg.Type) != persistenceRealtime {
			s.diagnostic(slog.LevelDebug, "command.received", "campaign", p.session, "operation", diagnosticCommand(msg.Type), "client", diagnostics.ID(msg.Client), "seq", msg.Seq, "scene", diagnostics.ID(msg.SceneID))
		}
		s.command(ss, p, msg)
		if !startedAt.IsZero() {
			wait, elapsed := startedAt.Sub(receivedAt), time.Since(startedAt)
			if wait >= 500*time.Millisecond || elapsed >= 500*time.Millisecond {
				s.diagnostic(slog.LevelWarn, "command.slow", "campaign", p.session, "operation", diagnosticCommand(msg.Type), "client", diagnostics.ID(msg.Client), "seq", msg.Seq, "queue_wait_ms", wait.Milliseconds(), "duration_ms", elapsed.Milliseconds())
			}
		}
	}
}

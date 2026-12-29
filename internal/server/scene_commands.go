package server

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"planar/internal/board"
	geom "planar/internal/geometry"
	"planar/internal/maptools"
	"planar/internal/raster"
)

func sceneContentCommand(commandType string) bool {
	if geometryCommand(commandType) {
		return true
	}
	switch commandType {
	case "editorElements", "areaCreate", "areaDelete", "areaGeometrySet", "mapToolsSet", "initiativeUpdate", "floorCreate", "floorUpdate", "floorDelete",
		"npcRouteSet", "npcRouteStop", "npcBehavior", "npcSpawn",
		"layerCreate", "layerUpdate", "layerDelete",
		"elementCreate", "elementUpdate", "elementDelete", "elementPreview", "elementTransform", "elementFixRotation",
		"transitionCreate", "transitionUpdate", "transitionDelete", "transitionVisibility",
		"assetRetention":
		return true
	}
	return false
}

func (s *Server) contentCommand(session *Session, peer *peer, command Command) {
	if command.at.IsZero() {
		command.at = time.Now()
	}
	sceneID := command.SceneID
	if sceneID == "" {
		sceneID = peer.sceneID
	}
	persistence := commandPersistence(command.Type)
	reliable := persistence != persistenceRealtime
	stream := peer.member.ID + ":" + command.Client
	if session.Receipts == nil {
		session.Receipts = map[string]Receipt{}
	}
	previousReceipt := session.Receipts[stream]
	brush := command.Type == "npcSpawn" && command.NPCSpawn != nil && command.NPCSpawn.PreviewID != ""
	var generation *generationResult
	ack := func(receipt Receipt) {
		msg := map[string]any{"type": "ack", "client": command.Client, "seq": command.Seq, "error": receipt.Error, "revision": sceneRevision(session, sceneID), "sceneId": sceneID}
		if brush {
			if generationGM(session, peer, command) {
				msg["generation"] = receipt.Generation
			} else {
				msg["error"] = "Доступно ведущему"
				msg["generation"] = &generationResult{Problem: problem("forbidden", "npcSpawn", "Доступно ведущему")}
			}
		}
		s.send(peer, msg)
	}
	digest := ""
	if command.Seq > 0 {
		encoded, _ := json.Marshal(command)
		sum := sha256.Sum256(encoded)
		digest = hex.EncodeToString(sum[:])
		if !reliable || command.Client == "" || len(command.Client) > 80 {
			s.send(peer, map[string]string{"type": "fatal", "message": "Некорректный поток команд"})
			return
		}
		if command.Seq == previousReceipt.Seq {
			if previousReceipt.Digest != digest {
				s.send(peer, map[string]string{"type": "fatal", "message": "Номер команды уже занят другой командой. Откройте стол в новой вкладке"})
				return
			}
			ack(previousReceipt)
			return
		}
		if command.Seq < previousReceipt.Seq || (command.Seq != previousReceipt.Seq+1 && !receiptGapAllowed(command)) {
			s.send(peer, map[string]string{"type": "fatal", "message": "Нарушена последовательность команд. Откройте новую вкладку"})
			return
		}
	}

	if why := session.playerTimeIssue(peer, command); why != "" {
		s.rejectEdit(session, peer, command, stream, digest, previousReceipt, errors.New(why))
		return
	}
	if command.Type == "combatUndo" || command.Type == "combatRedo" {
		s.traverseCombat(session, peer, command, stream, digest, previousReceipt)
		return
	}
	if command.Type == "editorUndo" || command.Type == "editorRedo" {
		s.traverseEditor(session, peer, command, stream, digest, previousReceipt)
		return
	}
	scene := session.Scenes[sceneID]
	issue := ""
	if scene == nil {
		issue = "Сцена не найдена"
	} else if !memberIsGM(peer.member) && !scene.Published {
		issue = "Сцена скрыта"
	}
	oldRevision, oldDirty := uint64(0), s.dirty
	if scene != nil {
		oldRevision = scene.Revision
	}
	changed := false
	structural := false
	assetRefsChanged := false
	resyncOnIssue := false
	clock := effectClockBatch{ss: session, clockTime: command.at}
	var changes *changeBuilder
	var scaleChanged bool
	var obstacleBefore board.Floor
	game := command.Type == "initiativeUpdate" || command.Type == "areaCreate" || command.Type == "areaDelete" || command.Type == "areaGeometrySet"
	if game && issue == "" {
		issue = session.combatIssue(command)
	}
	if command.Type == "patchObstacles" || game {
		changes = newChangeBuilder(session, sceneID, peer.member.ID, command, stream, digest, currentChangeRevisions(session, sceneID))
	}
	var restore func()
	var resetNPC map[string]bool
	var draftOnly bool
	var oldElement, nextElement SceneElement
	var elementExisted, elementExists bool
	var oldToken, nextToken Token
	var tokenExisted, tokenExists bool
	var assetsBeforeMutation map[string]raster.Asset

	var editorBase editorBefore
	var batchBuilder *changeBuilder
	var batchFiles []string
	if issue == "" && command.Seq > 0 && memberIsGM(peer.member) && !peer.playerPreview {
		editorBase = captureEditor(scene, command)
	}
	if issue == "" && peer.playerPreview && (command.Type == "editorElements" || strings.HasPrefix(command.Type, "element") || strings.HasPrefix(command.Type, "floor") || strings.HasPrefix(command.Type, "layer") || strings.HasPrefix(command.Type, "transition")) {
		issue = "Правка недоступна в режиме игрока"
	}
	if issue == "" && (geometryCommand(command.Type) || command.Type == "editorElements") && !command.assembled && command.wireBytes > geom.MaxGeometryCommandBytes {
		issue = "Превышен лимит размера геометрической команды"
		resyncOnIssue = true
	}
	if issue == "" && command.Type == "initiativeUpdate" && !previewContextMatches(peer, command) {
		issue = previewContextChangedIssue
	}
	playerTurn := command.Type == "initiativeUpdate" && command.InitiativeCommand != nil && command.InitiativeCommand.Operation == "next" && peerUsesPlayerProjection(peer)
	if issue == "" && playerTurn {
		c := command.InitiativeCommand
		if peer.sceneID != scene.ID || !canFinishCombatTurn(session, scene, peer.member, c) || !peerCanControlToken(peer, scene.Tokens[c.TokenID]) {
			issue = "Ход изменился или недоступен"
		}
	}
	if issue == "" && !playerTurn && (!memberIsGM(peer.member) || ((command.Type == "mapToolsSet" || command.Type == "initiativeUpdate" || command.Type == "areaDelete" || command.Type == "areaCreate" || command.Type == "areaGeometrySet" || geometryCommand(command.Type)) && peer.playerPreview)) {
		issue = "Действие доступно ведущему"
	}
	if issue == "" {
		switch command.Type {
		case "npcSpawn":
			if command.Seq == 0 || peer.playerPreview || peer.sceneID != scene.ID || command.FloorID != currentFloorForPeer(peer, scene) || !previewContextMatches(peer, command) {
				issue = "Создание токенов недоступно"
				break
			}
			var err error
			if brush {
				req := *command.NPCSpawn
				command.NPCSpawn = &req
				batch, e := session.prepareBrush(peer, command)
				if e != nil {
					issue = e.Error()
					generation = &generationResult{Problem: generationIssue(e, "npcSpawn")}
					break
				}
				result := batch.result
				generation = &result
			}
			restore, err = scene.spawnTokenBatch(session, command, &clock, &editorBase)
			if brush && err != nil {
				generation = &generationResult{Problem: generationIssue(err, "npcSpawn")}
			}
			if err != nil {
				issue = err.Error()
				break
			}
			changed, structural = true, true
		case "npcBehavior":
			if command.Seq == 0 || command.NPCEdit == nil || peer.playerPreview || peer.sceneID != scene.ID || !previewContextMatches(peer, command) {
				issue = "Управление NPC недоступно"
				break
			}
			if command.NPCEdit.Operation == "wallEditor" {
				break
			}
			b, reset, err := scene.editNPCs(session, command.NPCEdit)
			if err != nil {
				issue = err.Error()
				break
			}
			resetNPC = reset
			oldBehavior := scene.NPCBehavior
			oldOrders := map[string]npcOrder{}
			for id := range reset {
				if order, ok := scene.NPCOrders[id]; ok {
					oldOrders[id] = order
					delete(scene.NPCOrders, id)
				}
			}
			scene.NPCBehavior = b
			changed = true
			restore = func() {
				scene.NPCBehavior = oldBehavior
				for id, order := range oldOrders {
					scene.NPCOrders[id] = order
				}
			}
		case "npcRouteSet", "npcRouteStop":
			id := command.Token.ID
			token := scene.Tokens[id]
			if command.Seq == 0 || peer.playerPreview || peer.sceneID != scene.ID || !previewContextMatches(peer, command) ||
				token.ID == "" || token.FloorID != command.Token.FloorID || !session.auraNPC(token) ||
				command.Type == "npcRouteSet" && session.CombatSceneID == scene.ID {
				issue = "Маршрут этого NPC недоступен"
				break
			}
			old, existed := scene.NPCOrders[id]
			var undoManual func()
			if command.Type == "npcRouteStop" {
				undoManual = scene.stageNPCManual(id, command.at, false)
				delete(scene.NPCOrders, id)
				changed = existed || undoManual != nil
			} else {
				goal, next := command.NPCGoal, command.NPCNext
				if goal == nil || !validNPCDestination(*goal) || next != nil && !validNPCDestination(*next) ||
					!existed && len(scene.NPCOrders) >= maxNPCRoutesPerScene {
					issue = "Некорректная цель, скорость или превышен лимит маршрутов NPC"
					break
				}
				if err := session.tokenMovementError(scene, token); err != nil {
					issue = err.Error()
					break
				}
				if scene.NPCOrders == nil {
					scene.NPCOrders = map[string]npcOrder{}
				}
				scene.NPCOrders[id] = newNPCOrder(token, *goal, next)
				changed = true
			}
			restore = func() {
				if undoManual != nil {
					undoManual()
				}
				if existed {
					scene.NPCOrders[id] = old
				} else {
					delete(scene.NPCOrders, id)
				}
			}
		case "areaGeometrySet":
			if command.Seq == 0 || peer.sceneID != scene.ID {
				issue = "Редактирование области требует надёжной команды на текущей сцене"
				break
			}
			oldCharacter := session.CharacterRevision
			if err := clock.editAreaGeometry(scene, command.AreaID, currentFloorForPeer(peer, scene), command.AreaGeometry); err != nil {
				clock.rollback()
				issue = err.Error()
				break
			}
			changed = true
			if len(clock.changed) > 0 {
				session.CharacterRevision++
			}
			restore = func() { clock.rollback(); session.CharacterRevision = oldCharacter }
		case "areaCreate":
			if peer.sceneID != scene.ID {
				issue = "Сцена изменилась"
				break
			}
			oldCharacter := session.CharacterRevision
			if err := clock.createManualArea(scene, command.ManualArea, currentFloorForPeer(peer, scene), command.at); err != nil {
				clock.rollback()
				issue = err.Error()
				break
			}
			changed = true
			if len(clock.changed) > 0 {
				session.CharacterRevision++
			}
			restore = func() { clock.rollback(); session.CharacterRevision = oldCharacter }
		case "areaDelete":
			old := scene.Areas
			i := slices.IndexFunc(old, func(a AreaEffect) bool { return a.ID == command.AreaID })
			if i < 0 {
				issue = "Область не найдена"
				break
			}
			oldCharacter := session.CharacterRevision
			clock.areaStage(scene, slices.Delete(slices.Clone(old), i, i+1))
			if err := clock.reconcileEditedArea(scene, old[i], true); err != nil {
				clock.rollback()
				issue = err.Error()
				break
			}
			changed = true
			if len(clock.changed) > 0 {
				session.CharacterRevision++
			}
			restore = func() { clock.rollback(); session.CharacterRevision = oldCharacter }
		case "mapToolsSet":
			old := scene.MapTools
			next, ok := maptools.PatchMapTools(old, command.MapToolPatch)
			if !ok {
				issue = "Некорректные настройки масштаба или инструментов"
				break
			}
			if len(scene.Areas) > 0 && next.Calibration != old.Calibration {
				for _, a := range scene.Areas {
					if next.Calibration.MetersPerUnit <= 0 || a.extent(a.RadiusMeters)/next.Calibration.MetersPerUnit > maxAreaWorldRadius {
						issue = "Сначала удалите области воздействия"
						break
					}
				}
				if issue != "" {
					break
				}
			}
			scaleChanged = next.Calibration != old.Calibration
			oldTokens := scene.Tokens
			oldObstacleSettings, oldObstacleRevision := scene.ObstacleSettings, scene.ObstacleSettingsRevision
			var resized map[string]Token
			// Resetting a calibrated map can restore the standard size without
			// changing the scale factor. Never resize artwork during a reset.
			if command.MapToolPatch.Calibration == nil || next.Calibration.MetersPerUnit != old.Calibration.MetersPerUnit {
				resized = rescaleSceneTokens(old, &next, oldTokens)
			}
			if next != old {
				scene.MapTools = next
				if next.Calibration.MetersPerUnit <= 0 {
					scene.ObstacleSettings.FieldOfView = false
					scene.ObstacleSettings.SpatialActions = false
					if scene.ObstacleSettings != oldObstacleSettings {
						scene.ObstacleSettingsRevision++
						structural = true
					}
				}
				if resized != nil {
					scene.Tokens, structural = resized, true
				}
				changed = true
				restore = func() {
					scene.MapTools, scene.Tokens = old, oldTokens
					scene.ObstacleSettings, scene.ObstacleSettingsRevision = oldObstacleSettings, oldObstacleRevision
				}
			}
		case "initiativeUpdate":
			old := scene.Initiative
			oldTimeDisabled := session.EffectTimeDisabled
			oldSettings := session.CombatSettings
			oldCombat, oldInterval, oldCharacter, oldPolicy := session.CombatSceneID, session.RealIntervalMS, session.CharacterRevision, session.MovementPolicy
			if command.Seq == 0 {
				issue = "Инициатива требует надёжной команды"
				break
			}
			if c := command.InitiativeCommand; c != nil && c.Operation == "next" && (c.TokenID != "" || c.TurnID != "" || session.Ruleset.initiative != nil) && (c.TokenID != activeInitiativeToken(scene) || c.Round != scene.Initiative.Round || c.TurnID != scene.Initiative.TurnID) {
				issue = "Ход уже изменился"
				break
			}
			cmd := command.InitiativeCommand
			if cmd != nil && cmd.Operation == "announceEvent" && peer.sceneID != scene.ID {
				issue = "Объявите событие на текущей сцене"
				break
			}
			oldManeuver := scene.Maneuver
			oldPreparations := scene.Preparations
			oldEpoch := scene.RealtimeMoveEpoch
			if oldManeuver != nil && (cmd == nil || cmd.Operation != "end") {
				issue = waitingManeuverIssue
				break
			}
			oldHistory, oldActionRevision, oldRollRevision := session.ActionHistory, session.ActionRevision, session.RollRevision
			next, err := clock.initiativeWithAuras(scene, cmd, command.at)
			if err != nil {
				scene.Initiative, scene.Maneuver, scene.RealtimeMoveEpoch = old, oldManeuver, oldEpoch
				scene.Preparations = oldPreparations
				clock.rollback()
				session.CombatSettings = oldSettings
				session.EffectTimeDisabled = oldTimeDisabled
				session.CombatSceneID, session.RealIntervalMS, session.MovementPolicy = oldCombat, oldInterval, oldPolicy
				issue = err.Error()
				break
			}
			scene.Initiative = next
			clock.reactionNotices = append(clock.reactionNotices, prunePreparations(session, scene)...)
			var ordersBeforeEnd map[string]npcOrder
			if cmd.Operation == "start" || cmd.Operation == "end" {
				scene.RealtimeMoveEpoch = scene.Revision + 1
			}
			if cmd.Operation == "end" {
				ordersBeforeEnd = stageNPCResume(scene)
			}
			clock.commitManeuverChecks()
			changes.transition = oldCombat != session.CombatSceneID
			changes.operation = cmd.Operation
			changes.record(changeKey{SceneID: scene.ID, Entity: "scene", ID: scene.ID, Component: "maneuver"}, oldManeuver, oldManeuver != nil, scene.Maneuver, scene.Maneuver != nil)
			changes.record(changeKey{SceneID: scene.ID, Entity: "scene", ID: scene.ID, Component: "initiative"}, old, true, scene.Initiative, true)
			changes.record(changeKey{SceneID: scene.ID, Entity: "scene", ID: scene.ID, Component: "preparations"}, oldPreparations, oldPreparations != nil, scene.Preparations, scene.Preparations != nil)
			changes.record(changeKey{Entity: "campaign", ID: session.ID, Component: "combatSceneId"}, oldCombat, true, session.CombatSceneID, true)
			changed = true
			if clock.hasChanges() || command.InitiativeCommand.Operation == "combatSettings" {
				session.CharacterRevision++
			}
			restore = func() {
				for id, order := range ordersBeforeEnd {
					scene.NPCOrders[id] = order
				}
				scene.Initiative, scene.Maneuver, scene.RealtimeMoveEpoch = old, oldManeuver, oldEpoch
				scene.Preparations = oldPreparations
				session.ActionHistory, session.ActionRevision, session.RollRevision = oldHistory, oldActionRevision, oldRollRevision
				session.CombatSettings = oldSettings
				if cmd.Operation == "combatSettings" {
					session.rebuildBoundaryRefills()
				}
				clock.rollback()
				session.CharacterRevision = oldCharacter
				session.EffectTimeDisabled = oldTimeDisabled
				session.CombatSceneID, session.RealIntervalMS, session.MovementPolicy = oldCombat, oldInterval, oldPolicy
			}
		case "elementFixRotation":
			issue = "Фиксация ротации отключена"
		case "resetFog":
			resyncOnIssue = true
			if command.Seq == 0 || command.ExpectedObstacleSettingsRevision == nil || *command.ExpectedObstacleSettingsRevision != scene.ObstacleSettingsRevision || scene.Fog == nil {
				issue = "Настройки тумана изменились. Обновите сцену"
				break
			}
			old := scene.Fog
			scene.Fog = newFogGrid(scene)
			scene.ObstacleSettingsRevision++
			changed = true
			restore = func() { scene.Fog = old; scene.ObstacleSettingsRevision-- }
		case "setObstacleSettings":
			resyncOnIssue = true
			if command.Seq == 0 || command.ObstacleSettings == nil || command.ExpectedObstacleSettingsRevision == nil {
				issue = "Укажите настройки препятствий и их ревизию"
				break
			}
			old, revision := scene.ObstacleSettings, scene.ObstacleSettingsRevision
			if *command.ExpectedObstacleSettingsRevision != revision {
				issue = "Настройки препятствий уже изменены"
				break
			}
			if (command.ObstacleSettings.FieldOfView || command.ObstacleSettings.SpatialActions) && (!(scene.MapTools.Calibration.MetersPerUnit > 0) || !maptools.ValidMapTools(scene.MapTools)) {
				issue = "Сначала задайте масштаб сцены"
				break
			}
			if old != *command.ObstacleSettings {
				oldGrid := scene.Fog
				scene.ObstacleSettings = *command.ObstacleSettings
				if scene.ObstacleSettings.FogOfWar && scene.Fog == nil {
					scene.Fog = newFogGrid(scene)
				}
				scene.ObstacleSettingsRevision++
				changed = true
				restore = func() { scene.ObstacleSettings, scene.ObstacleSettingsRevision, scene.Fog = old, revision, oldGrid }
			}
		case "saveObstacleDraft":
			floor, ok := scene.Floors[command.FloorID]
			if !ok || command.Seq == 0 || !validObstacleDraft(floor, command.ObstacleDraft, session.Ruleset) {
				issue = "Черновик препятствий устарел или некорректен"
				break
			}
			old := floor
			floor = withEditorDraft(floor, peer.member.ID, "", command.ObstacleDraft, nil)
			scene.Floors[floor.ID] = floor
			changed, draftOnly = true, true
			restore = func() { scene.Floors[old.ID] = old }
		case "saveAreaDraft":
			floor, ok := scene.Floors[command.FloorID]
			if !ok || command.Seq == 0 || !validAreaDraft(command.AreaKind, command.AreaDraft) {
				issue = "Некорректный черновик границы"
				break
			}
			old := floor
			floor = withEditorDraft(floor, peer.member.ID, command.AreaKind, nil, command.AreaDraft)
			scene.Floors[floor.ID] = floor
			changed, draftOnly = true, true
			restore = func() { scene.Floors[old.ID] = old }
		case "addWalkableRect", "subtractWalkableRect", "moveWalkableComponent", "deleteWalkableComponent", "setWalkableMode", "setRenderBounds", "clearRenderBounds", "editAreaGeometry", "patchObstacles":
			if command.Seq == 0 || command.Client == "" {
				issue = "Изменение геометрии требует надёжной команды"
				resyncOnIssue = true
				break
			}
			floor, ok := scene.Floors[command.FloorID]
			if !ok {
				issue = "Этаж не найден"
				resyncOnIssue = true
				break
			}
			if command.ExpectedGeometryRevision == nil {
				issue = "Не указана версия геометрии"
				resyncOnIssue = true
				break
			}
			if *command.ExpectedGeometryRevision != floor.GeometryRevision && command.Type != "patchObstacles" && !session.independentArea(scene.ID, floor, command) {
				issue = "Геометрия этажа уже изменена"
				resyncOnIssue = true
				break
			}
			old := floor
			obstacleBefore = old
			operationChanged := false
			var operationErr error
			switch command.Type {
			case "patchObstacles":
				patch, err := session.mergeWalls(scene.ID, old, command)
				if err != nil {
					issue = err.Error()
					resyncOnIssue = true
					break
				}
				limit := board.MaxObstaclePatchEntries
				if command.assembled {
					limit = board.MaxObstacleSegments * 3
				}
				floor.Obstacles, operationErr = applyWallPatch(old.Obstacles, patch, session.Ruleset, limit)
				operationChanged = operationErr == nil
			case "addWalkableRect", "subtractWalkableRect":
				bounds, err := board.CommandWalkableAABB(command.WalkableBounds)
				if err != nil {
					operationErr = err
					break
				}
				if command.Type == "addWalkableRect" {
					floor.WalkableComponents, operationChanged, operationErr = board.AddWalkableRect(floor.WalkableComponents, bounds, id)
				} else {
					floor.WalkableComponents, operationChanged, operationErr = board.SubtractWalkableRect(floor.WalkableComponents, bounds, id)
				}
			case "moveWalkableComponent":
				floor.WalkableComponents, operationChanged, operationErr = board.MoveWalkableComponent(floor.WalkableComponents, command.ComponentID, command.DeltaX, command.DeltaY)
			case "deleteWalkableComponent":
				floor.WalkableComponents, operationChanged, operationErr = board.DeleteWalkableComponent(floor.WalkableComponents, command.ComponentID)
			case "setWalkableMode":
				floor, operationChanged, operationErr = board.SetWalkableMode(floor, command.WalkableMode)
			case "editAreaGeometry":
				floor, operationChanged, operationErr = editAreaGeometry(floor, command, id)
			case "setRenderBounds":
				floor, operationChanged, operationErr = board.SetRenderBounds(floor, command.RenderBounds)
			case "clearRenderBounds":
				floor, operationChanged, operationErr = board.ClearRenderBounds(floor)
			}
			if operationErr != nil {
				issue = walkableCommandIssue(operationErr)
				resyncOnIssue = true
				break
			}
			if command.Type == "editAreaGeometry" && (command.AreaFinishDraft || command.AreaOperation == "clear") {
				floor = withEditorDraft(floor, peer.member.ID, command.AreaKind, nil, nil)
				operationChanged = true
			}
			if operationChanged {
				floor.GeometryRevision++
				if command.FinishChain && command.Type == "patchObstacles" {
					floor = withEditorDraft(floor, peer.member.ID, "", nil, nil)
				}
				scene.Floors[floor.ID] = floor
				changed = true
				restore = func() { scene.Floors[old.ID] = old }
			}
		case "floorCreate":
			if len(scene.Floors) >= geom.MaxSceneFloors {
				issue = "Сейчас сцена поддерживает не больше двух этажей"
				break
			}
			name := strings.TrimSpace(command.Floor.Name)
			if name == "" || utf8.RuneCountInString(name) > 80 {
				issue = "Некорректное имя этажа"
				break
			}
			floor := board.Floor{ID: id(), Name: name, Order: command.Floor.Order, Opacity: 1, WalkableMode: board.WalkableModeExclude, WalkableComponents: []geom.WalkableComponent{}}
			scene.Floors[floor.ID] = floor
			addFloorLayers(scene, floor.ID)
			changed, structural = true, true
			restore = func() {
				delete(scene.Floors, floor.ID)
				for layerID, layer := range scene.Layers {
					if layer.FloorID == floor.ID {
						delete(scene.Layers, layerID)
					}
				}
			}
		case "floorUpdate":
			floor, ok := scene.Floors[command.Floor.ID]
			if !ok {
				issue = "Этаж не найден"
				break
			}
			old := floor
			props := command.FloorProperties
			if props.SwapWith != nil {
				other, exists := scene.Floors[*props.SwapWith]
				if !exists || other.ID == floor.ID {
					issue = "Этаж не найден"
					break
				}
				previousOther := other
				floor.Order, other.Order = other.Order, floor.Order
				if floor.Order == other.Order {
					if floor.ID < other.ID {
						floor.Order++
					} else {
						other.Order++
					}
				}
				scene.Floors[floor.ID], scene.Floors[other.ID] = floor, other
				changed, structural = true, true
				restore = func() { scene.Floors[old.ID], scene.Floors[previousOther.ID] = old, previousOther }
				break
			}
			if props.Name != nil {
				name := strings.TrimSpace(*props.Name)
				if name == "" || utf8.RuneCountInString(name) > 80 {
					issue = "Некорректное имя этажа"
					break
				}
				floor.Name = name
			}
			if props.Order != nil {
				floor.Order = *props.Order
			}
			if props.Opacity != nil {
				if !geom.ValidNumber(*props.Opacity) || *props.Opacity < 0 || *props.Opacity > 1 {
					issue = "Некорректная непрозрачность этажа"
					break
				}
				floor.Opacity = *props.Opacity
			}
			if props.OpacityWhenViewedFromBelow != nil {
				if !geom.ValidNumber(*props.OpacityWhenViewedFromBelow) || *props.OpacityWhenViewedFromBelow < 0 || *props.OpacityWhenViewedFromBelow > 1 {
					issue = "Некорректная видимость этажа снизу"
					break
				}
				floor.OpacityWhenViewedFromBelow = *props.OpacityWhenViewedFromBelow
			}
			if props.RenderFeather != nil {
				if !validRenderFeather(*props.RenderFeather) {
					issue = "Ширина растушёвки должна быть от 0 до 256 пикселей"
					break
				}
				floor.RenderFeather = *props.RenderFeather
			}
			if props.ShowWalkableToPlayers != nil {
				floor.ShowWalkableToPlayers = *props.ShowWalkableToPlayers
			}
			if floor.Name != old.Name || floor.Order != old.Order || floor.Opacity != old.Opacity || floor.OpacityWhenViewedFromBelow != old.OpacityWhenViewedFromBelow || floor.ShowWalkableToPlayers != old.ShowWalkableToPlayers || floor.RenderFeather != old.RenderFeather {
				scene.Floors[floor.ID] = floor
				changed, structural = true, true
				restore = func() { scene.Floors[old.ID] = old }
			}
		case "floorDelete":
			floor, ok := scene.Floors[command.Floor.ID]
			if !ok || len(scene.Floors) <= 1 {
				issue = "Нельзя удалить этот этаж"
				break
			}
			if scene.NPCBehavior != nil {
				for _, z := range scene.NPCBehavior.Zones {
					if z.Floor == floor.ID {
						issue = "Сначала удалите зоны интереса этажа"
						break
					}
				}
			}
			for _, a := range scene.Areas {
				if a.FloorID == floor.ID {
					issue = "Сначала удалите области воздействия этажа"
					break
				}
			}
			if issue != "" {
				break
			}
			for _, token := range scene.Tokens {
				if token.FloorID == floor.ID {
					issue = "Сначала перенесите токены с этажа"
					break
				}
			}
			for _, element := range scene.Elements {
				if element.FloorID == floor.ID {
					issue = "Сначала удалите или перенесите элементы этажа"
					break
				}
			}
			for _, transition := range scene.Transitions {
				if transition.EndpointA.FloorID == floor.ID || transition.EndpointB.FloorID == floor.ID {
					issue = "Сначала удалите переходы этажа"
					break
				}
			}
			if issue != "" {
				break
			}
			removedLayers := map[string]Layer{}
			for layerID, layer := range scene.Layers {
				if layer.FloorID == floor.ID {
					removedLayers[layerID] = layer
					delete(scene.Layers, layerID)
				}
			}
			delete(scene.Floors, floor.ID)
			changed, structural = true, true
			restore = func() {
				scene.Floors[floor.ID] = floor
				for layerID, layer := range removedLayers {
					scene.Layers[layerID] = layer
				}
			}
		case "layerCreate":
			name := strings.TrimSpace(command.Layer.Name)
			if scene.Floors[command.Layer.FloorID].ID == "" || name == "" || utf8.RuneCountInString(name) > 80 {
				issue = "Некорректный слой"
				break
			}
			layer := Layer{ID: id(), FloorID: command.Layer.FloorID, Name: name, Kind: layerKindVisual, Order: command.Layer.Order, Visible: true, Opacity: 1}
			scene.Layers[layer.ID] = layer
			changed, structural = true, true
			restore = func() { delete(scene.Layers, layer.ID) }
		case "layerUpdate":
			layer, ok := scene.Layers[command.Layer.ID]
			if !ok {
				issue = "Слой не найден"
				break
			}
			old := layer
			props := command.LayerProperties
			if props.FloorID != nil {
				if layer.Kind == layerKindTokens && *props.FloorID != layer.FloorID {
					issue = "Слой персонажей привязан к этажу"
					break
				}
				if scene.Floors[*props.FloorID].ID == "" {
					issue = "Этаж не найден"
					break
				}
				if *props.FloorID != layer.FloorID && len(session.effectLinks) != 0 {
					for id, e := range scene.Elements {
						if e.LayerID != layer.ID {
							continue
						}
						e.FloorID = *props.FloorID
						if !session.validAnchorEdit(scene, id, e) {
							issue = errAnchorEdit.Error()
							break
						}
					}
					if issue != "" {
						break
					}
				}
				layer.FloorID = *props.FloorID
			}
			if props.Name != nil {
				name := strings.TrimSpace(*props.Name)
				if name == "" || utf8.RuneCountInString(name) > 80 {
					issue = "Некорректное имя слоя"
					break
				}
				layer.Name = name
			}
			if props.Order != nil {
				layer.Order = *props.Order
			}
			if props.Visible != nil && layer.Kind == layerKindVisual {
				layer.Visible = *props.Visible
			}
			if props.Locked != nil && layer.Kind == layerKindVisual {
				layer.Locked = *props.Locked
				layer.IndividualLocks = layer.Locked
			}
			if props.Opacity != nil {
				if layer.Kind != layerKindVisual {
					issue = "Непрозрачность доступна только визуальному слою"
					break
				}
				if !geom.ValidNumber(*props.Opacity) || *props.Opacity < 0 || *props.Opacity > 1 {
					issue = "Некорректная прозрачность"
					break
				}
				layer.Opacity = *props.Opacity
			}
			previousOrders := map[string]Layer{}
			if props.Slot != nil {
				// Slot is an index in descending visual order, excluding the moving layer.
				others := orderedLayers(scene, layer.FloorID)
				filtered := make([]Layer, 0, len(others))
				for i := len(others) - 1; i >= 0; i-- {
					if others[i].ID != layer.ID {
						filtered = append(filtered, others[i])
					}
				}
				slot := *props.Slot
				if slot < 0 || slot > len(filtered) {
					issue = "Некорректная позиция слоя"
					break
				}
				for i, other := range filtered {
					order := len(filtered) + 1 - i
					if i >= slot {
						order--
					}
					if other.Order != order {
						previousOrders[other.ID] = other
						other.Order = order
						scene.Layers[other.ID] = other
					}
				}
				layer.Order = len(filtered) + 1 - slot
			}
			var changedLocks []string
			if props.Locked != nil && layer.Kind == layerKindVisual {
				changedLocks = setLayerLocks(scene, layer.ID, layer.Locked)
			}
			if layer != old || len(previousOrders) != 0 || len(changedLocks) != 0 {
				scene.Layers[layer.ID] = layer
				changed, structural = true, true
				// Move contents with their layer in one durable mutation; preserve IDs and transforms.
				if old.FloorID != layer.FloorID {
					moveLayerContents(scene, layer.ID, layer.FloorID)
				}
				restore = func() {
					scene.Layers[old.ID] = old
					for _, id := range changedLocks {
						element := scene.Elements[id]
						element.Locked = !layer.Locked
						scene.Elements[id] = element
					}
					for id, previous := range previousOrders {
						scene.Layers[id] = previous
					}
					if old.FloorID != layer.FloorID {
						moveLayerContents(scene, old.ID, old.FloorID)
					}
				}
			}
		case "layerDelete":
			layer, ok := scene.Layers[command.Layer.ID]
			if !ok || layer.Kind != layerKindVisual {
				issue = "Нельзя удалить этот слой"
				break
			}
			for _, element := range scene.Elements {
				if element.LayerID == layer.ID {
					issue = "Сначала удалите или перенесите элементы слоя"
					break
				}
			}
			if issue != "" {
				break
			}
			delete(scene.Layers, layer.ID)
			changed, structural = true, true
			restore = func() { scene.Layers[layer.ID] = layer }
		case "elementCreate":
			if command.CopyElementID != "" {
				source, ok := scene.Elements[command.CopyElementID]
				if !ok {
					issue = "Элемент для копирования не найден"
					break
				}
				source.Transform = command.Element.Transform
				source.Name = command.Element.Name
				if command.CopyElementZOrder != nil {
					source.ZOrder = *command.CopyElementZOrder
				}
				command.Element = source
			}
			if command.SceneObjectPresetID != "" {
				if command.CopyElementID != "" {
					issue = "Несовместимые источники объекта"
					break
				}
				element, err := session.Ruleset.instantiateSceneObjectPreset(command.SceneObjectPresetID, command.Element)
				if err != nil {
					issue = err.Error()
					break
				}
				if command.SceneObjectWithoutAsset {
					element.AssetID = ""
				}
				command.Element = element
			}
			asset, ok := session.Assets[command.Element.AssetID]
			if !(command.Element.AssetID == "" && command.Element.Interaction != nil) && (!ok || !raster.IsSceneRasterKind(asset.Kind)) {
				issue = "Изображение не найдено"
				break
			}
			if raster.UniversalMedia(asset) && !mediaReady(s.root, asset, "scene") {
				issue = "Сначала подготовьте изображение в медиатеке"
				break
			}
			element := command.Element
			if err := validateObjectInteraction(session, element.Interaction); err != nil {
				issue = err.Error()
				break
			}
			element.ID = id()
			if element.FloorID == "" {
				element.FloorID = firstFloorID(scene)
			}
			if element.LayerID == "" {
				element.LayerID = firstLayerID(scene, element.FloorID)
			}
			layer := scene.Layers[element.LayerID]
			if element.FloorID != layer.FloorID || layer.Kind != layerKindVisual {
				issue = "Элемент можно поместить только в визуальный слой своего этажа"
				break
			}
			if command.SceneObjectPresetID != "" {
				if !layer.Visible || layer.Opacity <= 0 || scene.Floors[layer.FloorID].Opacity <= 0 {
					issue = "Нужен видимый визуальный слой"
					break
				}
				element.ZOrder = 0
				for _, other := range scene.Elements {
					if other.LayerID == layer.ID && other.ZOrder >= element.ZOrder {
						element.ZOrder = other.ZOrder + 1
					}
				}
			}
			if element.Transform.Width <= 0 {
				element.Transform.Width = float64(asset.Width)
				if element.AssetID == "" {
					element.Transform.Width = 48
				}
			}
			if element.Transform.Height <= 0 {
				element.Transform.Height = float64(asset.Height)
				if element.AssetID == "" {
					element.Transform.Height = 48
				}
			}
			if !validTransform(element.Transform) || element.Opacity < 0 || element.Opacity > 1 {
				issue = "Некорректный элемент"
				break
			}
			if element.Name == "" {
				element.Name = strings.TrimSuffix(asset.Filename, ".png")
				if element.AssetID == "" {
					element.Name = "Объект"
				}
			}
			element.Locked = element.Locked || layer.Locked
			scene.Elements[element.ID] = element
			oldElement, nextElement, elementExisted, elementExists = SceneElement{}, element, false, true
			changed, assetRefsChanged = true, true
			restore = func() { delete(scene.Elements, element.ID) }
		case "elementUpdate":
			element, ok := scene.Elements[command.Element.ID]
			if groundItem(element) != nil {
				issue = errGroundEdit.Error()
				break
			}
			if !ok {
				issue = "Элемент не найден"
				break
			}
			old := element
			if command.SceneObjectPresetID != "" {
				layer := scene.Layers[element.LayerID]
				if element.AssetID == "" || element.Interaction != nil || element.Locked || !element.Visible || element.Opacity <= 0 || !layer.Visible || layer.Opacity <= 0 || scene.Floors[element.FloorID].Opacity <= 0 {
					issue = "Нужен видимый незаблокированный ассет без настроенной интерактивности"
					break
				}
				next, err := session.Ruleset.instantiateSceneObjectPreset(command.SceneObjectPresetID, element)
				if err != nil {
					issue = err.Error()
					break
				}
				// Assign only gameplay data and the template name; preserve the placed image and geometry.
				element = next
				scene.Elements[element.ID] = element
				oldElement, nextElement, elementExisted, elementExists = old, element, true, true
				changed, assetRefsChanged = true, true
				restore = func() { scene.Elements[old.ID] = old }
				break
			}
			props := command.ElementProperties
			if props.AssetID != nil {
				asset, ok := session.Assets[*props.AssetID]
				if !ok || !raster.IsSceneRasterKind(asset.Kind) {
					issue = "Изображение не найдено"
					break
				}
				if raster.UniversalMedia(asset) && !mediaReady(s.root, asset, "scene") {
					issue = "Сначала подготовьте изображение в медиатеке"
					break
				}
				element.AssetID = asset.ID
			}
			if props.RemoveInteraction {
				if element.AssetID == "" {
					issue = "Сначала назначьте изображение объекту или удалите сам объект"
					break
				}
				element.Interaction = nil
			} else if props.Interactive != nil {
				interaction := ObjectInteraction{}
				if element.Interaction != nil {
					interaction = *element.Interaction
				}
				interaction.Disabled = !*props.Interactive
				element.Interaction = &interaction
			}
			if props.Name != nil {
				name := strings.TrimSpace(*props.Name)
				if utf8.RuneCountInString(name) > 120 {
					issue = "Слишком длинное имя элемента"
					break
				}
				element.Name = name
			}
			if props.FloorID != nil {
				element.FloorID = *props.FloorID
			}
			if props.LayerID != nil {
				element.LayerID = *props.LayerID
			}
			layer := scene.Layers[element.LayerID]
			if layer.ID == "" || layer.Kind != layerKindVisual || layer.FloorID != element.FloorID {
				issue = "Элемент можно поместить только в визуальный слой своего этажа"
				break
			}
			if props.ZOrder != nil {
				element.ZOrder = *props.ZOrder
			}
			if props.Visible != nil {
				element.Visible = *props.Visible
			}
			if props.Locked != nil {
				element.Locked = *props.Locked
			}
			if props.Opacity != nil {
				if !geom.ValidNumber(*props.Opacity) || *props.Opacity < 0 || *props.Opacity > 1 {
					issue = "Некорректная прозрачность"
					break
				}
				element.Opacity = *props.Opacity
			}
			if !session.validAnchorEdit(scene, element.ID, element) {
				issue = errAnchorEdit.Error()
				break
			}
			if element != old {
				scene.Elements[element.ID] = element
				oldElement, nextElement, elementExisted, elementExists = old, element, true, true
				changed = true
				assetRefsChanged = old.AssetID != element.AssetID || old.Interaction != element.Interaction
				restore = func() { scene.Elements[old.ID] = old }
			}
		case "editorElements":
			if command.Seq == 0 || sceneID != peer.sceneID {
				issue = "Требуется подтверждение группы"
				break
			}
			batchBuilder = session.editBuilder(scene, peer.member.ID, command, stream, digest, oldRevision)
			var err error
			restore, batchFiles, err = editElements(session, scene, command.EditorElements, batchBuilder)
			if err != nil {
				if restore != nil {
					restore()
					restore = nil
				}
				issue = err.Error()
				break
			}
			changed, structural, assetRefsChanged = len(batchBuilder.set.Changes) > 0, true, len(batchFiles) > 0
		case "elementPreview", "elementTransform":
			element, ok := scene.Elements[command.Element.ID]
			if !ok {
				issue = "Элемент не найден"
				break
			}
			if element.Locked {
				issue = "Изображение заблокировано"
				break
			}
			if !validTransform(command.Element.Transform) {
				issue = "Некорректный transform"
				break
			}
			if command.Type == "elementPreview" {
				preview := element
				preview.Transform = command.Element.Transform
				s.publishElement(session, sceneID, element, true, preview, true, true)
				return
			}
			old := element
			element.Transform = command.Element.Transform
			if element != old {
				scene.Elements[element.ID] = element
				oldElement, nextElement, elementExisted, elementExists = old, element, true, true
				changed = true
				restore = func() { scene.Elements[old.ID] = old }
			}
		case "elementDelete":
			element, ok := scene.Elements[command.Element.ID]
			if groundItem(element) != nil {
				issue = errGroundEdit.Error()
				break
			}
			if !ok {
				issue = "Элемент не найден"
				break
			}
			if !session.validAnchorEdit(scene, element.ID, SceneElement{}) {
				issue = errAnchorEdit.Error()
				break
			}
			delete(scene.Elements, element.ID)
			oldElement, elementExisted = element, true
			changed, assetRefsChanged = true, true
			restore = func() { scene.Elements[element.ID] = element }
		case "transitionCreate":
			transition := command.Transition
			transition.ID = id()
			if transition.Direction == "" {
				transition.Direction = "bidirectional"
			}
			if !validTransition(scene, transition) {
				issue = "Некорректный переход"
				break
			}
			scene.Transitions[transition.ID] = transition
			changed, structural = true, true
			restore = func() { delete(scene.Transitions, transition.ID) }
		case "transitionVisibility":
			if command.TransitionVisibility == nil || command.Seq == 0 || sceneID != peer.sceneID {
				issue = "Не удалось изменить видимость переходов"
				break
			}
			visible := *command.TransitionVisibility
			for key, t := range scene.Transitions {
				if t.ShowToPlayers == visible && t.VisibleEndpoint == "" {
					continue
				}
				t.ShowToPlayers, t.VisibleEndpoint = visible, ""
				scene.Transitions[key] = t
				changed = true
			}
			structural = changed
			restore = func() { scene.Transitions = editorBase.transitions }
		case "transitionUpdate":
			old, ok := scene.Transitions[command.Transition.ID]
			if !ok {
				issue = "Переход не найден"
				break
			}
			transition := command.Transition
			if transition.Direction == "" {
				transition.Direction = old.Direction
			}
			if !validTransition(scene, transition) {
				issue = "Некорректный переход"
				break
			}
			if transition != old {
				scene.Transitions[transition.ID] = transition
				changed, structural = true, true
				restore = func() { scene.Transitions[old.ID] = old }
			}
		case "transitionDelete":
			transition, ok := scene.Transitions[command.Transition.ID]
			if !ok {
				issue = "Переход не найден"
				break
			}
			delete(scene.Transitions, transition.ID)
			changed, structural = true, true
			restore = func() { scene.Transitions[transition.ID] = transition }
		case "assetRetention":
			asset, ok := session.Assets[command.AssetID]
			if !ok || (command.RetentionPolicy != raster.AssetKeep && command.RetentionPolicy != raster.AssetReclaimable) {
				issue = "Некорректная политика ассета"
				break
			}
			old := asset
			assetsBeforeMutation = make(map[string]raster.Asset, len(session.Assets))
			for assetID, current := range session.Assets {
				assetsBeforeMutation[assetID] = current
			}
			asset.RetentionPolicy = command.RetentionPolicy
			session.Assets[asset.ID] = asset
			if asset != old {
				changed, assetRefsChanged = true, true
				restore = func() { session.Assets[old.ID] = old }
			}
		}
	}

	geometryChangesAreas := issue == "" && changed && command.Type == "patchObstacles" && session.sceneHasAreaModifiers(scene)
	if geometryChangesAreas {
		beforeCharacters := session.CharacterRevision
		if err := clock.reconcileAreaModifiers(true); err != nil {
			clock.rollback()
			restore()
			issue, changed, resyncOnIssue = err.Error(), false, true
		} else {
			if len(clock.changed) > 0 {
				session.CharacterRevision++
			}
			restoreGeometry := restore
			restore = func() { clock.rollback(); restoreGeometry(); session.CharacterRevision = beforeCharacters }
		}
	}
	oldAssets := map[string]raster.Asset(nil)
	if issue == "" && changed && !draftOnly {
		if assetRefsChanged {
			oldAssets = assetsBeforeMutation
			if oldAssets == nil {
				oldAssets = make(map[string]raster.Asset, len(session.Assets))
				for assetID, asset := range session.Assets {
					oldAssets[assetID] = asset
				}
			}
			refreshAssetOrphans(session, time.Now())
		}
		scene.Revision++
		s.dirty = true
		if elementExisted || elementExists {
			scene.applyElementRuntimeChange(oldElement, elementExisted, nextElement, elementExists)
		} else if tokenExisted || tokenExists {
			scene.applyTokenRuntimeChange(oldToken, tokenExisted, nextToken, tokenExists)
		} else if structural {
			scene.rebuildRuntime()
		} else if (command.Type == "patchObstacles" || command.Type == "setObstacleSettings" || command.Type == "resetFog" || command.Type == "npcBehavior" || command.Type == "npcRouteSet" || command.Type == "npcRouteStop") &&
			scene.runtime != nil && scene.runtime.revision == oldRevision {
			scene.runtime.revision = scene.Revision
			if command.Type == "patchObstacles" {
				delete(scene.runtime.preparedObstacles, command.FloorID)
			}
		}
	}
	if command.Seq > 0 {
		if brush && generation == nil {
			generation = &generationResult{Problem: problem("forbidden", "npcSpawn", issue)}
		}
		if generation != nil && issue == "" {
			generation.Revision = session.CharacterRevision
		}
		session.Receipts[stream] = Receipt{Seq: command.Seq, Error: issue, Digest: digest, Updated: time.Now().Unix(), Generation: generation}
		if persistence == persistenceImmediate || issue != "" || changed {
			s.dirty = true
		}
	}
	immediateSave := persistence == persistenceImmediate || (persistence == persistenceCoalesced && (issue != "" || changed && command.Type == "elementTransform") && command.Seq > 0)
	if immediateSave {
		if game && issue == "" && changed {
			changes.game = true
			changes.full = changes.transition || changes.operation != "next"
			before := newActionChangeBefore()
			before.includeClock(&clock)
			if c := clock.joined; c != nil {
				before.characters[c.ID] = *c
			}
			before.record(changes, session)
		}
		if changes != nil && !game && issue == "" && changed {
			changes.obstaclePatch(scene, obstacleBefore, scene.Floors[obstacleBefore.ID], command.ObstaclePatch)
			if geometryChangesAreas {
				before := newActionChangeBefore()
				before.includeClock(&clock)
				before.record(changes, session)
			}
		}
		var editErr error
		if !game && issue == "" && changed && !draftOnly && command.Seq > 0 && !playerTurn && !peer.playerPreview && !(command.Type == "npcSpawn" && !brush && session.CombatSceneID == sceneID) {
			b := changes
			if b == nil {
				b = session.editBuilder(scene, peer.member.ID, command, stream, digest, oldRevision)
			}
			if batchBuilder != nil {
				editErr = session.recordEdit(batchBuilder, currentFloorForPeer(peer, scene), batchFiles...)
				if !assetRefsChanged {
					changes = batchBuilder
				}
			} else {
				editErr = editorBase.record(session, b, scene, command, obstacleBefore, oldElement, nextElement, elementExisted, elementExists, &clock)
				if command.Type == "elementTransform" {
					changes = b
				}
			}
		}
		if session.editing != nil && oldAssets != nil {
			refreshAssetOrphans(session, command.at)
		}
		if issue == "" && scaleChanged && changed {
			editErr = session.stageCombatBoundary(command, sceneID, nil, true)
		}
		if editErr == nil && session.editing != nil && !game {
			for _, e := range session.editing.rows {
				if e != nil && e.AuthorID == peer.member.ID && e.SceneID == sceneID && e.Seq == command.Seq && e.Stream == stream {
					editErr = session.stageCombatBoundary(command, sceneID, e.Changes, false)
					break
				}
			}
		}
		saveErr := editErr
		if saveErr == nil {
			saveErr = changes.save(s, session)
		}
		edited := session.editing != nil
		session.finishEdit(saveErr == nil)
		s.finishCombatBoundary(session, saveErr == nil)
		if saveErr != nil {
			if restore != nil {
				restore()
			}
			if oldAssets != nil {
				session.Assets = oldAssets
			}
			if scene != nil {
				scene.Revision = oldRevision
				scene.rebuildRuntime()
			}
			s.dirty = oldDirty
			if previousReceipt.Seq == 0 {
				delete(session.Receipts, stream)
			} else {
				session.Receipts[stream] = previousReceipt
			}
			if errors.Is(saveErr, errCombatCapacity) {
				editErr = errCombatCapacity
			}
			if editErr != nil {
				s.rejectEdit(session, peer, command, stream, digest, previousReceipt, editErr)
				return
			}
			s.send(peer, map[string]any{"type": "saveError", "client": command.Client, "seq": command.Seq, "message": "Не удалось сохранить изменение сцены. Команда не подтверждена; будет повторена"})
			if scene != nil {
				s.send(peer, s.snapshotSceneForPeer(session, peer))
			}
			return
		}
		if edited {
			s.publishEdits(session, sceneID)
		}
	}
	if issue == "" && command.Type == "floorDelete" {
		delete(scene.npcFloors, command.Floor.ID)
		delete(scene.npcNav, command.Floor.ID)
	}
	if issue == "" && command.Type == "npcBehavior" && command.NPCEdit.Operation == "wallEditor" && command.NPCEdit.EditorSession == peer.wallEditorSession {
		if command.NPCEdit.Value {
			s.enterWallEditor(session, scene, peer, command.at)
		} else {
			s.leaveWallEditor(session, peer)
		}
	}
	if !immediateSave && issue == "" {
		if changed {
			s.deferContent(session, scene, command)
		}
		if command.Seq > 0 {
			s.deferReceipt(session, stream)
		}
	}
	if command.Seq > 0 && s.pruneStoredReceipts(session, stream) && (persistence == persistenceImmediate || issue != "" || changed) {
		s.dirty = true
	}
	if issue == "" && changed && !draftOnly {
		if scene.Fog != nil && (command.Type == "resetFog" || command.Type == "floorDelete" || command.Type == "floorCreate" || command.Type == "setObstacleSettings") {
			s.fog.cleanup = true
		}
		if command.Type != "npcBehavior" && command.Type != "initiativeUpdate" && command.Type != "areaDelete" && command.Type != "areaCreate" && session.sceneHasAreaModifiers(scene) {
			session.areaModifiersDirty = true
		}
		switch {
		case command.Type == "npcBehavior":
			s.commitNPCEdit(session, scene, command.NPCEdit, resetNPC, maxTime(command.at, time.Now()))
		case command.Type == "npcRouteSet":
			s.installNPCOrder(session, scene, command.Token.ID, command.at)
		case command.Type == "npcRouteStop":
			s.manualNPC(session, scene, command.Token.ID, command.at)
		case command.Type == "initiativeUpdate":
			now := command.at
			switch command.InitiativeCommand.Operation {
			case "start":
				s.pauseSceneNPCs(scene)
				s.publishVisionChanges(session, scene)
			case "end":
				scene.discardCombatHeadings()
				s.resumeSceneNPCs(scene, now)
				s.syncNPCBehavior(session, scene, now)
				s.publishVisionChanges(session, scene)
			}
			clock.publish(s, now)
			if len(session.PendingActions) != 0 {
				s.expireSessionActions(session, now)
			}
			switch command.InitiativeCommand.Operation {
			case "start", "end", "interval", "movementPolicy", "effectTime", "combatSettings", "combatOptions":
				if command.InitiativeCommand.Operation == "combatSettings" {
					s.publishResourceOverlayConfig(session)
					s.refreshCharacterWatches(session, nil, true)
				}
				for p := range s.peers {
					if p.session == session.ID {
						if sc := session.Scenes[p.sceneID]; sceneVisible(sc, p.member) && (!p.playerPreview || sc.Published) {
							s.sendMapState(session, sc, p)
						}
					}
				}
			default:
				s.publishMapState(session, scene)
			}
		case command.Type == "areaDelete" || command.Type == "areaCreate" || command.Type == "areaGeometrySet":
			clock.publish(s, time.Now())
		case command.Type == "patchObstacles" && scene.ObstacleSettings.FieldOfView:
			s.publishObstacleFloor(session, scene, command.FloorID)
			s.publishAreaState(session, scene)
			if geometryChangesAreas {
				clock.publish(s, time.Now())
			}
		case command.Type == "mapToolsSet" || command.Type == "npcSpawn":
			if command.Type == "npcSpawn" {
				s.syncNPCBehavior(session, scene, time.Now())
				clock.publish(s, time.Now())
				s.publishBestiaryChanged(session)
				s.refreshCharacterWatches(session, nil, true)
				for p := range s.peers {
					if p.session == session.ID && p.sceneID == scene.ID {
						p.previewChoicesSent = false
					}
				}
			}
			if structural {
				var catalog map[string]GMTokenLocator
				for p := range s.peers {
					if p.session == session.ID && p.sceneID == scene.ID && sceneVisible(scene, p.member) {
						snapshot := s.snapshotSceneForPeer(session, p)
						if value, ok := snapshot.(map[string]any); ok && value["type"] == "snapshot" && memberIsGM(p.member) && !p.playerPreview {
							if catalog == nil {
								registry, _ := MergeDefinitionRegistries(sessionRegistries(session))
								catalog = gmTokenCatalog(session, registry, scene)
							}
							value["tokenCatalog"] = catalog
						}
						s.send(p, snapshot)
					}
				}
			} else {
				s.publishMapState(session, scene)
			}
			s.publishAreaState(session, scene)
		case elementExisted || elementExists:
			s.publishElement(session, sceneID, oldElement, elementExisted, nextElement, elementExists, command.Type == "elementPreview")
		case tokenExisted || tokenExists:
			s.publish(session, sceneID, "upsert", oldToken, tokenExisted, nextToken)
		default:
			s.publishSceneSnapshot(session, sceneID)
			if geometryChangesAreas {
				clock.publish(s, time.Now())
			}
		}
	} else if issue != "" {
		if command.Seq == 0 {
			s.send(peer, map[string]string{"type": "error", "message": issue})
		}
		if scene != nil && (command.Seq == 0 || resyncOnIssue) {
			s.send(peer, s.snapshotSceneForPeer(session, peer))
		}
	}
	if command.Seq > 0 {
		if brush && issue == "" {
			delete(session.generationDrafts, command.NPCSpawn.PreviewID)
		}
		ack(session.Receipts[stream])
	}
}

func geometryCommand(commandType string) bool {
	switch commandType {
	case "combatUndo", "combatRedo", "editorUndo", "editorRedo", "addWalkableRect", "subtractWalkableRect", "moveWalkableComponent", "deleteWalkableComponent", "setWalkableMode", "setRenderBounds", "clearRenderBounds", "editAreaGeometry", "saveAreaDraft", "saveObstacleDraft", "patchObstacles", "setObstacleSettings", "resetFog":
		return true
	}
	return false
}

func walkableCommandIssue(err error) string {
	if errors.Is(err, geom.ErrGeometryLimitExceeded) {
		return "Превышен лимит геометрии"
	}
	return "Некорректная геометрия"
}

func sceneRevision(session *Session, sceneID string) uint64 {
	if scene := session.Scenes[sceneID]; scene != nil {
		return scene.Revision
	}
	return 0
}

func elementVisibleToPeer(peer *peer, scene *Scene, element SceneElement) bool {
	if _, visible := visibleFloorSet(scene, currentFloorForPeer(peer, scene))[element.FloorID]; !visible {
		return false
	}
	return !peerUsesPlayerProjection(peer) || scene.ensureRuntime().elementPublic(element)
}

func elementLoadedForPeer(peer *peer, scene *Scene, element SceneElement) bool {
	return peer.region != nil && elementVisibleToPeer(peer, scene, element) && elementIntersectsRegion(element, *peer.region)
}

func (s *Server) publishElement(session *Session, sceneID string, old SceneElement, existed bool, next SceneElement, nextExists bool, compact bool) {
	for peer := range s.peers {
		if peer.session != session.ID || peer.sceneID != sceneID {
			continue
		}
		scene := session.Scenes[sceneID]
		if scene == nil {
			continue
		}
		oldLoaded := existed && elementLoadedForPeer(peer, scene, old)
		newLoaded := nextExists && elementLoadedForPeer(peer, scene, next)
		v := visionForPeer(session, scene, peer, currentFloorForPeer(peer, scene))
		if v != nil {
			_, oldLoaded = peer.visionElements[old.ID]
			newLoaded = newLoaded && elementInVision(v, next)
			if peer.visionElements != nil {
				if newLoaded {
					peer.visionElements[next.ID] = next
				} else {
					delete(peer.visionElements, old.ID)
				}
			}
		}
		gmCatalog := memberIsGM(peer.member) && !peer.playerPreview && !compact
		if !oldLoaded && !newLoaded && !gmCatalog {
			continue
		}
		message := map[string]any{"type": "elementUpsert", "sceneId": sceneID, "revision": scene.Revision, "id": next.ID}
		switch {
		case !oldLoaded && !newLoaded && nextExists:
			message["type"] = "elementCatalogUpsert"
		case !oldLoaded && !newLoaded:
			message["type"] = "elementCatalogDelete"
			message["id"] = old.ID
		case oldLoaded && !newLoaded:
			message["type"] = "elementDelete"
			message["id"] = old.ID
		case compact && oldLoaded && newLoaded:
			message["type"] = "elementTransform"
			message["transform"] = next.Transform
		case newLoaded:
			message["element"] = projectObjectElement(next)
			if existed && !oldLoaded && visionVisualSettings(session).EntityFade && peerUsesPlayerProjection(peer) && restrictedVision(v) && old.Interaction != nil && next.Interaction != nil && old.FloorID == next.FloorID && peer.region != nil && elementIntersectsRegion(old, *peer.region) && !elementInVision(v, old) {
				message["revealed"] = true
			}
			if asset, ok := session.Assets[next.AssetID]; ok {
				message["asset"] = raster.PublicAsset(asset)
			}
		}
		if gmCatalog {
			if nextExists {
				message["catalogElement"] = catalogElement(next)
			} else {
				message["catalogDeleted"] = true
			}
		}
		peer.delivery++
		message["delivery"] = peer.delivery
		s.send(peer, message)
	}
}

// A layer lock is a bulk edit. Only changed elements need rollback on save failure.
func setLayerLocks(scene *Scene, layerID string, locked bool) []string {
	var changed []string
	for id, element := range scene.Elements {
		if element.LayerID != layerID || element.Locked == locked {
			continue
		}
		element.Locked = locked
		scene.Elements[id] = element
		changed = append(changed, id)
	}
	return changed
}

// Moving a layer changes only the floor association of its own contents.
func moveLayerContents(scene *Scene, layerID, floorID string) {
	for id, e := range scene.Elements {
		if e.LayerID == layerID {
			e.FloorID = floorID
			scene.Elements[id] = e
		}
	}
}

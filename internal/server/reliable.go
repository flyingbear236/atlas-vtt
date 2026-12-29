package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"planar/internal/board"
	defs "planar/internal/definition"
	"planar/internal/dice"
	geom "planar/internal/geometry"
	"planar/internal/maptools"
	"planar/internal/raster"
)

// One outstanding reliable command per browser stream. Business receipts are
// persisted before ACK; coalesced transform receipts persist on the next flush.
type Receipt struct {
	Generation        *generationResult   `json:"generation,omitempty"`
	Seq               uint64              `json:"seq"`
	Error             string              `json:"error,omitempty"`
	RequirementFailed bool                `json:"requirementFailed,omitempty"`
	Digest            string              `json:"digest"`
	Updated           int64               `json:"updated,omitempty"`
	CharacterID       string              `json:"characterId,omitempty"`
	RollEvent         *dice.RollEvent     `json:"rollEvent,omitempty"`
	Action            *actionJournalEntry `json:"action,omitempty"`
}

const maxReceiptsPerSession = 2048

const persistenceFlushInterval = 5 * time.Second

const storageDegradedMessage = "Сервер временно не может сохранять изменения на диск. Работа продолжается, но при аварийном завершении процесса несохранённые изменения могут быть потеряны"

const movementBlockedErrorCode = "movementBlocked"

const previewContextChangedErrorCode = "previewContextChanged"

const previewContextChangedIssue = "Контекст Player View изменился"

const movementBlockedIssue = "Путь перекрыт"
const movementPlacementIssue = "Нельзя остановиться в выбранной точке. Выберите свободное место"

func isMovementGeometryIssue(issue string) bool {
	return issue == movementBlockedIssue || issue == movementPlacementIssue
}

type persistenceClass uint8

const (
	persistenceImmediate persistenceClass = iota
	persistenceRealtime
	persistenceCoalesced
)

// Position/transform commands are classified here rather than in Token
// storage. Future movable Scene Objects and Layers can use the same lifecycle.
func commandPersistence(commandType string) persistenceClass {
	switch commandType {
	case "move", "visionDirectionPreview":
		return persistenceRealtime
	case "elementPreview":
		return persistenceRealtime
	case "final", "visionDirectionFinal", "elementTransform", "saveAreaDraft", "saveObstacleDraft":
		return persistenceCoalesced
	default:
		return persistenceImmediate
	}
}

func receiptGapAllowed(c Command) bool {
	// Coalesced positions deliberately tolerate sequence gaps after an unclean
	// server stop: ACKed transforms may have been accepted in RAM but not yet
	// reached the periodic persistence flush.
	return commandPersistence(c.Type) == persistenceCoalesced
}

func (s *Server) pruneStoredReceipts(ss *Session, keep string) bool {
	if !pruneReceipts(ss, keep) {
		return false
	}
	s.deferCampaign(ss)
	return true
}

func pruneReceipts(ss *Session, keep string) bool {
	if len(ss.Receipts) <= maxReceiptsPerSession {
		return false
	}
	type receiptAge struct {
		key     string
		updated int64
	}
	items := make([]receiptAge, 0, len(ss.Receipts))
	for key, receipt := range ss.Receipts {
		if key != keep {
			items = append(items, receiptAge{key: key, updated: receipt.Updated})
		}
	}
	sort.Slice(items, func(i, j int) bool { return items[i].updated < items[j].updated })
	remove := len(ss.Receipts) - maxReceiptsPerSession
	for i := 0; i < remove && i < len(items); i++ {
		key := items[i].key
		delete(ss.Receipts, key)
		if _, usedForActions := ss.ActionStreams[key]; usedForActions {
			// The evicted sequence can no longer distinguish a retry from a
			// fresh tab. Require a newer generation to open another stream.
			delete(ss.ActionStreams, key)
			ss.ActionGeneration++
		}
	}
	return remove > 0
}

type Properties struct {
	Name     *string   `json:"name,omitempty"`
	Size     *float64  `json:"size,omitempty"`
	Color    *string   `json:"color,omitempty"`
	Opacity  *float64  `json:"opacity,omitempty"`
	OwnerIDs *[]string `json:"ownerIds,omitempty"`
	Hidden   *bool     `json:"hidden,omitempty"`
	Asset    *string   `json:"asset,omitempty"`
	FloorID  *string   `json:"floorId,omitempty"`
}

type ElementProperties struct {
	AssetID           *string  `json:"assetId,omitempty"`
	Interactive       *bool    `json:"interactive,omitempty"`
	RemoveInteraction bool     `json:"removeInteraction,omitempty"`
	Name              *string  `json:"name,omitempty"`
	FloorID           *string  `json:"floorId,omitempty"`
	LayerID           *string  `json:"layerId,omitempty"`
	ZOrder            *int     `json:"zOrder,omitempty"`
	Visible           *bool    `json:"visible,omitempty"`
	Locked            *bool    `json:"locked,omitempty"`
	Opacity           *float64 `json:"opacity,omitempty"`
}

type LayerProperties struct {
	Slot    *int     `json:"slot,omitempty"`
	FloorID *string  `json:"floorId,omitempty"`
	Name    *string  `json:"name,omitempty"`
	Order   *int     `json:"order,omitempty"`
	Visible *bool    `json:"visible,omitempty"`
	Locked  *bool    `json:"locked,omitempty"`
	Opacity *float64 `json:"opacity,omitempty"`
}

type FloorProperties struct {
	SwapWith                   *string  `json:"swapWith,omitempty"`
	Name                       *string  `json:"name,omitempty"`
	Order                      *int     `json:"order,omitempty"`
	Opacity                    *float64 `json:"opacity,omitempty"`
	OpacityWhenViewedFromBelow *float64 `json:"opacityWhenViewedFromBelow,omitempty"`
	RenderFeather              *int     `json:"renderFeather,omitempty"`
	ShowWalkableToPlayers      *bool    `json:"showWalkableToPlayers,omitempty"`
}

type Command struct {
	ReactionPolicy    *reactionPolicyEdit `json:"reactionPolicy,omitempty"`
	Simulation        *simulationSettings `json:"simulation,omitempty"`
	Background        *bool               `json:"background,omitempty"`
	Generation        json.RawMessage     `json:"generation,omitempty"`
	CombatBoundary    *combatRequest      `json:"combatBoundary,omitempty"`
	Combat            *combatRequest      `json:"combat,omitempty"`
	BattleContext     string              `json:"battleContext,omitempty"`
	Editor            *editorRequest      `json:"editor,omitempty"`
	Cooperative       bool                `json:"cooperative,omitempty"`
	FinishChain       bool                `json:"finishChain,omitempty"`
	EditorChunk       *editorChunk        `json:"editorChunk,omitempty"`
	EditorElements    []elementEdit       `json:"editorElements,omitempty"`
	assembled         bool
	NPCTraffic        bool               `json:"npcTraffic,omitempty"`
	NPCSpawn          *npcSpawnRequest   `json:"npcSpawn,omitempty"`
	NPCEdit           *npcEdit           `json:"npcEdit,omitempty"`
	NPCGoal           *npcDestination    `json:"npcGoal,omitempty"`
	NPCNext           *npcDestination    `json:"npcNext,omitempty"`
	Motion            *motionInput       `json:"motion,omitempty"`
	RealtimeMoveEpoch uint64             `json:"realtimeMoveEpoch,omitempty"`
	VisionMode        string             `json:"visionMode,omitempty"`
	LookAngle         *float64           `json:"lookAngle,omitempty"`
	AreaGeometry      *areaGeometryPatch `json:"areaGeometry,omitempty"`

	ExpectedTransitionRevision *uint64             `json:"expectedTransitionRevision,omitempty"`
	CombatMove                 *CombatMove         `json:"combatMove,omitempty"`
	Preparation                *preparationCommand `json:"preparation,omitempty"`
	ManeuverAnswer             *maneuverAnswer     `json:"maneuverAnswer,omitempty"`
	AdministrativeMove         bool                `json:"administrativeMove,omitempty"`

	IgnoreObstacles                  bool                    `json:"ignoreObstacles,omitempty"`
	ObstaclePatch                    *board.ObstaclePatch    `json:"obstaclePatch,omitempty"`
	ObstacleSettings                 *board.ObstacleSettings `json:"obstacleSettings,omitempty"`
	ExpectedObstacleSettingsRevision *uint64                 `json:"expectedObstacleSettingsRevision,omitempty"`

	ManualArea               *manualAreaRequest          `json:"manualArea,omitempty"`
	AreaID                   string                      `json:"areaId,omitempty"`
	MapToolPatch             *maptools.MapToolPatch      `json:"mapToolPatch,omitempty"`
	InitiativeCommand        *maptools.InitiativeCommand `json:"initiativeCommand,omitempty"`
	MapEvent                 *maptools.MapEvent          `json:"mapEvent,omitempty"`
	Type                     string                      `json:"type"`
	MovementPreviewID        uint64                      `json:"movementPreviewId,omitempty"`
	DiagnosticNonce          uint64                      `json:"diagnosticNonce,omitempty"`
	Token                    Token                       `json:"token"`
	Properties               Properties                  `json:"properties"`
	Client                   string                      `json:"client"`
	Seq                      uint64                      `json:"seq"`
	After                    uint64                      `json:"after"`
	SceneID                  string                      `json:"sceneId,omitempty"`
	SceneName                string                      `json:"sceneName,omitempty"`
	SceneCover               *string                     `json:"sceneCover,omitempty"`
	Published                *bool                       `json:"published,omitempty"`
	Region                   *SceneRegion                `json:"region,omitempty"`
	ViewFloorID              string                      `json:"viewFloorId,omitempty"`
	ActiveTokenID            string                      `json:"activeTokenId,omitempty"`
	Focus                    bool                        `json:"focus,omitempty"`
	PreviewEnabled           *bool                       `json:"enabled,omitempty"`
	PreviewRevision          uint64                      `json:"previewRevision,omitempty"`
	Bounds                   *SceneBounds                `json:"bounds,omitempty"`
	Floor                    board.Floor                 `json:"floor,omitempty"`
	FloorProperties          FloorProperties             `json:"floorProperties,omitempty"`
	Layer                    Layer                       `json:"layer,omitempty"`
	LayerProperties          LayerProperties             `json:"layerProperties,omitempty"`
	SceneObjectWithoutAsset  bool                        `json:"sceneObjectWithoutAsset,omitempty"`
	SceneObjectPresetID      string                      `json:"sceneObjectPresetId,omitempty"`
	CopyElementID            string                      `json:"copyElementId,omitempty"`
	CopyElementZOrder        *int                        `json:"copyElementZOrder,omitempty"`
	Element                  SceneElement                `json:"element,omitempty"`
	ElementProperties        ElementProperties           `json:"elementProperties,omitempty"`
	Transition               Transition                  `json:"transition,omitempty"`
	TransitionVisibility     *bool                       `json:"transitionVisibility,omitempty"`
	AssetID                  string                      `json:"assetId,omitempty"`
	RetentionPolicy          string                      `json:"retentionPolicy,omitempty"`
	MemberID                 string                      `json:"memberId,omitempty"`
	GM                       *bool                       `json:"gm,omitempty"`
	FloorID                  string                      `json:"floorId,omitempty"`
	ComponentID              string                      `json:"componentId,omitempty"`
	WalkableBounds           *board.WalkableBounds       `json:"walkableBounds,omitempty"`
	AreaKind                 string                      `json:"areaKind,omitempty"`
	AreaOperation            string                      `json:"areaOperation,omitempty"`
	AreaStroke               *areaStroke                 `json:"areaStroke,omitempty"`
	AreaPolygon              *geom.Polygon               `json:"areaPolygon,omitempty"`
	AreaComponentIndex       int                         `json:"areaComponentIndex,omitempty"`
	AreaDraft                *board.AreaDraft            `json:"areaDraft,omitempty"`
	AreaRingIndex            int                         `json:"areaRingIndex,omitempty"`
	AreaVertexIndex          int                         `json:"areaVertexIndex,omitempty"`
	AreaPoint                *geom.ScenePoint            `json:"areaPoint,omitempty"`
	ObstacleDraft            *board.ObstacleDraft        `json:"obstacleDraft,omitempty"`
	AreaFinishDraft          bool                        `json:"areaFinishDraft,omitempty"`
	RenderBounds             *geom.Polygon               `json:"renderBounds,omitempty"`
	WalkableMode             string                      `json:"walkableMode,omitempty"`
	DeltaX                   float64                     `json:"deltaX,omitempty"`
	DeltaY                   float64                     `json:"deltaY,omitempty"`
	ExpectedGeometryRevision *uint64                     `json:"expectedGeometryRevision,omitempty"`
	DefinitionKind           string                      `json:"definitionKind,omitempty"`
	DefinitionID             string                      `json:"definitionId,omitempty"`
	DuplicateDefinitionID    string                      `json:"duplicateDefinitionId,omitempty"`
	StatDefinition           *defs.StatDefinition        `json:"statDefinition,omitempty"`
	ActionDefinition         *ActionDefinition           `json:"actionDefinition,omitempty"`
	PresetDefinition         *CharacterPresetDefinition  `json:"presetDefinition,omitempty"`
	ExpectedRegistryRevision *uint64                     `json:"expectedRegistryRevision,omitempty"`
	CharacterID              string                      `json:"characterId,omitempty"`
	CharacterDefinitionID    string                      `json:"characterDefinitionId,omitempty"`
	Collection               *collectionEdit             `json:"collection,omitempty"`
	InheritanceBlock         string                      `json:"inheritanceBlock,omitempty"`
	CharacterEdit            *CharacterEditPayload       `json:"characterEdit,omitempty"`
	CharacterHotkey          *characterHotkeyEdit        `json:"characterHotkey,omitempty"`
	TraceEdit                *characterTraceEdit         `json:"traceEdit,omitempty"`
	CharacterDelta           bool                        `json:"characterDelta,omitempty"`
	CharacterSequence        uint64                      `json:"characterSequence,omitempty"`
	CharacterWatch           uint64                      `json:"characterWatch,omitempty"`
	CharacterName            string                      `json:"characterName,omitempty"`
	CharacterDescription     *string                     `json:"characterDescription,omitempty"`
	TraitID                  string                      `json:"traitId,omitempty"`
	EffectID                 string                      `json:"effectId,omitempty"`
	TimedEffectID            string                      `json:"timedEffectId,omitempty"`
	ItemID                   string                      `json:"itemId,omitempty"`
	ItemMove                 string                      `json:"itemMove,omitempty"`
	TargetTokenID            string                      `json:"targetTokenId,omitempty"`
	ObjectID                 string                      `json:"objectId,omitempty"`
	ItemCount                int                         `json:"itemCount,omitempty"`
	ItemGrants               []characterItemGrant        `json:"itemGrants,omitempty"`
	ObjectDraft              *CharacterObjectDraft       `json:"objectDraft,omitempty"`
	Equipped                 *bool                       `json:"equipped,omitempty"`
	PresetID                 string                      `json:"presetId,omitempty"`
	TokenID                  string                      `json:"tokenId,omitempty"`
	TokenEffects             string                      `json:"tokenEffects,omitempty"`
	StatID                   string                      `json:"statId,omitempty"`
	StatValue                *defs.StatValue             `json:"statValue,omitempty"`
	ActionID                 string                      `json:"actionId,omitempty"`
	Persistent               *bool                       `json:"persistent,omitempty"`
	AvatarAssetID            *string                     `json:"avatarAssetId,omitempty"`
	ResourceOverlays         []ResourceOverlayConfig     `json:"resourceOverlays,omitempty"`
	Roll                     *dice.RollRequest           `json:"roll,omitempty"`
	Action                   *ActionExecutionRequest     `json:"action,omitempty"`
	ActionStep               *actionStepRequest          `json:"actionStep,omitempty"`
	ActionGeneration         uint64                      `json:"actionGeneration,omitempty"`
	PlayerDetails            bool                        `json:"playerDetails,omitempty"`
	BeforeActionRevision     uint64                      `json:"beforeActionRevision,omitempty"`
	invalidActionDigest      string
	wireBytes                int
	at                       time.Time
	checkpointErr            error
}

func (command *Command) UnmarshalJSON(data []byte) error {
	type commandWire Command
	var decoded commandWire
	err := json.Unmarshal(data, &decoded)
	if err != nil && decoded.Type != "actionExecute" {
		return err
	}
	*command = Command(decoded)
	if command.Type == "actionExecute" {
		var envelope actionCommandWire
		decoder := json.NewDecoder(bytes.NewReader(data))
		decoder.DisallowUnknownFields()
		if err != nil || rejectDuplicateJSONKeys(data) != nil || decoder.Decode(&envelope) != nil {
			sum := sha256.Sum256(data)
			command.invalidActionDigest = hex.EncodeToString(sum[:])
		}
	}
	command.wireBytes = len(data)
	return nil
}

// Keep the diagnostic reason separate from the generic response sent to the client.
func visionDirectionIssue(ss *Session, scene *Scene, p *peer, c Command, sceneID string, old Token, exists bool) string {
	preview := c.Type == "visionDirectionPreview"
	switch {
	case !preview && c.Seq == 0, preview && (c.Seq != 0 || c.Client == "" || len(c.Client) > 80):
		return "Поворот взгляда: некорректный поток команд"
	case p.sceneID != sceneID || !exists:
		return "Поворот взгляда: токен недоступен в текущем контексте"
	case !previewContextMatches(p, c):
		return "Поворот взгляда: изменился режим просмотра"
	case !scene.ObstacleSettings.FieldOfView:
		return "Поворот взгляда: FOV выключен"
	case !peerCanControlToken(p, old), peerUsesPlayerProjection(p) && (old.Hidden || tokenFloorID(scene, old) != currentFloorForPeer(p, scene)):
		return "Поворот взгляда: токен недоступен в текущем контексте"
	case !validLookAngle(c.LookAngle):
		return "Поворот взгляда: некорректный угол направления"
	case resolveVisionLens(ss, old.CharacterInstanceID).angle >= 360:
		return "Поворот взгляда: действующий угол обзора равен 360 градусам"
	}
	return ""
}

func (s *Server) command(ss *Session, p *peer, c Command) {
	if c.checkpointErr != nil {
		s.send(p, map[string]any{"type": "storageError", "message": storageDegradedMessage})
		return
	}
	if c.at.IsZero() {
		c.at = time.Now()
	}
	defer func() { s.flushNPCProjections(time.Now()) }()
	s.simulationDeadlines(ss, c.at)
	if ss.boundaryError() != nil {
		s.send(p, map[string]any{"type": "storageError", "message": storageDegradedMessage})
		return
	}
	defer s.afterSimulationCommand(ss, c, ss.CombatSceneID)
	if c.Seq > 0 && s.diag.Enabled(slog.LevelInfo) {
		if operation := s.beginDiagnosticOperation(ss, p, c); operation != nil {
			defer s.finishDiagnosticOperation(ss, p, c, operation)
		}
	}
	if c.Type == "generationQuery" {
		s.generationQuery(ss, p, c)
		return
	}
	if c.Type == "movementPreview" {
		s.sendMovementPreview(ss, p, c)
		return
	}
	finishNPC, npcErr := s.beforeNPCCommand(ss, p, c, c.at)
	if npcErr != nil {
		if npcErr == errNPCBacklog {
			// No command or receipt has been committed. Keep the stream head
			// pending and retry it on this connection, without losing the map.
			if c.Seq > 0 && c.Client != "" && len(c.Client) <= 80 {
				s.send(p, map[string]any{"type": "commandDeferred", "client": c.Client, "seq": c.Seq, "errorCode": "npcBacklog"})
				s.diagnostic(slog.LevelInfo, "command.deferred", "operation", diagnosticCommand(c.Type), "seq", c.Seq, "reason", "npc_backlog")
			} else if c.Type != "move" && c.Type != "visionDirectionPreview" {
				s.send(p, map[string]any{"type": "error", "message": npcErr.Error()})
			}
			return
		}
		s.send(p, map[string]any{"type": "storageError", "message": storageDegradedMessage})
		return
	}
	if c.Type == "roll" || c.Type == "actionExecute" {
		changes := s.diceCommand(ss, p, c)
		if finishNPC != nil {
			finishNPC(changes)
		}
		return
	}
	if finishNPC != nil {
		defer finishNPC(nil)
	}
	if c.Type == "resourceOverlayConfigSet" {
		s.resourceOverlayCommand(ss, p, c)
		return
	}
	if characterCommandType(c.Type) {
		s.characterCommand(ss, p, c)
		return
	}
	if definitionCommandType(c.Type) {
		s.definitionCommand(ss, p, c)
		return
	}
	if c.Type == "simulationSet" || c.Type == "sceneCreate" || c.Type == "sceneUpdate" || c.Type == "sceneDelete" || c.Type == "memberUpdate" {
		s.sceneCommand(ss, p, c)
		return
	}
	if sceneContentCommand(c.Type) {
		s.contentCommand(ss, p, c)
		return
	}
	sceneID := c.SceneID
	if sceneID == "" {
		sceneID = p.sceneID
	}
	persistence := commandPersistence(c.Type)
	reliable := persistence != persistenceRealtime
	stream := p.member.ID + ":" + c.Client
	if ss.Receipts == nil {
		ss.Receipts = map[string]Receipt{}
	}
	receipt := ss.Receipts[stream]
	digest := ""
	if c.Seq > 0 {
		encoded, _ := json.Marshal(c)
		sum := sha256.Sum256(encoded)
		digest = hex.EncodeToString(sum[:])
	}
	if (c.Type == "move" || c.Type == "visionDirectionPreview") && c.Client != "" && c.After < receipt.Seq {
		return
	}
	ack := func(r Receipt) {
		var revision uint64
		if current := ss.Scenes[sceneID]; current != nil {
			revision = current.Revision
		}
		response := map[string]any{"type": "ack", "client": c.Client, "seq": c.Seq, "error": r.Error, "revision": revision, "sceneId": sceneID}
		if isMovementGeometryIssue(r.Error) || r.Error == errCombatTokenState.Error() || isMovementLinkIssue(r.Error) {
			response["errorCode"] = movementBlockedErrorCode
			if r.Error == errCombatTokenState.Error() && c.Type == "final" && ss.CombatSceneID != sceneID {
				if current := ss.Scenes[sceneID]; current != nil {
					if token, ok := current.Tokens[c.Token.ID]; ok && memberCanControlToken(p.member, token) && ss.tokenStateBlockError(token) == errCombatTokenState {
						response["stateBlocked"] = true
					}
				}
			}
		} else if r.Error == previewContextChangedIssue {
			response["errorCode"] = previewContextChangedErrorCode
			response["previewRevision"] = p.previewRevision
		}
		s.send(p, response)
	}
	if c.Seq > 0 {
		if !reliable || c.Client == "" || len(c.Client) > 80 {
			s.send(p, map[string]string{"type": "fatal", "message": "Некорректный поток команд"})
			return
		}
		if c.Seq == receipt.Seq {
			if receipt.Digest != digest {
				s.send(p, map[string]string{"type": "fatal", "message": "Номер команды уже занят другой командой. Откройте стол в новой вкладке"})
				return
			}
			ack(receipt)
			return
		}
		if c.Seq < receipt.Seq || (c.Seq != receipt.Seq+1 && !receiptGapAllowed(c)) {
			s.send(p, map[string]string{"type": "fatal", "message": "Нарушена последовательность команд. Откройте новую вкладку"})
			return
		}
	}
	// During combat a drag is one authoritative final, including free movement.
	if ss.CombatSceneID == sceneID && sceneID != "" && c.Type == "move" {
		return
	}
	if why := ss.playerTimeIssue(p, c); why != "" {
		if c.Seq != 0 {
			s.rejectEdit(ss, p, c, stream, digest, receipt, errors.New(why))
		}
		return
	}
	if why := ss.combatIssue(c); why != "" {
		s.rejectEdit(ss, p, c, stream, digest, receipt, errors.New(why))
		return
	}
	scene := ss.Scenes[sceneID]
	accessIssue := ""
	if scene == nil {
		accessIssue = "Сцена не найдена"
	} else if !memberIsGM(p.member) && !scene.Published {
		accessIssue = "Сцена скрыта"
	}
	if accessIssue != "" {
		if c.Seq == 0 {
			s.send(p, map[string]string{"type": "error", "message": accessIssue})
			return
		}
		oldDirty := s.dirty
		ss.Receipts[stream] = Receipt{Seq: c.Seq, Error: accessIssue, Digest: digest, Updated: time.Now().Unix()}
		s.dirty = true
		if err := s.saveCampaignLocked(ss); err != nil {
			if receipt.Seq == 0 {
				delete(ss.Receipts, stream)
			} else {
				ss.Receipts[stream] = receipt
			}
			s.dirty = oldDirty
			s.send(p, map[string]any{"type": "saveError", "client": c.Client, "seq": c.Seq, "message": "Не удалось записать отказ команды на диск. Команда не подтверждена; будет повторена"})
			return
		}
		if s.pruneStoredReceipts(ss, stream) {
			s.dirty = true
		}
		ack(ss.Receipts[stream])
		return
	}
	// Ignore old realtime previews in combat without producing full-scene
	// corrections on every pointer event. The final command reports rejection.
	if c.Type == "move" && (scene.Maneuver != nil || c.RealtimeMoveEpoch != scene.RealtimeMoveEpoch || !c.AdministrativeMove && ss.CombatSceneID == scene.ID && (scene.hasAuras() || len(scene.Preparations) > 0 || ss.Ruleset.exitRadius > 0)) {
		return
	}
	if c.Type == "move" && movementBudgetRequired(ss, scene) && !(c.AdministrativeMove && memberIsGM(p.member) && !p.playerPreview) {
		return
	}
	if c.Type == "maneuverAnswer" && scene.Maneuver != nil {
		c.Token.ID = scene.Maneuver.Path.From.ID
	}
	old, exists := scene.Tokens[c.Token.ID]
	old = cloneToken(old)
	t := cloneToken(old)
	gm := memberIsGM(p.member) && !p.playerPreview
	var editorSource CharacterTOMLSource
	if c.Type == "delete" {
		editorSource = ss.CharacterSources[old.CharacterInstanceID]
	}
	kind := "upsert"
	var issue string
	oldCharacterRevision := ss.CharacterRevision
	createdCharacterID := ""
	updatedCharacterID := ""
	var updatedCharacterBefore CharacterInstance
	var moveEffects *effectClockBatch
	var sight *maneuverSight
	var stoppedByState bool
	realtimeMove := (c.Type == "move" || c.Type == "final") && !c.AdministrativeMove && ss.CombatSceneID != scene.ID
	characterStateChanged := false
	oldInitiative, oldCombat, oldManeuver := scene.Initiative, ss.CombatSceneID, scene.Maneuver
	oldPreparations := scene.Preparations
	oldEpoch := scene.RealtimeMoveEpoch
	oldHistory, oldActionRevision, oldRollRevision := ss.ActionHistory, ss.ActionRevision, ss.RollRevision
	oldMovementUsed := oldInitiative.MovementUsed
	maneuverChanged := false
	maneuverStops := []maneuverStop(nil)
	switch c.Type {
	case "prepareReaction", "cancelReaction":
		if c.Type == "prepareReaction" && scene.Initiative.Window == "turn_end" {
			issue = errTurnActionUnavailable.Error()
			break
		}
		moveEffects = &effectClockBatch{ss: ss, clockTime: time.Now()}
		if err := moveEffects.prepareReaction(scene, p, c); err != nil {
			issue = err.Error()
			break
		}
		maneuverChanged = true
		characterStateChanged = len(moveEffects.changed) > 0
		t = Token{}
	case "maneuverAnswer":
		if scene.wallEditors > 0 {
			issue = wallEditPause
			break
		}
		if old.ID != "" {
			sight = s.newManeuverSight(ss, scene, old)
		}
		moveEffects = &effectClockBatch{ss: ss, clockTime: time.Now(), sight: sight}
		next, err := moveEffects.answerManeuverWithServer(scene, p, c, s.rollService.rng, s)
		if m := moveEffects.maneuver; err == nil && m != nil && m.EndTurnAfterChecks && m.Wait == nil {
			err = moveEffects.endPreparedTurn(scene)
		}
		if err != nil {
			issue = err.Error()
			break
		}
		t = next
		maneuverChanged = true
		characterStateChanged = len(moveEffects.changed) > 0
	case "visionDirection", "visionDirectionFinal", "visionDirectionPreview":
		if scene.Maneuver != nil {
			issue = waitingManeuverIssue
			break
		}
		if paidTurns(ss, scene) {
			issue = "Платный поворот требует боевого манёвра"
			break
		}
		if ss.CombatSceneID == scene.ID {
			if err := ss.tokenCombatError(scene, old); err != nil {
				issue = err.Error()
				break
			}
			if !ss.MovementPolicy.AllowOutsideTurn && scene.Initiative.Active != old.ID {
				issue = "Сейчас не ваш ход"
				break
			}
		}
		if c.Type == "visionDirectionPreview" || c.Type == "visionDirectionFinal" {
			// Both ordered finals and previews can publish the compact pose.
			// Persistence and command receipts still depend on the command type.
			kind = "move"
		}
		if visionDirectionIssue(ss, scene, p, c, sceneID, old, exists) != "" {
			issue = "Направление взгляда недоступно"
			break
		}
		// A queued heading from the entrance must not rotate a token at the exit.
		if c.Token.FloorID != "" && c.Token.FloorID != old.FloorID ||
			c.ExpectedTransitionRevision != nil && *c.ExpectedTransitionRevision != old.TransitionRevision {
			break
		}
		if c.Motion != nil && (c.RealtimeMoveEpoch != scene.RealtimeMoveEpoch || scene.staleMotion(p, c)) {
			issue = staleMotionIssue
			break
		}
		t.LookAngle = *c.LookAngle
		if old.LookAngle != t.LookAngle {
			sight = s.newManeuverSight(ss, scene, old)
			sight.record(ss, scene, auraPath{old, t}, 0, 1)
		}
	case "move", "final", "combatMove":
		if c.Type == "combatMove" && scene.Initiative.Window == "turn_end" {
			issue = errTurnActionUnavailable.Error()
			break
		}
		if scene.wallEditors > 0 {
			issue = wallEditPause
			break
		}
		if c.Type != "combatMove" && c.RealtimeMoveEpoch != scene.RealtimeMoveEpoch {
			issue = "Режим сцены изменился. Укажите перемещение заново"
			break
		}
		if scene.Maneuver != nil {
			issue = waitingManeuverIssue
			break
		}
		if p.playerPreview && !peerCanControlToken(p, old) {
			issue = "Токен недоступен в режиме игрока"
			break
		}
		if c.AdministrativeMove && (!gm || p.playerPreview || c.Type == "combatMove") {
			issue = "Административное перемещение доступно ведущему"
			break
		}
		if c.Type != "combatMove" && (movementBudgetRequired(ss, scene) || ss.CombatSceneID == scene.ID && (scene.hasAuras() || len(scene.Preparations) > 0 || ss.Ruleset.exitRadius > 0)) && !c.AdministrativeMove {
			issue = "Используйте боевое перемещение"
			break
		}
		if c.Type == "move" {
			kind = "move"
		}
		if !previewContextMatches(p, c) {
			issue = previewContextChangedIssue
			break
		}
		if !exists || !memberCanControlToken(p.member, old) {
			issue = "Нет права перемещать этот токен"
			break
		}
		if peerUsesPlayerProjection(p) && old.FloorID != currentFloorForPeer(p, scene) {
			issue = "Токен находится на другом этаже"
			break
		}
		// In-flight samples and the final position from the entrance must not
		// undo a transition, even when both endpoints are on the same floor.
		if c.Token.FloorID != "" && c.Token.FloorID != old.FloorID ||
			c.ExpectedTransitionRevision != nil && *c.ExpectedTransitionRevision != old.TransitionRevision {
			break
		}
		if realtimeMove && c.Motion != nil && scene.staleMotion(p, c) {
			issue = staleMotionIssue
			break
		}
		if !geom.ValidNumber(c.Token.X) || !geom.ValidNumber(c.Token.Y) {
			issue = "Некорректные координаты"
			break
		}
		if !c.AdministrativeMove && c.Type != "combatMove" {
			if err := ss.tokenMovementError(scene, old); err != nil {
				issue = err.Error()
				break
			}
		}
		// Only a GM actually repositioning the token can include a free turn.
		// A paid turn in place still requires a combat manoeuvre.
		adminReposition := c.AdministrativeMove && (old.X != c.Token.X || old.Y != c.Token.Y)
		if c.LookAngle != nil && (!validLookAngle(c.LookAngle) || !scene.ObstacleSettings.FieldOfView || resolveVisionLens(ss, old.CharacterInstanceID).angle >= 360 || c.Type != "combatMove" && !adminReposition && paidTurns(ss, scene)) {
			issue = "Направление взгляда недоступно"
			break
		}
		if c.Type == "combatMove" {
			path := maneuverPath(old, c)
			sight = s.newManeuverSight(ss, scene, old)
			var auraEvents []auraEvent
			if scene.hasAuras() {
				auraEvents = ss.auraEvents(scene, &path, "move")
			}
			if len(auraEvents) > 0 || len(scene.Preparations) > 0 {
				if !previewContextMatches(p, c) {
					issue = previewContextChangedIssue
					break
				}
				moveEffects = &effectClockBatch{ss: ss, clockTime: time.Now(), sight: sight}
				var err error
				t, err = moveEffects.beginManeuver(scene, p, c, path, auraEvents)
				if err != nil {
					issue = err.Error()
					break
				}
				maneuverChanged = true
				characterStateChanged = len(moveEffects.changed) > 0
				break
			}
			var crossings []crossingHit
			next, err := planCombatMove(ss, scene, p, c, old, nil, &crossings)
			if err != nil {
				issue = err.Error()
				break
			}
			exits := []preparedEvent{}
			if ss.CombatSceneID == scene.ID && ss.Ruleset.exitRadius > 0 && auraPoint(path.From) != auraPoint(path.To) {
				exits = (&effectClockBatch{ss: ss}).reactionEvents(scene, path)
			}
			if len(exits) > 0 || old.CharacterInstanceID != "" && slices.ContainsFunc(crossings, func(h crossingHit) bool { return h.Rule.Duration != nil }) {
				if !previewContextMatches(p, c) {
					issue = previewContextChangedIssue
					break
				}
				moveEffects = &effectClockBatch{ss: ss, clockTime: time.Now(), sight: sight}
				t, err = moveEffects.beginValidatedManeuver(scene, p, c, path, []auraEvent{}, exits)
				if err != nil {
					issue = err.Error()
					break
				}
				maneuverChanged = true
				characterStateChanged = len(moveEffects.changed) > 0
				break
			}
			sight.record(ss, scene, path, 0, 1)
			if next.ID != "" {
				updatedCharacterID = next.ID
				updatedCharacterBefore = ss.CharacterInstances[next.ID]
				ss.CharacterInstances[next.ID] = next
				characterStateChanged = true
			}
			if movementLimited(ss, scene) && ss.MovementPolicy.SingleSegment && (old.X != c.Token.X || old.Y != c.Token.Y) {
				scene.Initiative.MovementUsed = append(slices.Clone(oldMovementUsed), old.CharacterInstanceID)
			}
		}
		swept := false
		if c.Type != "combatMove" && !c.AdministrativeMove {
			from, to := geom.ScenePoint{X: old.X, Y: old.Y}, geom.ScenePoint{X: c.Token.X, Y: c.Token.Y}
			player := peerUsesPlayerProjection(p)
			limits := ss.movementLimits(old, "move")
			limits.ignoreAreas, limits.ignoreObstacles = !player, !player && c.IgnoreObstacles
			if routeIssue := scene.movementIssue(old.FloorID, from, to, limits); routeIssue != "" {
				issue = routeIssue
				break
			}
			if err := ss.checkMovementLinks(scene, old, to, "", c.at); err != nil {
				issue = err.Error()
				break
			}
			if realtimeMove {
				sight = s.newManeuverSight(ss, scene, old)
			}
			if realtimeMove && old.CharacterInstanceID != "" && scene.hasAuras() && from != to {
				path := auraPath{From: old, To: old}
				path.To.X, path.To.Y = to.X, to.Y
				if c.LookAngle != nil {
					path.To.LookAngle = *c.LookAngle
				}
				if events := ss.auraEvents(scene, &path, "move"); len(events) > 0 {
					swept = true
					moveEffects = &effectClockBatch{ss: ss, clockTime: c.at, sight: sight}
					var err error
					t, stoppedByState, err = moveEffects.applyAuraMove(scene, path, events, limits.ignoreObstacles)
					if err != nil {
						issue = err.Error()
						break
					}
					if moveEffects.realtimeCheck != nil {
						s.checkpointSceneNPCs(scene, c.at)
						tInitiative, err := moveEffects.beginCombatAtAura(scene, t)
						if err != nil {
							issue = err.Error()
							break
						}
						scene.Initiative = tInitiative
						scene.RealtimeMoveEpoch = scene.Revision + 1
						kind = "upsert"
						maneuverChanged = true
					}
				}
			}
			if !swept {
				hits, err := movementCrossingsAt(ss, scene, old.FloorID, from, to, limits.ignoreObstacles, realtimeMove)
				if err != nil {
					issue = err.Error()
					break
				}
				if old.CharacterInstanceID != "" && slices.ContainsFunc(hits, func(h crossingHit) bool { return h.Rule.Duration != nil }) {
					moveEffects = &effectClockBatch{ss: ss}
					if err := moveEffects.applyMovementGrants(scene, old, hits, 0, 1); err != nil {
						issue = err.Error()
						break
					}
				}
			}
		}
		if !swept {
			t.X = c.Token.X
			t.Y = c.Token.Y
			if c.LookAngle != nil {
				t.LookAngle = *c.LookAngle
			}
			followers, err := ss.followerPaths(scene, old, auraPoint(t), c.at, adminReposition)
			if err != nil {
				issue = err.Error()
				break
			}
			if len(followers) != 0 {
				if moveEffects == nil {
					moveEffects = &effectClockBatch{ss: ss, clockTime: c.at}
				}
				if err := moveEffects.stageFollowers(scene, followers, adminReposition); err != nil {
					issue = err.Error()
					break
				}
			}
		}
		if !swept && realtimeMove {
			sight.record(ss, scene, auraPath{old, t}, 0, 1)
		}
		if destination, ok := transitionForMove(scene, old, geom.ScenePoint{X: t.X, Y: t.Y}); ok && !stoppedByState && !maneuverChanged && (old.X != t.X || old.Y != t.Y) {
			t.TransitionRevision = scene.Revision + 1
			t.FloorID = destination.FloorID
			t.LayerID = layerIDByKind(scene, t.FloorID, layerKindTokens)
			t.X, t.Y = destination.Position.X, destination.Position.Y
			kind = "upsert"
		}
		if realtimeMove && !maneuverChanged && (!swept || t.TransitionRevision != old.TransitionRevision) {
			boundary, transit := ss.realtimeAreaEntries(scene, old, t)
			if t.TransitionRevision != old.TransitionRevision && scene.hasAuras() {
				boundary = true
				transit = nil
			}
			if boundary || len(transit) > 0 {
				if moveEffects == nil {
					moveEffects = &effectClockBatch{ss: ss}
				}
				if t.TransitionRevision == old.TransitionRevision {
					moveEffects.realtime = &realtimeImpactPath{scene: scene, from: old, to: t, end: 1}
				}
				if err := moveEffects.reconcileRealtimeMove(scene, old, t, boundary, transit); err != nil {
					issue = err.Error()
					break
				}
			}
		}
		characterStateChanged = characterStateChanged || moveEffects != nil && len(moveEffects.changed) > 0
	case "properties", "create":
		if !gm {
			issue = "Действие доступно ведущему"
			break
		}
		if c.Type == "create" {
			if len(scene.Tokens) >= maxSceneTokens {
				issue = "Лимит объектов сцены достигнут"
				break
			}
			t = c.Token
			t.TransitionRevision = 0
			t.ID = id()
			if t.Size == 0 {
				t.Size = maptools.NormalizedMapTools(scene.MapTools).DefaultTokenSize
			}
			if t.legacyOwnerField {
				t.OwnerIDs = []string{}
			}
			t.OwnerIDs, _ = normalizeOwnerIDs(t.OwnerIDs)
			t.legacyOwnerField = false
			t.Name = ""
			t.Asset = ""
			if c.CharacterID != "" {
				character := ss.CharacterInstances[c.CharacterID]
				if character.ID == "" {
					issue = "Персонаж не найден"
					break
				}
				if !character.Persistent && len(ss.characterReferences[character.ID]) > 0 {
					issue = saveCharacterBeforeRepeating
					break
				}
				t.CharacterInstanceID = c.CharacterID
			} else {
				registry, registryErr := MergeDefinitionRegistries(sessionRegistries(ss))
				if registryErr != nil {
					issue = registryErr.Error()
					break
				}
				var preset *CharacterPresetDefinition
				if c.PresetID != "" {
					definition, found := registry.Presets[c.PresetID]
					if !found {
						issue = "Шаблон персонажа не найден"
						break
					}
					definition = clonePresetDefinition(definition)
					preset = &definition
				}
				createdCharacterID = nextCharacterID(ss)
				instance, genErr := registry.newCharacterInstance(createdCharacterID, preset)
				if genErr != nil {
					issue = genErr.Error()
					break
				}
				if preset == nil {
					if name := strings.TrimSpace(c.CharacterName); name != "" {
						instance.Name = name
					} else if name = strings.TrimSpace(c.Token.Name); name != "" {
						instance.Name = name
					}
				}
				artworkID := ""
				if c.AvatarAssetID != nil {
					artworkID = *c.AvatarAssetID
				} else {
					artworkID = c.Token.Asset
				}
				if artworkID != "" {
					if !raster.IsCharacterArtworkAsset(ss.Assets[artworkID]) {
						issue = "Изображение персонажа не найдено"
						break
					}
					instance.AvatarAssetID = &artworkID
				}
				if validationErr := ValidateCharacterInstance(instance, registry); validationErr != nil {
					issue = validationErr.Error()
					break
				}
				if registry.statPlan != nil {
					if _, err := characterStatsForRegistry(instance, registry); err != nil {
						issue = err.Error()
						break
					}
				}
				ss.CharacterInstances[createdCharacterID] = instance
				t.CharacterInstanceID = createdCharacterID
				characterStateChanged = true
			}
			if t.FloorID == "" {
				t.FloorID = firstFloorID(scene)
			}
			t.LayerID = layerIDByKind(scene, t.FloorID, layerKindTokens)
		} else if !exists {
			issue = "Токен не найден"
			break
		}
		if c.Type == "properties" {
			v := c.Properties
			if v.OwnerIDs != nil && c.CharacterID != "" && t.CharacterInstanceID != c.CharacterID {
				issue = "Персонаж токена изменился. Обновите список персонажей."
				break
			}
			if v.Name != nil {
				instance := ss.CharacterInstances[t.CharacterInstanceID]
				if instance.ID == "" {
					issue = "Персонаж не найден"
					break
				}
				updatedCharacterID = instance.ID
				updatedCharacterBefore = cloneCharacterInstance(instance)
				instance.Name = strings.TrimSpace(*v.Name)
				registry, registryErr := MergeDefinitionRegistries(sessionRegistries(ss))
				if registryErr != nil {
					issue = registryErr.Error()
					break
				}
				if validationErr := ValidateCharacterInstance(instance, registry); validationErr != nil {
					issue = validationErr.Error()
					break
				}
				if instance.Name != updatedCharacterBefore.Name {
					instance, _, registryErr = preserveResourceCurrents(updatedCharacterBefore, registry, instance, registry, "")
					if registryErr != nil {
						issue = registryErr.Error()
						break
					}
					ss.CharacterInstances[instance.ID] = instance
					characterStateChanged = true
				}
			}
			if v.Size != nil {
				t.Size = *v.Size
			}
			if v.Color != nil {
				t.Color = *v.Color
			}
			if v.Opacity != nil {
				t.Opacity = *v.Opacity
			}
			if v.OwnerIDs != nil {
				t.OwnerIDs, _ = normalizeOwnerIDs(*v.OwnerIDs)
			}
			if v.Hidden != nil {
				t.Hidden = *v.Hidden
			}
			if v.Asset != nil {
				issue = "Изображение принадлежит персонажу"
				break
			}
			if v.FloorID != nil {
				if scene.wallEditors > 0 && *v.FloorID != t.FloorID {
					issue = wallEditPause
					break
				}
				t.FloorID = *v.FloorID
				t.LayerID = layerIDByKind(scene, t.FloorID, layerKindTokens)
			}
		}
		tokenLayer := scene.Layers[t.LayerID]
		if !geom.ValidNumber(t.X) || !geom.ValidNumber(t.Y) || !maptools.ValidTokenSize(t.Size) || !geom.ValidNumber(t.Rotation) || !geom.ValidNumber(t.Opacity) || t.Opacity < 0 || t.Opacity > 1 || len(t.Color) > 32 || scene.Floors[t.FloorID].ID == "" || tokenLayer.Kind != layerKindTokens || tokenLayer.FloorID != t.FloorID || t.CharacterInstanceID == "" || ss.CharacterInstances[t.CharacterInstanceID].ID == "" {
			issue = "Некорректные свойства токена"
			break
		}
		if !validateTokenOwners(t, ss.Members) {
			issue = "Игрок не найден"
			break
		}
		if t.Asset != "" && ss.Assets[t.Asset].ID == "" {
			issue = "Изображение не найдено"
			break
		}
		if scene.Maneuver != nil && c.Type == "properties" && scene.Maneuver.involves(t.ID) {
			if slices.Equal(old.OwnerIDs, t.OwnerIDs) {
				issue = waitingManeuverIssue
				break
			}
			moveEffects = &effectClockBatch{ss: ss, clockTime: time.Now()}
			maneuverChanged = true
		}
	case "delete":
		if scene.Maneuver != nil && scene.Maneuver.involves(t.ID) {
			issue = waitingManeuverIssue
			break
		}
		if !gm {
			issue = "Действие доступно ведущему"
			break
		}
		if !exists {
			issue = "Токен не найден"
			break
		}
		if ss.CombatSceneID == scene.ID && initiativeContains(scene, old.ID) {
			issue = "Сначала исключите токен из боя"
			break
		}
		kind = "delete"
	default:
		issue = "Неизвестное событие"
	}
	if issue == "" && maneuverChanged && moveEffects.maneuver != nil {
		next, err := moveEffects.autoPrepared(scene, s, t)
		if err != nil {
			issue = err.Error()
		} else {
			t = next
			characterStateChanged = characterStateChanged || len(moveEffects.changed) > 0
		}
	}
	if issue == "" && maneuverChanged {
		scene.Maneuver = nil
		if m := moveEffects.maneuver; m != nil {
			// A resumed action retains the same movement policy as its
			// uninterrupted path, including the revision that invalidated drags.
			if m.Cause != nil {
				t.TransitionRevision = old.TransitionRevision
			}
			if m.Cause == nil && m.Phase == "" && auraPoint(old) != auraPoint(t) && movementLimited(ss, scene) && ss.MovementPolicy.SingleSegment &&
				!slices.Contains(oldMovementUsed, t.CharacterInstanceID) {
				scene.Initiative.MovementUsed = append(slices.Clone(oldMovementUsed), t.CharacterInstanceID)
			}
			if m.Cause == nil && m.Phase == "" && m.Fraction == 1 && !m.Stopped && m.Wait == nil && !m.Choice && auraPoint(old) != auraPoint(t) {
				if dst, ok := transitionForMove(scene, old, auraPoint(t)); ok {
					t.TransitionRevision = scene.Revision + 1
					t.FloorID = dst.FloorID
					t.LayerID = layerIDByKind(scene, t.FloorID, layerKindTokens)
					t.X, t.Y = dst.Position.X, dst.Position.Y
					if err := moveEffects.reconcileTokenPose(scene, t, true); err != nil {
						issue = err.Error()
					}
					characterStateChanged = characterStateChanged || len(moveEffects.changed) > 0
				}
			}
			maneuverStops = m.Stops
			if oldManeuver != nil {
				maneuverStops = maneuverStops[len(oldManeuver.Stops):]
			}
			if m.Wait != nil || m.Choice {
				scene.Maneuver = m
			}
		}
		if issue == "" {
			moveEffects.commitManeuverChecks()
		}
		if oldCombat != ss.CombatSceneID {
			persistence = persistenceImmediate
		}
	}
	poseChanged := (!maneuverChanged || c.Type == "properties") && !realtimeMove && (!exists || kind == "delete" || old.X != t.X || old.Y != t.Y || old.FloorID != t.FloorID || old.CharacterInstanceID != t.CharacterInstanceID || !slices.Equal(old.OwnerIDs, t.OwnerIDs))
	// Finish the old personal clock before capturing reversible contact
	// changes. Undo may restore the token, but cannot undo elapsed time.
	var departures *effectClockBatch
	if issue == "" && kind == "delete" && ss.sim != nil && ss.sim.timers[old.CharacterInstanceID] {
		cid := old.CharacterInstanceID
		last := true
		for ref := range ss.characterReferences[cid] {
			if (ref.SceneID != scene.ID || ref.TokenID != old.ID) && ss.sim.real[ref.SceneID] != nil {
				last = false
				break
			}
		}
		if last {
			departures = &effectClockBatch{ss: ss, clockTime: c.at}
			if err := departures.advance(cid, c.at, ss.realInterval(), false, false, true); err != nil {
				issue = err.Error()
			}
		}
	}
	if issue == "" && exists && (kind == "delete" || old.FloorID != t.FloorID || old.CharacterInstanceID != t.CharacterInstanceID ||
		moveEffects != nil && moveEffects.maneuver != nil && moveEffects.maneuver.Cause != nil) &&
		(len(ss.effectLinkSources[old.CharacterInstanceID]) != 0 || len(ss.effectLinks[old.CharacterInstanceID]) != 0) {
		if moveEffects == nil {
			moveEffects = &effectClockBatch{ss: ss, clockTime: c.at}
		}
		cause, next := "", t
		if kind == "delete" {
			next = Token{}
		}
		if m := moveEffects.maneuver; m != nil && m.Cause != nil {
			cause = m.Cause.Kind
		}
		if err := moveEffects.reconcileMovementLinks(scene, old, next, cause); err != nil {
			issue = errRuleMovement.Error()
		}
		characterStateChanged = characterStateChanged || len(moveEffects.changed) != 0
	}
	if issue == "" && poseChanged && ss.sceneHasAreaModifiers(scene) {
		if moveEffects == nil {
			moveEffects = &effectClockBatch{ss: ss, clockTime: c.at}
		}
		if err := moveEffects.reconcileTokenPose(scene, t, kind != "delete"); err != nil {
			issue = err.Error()
		}
		characterStateChanged = characterStateChanged || len(moveEffects.changed) > 0
	}
	combatPreview := oldCombat == scene.ID && c.Type == "visionDirectionPreview"
	revision, dirty := scene.Revision, s.dirty
	changed := false
	characterWatchChanged := false
	var assetsBeforeReferences map[string]raster.Asset
	var collectedCharacter CharacterInstance
	collectedCharacterExists := false
	if issue == "" {
		if scene.Initiative.Window == "turn_start" && old.ID == scene.Initiative.Active && t.ID == old.ID {
			walking := c.Type == "combatMove" || c.Type == "maneuverAnswer" && oldManeuver != nil && oldManeuver.Cause == nil && oldManeuver.Phase == ""
			paid := updatedCharacterID != "" || moveEffects != nil && moveEffects.maneuver != nil && moveEffects.maneuver.Paid > 0
			if walking && (auraPoint(old) != auraPoint(t) || paid && headingChange(old.LookAngle, t.LookAngle) > 0 && paidTurns(ss, scene)) {
				scene.Initiative.Window = ""
			}
		}
		if kind == "delete" {
			delete(scene.Tokens, t.ID)
			if scene.Initiative.Active == t.ID {
				scene.Initiative.TurnActions = nil
				scene.Initiative.TurnUsed, scene.Initiative.HasTurnEnd = nil, false
				scene.Initiative.Window = ""
			}
			changed = true
		} else if t.ID != "" && (!exists || !tokensEqual(t, old)) {
			scene.Tokens[t.ID] = t
			changed = true
		}
		if changed {
			scene.Revision++
			if combatPreview {
				if scene.combatHeadings == nil {
					scene.combatHeadings = make(map[string]float64)
				}
				if _, ok := scene.combatHeadings[t.ID]; !ok {
					scene.combatHeadings[t.ID] = old.LookAngle
				}
			} else {
				s.dirty = true
			}
			scene.applyTokenRuntimeChange(old, exists, t, kind != "delete")
			if moveEffects != nil {
				moveEffects.followers.stampRevision()
			}
			if poseChanged && (moveEffects == nil || !moveEffects.areaReconciled) && ss.sceneHasAreaModifiers(scene) {
				ss.areaModifiersDirty = true
			}
			updateCharacterReference(ss, sceneID, old, exists, t, kind != "delete")
			characterWatchChanged = (old.CharacterInstanceID != "" || t.CharacterInstanceID != "") && (!exists || kind == "delete" || old.Hidden != t.Hidden || !slices.Equal(old.OwnerIDs, t.OwnerIDs))
			if kind == "delete" && old.CharacterInstanceID != "" {
				collectedCharacter, collectedCharacterExists = gcCharacterIfUnreferenced(ss, old.CharacterInstanceID)
				if !collectedCharacterExists {
					collectedCharacter, collectedCharacterExists = rememberUnplacedCharacterOwners(ss, old.CharacterInstanceID, old.OwnerIDs)
				}
				characterStateChanged = characterStateChanged || collectedCharacterExists
			}
			if c.Type == "create" || c.Type == "delete" || old.Asset != t.Asset {
				assetsBeforeReferences = make(map[string]raster.Asset, len(ss.Assets))
				for assetID, asset := range ss.Assets {
					assetsBeforeReferences[assetID] = asset
				}
				refreshAssetOrphans(ss, time.Now())
			}
		}
		if characterWatchChanged || characterStateChanged {
			ss.CharacterRevision++
		}
		if !combatPreview && len(scene.Preparations) > 0 && (characterStateChanged || changed || maneuverChanged) {
			before := len(scene.Preparations)
			if moveEffects == nil {
				moveEffects = &effectClockBatch{ss: ss, clockTime: time.Now()}
			}
			moveEffects.reactionNotices = append(moveEffects.reactionNotices, prunePreparations(ss, scene)...)
			if len(scene.Preparations) != before {
				maneuverChanged = true
			}
		}
		if (characterStateChanged || maneuverChanged) && !changed {
			scene.Revision++
			if moveEffects != nil {
				moveEffects.followers.stampRevision()
			}
			s.dirty = true
			changed = true
		}
	}
	if issue != "" {
		if moveEffects != nil {
			moveEffects.rollback()
		}
		if departures != nil {
			departures.rollback()
		}
		scene.Initiative, ss.CombatSceneID, scene.Maneuver, scene.RealtimeMoveEpoch = oldInitiative, oldCombat, oldManeuver, oldEpoch
		scene.Preparations = oldPreparations
		ss.ActionHistory, ss.ActionRevision, ss.RollRevision = oldHistory, oldActionRevision, oldRollRevision
		if createdCharacterID != "" {
			delete(ss.CharacterInstances, createdCharacterID)
		}
		if updatedCharacterID != "" {
			ss.CharacterInstances[updatedCharacterID] = updatedCharacterBefore
		}
		ss.CharacterRevision = oldCharacterRevision
	}
	if c.Seq > 0 {
		ss.Receipts[stream] = Receipt{Seq: c.Seq, Error: issue, Digest: digest, Updated: time.Now().Unix()}
		if persistence == persistenceImmediate || issue != "" || changed {
			s.dirty = true
		}
	}
	poseCommand := c.Type == "prepareReaction" || c.Type == "cancelReaction" || c.Type == "move" || c.Type == "final" || c.Type == "combatMove" || c.Type == "maneuverAnswer" ||
		c.Type == "visionDirection" || c.Type == "visionDirectionPreview" || c.Type == "visionDirectionFinal"
	// A realtime sample may cross a transition or trigger durable changes
	// through movement grants, auras or combat entry.
	if issue == "" && oldCombat == scene.ID && poseCommand && c.Seq > 0 {
		persistence = persistenceImmediate
	}
	if issue == "" && poseCommand && (characterStateChanged || maneuverChanged || t.TransitionRevision != old.TransitionRevision ||
		moveEffects != nil && (ss.ActionRevision != oldActionRevision || len(moveEffects.areaBefore) > len(moveEffects.contactsOnly))) {
		persistence = persistenceImmediate
		s.dirty = true
	}
	immediateSave := persistence == persistenceImmediate || (persistence == persistenceCoalesced && issue != "" && c.Seq > 0)
	handoff := issue == "" && t.ID != "" && oldCombat != scene.ID && (old.X != t.X || old.Y != t.Y || old.LookAngle != t.LookAngle) &&
		(c.Type == "move" || c.Type == "final" || c.Type == "visionDirection" || c.Type == "visionDirectionPreview" || c.Type == "visionDirectionFinal")
	var undoManual func()
	var repeatedHandoff bool
	var npcBefore npcActor
	var orderBefore npcOrder
	var orderExisted bool
	if handoff {
		npcBefore = scene.npcActor(t.ID)
		if immediateSave {
			orderBefore, orderExisted = scene.NPCOrders[t.ID]
		}
		repeatedHandoff = npcBefore.Manual && scene.npcRoutes[t.ID] == nil
		undoManual = scene.stageNPCManual(t.ID, c.at, true)
	}
	if immediateSave {
		// The final may repeat the last preview. Capture the pre-gesture
		// pose and publish the final angle to storage only for this commit.
		beforePose := poseOf(old)
		angle, previewed := scene.combatHeadings[old.ID]
		commitHeading := previewed && issue == "" && (kind == "delete" || poseCommand && t.ID != "")
		if commitHeading {
			beforePose.LookAngle = angle
			delete(scene.combatHeadings, old.ID)
		}
		var changes *changeBuilder
		if issue == "" && poseCommand {
			revisions := currentChangeRevisions(ss, sceneID)
			revisions.Scene, revisions.Character = revision, oldCharacterRevision
			revisions.Action, revisions.Roll = oldActionRevision, oldRollRevision
			changes = newChangeBuilder(ss, sceneID, p.member.ID, c, stream, digest, revisions)
			changes.game = true
			changes.transition = oldCombat != ss.CombatSceneID
			if t.ID != "" && beforePose != poseOf(t) {
				changes.record(changeKey{SceneID: scene.ID, Entity: "token", ID: t.ID, Component: "pose"}, beforePose, exists, poseOf(t), true)
			}
			before := newActionChangeBefore()
			if updatedCharacterID != "" {
				before.characters[updatedCharacterID] = updatedCharacterBefore
			}
			before.includeClock(moveEffects)
			if moveEffects != nil {
				moveEffects.followers.record(changes)
			}
			if maneuverChanged {
				before.preparations[scene] = oldPreparations
				key := changeKey{SceneID: scene.ID, Entity: "scene", ID: scene.ID, Component: "maneuver"}
				changes.record(key, oldManeuver, oldManeuver != nil, scene.Maneuver, scene.Maneuver != nil)
				if current := moveEffects.maneuver; current != nil {
					changes.set.RootActionID = current.ID
					if scene.Maneuver != nil {
						changes.set.Progress = "waiting"
					} else {
						changes.set.Progress = "completed"
					}
				}
			}
			before.record(changes, ss)
			key := changeKey{SceneID: scene.ID, Entity: "scene", ID: scene.ID, Component: "initiative"}
			changes.record(key, oldInitiative, true, scene.Initiative, true)
			if oldEpoch != scene.RealtimeMoveEpoch {
				key.Component = "realtimeMoveEpoch"
				changes.record(key, oldEpoch, true, scene.RealtimeMoveEpoch, true)
			}
			if oldCombat != ss.CombatSceneID {
				changes.record(changeKey{Entity: "campaign", ID: ss.ID, Component: "combatSceneId"}, oldCombat, true, ss.CombatSceneID, true)
			}
			if undoManual != nil {
				changes.record(changeKey{SceneID: scene.ID, Entity: "npcActor", ID: t.ID}, npcBefore, true, scene.npcActor(t.ID), true)
				order, ok := scene.NPCOrders[t.ID]
				changes.record(changeKey{SceneID: scene.ID, Entity: "npcOrder", ID: t.ID}, orderBefore, orderExisted, order, ok)
			}
		}
		var editErr error
		var restoreNPC func()
		if issue == "" && collectedCharacterExists && ss.CharacterInstances[collectedCharacter.ID].ID == "" && len(ss.effectLinks[collectedCharacter.ID]) != 0 {
			if moveEffects == nil {
				moveEffects = &effectClockBatch{ss: ss, clockTime: c.at}
			}
			editErr = moveEffects.reconcileEffectSource(collectedCharacter.ID)
		}
		if editErr == nil && issue == "" && (changed || updatedCharacterID != "") && gm && c.Seq != 0 && oldCombat != scene.ID && ss.CombatSceneID != scene.ID && (c.Type == "create" || c.Type == "delete" || c.Type == "properties") && !maneuverChanged {
			original := updatedCharacterBefore
			if collectedCharacterExists {
				original = collectedCharacter
			}
			b := ss.editBuilder(scene, p.member.ID, c, stream, digest, revision)
			editErr = ss.recordTokenEdit(b, scene, old, t, createdCharacterID, original, editorSource, moveEffects)
			if c.Type == "delete" && editErr == nil {
				actor := scene.npcActor(old.ID)
				order, hasOrder := scene.NPCOrders[old.ID]
				if actor.Character != "" {
					delete(scene.NPCBehavior.Actors, old.ID)
				}
				delete(scene.NPCOrders, old.ID)
				restoreNPC = func() {
					if actor.Character != "" {
						scene.NPCBehavior.Actors[old.ID] = actor
					}
					if hasOrder {
						scene.NPCOrders[old.ID] = order
					}
				}
			}
			if assetsBeforeReferences != nil {
				refreshAssetOrphans(ss, c.at)
			}
		}
		if editErr == nil && issue == "" && gm && changed && oldCombat == scene.ID && (c.Type == "delete" || c.Type == "properties") {
			edits := []stateChange{{Key: changeKey{Entity: "editorToken", ID: old.ID}}, {Key: changeKey{Entity: "editorCharacter", ID: old.CharacterInstanceID}}}
			editErr = ss.stageCombatBoundary(c, scene.ID, edits, false)
		}
		saveErr := editErr
		if saveErr == nil {
			saveErr = changes.save(s, ss)
		}
		edited := ss.editing != nil
		ss.finishEdit(saveErr == nil)
		s.finishCombatBoundary(ss, saveErr == nil)
		if saveErr != nil {
			if commitHeading {
				scene.combatHeadings[old.ID] = angle
			}
			if restoreNPC != nil {
				restoreNPC()
			}
			if editorSource.FileName != "" {
				ss.CharacterSources[old.CharacterInstanceID] = editorSource
			}
			if undoManual != nil {
				undoManual()
			}
			if issue == "" && changed && collectedCharacterExists {
				ss.CharacterInstances[collectedCharacter.ID] = collectedCharacter
			}
			if moveEffects != nil {
				moveEffects.rollback()
			}
			if departures != nil {
				departures.rollback()
			}
			if issue == "" && changed {
				if c.Type == "create" {
					delete(scene.Tokens, t.ID)
				} else if exists {
					scene.Tokens[old.ID] = old
				} else {
					delete(scene.Tokens, t.ID)
				}
			}
			if createdCharacterID != "" {
				delete(ss.CharacterInstances, createdCharacterID)
			}
			if updatedCharacterID != "" {
				ss.CharacterInstances[updatedCharacterID] = updatedCharacterBefore
			}
			if assetsBeforeReferences != nil {
				ss.Assets = assetsBeforeReferences
			}
			scene.Initiative, ss.CombatSceneID, scene.Maneuver, scene.RealtimeMoveEpoch = oldInitiative, oldCombat, oldManeuver, oldEpoch
			scene.Preparations = oldPreparations
			ss.ActionHistory, ss.ActionRevision, ss.RollRevision = oldHistory, oldActionRevision, oldRollRevision
			scene.Revision = revision
			ss.CharacterRevision = oldCharacterRevision
			scene.rebuildRuntime()
			rebuildCharacterReferences(ss)
			s.dirty = dirty
			if receipt.Seq == 0 {
				delete(ss.Receipts, stream)
			} else {
				ss.Receipts[stream] = receipt
			}
			if errors.Is(saveErr, errCombatCapacity) {
				editErr = errCombatCapacity
			}
			if editErr != nil {
				s.rejectEdit(ss, p, c, stream, digest, receipt, editErr)
				return
			}
			s.send(p, map[string]any{"type": "saveError", "client": c.Client, "seq": c.Seq, "message": "Не удалось записать изменения на диск. Команда не подтверждена; будет повторена"})
			s.send(p, s.snapshotSceneForPeer(ss, p))
			return
		}
		if issue == "" && departures != nil && departures.hasChanges() {
			departures.publish(s, c.at)
		}
		if edited {
			if restoreNPC != nil {
				s.cancelNPCDecision(scene, old.ID)
			}
			s.publishEdits(ss, sceneID)
		}
	} else if issue == "" && poseCommand && !combatPreview {
		if t.ID != "" && changed {
			s.markTokenPose(ss, scene, t.ID)
			if moveEffects != nil {
				for id := range moveEffects.followers.poses {
					s.markTokenPose(ss, scene, id)
				}
			}
		}
		if c.Seq > 0 {
			s.deferReceipt(ss, stream)
		}
	}
	if c.Seq > 0 && s.pruneStoredReceipts(ss, stream) {
		// A no-op coalesced receipt may remain intentionally volatile. Pruning it
		// must not turn a no-op transform into a disk write.
		if persistence == persistenceImmediate || issue != "" || changed {
			s.dirty = true
		}
	}
	if issue == "" && t.ID != "" {
		if handoff && !repeatedHandoff {
			s.manualNPC(ss, scene, t.ID, c.at)
		}
		if oldCombat != ss.CombatSceneID {
			s.pauseSceneNPCs(scene)
		}
		// Record only committed poses. A release often repeats the last preview
		// exactly and still has to close the observer's stream.
		recorded := scene.recordMotion(p, c, old, t, kind, ss.CombatSceneID == scene.ID, changed, stoppedByState, time.Now())
		if recorded && changed && moveEffects != nil && len(moveEffects.impactEvents) > 0 {
			moveEffects.bindRealtimeImpacts(scene, t, scene.motions[t.ID].stamp)
		}
		if recorded && !changed {
			s.publish(ss, sceneID, "move", old, exists, t)
		}
	}
	if issue == "" && changed {
		sight.commitMemory(scene)
		s.commitFog(sight)
		if kind == "delete" || old.CharacterInstanceID != t.CharacterInstanceID {
			scene.pruneMemory()
		}
		if updatedCharacterID != "" {
			ss.trackTimedCharacter(updatedCharacterID, time.Now())
		}
		if t.ID != "" {
			animate := (c.Type == "combatMove" || c.Type == "maneuverAnswer") && old.TransitionRevision == t.TransitionRevision && old.FloorID == t.FloorID
			registry, _ := MergeDefinitionRegistries(sessionRegistries(ss))
			s.publishObservedAt(ss, registry, sceneID, kind, old, exists, t, sight, c.at, animate)
			if moveEffects != nil {
				moveEffects.followers.publish(s, ss, registry, c.at)
			}
		} else if moveEffects != nil && len(moveEffects.followers.poses) > 0 {
			registry, _ := moveEffects.areaRegistry()
			moveEffects.followers.publish(s, ss, registry, c.at)
		}
		if maneuverChanged {
			s.publishManeuverState(ss, scene, t, maneuverStops)
			if oldCombat != ss.CombatSceneID {
				for viewer := range s.peers {
					if viewer.session == ss.ID && viewer.sceneID != sceneID {
						if sc := ss.Scenes[viewer.sceneID]; sceneVisible(sc, viewer.member) {
							s.sendMapState(ss, sc, viewer)
						}
					}
				}
			}
		}
		if stoppedByState {
			reason := errCombatTokenState
			if moveEffects != nil && moveEffects.movementStop != nil {
				reason = moveEffects.movementStop
			}
			s.send(p, map[string]any{"type": "error", "operation": "move", "errorCode": movementBlockedErrorCode, "sceneId": sceneID, "id": t.ID, "floorId": t.FloorID, "x": t.X, "y": t.Y, "message": reason.Error(), "stateBlocked": reason == errCombatTokenState})
		}
		if moveEffects != nil {
			now := time.Now()
			moveEffects.publish(s, now)
			if oldCombat == ss.CombatSceneID && oldInitiative.TurnID != scene.Initiative.TurnID && len(ss.PendingActions) > 0 {
				s.expireSessionActions(ss, now)
			}
		}
		if c.Type == "create" || c.Type == "delete" || old.CharacterInstanceID != t.CharacterInstanceID || !slices.Equal(old.OwnerIDs, t.OwnerIDs) || c.Type == "properties" && updatedCharacterID != "" {
			s.publishBestiaryChanged(ss)
		}
		if characterWatchChanged && len(ss.PendingActions) > 0 {
			// Finish invalidated requests before replacing the owners' HUD.
			s.expireSessionActions(ss, time.Now())
			s.syncSceneChecks(ss, sceneID)
		}
		if c.Type == "combatMove" && (ss.MovementPolicy.SingleSegment || oldInitiative.Window != scene.Initiative.Window) || (ss.CombatSceneID == scene.ID && characterWatchChanged && initiativeContains(scene, t.ID)) {
			s.publishMapState(ss, scene)
		}
		if updatedCharacterID != "" {
			characters := map[string]bool{updatedCharacterID: false}
			if c.Type != "combatMove" {
				s.publishCharacterTokens(ss, characters)
			}
			s.publishCharacterDisplayChanged(ss, characters)
		}
		if c.Type == "combatMove" && updatedCharacterID != "" {
			s.refreshCharacterWatches(ss, map[string]bool{updatedCharacterID: false}, false)
		} else if characterWatchChanged || characterStateChanged && moveEffects == nil {
			s.refreshCharacterWatches(ss, nil, true)
		}
	} else if issue != "" && c.Seq == 0 && issue != staleMotionIssue {
		if (isMovementGeometryIssue(issue) || issue == errCombatTokenState.Error() || isMovementLinkIssue(issue)) && exists {
			// Preview rejections are expected while a pointer presses against a
			// boundary. Return only the authoritative position: a full snapshot on
			// every pointer move is both disruptive and unnecessarily expensive.
			s.send(p, map[string]any{"type": "error", "operation": "move", "errorCode": movementBlockedErrorCode, "sceneId": sceneID, "id": old.ID, "floorId": old.FloorID, "x": old.X, "y": old.Y, "message": issue, "stateBlocked": issue == errCombatTokenState.Error()})
		} else if issue == previewContextChangedIssue {
			s.send(p, map[string]any{"type": "error", "operation": c.Type, "errorCode": previewContextChangedErrorCode, "message": issue, "previewRevision": p.previewRevision})
			s.send(p, s.snapshotSceneForPeer(ss, p))
		} else {
			s.send(p, map[string]string{"type": "error", "message": issue})
			s.send(p, s.snapshotSceneForPeer(ss, p))
		}
	}
	if c.Seq > 0 {
		ack(ss.Receipts[stream])
	}
}

func (s *Server) sceneCommand(ss *Session, p *peer, c Command) {
	stream := p.member.ID + ":" + c.Client
	if ss.Receipts == nil {
		ss.Receipts = map[string]Receipt{}
	}
	previousReceipt := ss.Receipts[stream]
	encoded, _ := json.Marshal(c)
	sum := sha256.Sum256(encoded)
	digest := hex.EncodeToString(sum[:])
	if c.Seq > 0 {
		if c.Client == "" || len(c.Client) > 80 {
			s.send(p, map[string]string{"type": "fatal", "message": "Некорректный поток команд"})
			return
		}
		if c.Seq == previousReceipt.Seq {
			if previousReceipt.Digest != digest {
				s.send(p, map[string]string{"type": "fatal", "message": "Номер команды уже занят другой командой. Откройте стол в новой вкладке"})
				return
			}
			s.send(p, map[string]any{"type": "ack", "client": c.Client, "seq": c.Seq, "error": previousReceipt.Error, "revision": ss.CampaignRevision})
			return
		}
		if c.Seq < previousReceipt.Seq || (c.Seq != previousReceipt.Seq+1 && !receiptGapAllowed(c)) {
			s.send(p, map[string]string{"type": "fatal", "message": "Нарушена последовательность команд. Откройте новую вкладку"})
			return
		}
	}

	oldRevision, oldCharacterRevision, oldDirty := ss.CampaignRevision, ss.CharacterRevision, s.dirty
	var oldAssets map[string]raster.Asset
	var collectedCharacters map[string]CharacterInstance
	previousScene := ss.Scenes[c.SceneID]
	var info editorSceneInfo
	var sources map[string]CharacterTOMLSource
	if previousScene != nil {
		info = editorSceneInfo{previousScene.Name, previousScene.Published, previousScene.Cover, previousScene.Background}
	}
	var issue, changedSceneID, changedMemberID string
	characterAccessChanged := false
	if !memberIsGM(p.member) || p.playerPreview {
		issue = "Действие доступно ведущему"
	}
	var restore func()
	switch {
	case issue != "":
	case c.Type == "simulationSet":
		if c.Seq == 0 || c.Simulation == nil || !c.Simulation.valid() {
			issue = "Некорректные настройки фоновой симуляции"
			break
		}
		old := ss.Simulation
		ss.Simulation = *c.Simulation
		restore = func() { ss.Simulation = old }
	case c.Type == "memberUpdate":
		member := ss.Members[c.MemberID]
		if member == nil || member.Revoked || c.GM == nil {
			issue = "Участник не найден"
			break
		}
		if memberIsGM(member) && !*c.GM {
			gmCount := 0
			for _, candidate := range ss.Members {
				if memberIsGM(candidate) {
					gmCount++
				}
			}
			if gmCount <= 1 {
				issue = "В кампании должен остаться хотя бы один ведущий"
				break
			}
		}
		oldRole, oldGM := member.Role, member.GM
		member.GM = *c.GM
		if member.GM {
			member.Role = "gm"
		} else {
			member.Role = "player"
		}
		changedMemberID = member.ID
		characterAccessChanged = oldRole != member.Role || oldGM != member.GM
		restore = func() { member.Role, member.GM = oldRole, oldGM }
	case c.Type == "sceneCreate":
		name := strings.TrimSpace(c.SceneName)
		if name == "" || utf8.RuneCountInString(name) > 80 {
			issue = "Некорректное имя сцены"
			break
		}
		if c.SceneCover != nil && !validLobbyCover(ss, "", *c.SceneCover, true) {
			issue = "Обложка не найдена в медиа кампании"
			break
		}
		changedSceneID = id()
		scene := newScene(changedSceneID, name)
		if c.Background != nil && ss.Simulation.Scope != "all" {
			scene.Background = *c.Background
		}
		if c.SceneCover != nil {
			scene.Cover = *c.SceneCover
		}
		if c.Published != nil {
			scene.Published = *c.Published
		}
		ss.Scenes[changedSceneID] = scene
		ss.Scenes[changedSceneID].rebuildRuntime()
		restore = func() { delete(ss.Scenes, changedSceneID) }
	case c.Type == "sceneUpdate":
		scene := ss.Scenes[c.SceneID]
		if scene == nil {
			issue = "Сцена не найдена"
			break
		}
		name := strings.TrimSpace(c.SceneName)
		if c.SceneName != "" && (name == "" || utf8.RuneCountInString(name) > 80) {
			issue = "Некорректное имя сцены"
			break
		}
		if c.SceneCover != nil && !validLobbyCover(ss, scene.Cover, *c.SceneCover, true) {
			issue = "Обложка не найдена в медиа кампании"
			break
		}
		oldName, oldPublished, oldCover, oldBackground := scene.Name, scene.Published, scene.Cover, scene.Background
		restore = func() {
			scene.Name, scene.Published, scene.Cover, scene.Background = oldName, oldPublished, oldCover, oldBackground
		}
		if c.Background != nil && ss.Simulation.Scope != "all" {
			scene.Background = *c.Background
		}
		if c.SceneCover != nil {
			scene.Cover = *c.SceneCover
		}
		if c.SceneName != "" {
			scene.Name = name
		}
		if c.Published != nil {
			scene.Published = *c.Published
			characterAccessChanged = oldPublished != scene.Published
		}
		changedSceneID = scene.ID
	case c.Type == "sceneDelete":
		scene := ss.Scenes[c.SceneID]
		if scene == nil {
			issue = "Нельзя удалить эту сцену"
			break
		}
		if ss.CombatSceneID == c.SceneID && c.SceneID != "" {
			issue = "Завершите бой перед удалением сцены"
			break
		}
		if issue = ss.sceneRemovalIssue(scene.ID); issue != "" {
			break
		}
		sources = map[string]CharacterTOMLSource{}
		gcCandidates := map[string][]string{}
		for _, token := range scene.Tokens {
			if token.CharacterInstanceID != "" {
				gcCandidates[token.CharacterInstanceID] = append(gcCandidates[token.CharacterInstanceID], token.OwnerIDs...)
			}
		}
		delete(ss.Scenes, c.SceneID)
		if len(scene.Areas) > 0 {
			ss.areaModifiersDirty = true
		}
		for _, token := range scene.Tokens {
			updateCharacterReference(ss, scene.ID, token, true, Token{}, false)
		}
		collectedCharacters = map[string]CharacterInstance{}
		for characterID, owners := range gcCandidates {
			if src, ok := ss.CharacterSources[characterID]; ok {
				sources[characterID] = src
			}
			if instance, collected := gcCharacterIfUnreferenced(ss, characterID); collected {
				collectedCharacters[characterID] = instance
			} else if original, changed := rememberUnplacedCharacterOwners(ss, characterID, owners); changed {
				collectedCharacters[characterID] = original
			}
		}
		oldAssets = make(map[string]raster.Asset, len(ss.Assets))
		for assetID, asset := range ss.Assets {
			oldAssets[assetID] = asset
		}
		refreshAssetOrphans(ss, time.Now())
		restore = func() {
			ss.Scenes[c.SceneID] = scene
			for id, src := range sources {
				ss.CharacterSources[id] = src
			}
			for characterID, instance := range collectedCharacters {
				ss.CharacterInstances[characterID] = instance
			}
			rebuildCharacterReferences(ss)
		}
		changedSceneID = c.SceneID
		characterAccessChanged = true
	}
	if issue == "" {
		ss.CampaignRevision++
		if characterAccessChanged {
			ss.CharacterRevision++
		}
		s.dirty = true
	}
	if c.Seq > 0 {
		ss.Receipts[stream] = Receipt{Seq: c.Seq, Error: issue, Digest: digest, Updated: time.Now().Unix()}
		s.dirty = true
	}
	var editErr error
	departures := effectClockBatch{ss: ss, clockTime: c.at}
	if issue == "" && c.Type == "sceneDelete" {
		for _, token := range previousScene.Tokens {
			if editErr = departures.reconcileMovementLinks(previousScene, token, Token{}, ""); editErr != nil {
				break
			}
		}
	}
	for _, cid := range defs.SortedIDs(collectedCharacters) {
		if editErr == nil && ss.CharacterInstances[cid].ID == "" {
			if editErr = departures.reconcileEffectSource(cid); editErr != nil {
				break
			}
		}
	}
	if editErr == nil && issue == "" && changedSceneID != "" && c.Seq > 0 {
		b := newChangeBuilder(ss, changedSceneID, p.member.ID, c, stream, digest, currentChangeRevisions(ss, changedSceneID))
		if previousScene != nil {
			b.set.Before.Scene = previousScene.Revision
		}
		if c.Type == "sceneCreate" {
			previousScene = nil
		}
		b.editorClock(ss, &departures)
		editErr = ss.recordSceneEdit(b, previousScene, info, collectedCharacters, sources)
		if oldAssets != nil {
			refreshAssetOrphans(ss, c.at)
		}
	}
	saveErr := editErr
	if saveErr == nil && issue == "" {
		disconnect := ""
		if s.actor != nil && changedMemberID != "" && !memberIsGM(ss.Members[changedMemberID]) {
			disconnect = changedMemberID
		}
		saveErr = s.stageDepartures(&departures, c.Type != "sceneCreate" && c.Type != "sceneDelete", disconnect)
		if departures.hasChanges() {
			ss.CharacterRevision++
		}
	}
	if saveErr == nil {
		saveErr = s.saveCampaignLocked(ss)
	}
	ss.finishEdit(saveErr == nil)
	if saveErr != nil {
		departures.rollback()
		if restore != nil {
			restore()
		}
		if oldAssets != nil {
			ss.Assets = oldAssets
		}
		ss.CampaignRevision, ss.CharacterRevision, s.dirty = oldRevision, oldCharacterRevision, oldDirty
		if previousReceipt.Seq == 0 {
			delete(ss.Receipts, stream)
		} else {
			ss.Receipts[stream] = previousReceipt
		}
		if editErr != nil {
			s.rejectEdit(ss, p, c, stream, digest, previousReceipt, editErr)
			return
		}
		s.send(p, map[string]any{"type": "saveError", "client": c.Client, "seq": c.Seq, "message": "Не удалось сохранить сцену. Команда не подтверждена; будет повторена"})
		return
	}
	if departures.hasChanges() {
		departures.publish(s, c.at)
		s.refreshNPCsAfterClock(&departures, c.at)
	}
	if c.Seq > 0 && s.pruneStoredReceipts(ss, stream) {
		s.dirty = true
	}
	if issue == "" {
		s.diagnostic(slog.LevelInfo, "campaign.changed", "campaign", ss.ID, "operation", diagnosticCommand(c.Type), "scene", changedSceneID, "revision", ss.CampaignRevision, "scenes", len(ss.Scenes))
		for peer := range s.peers {
			if s.actor != nil && peer.member.ID == changedMemberID && !memberIsGM(peer.member) {
				delete(s.previewPeers, peer.previewAssetKey)
				peer.invalidate()
				continue
			}
			if peer.session == ss.ID && changedMemberID != "" && peer.member.ID == changedMemberID && peer.playerPreview && !memberIsGM(peer.member) {
				s.setPeerPlayerPreview(peer, false)
				peer.activeTokenID = ""
			}
			if peer.session != ss.ID || peer.sceneID != changedSceneID {
				continue
			}
			if c.Type == "sceneDelete" || (c.Type == "sceneUpdate" && !ss.Scenes[changedSceneID].Published && !memberIsGM(peer.member)) {
				peer.sceneID = ""
				peer.fog = nil
			}
		}
		if c.Type == "sceneDelete" {
			s.fog.cleanup = true
		}
		s.publishCampaign(ss)
		if changedSceneID != "" {
			s.publishEdits(ss, changedSceneID)
		}
		if characterAccessChanged {
			s.refreshCharacterWatches(ss, nil, true)
		}
		if changedMemberID != "" {
			ss.areaModifiersDirty = true
			s.publishBestiaryChanged(ss)
			for peer := range s.peers {
				if peer.session != ss.ID || peer.sceneID == "" {
					continue
				}
				scene := ss.Scenes[peer.sceneID]
				if scene == nil {
					peer.sceneID = ""
					continue
				}
				if peer.member.ID == changedMemberID {
					if !memberIsGM(peer.member) && !scene.Published {
						peer.sceneID = ""
						continue
					}
					// A newly promoted GM needs the one-time catalog-bearing snapshot.
					peer.region = nil
				}
				s.send(peer, s.snapshotSceneForPeer(ss, peer))
			}
		}
	} else if c.Seq == 0 {
		s.send(p, map[string]string{"type": "error", "message": issue})
	}
	if c.Seq > 0 {
		s.send(p, map[string]any{"type": "ack", "client": c.Client, "seq": c.Seq, "error": issue, "revision": ss.CampaignRevision})
	}
}

func tokenVisibleToPeer(p *peer, token Token) bool {
	return !peerUsesPlayerProjection(p) || !token.Hidden
}

func tokenLoadedForPeer(ss *Session, p *peer, scene *Scene, token Token) bool {
	if !viewerCanSeeToken(ss, scene, p, token, true) {
		return false
	}
	if _, visible := visibleFloorSet(scene, currentFloorForPeer(p, scene))[tokenFloorID(scene, token)]; !visible {
		return false
	}
	return p.region != nil && tokenIntersectsRegion(token, *p.region)
}

func (s *Server) publishTokenLocator(p *peer, sceneID, kind string, old Token, existed bool, token Token, revision uint64) {
	oldListed := existed && tokenHasLocatorForPeer(old, p)
	newListed := kind != "delete" && tokenHasLocatorForPeer(token, p)
	if !oldListed && !newListed {
		return
	}
	message := map[string]any{"sceneId": sceneID, "revision": revision, "id": token.ID}
	switch {
	case !newListed:
		message["type"] = "tokenLocatorDelete"
	case kind == "move" && oldListed:
		message["type"] = "tokenLocatorMove"
		message["x"] = token.X
		message["y"] = token.Y
	default:
		message["type"] = "tokenLocatorUpsert"
		message["locator"] = tokenLocator(token)
		message["avatarAssetId"] = token.Asset
		if token.Appearance != nil {
			message["appearance"] = token.Appearance
		}
	}
	s.send(p, message)
}

// GM token metadata is delivered independently of the visible map region.
func (s *Server) publishGMTokenCatalog(p *peer, sceneID, kind string, old Token, existed bool, token Token, revision uint64) {
	if p == nil || !memberIsGM(p.member) || p.playerPreview {
		return
	}
	msg := map[string]any{"sceneId": sceneID, "revision": revision, "id": token.ID}
	switch {
	case kind == "delete":
		msg["type"] = "tokenCatalogDelete"
	case kind == "move" && existed:
		msg["type"] = "tokenCatalogMove"
		msg["x"] = token.X
		msg["y"] = token.Y
	default:
		msg["type"] = "tokenCatalogUpsert"
		msg["locator"] = gmTokenLocator(token)
	}
	s.send(p, msg)
}

func tokenHasLocatorForPeer(token Token, peer *peer) bool {
	if peer == nil || peer.member == nil {
		return false
	}
	if memberIsGM(peer.member) {
		return peer.playerPreview
	}
	return tokenHasLocator(token, peer.member)
}

func (s *Server) publish(ss *Session, sceneID, kind string, old Token, existed bool, t Token, combatMove ...bool) {
	registry, _ := MergeDefinitionRegistries(sessionRegistries(ss))
	s.publishWithRegistry(ss, registry, sceneID, kind, old, existed, t, combatMove...)
}

func (s *Server) publishWithRegistry(ss *Session, registry EffectiveRegistry, sceneID, kind string, old Token, existed bool, t Token, combatMove ...bool) {
	s.publishObserved(ss, registry, sceneID, kind, old, existed, t, nil, combatMove...)
}

func (s *Server) publishObserved(ss *Session, registry EffectiveRegistry, sceneID, kind string, old Token, existed bool, t Token, sight *maneuverSight, combatMove ...bool) {
	s.publishObservedAt(ss, registry, sceneID, kind, old, existed, t, sight, time.Now(), combatMove...)
}

func (s *Server) publishObservedAt(ss *Session, registry EffectiveRegistry, sceneID, kind string, old Token, existed bool, t Token, sight *maneuverSight, now time.Time, combatMove ...bool) {
	animate := len(combatMove) > 0 && combatMove[0] && existed && (old.X != t.X || old.Y != t.Y || old.LookAngle != t.LookAngle)
	scene := ss.Scenes[sceneID]
	if scene == nil {
		return
	}
	presentedOld := presentToken(ss, registry, old)
	presented := presentToken(ss, registry, t)
	initiativeChanged := kind != "move" && initiativeContains(scene, t.ID)
	// Heading samples reuse compact movement delivery but do not change the
	// position-only locators, catalog rows, or active turn position.
	headingOnly := kind == "move" && existed && old.X == t.X && old.Y == t.Y
	trackTurn := kind == "move" && !headingOnly && ss.CombatSceneID == sceneID && ss.CombatSettings.TurnIndicator == "arrow" && activeInitiativeToken(scene) == t.ID
	for p := range s.peers {
		if p.session != ss.ID || p.sceneID != sceneID {
			continue
		}
		if !headingOnly && (!scene.ObstacleSettings.FieldOfView || !p.playerPreview || t.ID == p.activeTokenID) {
			s.publishTokenLocator(p, sceneID, kind, presentedOld, existed, presented, scene.Revision)
		}
		if p.previewChoicesSent && p.playerPreview && memberIsGM(p.member) && kind != "move" &&
			(!t.Hidden || existed && !old.Hidden) {
			message := map[string]any{"type": "previewTokenChoice", "sceneId": scene.ID, "id": t.ID}
			if kind != "delete" && !t.Hidden {
				message["choice"] = previewTokenChoice{t.ID, presented.Name, tokenFloorID(scene, t)}
			}
			s.send(p, message)
		}
		if initiativeChanged && sceneVisible(scene, p.member) {
			s.sendMapState(ss, scene, p)
		}

		previousFloor, previousActive := p.floorID, p.activeTokenID
		p.floorID = currentFloorForPeer(p, scene)
		if peerUsesPlayerProjection(p) && previousFloor != "" && previousFloor != p.floorID {
			s.send(p, s.snapshotSceneForPeer(ss, p))
			continue
		}
		if peerUsesPlayerProjection(p) && previousActive != p.activeTokenID {
			s.send(p, s.snapshotSceneForPeer(ss, p))
			if scene.ObstacleSettings.FieldOfView {
				continue
			}
		}
		report := sight.projection(p)
		if report != nil && report.Realtime {
			if motion, ok := scene.motions[t.ID]; ok && motion.matches(scene, t) {
				report.StepMS = motion.step
			}
		}
		if s.refreshObservedProjectionAt(ss, scene, p, t.ID, false, false, nil, report, sight, now, animate) {
			if !headingOnly && memberIsGM(p.member) && !p.playerPreview {
				s.publishGMTokenCatalog(p, sceneID, kind, presentedOld, existed, presented, scene.Revision)
			}
			continue
		}
		oldLoaded := existed && tokenLoadedForPeer(ss, p, scene, old)
		newLoaded := kind != "delete" && tokenLoadedForPeer(ss, p, scene, t)
		if p.visionSent != nil {
			_, oldLoaded = p.visionTokens[old.ID]
			newLoaded = newLoaded && tokenInVision(p, scene, p.visionSent, t)
			if newLoaded {
				p.visionTokens[t.ID] = t
			} else {
				delete(p.visionTokens, t.ID)
			}
			if trackTurn && (oldLoaded != newLoaded || existed && tokenInVision(p, scene, p.visionSent, old) != tokenInVision(p, scene, p.visionSent, t)) {
				s.sendMapState(ss, scene, p)
			}
		}
		scene.reconcileMemory(ss, p, p.visionSent, p.visionTokens, t.ID, false, now)
		memory := scene.projectMemory(ss, p, p.visionSent, p.visionTokens, false, sight)
		// Loaded tokens already carry the same fields in their regular event.
		// The separate catalog stream is only needed to keep off-region entries fresh.
		if !newLoaded {
			if !headingOnly {
				s.publishGMTokenCatalog(p, sceneID, kind, presentedOld, existed, presented, scene.Revision)
			}
			if trackTurn && peerUsesPlayerProjection(p) && scene.Published && viewerCanSeeToken(ss, scene, p, t, false) && !tokenHasLocatorForPeer(t, p) {
				s.send(p, map[string]any{"type": "initiativePosition", "sceneId": sceneID, "tokenId": t.ID, "position": turnPosition(scene, t)})
			}
		}
		if !oldLoaded && !newLoaded {
			if report != nil || memory != nil {
				p.delivery++
				s.send(p, map[string]any{"type": "maneuverSight", "sceneId": sceneID, "revision": scene.Revision, "delivery": p.delivery, "sight": report, "memory": memory})
			}
			continue
		}

		v := map[string]any{"type": kind, "sceneId": sceneID, "revision": scene.Revision, "id": t.ID}
		if report != nil {
			v["sight"] = report
		}
		if memory != nil {
			v["memory"] = memory
		}
		switch {
		case oldLoaded && !newLoaded:
			v["type"] = "delete"
		case newLoaded:
			// Entering a loaded region or changing visibility needs a full token.
			// Compact move is safe only while both old/new state are already loaded.
			if kind == "move" && oldLoaded {
				v["x"] = t.X
				v["y"] = t.Y
				if t.LookAngle != old.LookAngle {
					v["lookAngle"] = t.LookAngle
				}
			} else {
				v["type"] = "upsert"
				v["token"] = presented
				if existed && !oldLoaded && visionVisualSettings(ss).EntityFade && peerUsesPlayerProjection(p) && restrictedVision(p.visionSent) && !visionOwnToken(p, t) && p.region != nil && tokenFloorID(scene, old) == tokenFloorID(scene, t) && tokenIntersectsRegion(old, *p.region) && !tokenInVision(p, scene, p.visionSent, old) {
					v["revealed"] = true
				}
				if p.visionSent != nil && visionOwnToken(p, t) {
					v["visionAngle"] = resolveVisionLens(ss, t.CharacterInstanceID).angle
				}
				if presented.Asset != "" {
					if asset, ok := ss.Assets[presented.Asset]; ok {
						v["asset"] = raster.PublicAsset(asset)
					}
				}
				if display, ok := characterDisplayForConfig(ss, registry, t.CharacterInstanceID); ok {
					if len(registry.Effects) > 0 && canInspectTokenEffects(ss, p.member, p.playerPreview, t.CharacterInstanceID) {
						display.EffectNames = tokenEffectNamesForCharacter(registry, ss.CharacterInstances[t.CharacterInstanceID])
						display.MovementPassage = len(ss.movementPassages(t.CharacterInstanceID, "move")) != 0
					}
					v["characterDisplay"] = display
				}
			}
		}
		if animate && oldLoaded && newLoaded {
			v["combatMoveToken"] = t.ID
		}
		if newLoaded && ss.CombatSceneID != sceneID {
			if stamp, ok := scene.motionFor(p, t, now); ok {
				v["motion"] = stamp
			}
		}
		p.delivery++
		v["delivery"] = p.delivery
		if p.cones != nil && (kind != "move" || oldLoaded != newLoaded) &&
			(t.ID == p.activeTokenID || len(t.OwnerIDs) != 0 || p.cones.lenses[t.ID].characterID != "") {
			if cones := p.coneUpdate(ss, scene, false); cones != nil {
				v["visionCones"] = cones
			}
		}
		s.send(p, v)
		if peerUsesPlayerProjection(p) && (oldLoaded != newLoaded || (old.Opacity == 0) != (t.Opacity == 0) || old.Hidden != t.Hidden) &&
			slices.ContainsFunc(scene.Areas, func(a AreaEffect) bool { return a.Aura != nil && a.Aura.TokenID == t.ID }) {
			s.sendAreaState(ss, scene, p)
		}
	}
}

func (s *Server) flushPersistence() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.flushLocked()
}

func (s *Server) flushLocked() error {
	// A long route may not reach a waypoint within one flush interval.
	// Never interpolate past a due effect or contact that the scheduler
	// has not yet processed. It will catch up on its next wake.
	now := time.Now()
	if s.actor != nil {
		s.simulationDeadlines(s.sessions[s.actor.id], now)
	}
	if s.storageDegraded {
		for _, ss := range s.sessions {
			if err := s.retryBoundary(ss, now); err != nil {
				return err
			}
		}
	}
	if next := s.npcEvents.first(); next != nil && next.deadline().After(now) {
		for _, route := range s.npcEvents {
			s.checkpointNPC(route, now, true)
		}
	}
	wasDirty := s.dirty
	err := s.persistLocked(campaignWrite{})
	if err != nil {
		if !s.storageDegraded {
			s.storageDegraded = true
			for p := range s.peers {
				s.send(p, map[string]string{"type": "storageError", "message": storageDegradedMessage})
			}
		}
		return err
	}
	if wasDirty {
		s.diagnostic(slog.LevelInfo, "storage.checkpoint_completed")
	}
	if s.storageDegraded {
		s.diagnostic(slog.LevelInfo, "storage.recovered")
		s.storageDegraded = false
		for p := range s.peers {
			s.send(p, map[string]string{"type": "storageRecovered"})
		}
	}
	return nil
}

// Reject all further mutations before taking the final snapshot, including WS
// connections (http.Server.Shutdown does not own hijacked connections).
func (s *Server) stop() error {
	s.mu.Lock()
	if s.stopping {
		s.mu.Unlock()
		return nil
	}
	s.stopping = true
	s.jobCancel()
	for p := range s.peers {
		p.conn.Close()
	}
	s.mu.Unlock()
	s.jobWG.Wait()
	s.peerWG.Wait()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.database != nil {
		defer s.database.db.Close()
	}
	return s.finishSimulation()
}
func (s *Server) finishSimulation() error {
	now := time.Now()
	for _, ss := range s.sessions {
		s.simulationDeadlines(ss, now)
		if err := s.retryBoundary(ss, now); err != nil {
			return err
		}
	}
	if err := s.settleNPCEvents(now); err != nil {
		return err
	}
	s.checkpointAllNPCs(now)
	defer s.checkpointWaiting(now)()
	if err := s.checkpointClocks(now); err != nil {
		return err
	}
	return s.saveLocked()
}

func (s *Server) serve(ctx context.Context, listener net.Listener) error {
	s.recoverPreparedFiles()
	if err := s.startCampaigns(); err != nil {
		return err
	}
	fogDone := make(chan error, 1)
	go func() { fogDone <- s.runFog() }()
	httpServer := &http.Server{Handler: s.routes(), ReadHeaderTimeout: 10 * time.Second}
	done := make(chan error, 1)
	go func() { done <- httpServer.Serve(listener) }()
	var serveErr error
	select {
	case <-ctx.Done():
	case serveErr = <-done:
	}
	return errors.Join(serveErr, s.hub.shutdown(httpServer, fogDone))
}

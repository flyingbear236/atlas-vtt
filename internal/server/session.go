package server

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"

	"planar/internal/dice"
	"planar/internal/maptools"
	"planar/internal/raster"
	"planar/internal/vision"
)

type Token struct {
	Appearance          *appearanceRecord `json:"-"` // presentation only, never accepted from token commands
	TransitionRevision  uint64            `json:"transitionRevision,omitempty"`
	ID                  string            `json:"id"`
	Name                string            `json:"name"`
	FloorID             string            `json:"floorId"`
	LayerID             string            `json:"layerId"`
	X                   float64           `json:"x"`
	Y                   float64           `json:"y"`
	Size                float64           `json:"size"`
	Rotation            float64           `json:"rotation"`
	LookAngle           float64           `json:"lookAngle"`
	Color               string            `json:"color"`
	Opacity             float64           `json:"opacity"`
	OwnerIDs            []string          `json:"ownerIds"`
	Hidden              bool              `json:"hidden"`
	Asset               string            `json:"asset"`
	CharacterInstanceID string            `json:"characterInstanceId,omitempty"`

	legacyOwnerField bool
	legacyOpacity    bool
}

type Member struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Role    string `json:"role"`
	GM      bool   `json:"gm"`
	Revoked bool   `json:"revoked,omitempty"`
	Secret  string `json:"-"`
}

func memberIsGM(member *Member) bool {
	return member != nil && !member.Revoked && (member.GM || member.Role == "gm")
}

type Session struct {
	Simulation           simulationSettings `json:"simulation"`
	sim                  *simulationState
	Brushes              map[string]campaignBrush `json:"brushes,omitempty"`
	generationDrafts     map[string]*generationDraft
	battle               *combatHistory
	previousBattle       *combatHistory
	battleDirty          bool
	edits                editorHistory
	editing              *editorMutation
	npcRecording         *npcRecording
	ID                   string          `json:"id"`
	Name                 string          `json:"name"`
	Cover                string          `json:"cover,omitempty"`
	LobbyAppearance      json.RawMessage `json:"lobbyAppearance,omitempty"`
	sceneCount           int
	publishedSceneCount  int
	Invite               string                                `json:"invite"`
	PlayerInvitations    map[string]playerInvitation           `json:"playerInvitations,omitempty"`
	Members              map[string]*Member                    `json:"members"`
	Assets               map[string]raster.Asset               `json:"assets"`
	Keys                 map[string]string                     `json:"keys"`
	Receipts             map[string]Receipt                    `json:"receipts,omitempty"`
	CampaignRevision     uint64                                `json:"campaignRevision"`
	LibraryRevision      uint64                                `json:"libraryRevision,omitempty"`
	RegistryRevision     uint64                                `json:"registryRevision"`
	CharacterRevision    uint64                                `json:"characterRevision"`
	RollRevision         uint64                                `json:"rollRevision,omitempty"`
	DefinitionOperations map[string]DefinitionOperationReceipt `json:"definitionOperations,omitempty"`
	RollHistory          []dice.RollEvent                      `json:"rollHistory,omitempty"`
	ActionHistory        []actionJournalEntry                  `json:"actionHistory,omitempty"`
	ActionRevision       uint64                                `json:"actionRevision,omitempty"`
	ActionGeneration     uint64                                `json:"actionGeneration,omitempty"`
	ActionStreams        map[string]uint64                     `json:"actionStreams,omitempty"`
	PendingActions       map[string]*actionProgress            `json:"pendingActions,omitempty"`
	Scenes               map[string]*Scene                     `json:"scenes"`
	Ruleset              RulesetSnapshot                       `json:"rulesetSnapshot"`
	CampaignDefinitions  CampaignRegistry                      `json:"-"`
	CharacterInstances   map[string]CharacterInstance          `json:"characterInstances"`
	CharacterSources     map[string]CharacterTOMLSource        `json:"characterSources,omitempty"`
	MemberMedia          map[string]map[string]bool            `json:"memberMedia,omitempty"`
	ItemArtwork          map[string]string                     `json:"itemArtwork,omitempty"`
	EffectArtwork        map[string]string                     `json:"effectArtwork,omitempty"`
	Bestiary             bestiaryFolders                       `json:"bestiary,omitempty"`
	MediaLibrary         CampaignMedia                         `json:"mediaLibrary,omitempty"`
	LibraryDirectories   []string                              `json:"libraryDirectories,omitempty"`
	UnknownTOML          map[string]string                     `json:"unknownToml,omitempty"`
	AppearancePacks      map[string]string                     `json:"appearancePacks,omitempty"`
	VisionVisual         *vision.VisionVisualSettings          `json:"visionVisual,omitempty"`
	ObjectGlow           ObjectGlowSettings                    `json:"objectGlow,omitempty"`
	ResourceOverlays     []ResourceOverlayConfig               `json:"resourceOverlays,omitempty"`

	CombatSettings       maptools.CombatSettings `json:"combatSettings,omitempty"`
	combatBlockCacheKey  combatBlockCacheKey
	combatBlockCache     map[string]bool
	movementRules        *movementRuleCache
	MovementPolicy       maptools.MovementPolicy `json:"movementPolicy,omitempty"`
	EffectTimeDisabled   bool                    `json:"effectTimeDisabled,omitempty"`
	RealIntervalMS       int64                   `json:"realIntervalMs,omitempty"`
	CombatSceneID        string                  `json:"combatSceneId,omitempty"`
	boundaryRefills      map[string]map[string]bool
	timedRecipients      map[string]bool
	effectLinks          map[string]map[string]bool
	effectLinkSources    map[string][]string
	followersBySource    map[string]map[string]bool
	effectBoundaries     map[effectBoundary]map[string]bool
	effectBoundaryKeys   map[string][]effectBoundary
	areaModifiersDirty   bool
	sheetArtworkRevision uint64
	characterReferences  map[string]map[CharacterTokenReference]struct{} `json:"-"`
}

func id() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

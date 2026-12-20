package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"time"
)

const changeSetVersion = 1

// Keys are scoped to a campaign by ChangeSet. A missing component denotes
// the whole entity. Subkey addresses individual entries such as resources.
type changeKey struct {
	SceneID   string `json:"sceneId,omitempty"`
	FloorID   string `json:"floorId,omitempty"`
	Entity    string `json:"entity"`
	ID        string `json:"id"`
	Component string `json:"component,omitempty"`
	Subkey    string `json:"subkey,omitempty"`
}

type stateChange struct {
	Key changeKey `json:"key"`
	// A nil value denotes absence. An encoded null is a present value.
	Before json.RawMessage `json:"before,omitempty"`
	After  json.RawMessage `json:"after,omitempty"`
}

type changeRevisions struct {
	Scene     uint64 `json:"scene"`
	Campaign  uint64 `json:"campaign"`
	Rules     uint64 `json:"rules"`
	Character uint64 `json:"character"`
	Action    uint64 `json:"action"`
	Roll      uint64 `json:"roll"`
}

type ChangeSet struct {
	Version      int             `json:"version"`
	ID           string          `json:"id"`
	RootActionID string          `json:"rootActionId"`
	CampaignID   string          `json:"campaignId"`
	SceneID      string          `json:"sceneId,omitempty"`
	AuthorID     string          `json:"authorId"`
	Kind         string          `json:"kind"`
	At           time.Time       `json:"at"`
	Stream       string          `json:"stream,omitempty"`
	Seq          uint64          `json:"seq,omitempty"`
	Digest       string          `json:"digest,omitempty"`
	Progress     string          `json:"progress,omitempty"`
	JournalIDs   []string        `json:"journalIds,omitempty"`
	Before       changeRevisions `json:"before"`
	After        changeRevisions `json:"after"`
	Changes      []stateChange   `json:"changes"`
}

type changeBuilder struct {
	game, transition, full bool
	operation              string
	evictedRoll            string
	set                    ChangeSet
	index                  map[changeKey]int
	err                    error
}

func currentChangeRevisions(ss *Session, sceneID string) changeRevisions {
	return changeRevisions{
		Scene: sceneRevision(ss, sceneID), Campaign: ss.CampaignRevision,
		Rules: ss.RegistryRevision, Character: ss.CharacterRevision,
		Action: ss.ActionRevision, Roll: ss.RollRevision,
	}
}

func newChangeBuilder(ss *Session, sceneID, authorID string, c Command, stream, digest string, before changeRevisions) *changeBuilder {
	b := &changeBuilder{set: ChangeSet{
		Version: changeSetVersion, ID: id(), CampaignID: ss.ID, SceneID: sceneID,
		AuthorID: authorID, Kind: c.Type, At: time.Now().UTC(), Before: before,
	}}
	b.set.RootActionID = b.set.ID
	if c.Seq > 0 {
		b.set.Stream, b.set.Seq, b.set.Digest = stream, c.Seq, digest
	}
	return b
}

func (b *changeBuilder) encode(value any, present bool) json.RawMessage {
	if !present || b.err != nil {
		return nil
	}
	data, err := json.Marshal(value)
	b.err = err
	return data
}

func (b *changeBuilder) recordRaw(key changeKey, before, after json.RawMessage) {
	if bytes.Equal(before, after) {
		return
	}
	if i, ok := b.index[key]; ok {
		b.set.Changes[i].After = after
		return
	}
	if b.index == nil {
		b.index = make(map[changeKey]int)
	}
	b.index[key] = len(b.set.Changes)
	b.set.Changes = append(b.set.Changes, stateChange{Key: key, Before: before, After: after})
}

func (b *changeBuilder) record(key changeKey, before any, existed bool, after any, exists bool) {
	b.recordRaw(key, b.encode(before, existed), b.encode(after, exists))
}

func (b *changeBuilder) save(s *Server, ss *Session) error {
	if b == nil {
		return s.saveCampaignLocked(ss)
	}
	if b.err != nil {
		return fmt.Errorf("encode change set for %s: %w", b.set.Kind, b.err)
	}
	b.set.After = currentChangeRevisions(ss, b.set.SceneID)
	first := len(ss.ActionHistory)
	for first > 0 && ss.ActionHistory[first-1].Revision > b.set.Before.Action {
		first--
	}
	for _, entry := range ss.ActionHistory[first:] {
		b.set.JournalIDs = append(b.set.JournalIDs, entry.ExecutionID)
	}
	b.set.Changes = slices.DeleteFunc(b.set.Changes, func(change stateChange) bool {
		return bytes.Equal(change.Before, change.After)
	})
	slices.SortFunc(b.set.Changes, func(a, z stateChange) int {
		return compareChangeKeys(a.Key, z.Key)
	})
	previous := ss.battle
	if err := ss.stageCombat(b); err != nil {
		return err
	}
	if previous != ss.battle {
		ss.previousBattle = previous
		ss.battleDirty = true
	}
	// Gameplay can open and close a door between two editor requests.
	// Record this dependency in the same commit, even for the same GM.
	external := ss.editing == nil && len(ss.edits) > 0 && b.set.Kind != "patchObstacles" && slices.ContainsFunc(b.set.Changes, func(c stateChange) bool { return c.Key.Entity == "obstacleSegment" })
	if external {
		ss.blockDoorEdits(&b.set)
	}
	write := campaignWrite{ChangeSet: &b.set, EvictedRoll: b.evictedRoll}
	if b.full {
		write.Full = map[string]*Session{ss.ID: ss}
	}
	err := s.persistLocked(write)
	if previous != ss.battle {
		ss.finishBattle(err == nil)
		if err == nil {
			s.publishCombatHistory(ss, b.transition)
			if b.transition && len(ss.edits) > 0 {
				s.publishEdits(ss, b.set.SceneID)
			}
		}
	}
	if external && ss.editing != nil {
		ss.finishEdit(err == nil)
		if err == nil {
			s.publishEdits(ss, b.set.SceneID)
		}
	}
	return err
}

func compareChangeKeys(a, b changeKey) int {
	for _, pair := range [][2]string{{a.SceneID, b.SceneID}, {a.FloorID, b.FloorID}, {a.Entity, b.Entity}, {a.ID, b.ID}, {a.Component, b.Component}, {a.Subkey, b.Subkey}} {
		if pair[0] < pair[1] {
			return -1
		}
		if pair[0] > pair[1] {
			return 1
		}
	}
	return 0
}

type tokenPoseKey struct {
	CampaignID, SceneID, TokenID string
}

type tokenPose struct {
	X, Y, LookAngle  float64
	FloorID, LayerID string
	Transition       uint64
}

func poseOf(t Token) tokenPose {
	return tokenPose{t.X, t.Y, t.LookAngle, t.FloorID, t.LayerID, t.TransitionRevision}
}

type savedTokenPose struct {
	Key           tokenPoseKey
	SceneRevision uint64
	Pose          tokenPose
}

// Keep only keys. At commit, read the current pose and skip deleted tokens.
// On overflow the full snapshot still includes every committed pose.
func (s *Server) markTokenPose(ss *Session, scene *Scene, tokenID string) {
	if s.posesOverflow {
		return
	}
	key := tokenPoseKey{ss.ID, scene.ID, tokenID}
	if _, exists := s.dirtyPoses[key]; exists {
		return
	}
	const maxDirtyPoses = 16384
	if len(s.dirtyPoses) >= maxDirtyPoses {
		s.dirtyPoses, s.posesOverflow = nil, true
		return
	}
	if s.dirtyPoses == nil {
		s.dirtyPoses = make(map[tokenPoseKey]struct{})
	}
	s.dirtyPoses[key] = struct{}{}
}

func (w campaignWrite) pendingTokenPoses() []savedTokenPose {
	if len(w.PoseKeys) == 0 {
		return nil
	}
	rows := make([]savedTokenPose, 0, len(w.PoseKeys))
	for key := range w.PoseKeys {
		if ss := w.Snapshot.Sessions[key.CampaignID]; ss != nil {
			if scene := ss.Scenes[key.SceneID]; scene != nil {
				if t, ok := scene.Tokens[key.TokenID]; ok {
					rows = append(rows, savedTokenPose{key, scene.Revision, poseOf(scene.committedToken(t))})
				}
			}
		}
	}
	return rows
}

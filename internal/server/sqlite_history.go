package server

import (
	"database/sql"
	"encoding/json"
	"errors"
)

const (
	maxChangeGroups = 500
	maxChangeBytes  = 64 << 20
)

type storedPart struct {
	change *ChangeSet
	body   []byte
	evict  []string
}

// Keep the existing editor and combat ChangeSets independently of the visible
// journals. A roll, a rejected command or a realtime sample creates no part.
// Immutable parts include intermediate decisions. The battle rows hold
// folded state and a cursor for fast traversal.
func (st *sqliteStore) preparePart(w campaignWrite) (*storedPart, error) {
	c := w.ChangeSet
	if c == nil || len(c.Changes) == 0 {
		return nil, nil
	}
	ss := w.Snapshot.Sessions[c.CampaignID]
	if c.Kind != "patchObstacles" && (ss.CombatSceneID == "" || ss.CombatSceneID != c.SceneID) {
		return nil, nil
	}
	switch c.Kind {
	case "patchObstacles", "combatMove", "maneuverAnswer", "actionExecute", "characterResourceCurrentSet", "characterResourceCurrentReset", "prepareReaction", "cancelReaction", "initiativeUpdate", "actionInterrupted", "maneuverInterrupted":
	default:
		return nil, nil
	}
	if c.RootActionID == "" {
		return nil, errors.New("missing root of change set")
	}
	body, err := json.Marshal(c)
	if err != nil {
		return nil, err
	}
	part := &storedPart{change: &ChangeSet{CampaignID: c.CampaignID, RootActionID: c.RootActionID, AuthorID: c.AuthorID, SceneID: c.SceneID, Version: c.Version}, body: body}
	// The covering index avoids reading historical bodies. The campaign owns the
	// plan and the generation guard rejects a concurrent external commit.
	reader := st.reader
	if reader == nil {
		reader = st.db
	}
	rows, err := reader.Query(`SELECT root,sum(bytes) FROM change_parts
 WHERE campaign=? GROUP BY root ORDER BY max(commit_no) DESC`, ss.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type group struct {
		root string
		size int64
	}
	var closed []group
	count, used := 1, int64(len(body))
	var maneuver string
	if scene := ss.Scenes[ss.CombatSceneID]; scene != nil && scene.Maneuver != nil {
		maneuver = scene.Maneuver.ID
	}
	for rows.Next() {
		var g group
		if err := rows.Scan(&g.root, &g.size); err != nil {
			return nil, err
		}
		if g.root == c.RootActionID {
			used += g.size
			continue
		}
		if ss.PendingActions[g.root] != nil || g.root == maneuver || ss.battle != nil && ss.battle.Open == g.root {
			count++
			used += g.size
		} else {
			closed = append(closed, g)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if count > maxChangeGroups || used > maxChangeBytes || ss.battle != nil && ss.battle.Open == c.RootActionID && used > maxChangeBytes-(64<<10) {
		if c.Kind != "patchObstacles" {
			return nil, errCombatCapacity
		}
		return nil, errors.New("change group exceeds storage budget")
	}
	// Keep the newest contiguous suffix of completed groups. Never evict
	// individual steps or a group awaiting player input.
	for i, g := range closed {
		if count == maxChangeGroups || used+g.size > maxChangeBytes {
			for _, old := range closed[i:] {
				part.evict = append(part.evict, old.root)
			}
			break
		}
		count++
		used += g.size
	}
	return part, nil
}

func (part *storedPart) write(tx *sql.Tx, n int64) error {
	c := part.change
	for _, root := range part.evict {
		if _, err := tx.Exec("DELETE FROM change_parts WHERE campaign=? AND root=?", c.CampaignID, root); err != nil {
			return err
		}
	}
	_, err := tx.Exec(`INSERT INTO change_parts(campaign,commit_no,root,author,scene,format,bytes,body)
 VALUES(?,?,?,?,?,?,?,?)`, c.CampaignID, n, c.RootActionID, c.AuthorID, c.SceneID, c.Version, len(part.body), part.body)
	return err
}

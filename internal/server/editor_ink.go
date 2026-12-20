package server

import (
	"errors"

	"planar/internal/maptools"
)

const inkEditKind = "mapInk"

// The pen streams immediately. Only the first accepted batch of a gesture
// joins the GM's stack. A peer can extend only its own untraversed stroke.
func (s *Server) beginInkEdit(ss *Session, sc *Scene, p *peer, c Command) (string, error) {
	gesture := c.MapEvent.Stroke
	if gesture != "" && gesture == p.inkGesture {
		if e := ss.edits[p.inkEntry]; e != nil && e.Kind == inkEditKind && e.SceneID == sc.ID && e.Floor == c.FloorID && e.AuthorID == p.member.ID && e.Stamp == e.Order {
			return e.ID, nil
		}
	}
	label := "Кисть"
	if c.MapEvent.Ink.Erase {
		label = "Ластик"
	}
	if name := sc.Floors[c.FloorID].Name; name != "" {
		label += " · " + name
	}
	b := newChangeBuilder(ss, sc.ID, p.member.ID, Command{Type: inkEditKind}, "", "", currentChangeRevisions(ss, sc.ID))
	b.set.After = b.set.Before
	e := &editorEntry{ChangeSet: b.set, Floor: c.FloorID, Label: label}
	if err := ss.stageEdit(e, false, nil); err != nil {
		return "", err
	}
	// A new stroke can invalidate a durable redo branch or evict an old
	// edit. Only that case needs a commit, never each streamed point.
	if len(ss.editing.rows) > 0 {
		if err := s.persistLocked(campaignWrite{ChangeSet: &b.set}); err != nil {
			ss.finishEdit(false)
			return "", errors.New("Не удалось сохранить изменение истории рисунков")
		}
	}
	ss.finishEdit(true)
	p.inkGesture, p.inkEntry = gesture, e.ID
	s.publishEdits(ss, sc.ID)
	return e.ID, nil
}

// e.Redo is the destination state. Never modify a slice already handed
// to the websocket writer. Point arrays are immutable and shared.
func applyInkEdit(sc *Scene, e *editorEntry) (func(), error) {
	if sc == nil {
		return nil, errEditConflict
	}
	old := sc.mapInk[e.Floor]
	if old == nil || sc.Floors[e.Floor].ID == "" {
		return nil, errEditConflict
	}
	next := *old
	if e.Redo {
		kept := make([]maptools.MapInk, 0, len(old.Batches))
		for _, batch := range old.Batches {
			if batch.Stroke != e.ID {
				kept = append(kept, batch)
				continue
			}
			next.Points -= len(batch.Points)
			e.ink = append(e.ink, batch)
		}
		if len(e.ink) == 0 {
			return nil, errEditConflict
		}
		next.Batches = kept
	} else {
		if len(e.ink) == 0 {
			return nil, errEditConflict
		}
		// A later eraser must still erase the restored line. Merge in the
		// original order, including any batches interleaved by other peers.
		merged := make([]maptools.MapInk, 0, len(old.Batches)+len(e.ink))
		rest := old.Batches
		for _, batch := range e.ink {
			for len(rest) > 0 && rest[0].Order < batch.Order {
				merged = append(merged, rest[0])
				rest = rest[1:]
			}
			merged = append(merged, batch)
			next.Points += len(batch.Points)
		}
		next.Batches = append(merged, rest...)
		e.ink = nil
	}
	sc.mapInk[e.Floor] = &next
	return func() { sc.mapInk[e.Floor] = old }, nil
}

func (s *Server) publishInkEdit(ss *Session, sc *Scene, p *peer, previous *editorEntry) {
	kind := "inkUndo"
	if previous.Redo {
		kind = "inkRedo"
	}
	event := maptools.MapEvent{Kind: kind, ID: previous.ID}
	s.broadcastMapEvent(ss, sc, p, previous.Floor, &event, previous.ink)
	s.publishEdits(ss, sc.ID)
}

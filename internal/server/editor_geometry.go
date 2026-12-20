package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"maps"

	"planar/internal/board"
	geom "planar/internal/geometry"
)

var errEditConflict = errors.New("Объект или его связи изменились. Проверьте правку")
var errEditStale = errors.New("Версия истории устарела. Проверьте следующую операцию")

func withEditorDraft(f board.Floor, author, kind string, wall *board.ObstacleDraft, area *board.AreaDraft) board.Floor {
	f.EditorDrafts = maps.Clone(f.EditorDrafts)
	if f.EditorDrafts == nil {
		f.EditorDrafts = map[string]board.EditorDrafts{}
	}
	d := f.EditorDrafts[author]
	if kind == "" {
		d.Obstacle = wall
	} else {
		d.Areas = withAreaDraft(board.Floor{AreaDrafts: d.Areas}, kind, area).AreaDrafts
	}
	if d.Obstacle == nil && len(d.Areas) == 0 {
		delete(f.EditorDrafts, author)
	} else {
		f.EditorDrafts[author] = d
	}
	return f
}

// Replay only the server's previously recorded field values. Missing JSON
// members and an explicit zero are distinct (e.g. inherited wall properties).
func editValue[T any](old T, exists bool, c stateChange) (T, bool, error) {
	var next T
	// Absent values have no encoding. In particular a zero StatValue does
	// not represent a valid stat and cannot be marshalled.
	var raw []byte
	var err error
	if exists {
		raw, err = json.Marshal(old)
		if err != nil {
			return old, exists, err
		}
	}
	if c.Key.Component == "" {
		if exists != (c.Before != nil) || exists && !bytes.Equal(raw, c.Before) {
			return old, exists, errEditConflict
		}
		if c.After == nil {
			return next, false, nil
		}
		err = json.Unmarshal(c.After, &next)
		return next, true, err
	}
	if !exists {
		return old, false, errEditConflict
	}
	var fields map[string]json.RawMessage
	if err = json.Unmarshal(raw, &fields); err != nil {
		return old, true, err
	}
	k := c.Key.Component
	parent := fields
	if c.Key.Subkey != "" {
		fields = nil
		if err = json.Unmarshal(parent[k], &fields); err != nil || fields == nil {
			return old, true, errEditConflict
		}
		k = c.Key.Subkey
	}
	if !bytes.Equal(fields[k], c.Before) {
		return old, true, errEditConflict
	}
	if c.After == nil {
		delete(fields, k)
	} else {
		fields[k] = c.After
	}
	if c.Key.Subkey != "" {
		parent[c.Key.Component], err = json.Marshal(fields)
		if err != nil {
			return old, true, err
		}
	}
	raw, err = json.Marshal(parent)
	if err == nil {
		err = json.Unmarshal(raw, &next)
	}
	return next, true, err
}

func editApply[T any](items map[string]T, c stateChange) error {
	old, exists := items[c.Key.ID]
	next, keep, err := editValue(old, exists, c)
	if err != nil {
		return err
	}
	if keep {
		if items == nil {
			return errEditConflict
		}
		items[c.Key.ID] = next
	} else {
		delete(items, c.Key.ID)
	}
	return nil
}

// A vertex move also moves every incident segment. A continuation may
// share an endpoint with its creator, but cannot silently follow an older drag.
func changedAttachments(changes []stateChange) map[string]bool {
	var touched map[string]bool
	for _, x := range changes {
		if x.Key.Entity != "obstacleSegment" || x.Key.Component != "" && x.Key.Component != "a" && x.Key.Component != "b" {
			continue
		}
		if touched == nil {
			touched = map[string]bool{}
		}
		for _, raw := range []json.RawMessage{x.Before, x.After} {
			if raw == nil {
				continue
			}
			if x.Key.Component == "" {
				var edge struct{ A, B string }
				if json.Unmarshal(raw, &edge) == nil {
					touched[edge.A] = true
					touched[edge.B] = true
				}
			} else {
				var id string
				if json.Unmarshal(raw, &id) == nil {
					touched[id] = true
				}
			}
		}
	}
	return touched
}

// Traversals share immutable changes with their original entry. Missing
// revisions (eviction, legacy clients or imports) demand a fresh gesture.
type geometryStep struct {
	revision uint64
	changes  []stateChange
	inverse  bool
}

func (ss *Session) geometrySince(scene string, f board.Floor, base uint64) ([]geometryStep, error) {
	if base == f.GeometryRevision {
		return nil, nil
	}
	if base > f.GeometryRevision || f.GeometryRevision-base > maxChangeGroups {
		return nil, errEditConflict
	}
	later := make([]geometryStep, f.GeometryRevision-base)
	var count int
	for _, e := range ss.edits {
		if e.SceneID != scene || e.Floor != f.ID || e.Geometry <= base {
			continue
		}
		if !geometryCommand(e.Kind) {
			return nil, errEditConflict
		}
		revision, inverse := e.Geometry, e.Redo
		for i := len(e.PreviousGeometry); revision > base; i-- {
			if revision > f.GeometryRevision {
				return nil, errEditConflict
			}
			index := f.GeometryRevision - revision
			if later[index].revision != 0 {
				return nil, errEditConflict
			}
			later[index] = geometryStep{revision, e.Changes, inverse}
			count++
			if i == 0 {
				break
			}
			revision, inverse = e.PreviousGeometry[i-1], !inverse
		}
	}
	if count != len(later) {
		return nil, errEditConflict
	}
	return later, nil
}

func (ss *Session) independentArea(scene string, f board.Floor, c Command) bool {
	if c.Type != "editAreaGeometry" || !c.Cooperative || c.ExpectedGeometryRevision == nil {
		return false
	}
	later, err := ss.geometrySince(scene, f, *c.ExpectedGeometryRevision)
	if err != nil {
		return false
	}
	for _, step := range later {
		for _, change := range step.changes {
			if change.Key.Entity != "boundary" {
				continue
			}
			render := change.Key.Component == "renderBounds" || change.Key.Component == "renderBoundsExtra"
			if render == (c.AreaKind == "render") {
				return false
			}
		}
	}
	return true
}

func (ss *Session) mergeWalls(scene string, f board.Floor, c Command) (*board.ObstaclePatch, error) {
	p := c.ObstaclePatch
	if p == nil || c.ExpectedGeometryRevision == nil {
		return nil, errEditConflict
	}
	base := *c.ExpectedGeometryRevision
	if base > f.GeometryRevision || base != f.GeometryRevision && !c.Cooperative {
		return nil, errEditConflict
	}
	var g board.ObstacleGeometry
	if f.Obstacles != nil {
		g = *f.Obstacles
	}
	for _, e := range ss.edits {
		if e.SceneID != scene || e.Floor != f.ID || e.Kind != "patchObstacles" {
			continue
		}
		// A deleted ID is reserved while it can be restored.
		for _, x := range e.Changes {
			if x.Key.Component != "" {
				continue
			}
			k := x.Key.ID
			if x.Key.Entity == "obstacleNode" {
				if _, adding := p.Nodes[k]; adding {
					if _, live := g.Nodes[k]; !live {
						return nil, errEditConflict
					}
				}
			}
			if x.Key.Entity == "obstacleSegment" {
				if _, adding := p.Segments[k]; adding {
					if _, live := g.Segments[k]; !live {
						return nil, errEditConflict
					}
				}
			}
		}
	}
	if base == f.GeometryRevision {
		return p, nil
	}
	later, err := ss.geometrySince(scene, f, base)
	if err != nil {
		return nil, err
	}
	nodes := map[string]bool{}
	for k := range p.Nodes {
		nodes[k] = true
	}
	for id, edge := range p.Segments {
		current := g.Segments[id]
		if current.A == edge.A && current.B == edge.B && current.Kind == edge.Kind {
			continue
		}
		nodes[edge.A] = true
		nodes[edge.B] = true
	}
	removed := map[string]bool{}
	for _, id := range p.Remove {
		removed[id] = true
		edge := g.Segments[id]
		nodes[edge.A] = true
		nodes[edge.B] = true
	}
	original := map[string]board.ObstacleSegment{}
	modified := map[string]map[changeKey]bool{}
	for _, e := range later {
		if len(p.Nodes) > 0 {
			for id := range changedAttachments(e.changes) {
				if _, moving := p.Nodes[id]; moving {
					return nil, errEditConflict
				}
			}
		}
		for _, x := range e.changes {
			id := x.Key.ID
			if x.Key.Entity == "obstacleNode" && nodes[id] {
				return nil, errEditConflict
			}
			if x.Key.Entity != "obstacleSegment" {
				continue
			}
			if removed[id] {
				return nil, errEditConflict
			}
			if _, ok := p.Segments[id]; !ok {
				continue
			}
			if x.Key.Component == "" || structuralEdge(x.Key) {
				return nil, errEditConflict
			}
			if modified[id] == nil {
				modified[id] = map[changeKey]bool{}
				original[id] = g.Segments[id]
			}
			modified[id][x.Key] = true
			if !e.inverse {
				x.Before, x.After = x.After, x.Before
			}
			if err := editApply(original, x); err != nil {
				return nil, err
			}
		}
	}
	out := *p
	out.Segments = maps.Clone(p.Segments)
	for id, fields := range modified {
		b := changeBuilder{}
		b.recordObjectFields(changeKey{SceneID: scene, FloorID: f.ID, ID: id, Entity: "obstacleSegment"}, original[id], p.Segments[id])
		if b.err != nil {
			return nil, b.err
		}
		out.Segments[id] = g.Segments[id]
		for _, x := range b.set.Changes {
			if fields[x.Key] || structuralEdge(x.Key) {
				return nil, errEditConflict
			}
			if err := editApply(out.Segments, x); err != nil {
				return nil, err
			}
		}
	}
	return &out, nil
}

func restoreWalls(f board.Floor, changes []stateChange, entry *editorEntry) (board.Floor, error) {
	g := &board.ObstacleGeometry{Nodes: map[string]geom.ScenePoint{}, Segments: map[string]board.ObstacleSegment{}}
	if f.Obstacles != nil {
		maps.Copy(g.Nodes, f.Obstacles.Nodes)
		maps.Copy(g.Segments, f.Obstacles.Segments)
	}
	for _, x := range changes {
		if x.Key.Entity == "obstacleSegment" {
			if err := editApply(g.Segments, x); err != nil {
				return f, err
			}

		}
	}
	used := map[string]bool{}
	for _, edge := range g.Segments {
		used[edge.A] = true
		used[edge.B] = true
	}
	for _, x := range changes {
		if x.Key.Entity != "obstacleNode" {
			continue
		}
		// A continuation by another author owns the common endpoint too.
		if used[x.Key.ID] {
			if x.After == nil {
				continue
			}
			if p, ok := g.Nodes[x.Key.ID]; ok && x.Before == nil {
				raw, _ := json.Marshal(p)
				if !bytes.Equal(raw, x.After) {
					return f, errEditConflict
				}
				continue
			}
		}
		if err := editApply(g.Nodes, x); err != nil {
			return f, err
		}
	}
	// The last continuation may be removed after the original author has
	// already undone their segment. Remember orphaned endpoints for Redo.
	for k, p := range entry.Endpoints {
		if _, live := g.Nodes[k]; !live && used[k] {
			g.Nodes[k] = p
		}
	}
	var detached map[string]geom.ScenePoint
	for k, p := range g.Nodes {
		if used[k] {
			continue
		}
		if detached == nil {
			detached = maps.Clone(entry.Endpoints)
			if detached == nil {
				detached = map[string]geom.ScenePoint{}
			}
		}
		detached[k] = p
		delete(g.Nodes, k)
	}
	if detached != nil {
		entry.Endpoints = detached
	}
	if err := board.ValidateObstacleGeometry(g); err != nil {
		return f, errEditConflict
	}
	if len(g.Segments) == 0 {
		g = nil
	}
	f.Obstacles = g
	f.GeometryRevision++
	return f, nil
}

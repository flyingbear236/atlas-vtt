package server

import (
	"cmp"
	"maps"
	"slices"
	"time"

	geom "planar/internal/geometry"
)

const maxMemoryObservers = 512
const maxMemoryTargets = 256

// The scene owns this runtime data across socket lifetimes. A GM's player
// preview is a separate audience, even when it uses the same token.
type memoryObserverKey struct {
	Floor, Token, Character, Viewer string
	Preview                         bool
}

type memoryMark struct {
	Target string  `json:"target"`
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Size   float64 `json:"size"`
}

type memoryEntry struct {
	memoryMark
	visible   bool
	pointSeen bool
	revision  uint64
	progress  float64
}

type observerMemory struct {
	entries  map[string]memoryEntry
	revision uint64
}

func memoryKey(p *peer, observer Token) memoryObserverKey {
	return memoryObserverKey{observer.FloorID, observer.ID, observer.CharacterInstanceID, p.member.ID, p.playerPreview}
}
func (scene *Scene) pruneMemory() {
	for key := range scene.visionMemory {
		t, ok := scene.Tokens[key.Token]
		_, floorExists := scene.Floors[key.Floor]
		if !ok || t.CharacterInstanceID != key.Character || !floorExists {
			delete(scene.visionMemory, key)
		}
	}
}

func (scene *Scene) remember(key memoryObserverKey, memory *observerMemory) {
	if scene.visionMemory == nil {
		scene.visionMemory = make(map[memoryObserverKey]*observerMemory)
	}
	if scene.visionMemory[key] == nil && len(scene.visionMemory) >= maxMemoryObservers {
		var oldest memoryObserverKey
		var revision uint64
		for k, o := range scene.visionMemory {
			if oldest.Token == "" || o.revision < revision {
				oldest, revision = k, o.revision
			}
		}
		delete(scene.visionMemory, oldest)
	}
	scene.visionMemory[key] = memory
}

func (m *observerMemory) put(e memoryEntry) {
	if _, ok := m.entries[e.Target]; !ok && len(m.entries) >= maxMemoryTargets {
		oldest := ""
		for id, prev := range m.entries {
			if oldest == "" || prev.revision < m.entries[oldest].revision || prev.revision == m.entries[oldest].revision && id < oldest {
				oldest = id
			}
		}
		delete(m.entries, oldest)
	}
	m.entries[e.Target] = e
	m.revision = max(m.revision, e.revision)
}

func memoryTarget(observer, target Token) bool {
	return target.ID != "" && target.ID != observer.ID && target.CharacterInstanceID != "" && target.FloorID == observer.FloorID && !target.Hidden && target.Opacity > 0
}

func seenMemory(t Token, rev uint64, at float64, visible bool) memoryEntry {
	return memoryEntry{memoryMark: memoryMark{t.ID, t.X, t.Y, t.Size}, visible: visible, pointSeen: true, revision: rev, progress: at}
}

// Consume a confirmed relative path for a pair. Only a later inspection
// can disprove the last observed pose. A boundary sample in the same event
// cannot erase its own observation.
func (m *observerMemory) observe(pass sightPass, target auraPath, region *SceneRegion, rev uint64, start, end float64, change func(memoryChange)) {
	id := target.From.ID
	entry, known := m.entries[id]
	observable := memoryTarget(pass.observer.From, target.From)
	var spans []sightInterval
	if observable {
		limit := region
		if known && entry.visible {
			limit = nil
		}
		spans = pass.intervals(target, limit)
		// Loading bounds qualify a new discovery but cannot cause loss of
		// sight. A qualified interval continues until actual occlusion.
		if limit != nil && len(spans) > 0 && (!tokenIntersectsRegion(target.From, *limit) || !tokenIntersectsRegion(target.To, *limit)) {
			loaded := spans
			spans = pass.intervals(target, nil)
			spans = slices.DeleteFunc(spans, func(interval sightInterval) bool {
				return !slices.ContainsFunc(loaded, func(visible sightInterval) bool {
					return visible.Start <= interval.End && visible.End >= interval.Start
				})
			})
		}
	}
	if !known && len(spans) == 0 {
		return
	}

	absolute := func(at float64) float64 {
		if at == 1 {
			return end
		}
		return start + (end-start)*at
	}
	lose := func(at float64) {
		entry.visible = false
		entry.progress, entry.revision = absolute(at), rev
		mark := entry.memoryMark
		change(memoryChange{Target: id, Mark: &mark, At: entry.progress})
	}
	inspect := func(lo, hi float64) {
		if !known || hi <= lo {
			return
		}
		point := geom.ScenePoint{X: entry.X, Y: entry.Y}
		seenAtEnd := false
		if nearSightPath(pass.observer, Token{X: point.X, Y: point.Y}, pass.maxRadius()) {
			for _, span := range pass.inspectedPoint(point) {
				if span.End < lo || span.Start > hi {
					continue
				}
				seenAtEnd = seenAtEnd || span.End >= hi
				at := max(lo, span.Start)
				later := span.Start > lo+1e-8 || !entry.pointSeen
				// Do not mistake the boundary of the just-finished sight interval
				// for a new inspection, or inspect a position still held by the target.
				if later && min(hi, span.End) > lo+1e-8 && (!observable || auraPoint(target.at(min(hi, span.End))) != point) {
					change(memoryChange{Target: id, At: absolute(at)})
					known = false
					return
				}
			}
		}
		entry.pointSeen = seenAtEnd
	}
	cursor := 0.
	if known && entry.visible && (len(spans) == 0 || spans[0].Start > 0) {
		lose(0)
	}
	for _, span := range spans {
		inspect(cursor, span.Start)
		if known && !entry.visible {
			change(memoryChange{Target: id, At: absolute(span.Start)})
		}
		known = true
		entry = seenMemory(target.at(span.End), rev, absolute(span.End), true)
		cursor = span.End
		if span.End < 1 {
			lose(span.End)
		}
	}
	inspect(cursor, 1)
	if known {
		m.put(entry)
	} else {
		delete(m.entries, id)
	}
}

func (p sightPass) maxRadius() float64 {
	if p.eye == nil || p.eye.key.scale <= 0 {
		return 0
	}
	return min(maxVisionWorldRadius, p.eye.key.lens.meters/p.eye.key.scale)
}

func (m *maneuverSight) memoryFor(scene *Scene, key memoryObserverKey) *observerMemory {
	if m.memory == nil {
		m.memory = make(map[memoryObserverKey]*observerMemory)
	}
	if got := m.memory[key]; got != nil {
		return got
	}
	o := &observerMemory{entries: map[string]memoryEntry{}}
	if old := scene.visionMemory[key]; old != nil {
		o.entries, o.revision = maps.Clone(old.entries), old.revision
	}
	m.memory[key] = o
	return o
}

// Reuse the server's swept sight queries for any executed path, including a
// future NPC route. The caller publishes this transaction only after commit.
func (m *maneuverSight) recordMemory(scene *Scene, key memoryObserverKey, pass sightPass, path auraPath, region *SceneRegion, start, end float64) {
	radius := pass.maxRadius()
	observer := pass.observer.From
	rev := scene.Revision + 1
	change := func(event memoryChange) {
		if m.memoryEvents == nil {
			m.memoryEvents = make(map[memoryObserverKey][]memoryChange)
		}
		if len(m.memoryEvents[key]) < maxMemoryTargets*2 {
			m.memoryEvents[key] = append(m.memoryEvents[key], event)
		}
	}
	if observer.ID != path.From.ID {
		baseline := m.memory[key]
		if baseline == nil {
			baseline = scene.visionMemory[key]
		}
		known := false
		if baseline != nil {
			_, known = baseline.entries[path.From.ID]
		}
		if !known && (!memoryTarget(observer, path.From) || !nearSightPath(path, observer, radius)) {
			return
		}
		m.memoryFor(scene, key).observe(pass, path, region, rev, start, end, change)
		return
	}
	m.recordMovingEye(scene, key, pass, region, rev, start, end, change)
}

func (m *maneuverSight) recordMovingEye(scene *Scene, key memoryObserverKey, pass sightPass, region *SceneRegion, rev uint64, start, end float64, change func(memoryChange)) {
	o := m.memoryFor(scene, key)
	path := pass.observer
	r := pass.maxRadius()
	q := *region
	q.Left = max(q.Left, min(path.From.X, path.To.X)-r)
	q.Top = max(q.Top, min(path.From.Y, path.To.Y)-r)
	q.Right = min(q.Right, max(path.From.X, path.To.X)+r)
	q.Bottom = min(q.Bottom, max(path.From.Y, path.To.Y)+r)
	visited := map[string]bool{}
	if q.Left <= q.Right && q.Top <= q.Bottom {
		candidates := scene.ensureRuntime().query(q)
		slices.SortFunc(candidates, func(a, b Token) int { return cmp.Compare(a.ID, b.ID) })
		for _, t := range candidates {
			if memoryTarget(path.From, t) && nearSightPath(path, t, r) {
				o.observe(pass, auraPath{t, t}, region, rev, start, end, change)
				visited[t.ID] = true
			}
		}
	}
	for id, e := range o.entries {
		if visited[id] || !e.visible && !nearSightPath(path, Token{X: e.X, Y: e.Y}, r) {
			continue
		}
		t := scene.Tokens[id]
		if t.ID == "" {
			t.ID = id
		}
		o.observe(pass, auraPath{t, t}, region, rev, start, end, change)
	}
}

func (m *maneuverSight) commitMemory(scene *Scene) {
	if m == nil {
		return
	}
	for key, memory := range m.memory {
		scene.remember(key, memory)
	}
	m.memory = nil
}

// Static changes (including doors, floors and removal) use actual server
// sight, even for known positions outside the current camera region.
func (scene *Scene) reconcileMemory(ss *Session, p *peer, v *peerVision, tokens map[string]Token, changed string, seedOnly bool, moment ...time.Time) {
	if visionVisualSettings(ss).MemoryDisabled || !restrictedVision(v) || len(v.ids) == 0 {
		return
	}
	at := time.Now()
	if len(moment) > 0 {
		at = moment[0]
	}
	for i, id := range v.ids {
		observer := scene.tokenAt(id, at)
		key := memoryKey(p, observer)
		o := scene.visionMemory[key]
		if o == nil {
			o = &observerMemory{entries: map[string]memoryEntry{}}
			scene.remember(key, o)
		}
		eye := v.eyes[i]
		pass := sightPass{ss: ss, scene: scene, observer: auraPath{observer, observer}, eye: eye}
		update := func(target string, t Token) {
			e, known := o.entries[target]
			if memoryTarget(observer, t) && pass.sees(observer, t) {
				if !known || !e.visible || e.X != t.X || e.Y != t.Y || e.Size != t.Size {
					o.put(seenMemory(t, scene.Revision, 1, true))
				}
				return
			}
			if !known || seedOnly {
				return
			}
			inspected := pass.sees(observer, Token{FloorID: key.Floor, Opacity: 1, X: e.X, Y: e.Y})
			// A discrete disappearance in a currently inspected position
			// demonstrates absence. Later hidden changes cannot inspect it.
			if inspected && (e.visible || changed == "" && e.revision != scene.Revision && !e.pointSeen) {
				delete(o.entries, target)
			} else {
				if e.visible {
					e.visible = false
					e.revision, e.progress = scene.Revision, 1
				}
				if changed == "" {
					e.pointSeen = inspected
				}
				o.entries[target] = e
			}
		}
		if changed != "" {
			t := scene.tokenAt(changed, at)
			if (p.region != nil && tokenIntersectsRegion(t, *p.region)) || o.entries[changed].Target != "" {
				update(changed, t)
			}
			continue
		}
		if !seedOnly {
			for target := range o.entries {
				update(target, scene.tokenAt(target, at))
			}
		}
		if p.region != nil {
			for id, t := range tokens {
				update(id, t)
			}
		}
	}
}

type memoryChange struct {
	Target string      `json:"target"`
	Mark   *memoryMark `json:"mark,omitempty"`
	At     float64     `json:"at"`
}

type memoryProjection struct {
	Mover    string         `json:"mover,omitempty"`
	Realtime bool           `json:"realtime,omitempty"`
	Reset    bool           `json:"reset,omitempty"`
	Changes  []memoryChange `json:"changes"`
}

// Only the projected eyes' markers travel to this connection. The cache
// holds the last sent map, so silent movement of a hidden target sends nothing.
func (scene *Scene) projectMemory(ss *Session, p *peer, v *peerVision, tokens map[string]Token, reset bool, sight *maneuverSight) *memoryProjection {
	out := make(map[string]memoryEntry)
	if !visionVisualSettings(ss).MemoryDisabled && restrictedVision(v) && p.region != nil {
		for _, id := range v.ids {
			if o := scene.visionMemory[memoryKey(p, scene.Tokens[id])]; o != nil {
				for target, e := range o.entries {
					prev := out[target]
					if e.visible || prev.Target == "" || !prev.visible && (e.revision > prev.revision || e.revision == prev.revision && e.progress >= prev.progress) {
						out[target] = e
					}
				}
			}
		}
	}

	changes := []memoryChange{}
	sent := p.memorySent
	normalize := func(at float64) float64 {
		if sight == nil || sight.end <= sight.start {
			return 1
		}
		return min(1, max(0, (at-sight.start)/(sight.end-sight.start)))
	}
	inRegion := func(mark memoryMark) bool {
		return p.region != nil && tokenIntersectsRegion(Token{X: mark.X, Y: mark.Y, Size: mark.Size}, *p.region)
	}
	// A selected observer can have several discoveries and inspections in
	// one command. With a union of eyes, project the final combined facts.
	if !reset && sight != nil && p.region != nil && restrictedVision(v) && len(v.ids) == 1 {
		key := memoryKey(p, scene.Tokens[v.ids[0]])
		events := sight.memoryEvents[key]
		if len(events) > 0 {
			sent = maps.Clone(sent)
			if sent == nil {
				sent = make(map[string]memoryMark)
			}
		}
		for _, c := range events {
			previous, exists := sent[c.Target]
			if c.Mark == nil || !inRegion(*c.Mark) {
				if !exists {
					continue
				}
				c.Mark = nil
				delete(sent, c.Target)
			} else {
				if exists && previous == *c.Mark {
					continue
				}
				sent[c.Target] = *c.Mark
			}
			c.At = normalize(c.At)
			changes = append(changes, c)
		}
	}
	next := make(map[string]memoryMark)
	ids := make([]string, 0, len(out))
	for id, e := range out {
		if !e.visible && tokens[id].ID == "" && inRegion(e.memoryMark) {
			ids = append(ids, id)
		}
	}
	slices.SortFunc(ids, func(a, b string) int {
		if n := cmp.Compare(out[b].revision, out[a].revision); n != 0 {
			return n
		}
		return cmp.Compare(a, b)
	})
	for _, id := range ids[:min(len(ids), maxMemoryTargets)] {
		e := out[id]
		at := 1.
		if sight != nil && e.revision == scene.Revision {
			at = normalize(e.progress)
		}
		if reset || sent[id] != e.memoryMark {
			changes = append(changes, memoryChange{Target: id, Mark: &e.memoryMark, At: at})
		}
		next[id] = e.memoryMark
	}
	if !reset {
		for id := range sent {
			if _, ok := next[id]; !ok {
				changes = append(changes, memoryChange{Target: id, At: 1})
			}
		}
	}
	if len(changes) == 0 && !reset {
		return nil
	}
	p.memorySent = next
	slices.SortStableFunc(changes, func(a, b memoryChange) int { return cmp.Compare(a.At, b.At) })
	result := &memoryProjection{Reset: reset, Changes: changes}
	if sight != nil && !reset {
		result.Mover, result.Realtime = sight.mover, sight.realtime
	}
	return result
}

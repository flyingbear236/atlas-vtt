package server

import (
	"encoding/binary"
	"math"
	"time"

	defs "planar/internal/definition"
	geom "planar/internal/geometry"
)

// One floor per recording. Keep the report bounded even on a busy server.
// Neither navigation nor collision checks are run to discover missing edges.
const (
	npcTrafficLegBytes  = 5 * 8 // little-endian float64: x0,y0,x1,y1,speed
	npcTrafficLegLimit  = 32768
	npcTrafficPairLimit = 16384
)

type npcTrafficZone struct {
	Bounds    SceneRegion `json:"bounds"`
	Weight    int         `json:"weight"`
	Automatic bool        `json:"automatic"`
	Attempts  int         `json:"attempts"`
	Planned   int         `json:"planned"`
}

type npcTrafficZoneKey struct {
	id     string
	bounds SceneRegion
	weight int
}

type npcTrafficCursor struct {
	start, end       time.Time
	from, to, target geom.ScenePoint
	offset           int
	speed            float64
}

type npcTraffic struct {
	Scale    float64             `json:"metersPerUnit"`
	Walls    [][5]float64        `json:"walls"`
	Walkable [][]geom.ScenePoint `json:"walkable"`
	Render   [][]geom.ScenePoint `json:"render"`
	Zones    []*npcTrafficZone   `json:"zones"`
	Nodes    []geom.ScenePoint   `json:"nodes"`
	// Four ordered pairs per byte, low bits first. 0 unknown, 1 blocked, 2 open.
	Matrix          []byte      `json:"matrix2bit"`
	Edges           [][4]uint32 `json:"edges"` // from, to, A* count, simplified count
	Legs            []byte      `json:"legsF64LE"`
	Changed         bool        `json:"geometryChanged"`
	GeometryLimited bool        `json:"geometryLimited"`
	GraphLimited    bool        `json:"graphLimited"`
	LegsLimited     bool        `json:"legsLimited"`
	floor           string
	key             npcGeometryKey
	graph           *npcNavigation
	index           map[geom.ScenePoint]uint32
	pairs           map[[2]uint32]int
	last            map[string]npcTrafficCursor
	zones           map[npcTrafficZoneKey]*npcTrafficZone
}

func newNPCTraffic(ss *Session, sc *Scene, floor string) *npcTraffic {
	t := &npcTraffic{floor: floor, key: npcGeometry(ss, sc, floor), Scale: sc.MapTools.Calibration.MetersPerUnit,
		last: make(map[string]npcTrafficCursor), zones: make(map[npcTrafficZoneKey]*npcTrafficZone)}
	for e, rule := range sc.npcFloors[floor].movement {
		if len(t.Walls) >= 4096 {
			t.GeometryLimited = true
			break
		}
		t.Walls = append(t.Walls, [5]float64{e[0], e[1], e[2], e[3], float64(rule.side)})
	}
	left := 8192
	add := func(dst *[][]geom.ScenePoint, ring []geom.ScenePoint) {
		if len(ring) > left {
			t.GeometryLimited = true
			return
		}
		if len(ring) > 0 {
			*dst = append(*dst, ring)
			left -= len(ring)
		}
	}
	polygon := func(dst *[][]geom.ScenePoint, p geom.Polygon) {
		add(dst, p.Outer)
		for _, hole := range p.Holes {
			add(dst, hole)
		}
	}
	f := sc.Floors[floor]
	for _, component := range f.WalkableComponents {
		polygon(&t.Walkable, component.Polygon)
	}
	for _, poly := range renderPolygons(f) {
		polygon(&t.Render, poly)
	}
	if b := sc.NPCBehavior; b != nil {
		for _, id := range defs.SortedIDs(b.Zones) {
			if z := b.Zones[id]; z.Floor == floor {
				t.zone(z)
			}
		}
	}
	if places := sc.npcPlaces[floor]; places != nil {
		for _, z := range places.zones {
			t.zone(z)
		}
	}
	t.attach(sc.npcNav[floor])
	return t
}

func (t *npcTraffic) zone(z npcZone) *npcTrafficZone {
	key := npcTrafficZoneKey{z.ID, z.Bounds, z.Weight}
	if found := t.zones[key]; found != nil {
		return found
	}
	if len(t.Zones) >= 256 {
		t.GeometryLimited = true
		return nil
	}
	v := &npcTrafficZone{Bounds: z.Bounds, Weight: z.Weight, Automatic: z.ID == ""}
	t.Zones = append(t.Zones, v)
	t.zones[key] = v
	return v
}

func recordingTraffic(ss *Session, sc *Scene, floor string) *npcTraffic {
	if rec := ss.npcRecording; rec != nil && rec.scene == sc && rec.traffic != nil && rec.traffic.active(sc, floor) {
		return rec.traffic
	}
	return nil
}

func (t *npcTraffic) active(sc *Scene, floor string) bool {
	if t.floor != floor || t.Changed {
		return false
	}
	if data := sc.npcFloors[floor]; data == nil || data.key != t.key || sc.MapTools.Calibration.MetersPerUnit != t.Scale {
		t.Changed = true
		return false
	}
	return true
}

func (t *npcTraffic) attach(g *npcNavigation) {
	if g == nil || g.key != t.key || t.graph != nil || t.Changed {
		return
	}
	if len(g.nodes) > npcMatrixLimit {
		t.GraphLimited = true
		return
	}
	t.graph = g
	t.Nodes = g.nodes
}

func (t *npcTraffic) path(g *npcNavigation, from geom.ScenePoint, path []geom.ScenePoint, phase int) {
	t.attach(g)
	if t.graph != nil && t.graph != g {
		t.Changed = true
	}
	if t.graph != g {
		return
	}
	if t.index == nil {
		t.index = make(map[geom.ScenePoint]uint32, len(g.nodes))
		for i, p := range g.nodes {
			t.index[p] = uint32(i)
		}
		t.pairs = make(map[[2]uint32]int)
	}
	i, known := t.index[from]
	for _, p := range path {
		j, ok := t.index[p]
		if known && ok && i != j {
			key := [2]uint32{i, j}
			slot, exists := t.pairs[key]
			if !exists {
				if len(t.Edges) >= npcTrafficPairLimit {
					t.GraphLimited = true
					i, known = j, ok
					continue
				}
				slot = len(t.Edges)
				t.pairs[key] = slot
				t.Edges = append(t.Edges, [4]uint32{i, j})
			}
			t.Edges[slot][2+phase]++
		}
		i, known = j, ok
	}
}

// Samples, command checkpoints and the final event may observe the same
// step many times. Extend its endpoint in place. Never log the future tail.
func (t *npcTraffic) move(r *npcRoute, start, end time.Time) {
	if !end.After(start) {
		return
	}
	from, to := auraPoint(r.step.pose(start)), auraPoint(r.step.pose(end))
	if from == to {
		return
	}
	target := auraPoint(r.step.path.To)
	if len(r.path) > 0 {
		target = r.path[0]
	}
	c, seen := t.last[r.tokenID]
	same := seen && c.start.Equal(start) && c.from == from && c.target == target
	if same && !end.After(c.end) {
		return
	}
	continued := seen && c.end.Equal(start) && c.to == from && c.target == target && c.speed == r.step.speed
	if !same && !continued {
		if len(t.Legs) >= npcTrafficLegLimit*npcTrafficLegBytes || !seen && len(t.last) >= 8192 {
			t.LegsLimited = true
			return
		}
		c.offset = len(t.Legs)
		t.Legs = binary.LittleEndian.AppendUint64(t.Legs, math.Float64bits(from.X))
		t.Legs = binary.LittleEndian.AppendUint64(t.Legs, math.Float64bits(from.Y))
		t.Legs = append(t.Legs, make([]byte, 16)...)
		t.Legs = binary.LittleEndian.AppendUint64(t.Legs, math.Float64bits(r.step.speed))
	}
	binary.LittleEndian.PutUint64(t.Legs[c.offset+16:], math.Float64bits(to.X))
	binary.LittleEndian.PutUint64(t.Legs[c.offset+24:], math.Float64bits(to.Y))
	t.last[r.tokenID] = npcTrafficCursor{start, end, from, to, target, c.offset, r.step.speed}
}

func (t *npcTraffic) finish(ss *Session, sc *Scene) {
	if _, ok := sc.Floors[t.floor]; !ok || npcGeometry(ss, sc, t.floor) != t.key || sc.MapTools.Calibration.MetersPerUnit != t.Scale {
		t.Changed = true
	}
	t.attach(sc.npcNav[t.floor])
	if t.graph != nil && len(t.graph.edges.matrix) > 0 {
		t.Matrix = make([]byte, 0, len(t.graph.edges.matrix)*8)
		for _, word := range t.graph.edges.matrix {
			t.Matrix = binary.LittleEndian.AppendUint64(t.Matrix, word)
		}
	}
	t.graph, t.index, t.pairs, t.last, t.zones = nil, nil, nil, nil, nil
}

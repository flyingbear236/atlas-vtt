package server

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"math/rand/v2"
	"os"
	"slices"
	"testing"
	"time"

	"planar/internal/board"
	geom "planar/internal/geometry"
)

// Maximum distance of a waypoint from the closest segment of the other path.
func npcRecordedDeviation(start geom.ScenePoint, path, other []geom.ScenePoint) float64 {
	var worst float64
	for _, p := range path {
		a, best := start, math.Inf(1)
		for _, b := range other {
			dx, dy := b.X-a.X, b.Y-a.Y
			u := 0.
			if d := dx*dx + dy*dy; d > 0 {
				u = max(0, min(1, ((p.X-a.X)*dx+(p.Y-a.Y)*dy)/d))
			}
			best = min(best, math.Hypot(p.X-a.X-u*dx, p.Y-a.Y-u*dy))
			a = b
		}
		worst = max(worst, best)
	}
	return worst
}

// Opt-in paired replay. Recordings omit trip identities and polygon grouping,
// so use seeded pairs of observed positions and require a single simple ring.
func TestNPCRecordedRoutes(t *testing.T) {
	file := os.Getenv("ATLAS_NPC_TRAFFIC")
	if file == "" {
		t.Skip("set ATLAS_NPC_TRAFFIC to a manual NPC report")
	}
	buf, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var report struct{ Traffic npcTraffic }
	i := bytes.IndexByte(buf, '{')
	if i < 0 || json.NewDecoder(bytes.NewReader(buf[i:])).Decode(&report) != nil {
		t.Fatal("missing NPC report")
	}
	data := report.Traffic
	n := len(data.Nodes)
	if n <= 17 || n > npcMatrixLimit || data.Changed || data.GraphLimited || data.GeometryLimited || len(data.Matrix) != (n*n+31)/32*8 || len(data.Walkable) != 1 || len(data.Render) != 0 || data.Scale <= 0 || len(data.Legs) < npcTrafficLegBytes*2 {
		t.Fatal("unsupported or incomplete floor")
	}
	walls := &board.ObstacleGeometry{Nodes: map[string]geom.ScenePoint{}, Segments: map[string]board.ObstacleSegment{}}
	for i, e := range data.Walls {
		a, b := fmt.Sprint("a", i), fmt.Sprint("b", i)
		walls.Nodes[a], walls.Nodes[b] = geom.ScenePoint{X: e[0], Y: e[1]}, geom.ScenePoint{X: e[2], Y: e[3]}
		block, side := true, int(e[4])
		walls.Segments[a] = board.ObstacleSegment{A: a, B: b, Kind: "wall", Overrides: board.ObstacleProperties{BlocksMovement: &block, MovementSide: &side}}
	}
	rng := rand.New(rand.NewPCG(19, 31))
	sample := func() geom.ScenePoint {
		offset := rng.IntN(len(data.Legs)/npcTrafficLegBytes) * npcTrafficLegBytes
		return geom.ScenePoint{X: math.Float64frombits(binary.LittleEndian.Uint64(data.Legs[offset:])), Y: math.Float64frombits(binary.LittleEndian.Uint64(data.Legs[offset+8:]))}
	}
	const pairs = 96
	const rounds = 8
	var trips [pairs][2]geom.ScenePoint
	for i := range trips {
		for tries := 0; ; tries++ {
			if tries > 10000 {
				t.Fatal("map too small for 100 m samples")
			}
			a, b := sample(), sample()
			if npcDistance(a, b)*data.Scale >= 100 {
				trips[i] = [2]geom.ScenePoint{a, b}
				break
			}
		}
	}
	for _, warm := range []bool{true, false} {
		var reached [rounds][pairs]bool
		for _, mode := range []string{"original", "individual", "traffic"} {
			_, ss, sc, tok := npcTestScene(t)
			f := sc.Floors[tok.FloorID]
			f.Obstacles = walls
			f.WalkableMode = board.WalkableModeRestricted
			f.WalkableComponents = []geom.WalkableComponent{{ID: "area", Polygon: geom.Polygon{Outer: data.Walkable[0]}}}
			sc.Floors[f.ID] = f
			sc.MapTools.Calibration.MetersPerUnit = data.Scale
			sc.ObstacleSettings.Collisions = true
			sc.NPCBehavior = &npcBehavior{IgnoreTraffic: mode != "traffic"}
			key := npcGeometry(ss, sc, f.ID)
			g := &npcNavigation{key: key, floorData: sc.npcFloors[f.ID], nodes: data.Nodes, edges: npcEdgeCache{size: n}}
			sc.npcNav = map[string]*npcNavigation{f.ID: g}
			if warm {
				for k := range n * n {
					if state := uint64(data.Matrix[k/4] >> (2 * (k % 4)) & 3); state != 0 {
						g.edges.put(k/n, k%n, state)
					}
				}
				for g.prepared < n {
					g.prepareNeighbours(maxNPCNavVisits)
				}
			}
			g.floorData.regions()
			var first [pairs][]geom.ScenePoint
			var varied, diverged [pairs]bool
			var finalLegs int
			times := make([]int64, 0, pairs*rounds)
			var distance float64
			success, legs, lost, gained := 0, 0, 0, 0
			for r := range rounds {
				for j, trip := range trips {
					a, b := trip[0], trip[1]
					var pref *npcPreference
					if mode != "original" {
						pref = &npcPreference{actor: fmt.Sprint("actor", r*pairs+j)}
					}
					start := time.Now()
					path, err := sc.searchNPCPath(ss, f.ID, a, b, nil, pref)
					times = append(times, time.Since(start).Nanoseconds())
					if mode == "original" {
						reached[r][j] = err == nil
					}
					if err != nil {
						if reached[r][j] {
							lost++
						}
						continue
					}
					if !reached[r][j] {
						gained++
					}
					success++
					tok.X, tok.Y = a.X, a.Y
					tok.ID = fmt.Sprint("actor", r*pairs+j)
					actual, safe := sc.npcSafeTrajectory(ss, tok, 3/data.Scale, nil, path, npcDanger{})
					if !safe {
						t.Fatal("failed trajectory")
					}
					if pref != nil {
						pref.accept(sc, a, path, len(actual))
					}
					prev := a
					for _, q := range actual {
						if !sc.npcCanWalk(f.ID, g.floorData.presets, prev, q) {
							t.Fatalf("%s blocked final segment %v -> %v", mode, prev, q)
						}
						prev = q
					}
					finalLegs += len(actual)
					legs += len(path)
					if first[j] == nil {
						first[j] = path
					} else if !slices.Equal(first[j], path) {
						varied[j] = true
						if npcRecordedDeviation(a, first[j], path)*data.Scale >= 10 || npcRecordedDeviation(a, path, first[j])*data.Scale >= 10 {
							diverged[j] = true
						}
					}
					for _, q := range path {
						if !sc.npcCanWalk(f.ID, g.floorData.presets, a, q) {
							t.Fatalf("%s blocked segment %v -> %v", mode, a, q)
						}
						distance += npcDistance(a, q) * data.Scale
						a = q
					}
				}
			}
			significant := 0
			for _, v := range diverged {
				if v {
					significant++
				}
			}
			changed := 0
			for _, v := range varied {
				if v {
					changed++
				}
			}
			slices.Sort(times)
			var ns int64
			for _, d := range times {
				ns += d
			}
			w := sc.npcWork
			if success == 0 || lost > 0 || w.BudgetStops != 0 {
				t.Errorf("%s success=%d lost=%d stops=%d", mode, success, lost, w.BudgetStops)
			}
			t.Logf("warm=%v %s n=%d queries=%d success=%d lost=%d gained=%d varied=%d/%d separated10m=%d "+
				"mean=%.1fus p95=%.1fus checks=%d widen=%d stops=%d legs=%.2f meters=%.2f "+
				"far=%d retained=%d busy=%d finalLegs=%.2f offsetChecks=%d",
				warm, mode, n, w.Searches, success, lost, gained, changed, pairs, significant,
				float64(ns)/float64(len(times))/1000, float64(times[len(times)*95/100])/1000, w.EdgeChecks, w.Widenings, w.BudgetStops,
				float64(legs)/float64(success), distance/float64(success), w.FarLinks, w.RetainedTurns, w.BusyLegs,
				float64(finalLegs)/float64(success), w.OffsetChecks)
		}
	}
}

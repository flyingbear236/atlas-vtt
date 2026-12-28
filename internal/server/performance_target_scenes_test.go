package server

import (
	"fmt"
	"os"
	"runtime"
	"slices"
	"testing"
	"time"

	defs "planar/internal/definition"
	geom "planar/internal/geometry"
	"planar/internal/maptools"
)

// Each operation opens the picker once, including server preparation and
// delivery to the peer. Keep setup and route progression outside the timer.
func BenchmarkTargetScenes(b *testing.B) {
	for _, tc := range []struct {
		name        string
		total, near int
	}{
		{"A-near", 5, 5}, {"B-dense", 100, 100}, {"C-wide", 500, 5},
		{"D-local", 500, 5}, {"E-dense", 500, 500}, {"I-unlimited", 500, 5},
	} {
		b.Run(tc.name, func(b *testing.B) {
			f := newDiceCommandFixture(b)
			rs := loadWorkingDND(b, f)
			unlimited := tc.name == "I-unlimited"
			if unlimited {
				plan := rs.actionPlans["heroes.aid"]
				plan.rangeLimit = nil
				rs.actionPlans["heroes.aid"] = plan
			}
			r1Install(b, f, rs, "mira", "iska")
			sc, ss := f.sceneA, f.session
			sc.MapTools.Calibration = maptools.MapCalibration{MetersPerUnit: .3048, CellSize: 5}
			actor := sc.Tokens["token-a"]
			actor.Size = 1
			sc.Tokens[actor.ID] = actor
			delete(sc.Tokens, "victim")
			for i := range tc.total {
				id := fmt.Sprintf("npc-%03d", i)
				ch := cloneCharacterInstance(ss.CharacterInstances["iska"])
				ch.ID, ch.Name = id, id
				ss.CharacterInstances[id] = ch
				if i%2 == 0 {
					r1Resource(f, id, "hp", 0)
				}
				tok := actor
				tok.ID, tok.CharacterInstanceID, tok.OwnerIDs = id, id, nil
				tok.X += float64(1 + i%4)
				tok.Y += float64(i%5) - 2
				if i >= tc.near {
					tok.X += 100 + float64(i%25)*24
					tok.Y += float64(i/25) * 24
				}
				sc.Tokens[id] = tok
			}
			sc.rebuildRuntime()
			rebuildCharacterReferences(ss)
			p := dndPeer(ss, sc, "alice", actor.ID)
			p.region = &SceneRegion{Right: 1000, Bottom: 1000}
			if tc.name == "D-local" {
				p.region = &SceneRegion{Right: 75, Bottom: 75}
			}
			cmd := Command{SceneID: sc.ID, Action: &ActionExecutionRequest{ActionID: "heroes.aid", CharacterID: "mira", ActorTokenID: actor.ID, ModeID: "use"}}
			want := (tc.near + 1) / 2
			if unlimited {
				want = tc.total / 2
			}
			benchmarkPicker(b, f.server, ss, p, cmd, want)
		})
	}
	// No actionTargets request for an ordinary strike. Measure the actual
	// attack including the roll and commit, resetting both characters each time.
	b.Run("J-weapon", func(b *testing.B) {
		f := newDiceCommandFixture(b)
		rs := loadWorkingDND(b, f)
		c := workingWeaponCase(weaponCase{"mira", "mace", "mace", "skeleton", "", []int{17, 5}})
		r1Install(b, f, rs, c.actor, c.target)
		ss := f.session
		ss.CombatSettings.ActionRollMode = "automatic"
		actor, target := ss.CharacterInstances[c.actor], ss.CharacterInstances[c.target]
		b.ReportAllocs()
		runtime.GC()
		start := diagnosticCPU()
		for b.Loop() {
			ss.CharacterInstances[c.actor], ss.CharacterInstances[c.target] = actor, target
			ss.ActionHistory = nil
			f.rng.next, f.rng.values = 0, c.dice
			if rs.actionPlans[c.action].needsAdmissionList(actor) || playWeapon(b, f, c).Dice != len(c.dice) {
				b.Fatal("ordinary strike changed")
			}
		}
		runtime.GC()
		b.ReportMetric((diagnosticCPU()-start)*1000/float64(b.N), "go-cpu-ms/op")
	})
}

const movingPickerRules = `
[stat.reach]
default = 1

[effect.extend]
kind = "modifier"
application = ["area", "action"]
target = "stat.reach"
formula = "target + 1"

[action.pick]
name = "Помощь"
target = "select(character)"
target_when = "target.id != actor.id AND target.stat.hp.current %s"
range = {formula="%s", unit="m"}
message = "Помощь {target.name}"
`

// Two player anchors allow the autonomous NPCs to receive real aura events
// outside combat. Only 24 paths cross the disks, below the recipient limit.
func movingPicker(t testing.TB, mode string) (diceCommandFixture, *peer, Command) {
	t.Helper()
	f := newDiceCommandFixture(t)
	ss, sc := f.session, f.sceneA
	src, condition, distance := npc500Rules, "== 100000", "1"
	if mode != "F" {
		src, condition = src+npc500Extra, "< 100000"
	}
	if mode == "H" {
		distance = "stat.reach"
	}
	rs, err := ParseRulesetTOML([]byte(src + fmt.Sprintf(movingPickerRules, condition, distance)))
	if err != nil {
		t.Fatal(err)
	}
	ss.Ruleset = rs
	sc.MapTools.Calibration = maptools.MapCalibration{MetersPerUnit: .1, CellSize: 10}
	sc.ObstacleSettings.FieldOfView = false
	sc.ObstacleSettings.SpatialActions = true
	floor := firstFloorID(sc)
	layer := layerIDByKind(sc, floor, layerKindTokens)
	sc.Tokens = map[string]Token{}
	for i := range 502 {
		id := fmt.Sprintf("npc-%03d", i)
		ch := NewCharacterInstance(id, nil)
		ch.Name, ch.Persistent = id, true
		ch.Materialized.ActionIDs = []string{"pick"}
		ch.ResourceCurrent = map[string]defs.StatValue{"hp": defs.IntegerStatValue(100000), "movement": defs.IntegerStatValue(20000)}
		tok := Token{ID: id, Name: id, CharacterInstanceID: id, FloorID: floor, LayerID: layer, Size: 2, Opacity: 1, X: 300 + float64(i%25)*10, Y: 300 + float64(i/25)*10}
		switch {
		case i >= 500:
			tok.X, tok.Y, tok.OwnerIDs = 145+float64(i-500)*10, 100, []string{"alice"}
			ch.ResourceCurrent["hp"] = defs.IntegerStatValue(100001)
		case i == 0:
			tok.X, tok.Y = 100, 100
		case i < 24:
			tok.X, tok.Y = 200, 100+float64(i%3)*6
		}
		sc.Tokens[id], ss.CharacterInstances[id] = tok, ch
	}
	sc.rebuildRuntime()
	rebuildCharacterReferences(ss)
	now := time.Unix(10000, 0)
	if mode != "F" {
		batch := effectClockBatch{ss: ss, clockTime: now}
		for i, damage := range []int64{1, 4} {
			req := &manualAreaRequest{EffectID: "contact", SourceFields: capturedFields{"source.damage": damage}, FloorID: floor, RadiusMeters: 2, DurationMS: -1, Color: "#e2a36e", Visible: true, AnchorTokenID: fmt.Sprintf("npc-%03d", 500+i), Aura: &auraRule{Triggers: []string{"enter", "exit"}, Targets: "npc", Combat: "auto"}}
			if err := batch.createManualArea(sc, req, floor, now); err != nil {
				t.Fatal(err)
			}
		}
		if mode == "H" {
			req := &manualAreaRequest{EffectID: "extend", FloorID: floor, RadiusMeters: 2, DurationMS: -1, Color: "#e2a36e", Visible: true, AnchorTokenID: "npc-500", Aura: &auraRule{Trigger: "inside", Targets: "npc", Combat: "auto"}}
			if err := batch.createManualArea(sc, req, floor, now); err != nil {
				t.Fatal(err)
			}
		}
	}
	actor := "npc-500"
	if mode == "H" {
		actor = "npc-000"
	}
	p := dndPeer(ss, sc, "gm", actor)
	p.region = &SceneRegion{Right: 800, Bottom: 800}
	cmd := Command{SceneID: sc.ID, at: now, Action: &ActionExecutionRequest{ActionID: "pick", CharacterID: actor, ActorTokenID: actor}}
	return f, p, cmd
}

func startPickerRoutes(t testing.TB, f diceCommandFixture, now time.Time, reverse bool) {
	t.Helper()
	for i := range 500 {
		id := fmt.Sprintf("npc-%03d", i)
		tok := f.sceneA.Tokens[id]
		dx := 100.
		if (i > 0 && i < 24) != reverse {
			dx = -dx
		}
		goal := npcDestination{Point: geom.ScenePoint{X: tok.X + dx, Y: tok.Y}, Speed: 20}
		if err := f.server.assignNPC(f.session, f.sceneA, id, goal, nil, now); err != nil {
			t.Fatal(id, err)
		}
	}
}

func BenchmarkTargetRoutes(b *testing.B) {
	for _, mode := range []string{"F", "G", "H"} {
		b.Run(mode, func(b *testing.B) {
			f, p, cmd := movingPicker(b, mode)
			startPickerRoutes(b, f, cmd.at, false)
			cmd.at = cmd.at.Add(2500 * time.Millisecond)
			if err := f.server.settleNPCEvents(cmd.at); err != nil {
				b.Fatal(err)
			}
			want := 16
			if mode == "H" {
				want = 23
			}
			benchmarkPicker(b, f.server, f.session, p, cmd, want)
		})
	}
}

// Keep TestAtlasNPC500 and its mixed combat workload unchanged. Here 500
// simultaneous real-time routes cross the same scene twice, in reverse order.
func TestAtlasNPC500Targets(t *testing.T) {
	if os.Getenv("ATLAS_NPC500") != "1" {
		t.Skip("opt in with ATLAS_NPC500=1")
	}
	for _, mode := range []string{"F", "G", "H"} {
		t.Run(mode, func(t *testing.T) {
			f, p, cmd := movingPicker(t, mode)
			sc, ss := f.sceneA, f.session
			var entries, exits, overlaps, changed, transitions int
			var previous []string
			minMoving := 500
			var ranges []float64
			var counts []int
			for round := range 2 {
				start := cmd.at
				startPickerRoutes(t, f, start, round == 1)
				// Contact boundaries split a trip into individually rounded steps.
				for _, ms := range []int{1000, 2500, 4250, 5250} {
					cmd.at = start.Add(time.Duration(ms) * time.Millisecond)
					if err := f.server.settleNPCEvents(cmd.at); err != nil {
						t.Fatal(err)
					}
					if ms == 5250 {
						if len(sc.npcRoutes) != 0 || len(sc.NPCOrders) != 0 {
							t.Fatal("unfinished routes")
						}
						continue
					}
					moving := 0
					for id, r := range sc.npcRoutes {
						tok := sc.tokenAt(id, cmd.at)
						if r.index >= 0 && r.step.phase == "move" && ss.auraNPC(tok) && tok.X != sc.tokenAt(id, cmd.at.Add(time.Millisecond)).X {
							moving++
						}
					}
					if moving != 500 {
						t.Fatalf("at %d ms only %d simultaneous movers", ms, moving)
					}
					minMoving = min(minMoving, moving)
					inside := ms == 2500
					ids, meters := checkPicker(t, f.server, ss, p, cmd)
					counts = append(counts, len(ids))
					ranges = append(ranges, meters)
					want, limit := 0, 1.
					if inside {
						want = 16
						if mode == "H" {
							want, limit = 23, 2
						}
					}
					if len(ids) != want || meters != limit {
						t.Fatalf("%d ms: range=%g targets=%v", ms, meters, ids)
					}
					if !slices.Equal(previous, ids) {
						transitions++
					}
					previous = ids
					if mode == "F" {
						continue
					}
					for i := range 24 {
						id := fmt.Sprintf("npc-%03d", i)
						contacts := 0
						for _, area := range sc.Areas {
							if area.Aura.Contacts[id].Inside {
								contacts++
							}
						}
						loss := int64(round * 10)
						if inside {
							if contacts != len(sc.Areas) || contacts < 2 {
								t.Fatal("missing overlap", id, contacts)
							}
							entries += contacts
							overlaps++
							loss += 5
						} else {
							if contacts != 0 {
								t.Fatal("contact outside disk", id)
							}
							if ms == 4250 {
								exits += len(sc.Areas)
								loss += 10
							}
						}
						if hp := ss.CharacterInstances[id].ResourceCurrent["hp"].Integer(); hp != 100000-loss {
							t.Fatal("wrong aura damage", id, hp, loss)
						}
						if ms != 1000 {
							changed++
						}
					}
				}
			}
			if transitions != 4 || f.rng.next != 0 || len(ss.ActionHistory) != 0 {
				t.Fatal("unexpected target transitions or action execution", transitions)
			}
			t.Logf("simultaneously moving=%d, entries=%d exits=%d overlapping recipients=%d HP changes=%d, range=%v targets=%v transitions=%d", minMoving, entries, exits, overlaps, changed, ranges, counts, transitions)
		})
	}
}

func benchmarkPicker(b *testing.B, s *Server, ss *Session, p *peer, cmd Command, want int) {
	sc := ss.Scenes[cmd.SceneID]
	subscribed, inRange := 0, 0
	actor := sc.tokenAt(cmd.Action.ActorTokenID, cmd.at)
	s.sendActionTargets(ss, p, cmd)
	limit, _ := (<-p.out).(map[string]any)["rangeMeters"].(float64)
	for id := range sc.Tokens {
		tok := sc.tokenAt(id, cmd.at)
		if !tokenIntersectsRegion(tok, *p.region) {
			continue
		}
		subscribed++
		d, ok := sc.MapTools.Calibration.DistanceMeters(geom.ScenePoint{X: actor.X, Y: actor.Y}, geom.ScenePoint{X: tok.X, Y: tok.Y})
		if ok && (limit == 0 || d <= limit+1e-9) {
			inRange++
		}
	}
	b.ReportAllocs()
	runtime.GC()
	start := diagnosticCPU()
	for b.Loop() {
		s.sendActionTargets(ss, p, cmd)
		msg := (<-p.out).(map[string]any)
		if got, ok := msg["targets"].([]actionTargetOption); !ok || len(got) != want {
			b.Fatal("wrong candidates", len(got), want, msg["error"])
		}
	}
	runtime.GC()
	b.ReportMetric((diagnosticCPU()-start)*1000/float64(b.N), "go-cpu-ms/op")
	b.ReportMetric(float64(subscribed), "subscribed")
	b.ReportMetric(float64(inRange), "in-range")
	b.ReportMetric(float64(want), "admitted")
}

package server

import (
	"fmt"
	"math"
	"math/rand/v2"
	"os"
	"runtime"
	"slices"
	"testing"
	"time"

	defs "planar/internal/definition"
	geom "planar/internal/geometry"
	"planar/internal/maptools"
)

// Override the timer where time.Now has millisecond resolution.
var profileClock = func() func() time.Duration {
	origin := time.Now()
	return func() time.Duration { return time.Since(origin) }
}

// PowerShell: $env:ATLAS_NPC500='1'; go test ./internal/server -run '^TestAtlasNPC500$' -count=3 -timeout=10m -v
// Real-time orders cannot run in combat. Keep the same population and auras
// on the same floor for both the autonomous trips and the prepared responses.
func TestAtlasNPC500(t *testing.T) {
	if os.Getenv("ATLAS_NPC500") != "1" {
		t.Skip("opt in with ATLAS_NPC500=1")
	}
	for _, name := range []string{"control", "mixed"} {
		t.Run(name, func(t *testing.T) {
			runNPC500(t, name == "mixed", 1, false)
			runNPC500(t, name == "mixed", 4, true)
		})
	}
}

const npc500Rules = `
[stat.hp]
resource = true
default = 100000

[stat.movement]
resource = true
movement = true
default = 20000

[action.strike]
name = "Удар"
target = "select(character)"
apply = {path="target.stat.hp.current", formula="value - 1"}
message = "Удар по {target.name}"
`
const npc500Extra = `
[effect.contact]
application = ["area"]
kind = "periodic"
apply = {path="target.stat.hp.current", formula="value - source.damage"}

[action.watch]
name = "Перехват"
target = "select(character)"
reaction = {trigger="enter", radius=1.5, angle=360, targets="all", only=true, auto=false}
apply = {path="target.stat.hp.current", formula="value - 7"}
message = "Перехват {target.name}"

[action.counter]
name = "Ответ"
target = "select(character)"
reaction = {trigger="defend", targets="all", only=true, auto=true}
apply = {path="target.stat.hp.current", formula="value - 11"}
message = "Ответ по {target.name}"
`

func runNPC500(t *testing.T, mixed bool, rounds int, measure bool) {
	t.Helper()
	const seed = 4902
	const movers = 24
	const step = 250 * time.Millisecond
	s := testServer(t, t.TempDir())
	src := npc500Rules
	if mixed {
		src += npc500Extra
	}
	rs, err := ParseRulesetTOML([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	s.defaultRuleset = rs
	ss := createSessionForStorageTest(t, s, "NPC500")
	sc := firstScene(ss)
	sc.Published = true
	sc.ObstacleSettings.FieldOfView = false
	sc.MapTools.Calibration = maptools.MapCalibration{MetersPerUnit: .1, CellSize: 10}
	sc.Initiative.Entries = nil
	rng := rand.New(rand.NewPCG(seed, 1))
	floor := firstFloorID(sc)
	layer := layerIDByKind(sc, floor, layerKindTokens)
	// Outside combat NPCs ignore other NPC auras. Keep two player-owned
	// anchors in BOTH fixtures, in addition to the 500 unowned tokens.
	owner := profileTestMember(ss, "player")
	ids := [502]string{}
	for i := range ids {
		id := fmt.Sprintf("npc-%03d", i)
		ids[i] = id
		ch := NewCharacterInstance(id, nil)
		ch.Name, ch.Persistent = id, true
		ch.Materialized.ActionIDs = []string{"strike"}
		if mixed && i < 2 {
			ch.Materialized.ActionIDs = append(ch.Materialized.ActionIDs, []string{"watch", "counter"}[i])
		}
		ch.ResourceCurrent = map[string]defs.StatValue{"hp": defs.IntegerStatValue(100000), "movement": defs.IntegerStatValue(20000)}
		ss.CharacterInstances[id] = ch
		tok := Token{ID: id, Name: id, CharacterInstanceID: id, FloorID: floor, LayerID: layer, Size: 4, Opacity: 1, X: 300 + float64(i%25)*10, Y: 300 + float64(i/25)*10}
		switch i {
		case 0, 1, 2: // watcher, defender and attacker
			tok.X, tok.Y = []float64{150, 180, 100}[i], 100
			sc.Initiative.Entries = append(sc.Initiative.Entries, maptools.InitiativeEntry{TokenID: id, Score: float64(30 - i)})
		case 500, 501:
			tok.OwnerIDs = []string{owner.ID}
			tok.X, tok.Y = 145+float64(i-500)*10, 100
		default:
			if i < 5+movers {
				tok.X, tok.Y = 100, 92+rng.Float64()*16
			}
		}
		sc.Tokens[id] = tok
	}
	sc.rebuildRuntime()
	rebuildCharacterReferences(ss)
	now := time.Now().Add(-time.Duration(rounds*21) * step)
	if mixed {
		b := effectClockBatch{ss: ss, clockTime: now}
		for i, damage := range []int64{1, 4} {
			req := &manualAreaRequest{EffectID: "contact", SourceFields: capturedFields{"source.damage": damage}, FloorID: floor, RadiusMeters: 2, DurationMS: -1, Color: "#e2a36e", Visible: true, AnchorTokenID: ids[500+i], Aura: &auraRule{Triggers: []string{"enter", "exit"}, Targets: "npc", Combat: "auto"}}
			if err := b.createManualArea(sc, req, floor, now); err != nil {
				t.Fatal(err)
			}
		}
	}
	s.dirty = true
	if err := s.saveLocked(); err != nil {
		t.Fatal(err)
	}
	gm := profileTestMember(ss, "gm")
	p := profileCampaignPeer(ss, sc, gm)
	p.out = make(chan any, 256)
	p.region = &SceneRegion{Right: 600, Bottom: 600}
	s.peers[p] = true
	defer delete(s.peers, p)
	population := func() {
		if len(sc.Tokens) != 502 || len(ss.Scenes) != 1 || len(s.sessions) != 1 || ss.sceneMode(sc.ID) == frozenTime {
			t.Fatal("inactive or incomplete scene")
		}
		for _, id := range ids[:500] {
			tok := sc.Tokens[id]
			if tok.ID != id || tok.CharacterInstanceID != id || tok.FloorID != floor || ss.CharacterInstances[id].ID != id || !ss.auraNPC(tok) {
				t.Fatal("lost distinct NPC", id)
			}
		}
	}
	hp := func(id string) int64 { return ss.CharacterInstances[id].ResourceCurrent["hp"].Integer() }
	var seq uint64
	var moves, entries, exits, overlaps, stays, answers, counters, attacks, peak int
	var offered *maneuverView
	clock := profileClock()
	times := map[string][]time.Duration{}
	record := func(op string, start time.Duration) { times[op] = append(times[op], clock()-start) }
	drain := func() {
		peak = max(peak, len(p.out))
		for len(p.out) > 0 {
			if msg, ok := (<-p.out).(map[string]any); ok {
				if msg["type"] == "storageError" || msg["type"] == "error" {
					t.Fatal(msg)
				}
				if e, ok := msg["event"].(ActionEvent); ok && msg["type"] == "actionMessage" && e.ActionID == "counter" {
					if e.CharacterID != ids[1] || e.Messages != nil {
						t.Fatal("wrong counter projection", e)
					}
					counters++
				}
				if v, ok := msg["initiative"].(initiativeView); ok && v.Maneuver != nil {
					offered = v.Maneuver
				}
			}
		}
	}
	send := func(c Command) {
		t.Helper()
		seq++
		c.Seq, c.SceneID, c.Client, c.at = seq, sc.ID, "npc500", now
		c.ActionGeneration, c.BattleContext = ss.ActionGeneration, ss.combatContext()
		p.activeTokenID = sc.Initiative.Active
		start := clock()
		s.command(ss, p, c)
		record(c.Type, start)
		drain()
		if receipt := ss.Receipts[gm.ID+":npc500"]; receipt.Seq != seq || receipt.Error != "" {
			t.Fatalf("%s seq=%d receipt=%+v", c.Type, seq, receipt)
		}
	}
	turn := func(op string) {
		send(Command{Type: "initiativeUpdate", InitiativeCommand: &maptools.InitiativeCommand{Operation: op}})
	}
	attack := func() {
		before := hp(ids[1])
		send(Command{Type: "actionExecute", Action: &ActionExecutionRequest{CharacterID: ids[2], ActorTokenID: ids[2], ActionID: "strike", Target: &ActionInstanceRef{CharacterID: ids[1]}, TargetTokenID: ids[1]}})
		if hp(ids[1]) != before-1 {
			t.Fatal("missing or repeated strike", before, hp(ids[1]))
		}
		attacks++
	}
	// Confirm membership and independent contributions from both sources.
	check := func(id string, inside bool, before, loss int64) {
		t.Helper()
		if !mixed {
			loss = 0
		}
		if hp(id) != before-loss {
			t.Fatalf("%s expected loss %d got %d", id, loss, before-hp(id))
		}
		if !mixed {
			return
		}
		if len(sc.Areas) != 2 {
			t.Fatal("lost auras")
		}
		for _, a := range sc.Areas {
			if a.Aura.Contacts[id].Inside != inside {
				t.Fatal("wrong contact", id, inside)
			}
		}
	}
	population()
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	cpu := diagnosticCPU()
	started := time.Now()
	for round := range rounds {
		end := 200.
		if round%2 == 1 {
			end = 100
		}
		var initial [movers]int64
		for i, id := range ids[5 : 5+movers] {
			tok := sc.Tokens[id]
			initial[i] = hp(id)
			start := clock()
			if err := s.assignNPC(ss, sc, id, npcDestination{Point: geom.ScenePoint{X: end, Y: tok.Y}, Speed: 20}, nil, now); err != nil {
				t.Fatal(err)
			}
			record("order", start)
		}
		for tick := 1; tick <= 21; tick++ {
			now = now.Add(step)
			start := clock()
			if err := s.advanceNPCEvents(now); err != nil {
				t.Fatal(err)
			}
			s.flushNPCProjections(now)
			record("tick", start)
			drain()
			if tick == 10 {
				population()
			}
			for i, id := range ids[5 : 5+movers] {
				if math.Abs(math.Abs(sc.tokenAt(id, now).X-end)-float64(max(0, 20-tick))*5) > 1e-4 {
					t.Fatalf("round %d tick %d %s x=%v", round, tick, id, sc.tokenAt(id, now).X)
				}
				switch tick {
				case 10, 11:
					check(id, true, initial[i], 5)
					if mixed {
						if tick == 10 {
							entries += 2
							overlaps++
						} else {
							stays++
						}
					}
				case 21:
					check(id, false, initial[i], 10)
					moves++
					if mixed {
						exits += 2
					}
				}
			}
			if tick%5 == 0 {
				attack()
			}
		}
		if len(sc.NPCOrders) != 0 || len(s.npcEvents) != 0 {
			t.Fatal("route did not finish", len(sc.NPCOrders), len(s.npcEvents))
		}
	}
	now = time.Now()
	turn("start")
	for round := range rounds {
		for i, action := range []string{"watch", "counter"} {
			if sc.Initiative.Active != ids[i] {
				t.Fatal("wrong turn", sc.Initiative.Active)
			}
			if mixed {
				send(Command{Type: "prepareReaction", Preparation: &preparationCommand{TurnID: sc.Initiative.TurnID, Request: ActionExecutionRequest{CharacterID: ids[i], ActorTokenID: ids[i], ActionID: action}}})
			}
			turn("next")
		}
		population()
		id := ids[2]
		base := hp(id)
		direction := 1.
		if round%2 == 1 {
			direction = -1
		}
		offered = nil
		for i, x := range []float64{150, 150 + direction*5, 150 + direction*50} {
			send(movementCommand(sc, sc.Tokens[id], seq+1, x, 100))
			if mixed && i == 0 {
				if sc.Maneuver == nil || offered == nil || !offered.CanAnswer || offered.Step != "reaction" || sc.Maneuver.Wait.Reaction.TargetToken != id {
					t.Fatalf("missing movement offer %+v", offered)
				}
				send(Command{Type: "maneuverAnswer", ManeuverAnswer: &maneuverAnswer{ID: offered.ID, Version: offered.Version, Step: offered.Step, Choice: "accept"}})
				answers++
			}
			if sc.Maneuver != nil || math.Abs(sc.Tokens[id].X-x) > 1e-5 {
				t.Fatal("movement stalled", sc.Tokens[id].X, sc.Maneuver)
			}
			check(id, i != 2, base, []int64{12, 12, 17}[i])
			if mixed {
				switch i {
				case 0:
					entries += 2
					overlaps++
				case 1:
					stays++
				case 2:
					exits += 2
				}
			}
			moves++
		}
		attack()
		check(id, false, base, 28)

		if sc.Maneuver != nil || len(sc.Preparations) != 0 || len(ss.PendingActions) != 0 {
			t.Fatal("pending reaction")
		}
		turn("next")
	}
	turn("end")
	population()
	elapsed := time.Since(started)

	runtime.ReadMemStats(&after)
	if moves != (movers+3)*rounds || attacks != 5*rounds || len(p.out) > 0 || len(s.npcEvents) > 0 || len(ss.PendingActions) > 0 || sc.Maneuver != nil || ss.CombatSceneID != "" {
		t.Fatal("incomplete workload")
	}
	if mixed && (entries != 2*(movers+1)*rounds || exits != entries || 2*overlaps != entries || stays != overlaps || answers != rounds || counters != rounds) {
		t.Fatal("reaction or contact count", answers, counters, entries, exits)
	}
	if !measure {
		return
	}
	runtime.GC()
	var live runtime.MemStats
	runtime.ReadMemStats(&live)
	endCPU := diagnosticCPU()
	ops := 0
	for _, op := range []string{"order", "tick", "actionExecute", "initiativeUpdate", "combatMove", "prepareReaction", "maneuverAnswer"} {
		samples := times[op]
		n := len(samples)
		if n == 0 {
			continue
		}
		ops += n
		slices.Sort(samples)
		t.Logf("%s n=%d p50/p95/max_ms=%.4f/%.4f/%.4f", op, n, float64(samples[(n-1)/2])/1e6, float64(samples[(95*n-1)/100])/1e6, float64(samples[n-1])/1e6)
	}
	t.Logf("NPC500 v1 seed=%d 0.1m/unit straight 10m 24/500 @20u/s step=%v sim=%vs + %d rounds observer=1 sources=%d moves=%d enter/exit=%d/%d overlap/stay=%d/%d strikes=%d replies=%d counters=%d errors=0 out_peak=%d pending=0", seed, step, float64(rounds)*5.25, rounds, len(sc.Areas), moves, entries, exits, overlaps, stays, attacks, answers, counters, peak)
	t.Logf("ops=%d elapsed_ms=%.1f ops/s=%.2f go_cpu_ms=%.2f B/op=%d allocs/op=%d live_B=%d GC=%d", ops, elapsed.Seconds()*1e3, float64(ops)/elapsed.Seconds(), (endCPU-cpu)*1e3, (after.TotalAlloc-before.TotalAlloc)/uint64(ops), (after.Mallocs-before.Mallocs)/uint64(ops), live.HeapAlloc, after.NumGC-before.NumGC)
}

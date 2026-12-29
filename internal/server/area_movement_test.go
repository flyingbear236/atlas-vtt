package server

import (
	"math"
	"slices"
	"testing"
	"time"

	"planar/internal/board"
	defs "planar/internal/definition"
	geom "planar/internal/geometry"
	"planar/internal/maptools"
)

type centerGame struct {
	*testing.T
	diceCommandFixture
}

func newCenterGame(t *testing.T, x, y float64) *centerGame {
	f := newDiceCommandFixture(t)
	f.server.mu.Lock()
	t.Cleanup(f.server.mu.Unlock)
	r1Install(t, f, loadWorkingDND(t, f), "djinni", "radan")
	placeConditionToken(f, "token-a", "djinni", "gm", 50, 50)
	placeConditionToken(f, "victim", "radan", "alice", x, y)
	// Survive even the maximum tick so death saves cannot mask the release.
	f.session.CharacterInstances["radan"].Materialized.Stats["hits"] = defs.IntegerStatValue(50)
	setupConditionMap(f)
	dndStartCombat(t, f)
	r1Resource(f, "djinni", "act", 1)
	r1Resource(f, "radan", "hp", 50)
	g := &centerGame{t, f}
	g.act("gm", "djinni_whirlwind", 171, true)
	g.act("gm", "djinni_whirlwind", 150, false)
	if len(f.sceneA.Areas) != 1 || math.Abs(f.sceneA.Areas[0].RadiusMeters-6.096) > 1e-8 || f.sceneA.Areas[0].Aura.ParentID == "" || f.session.CharacterInstances["djinni"].ResourceCurrent["act"].Integer() != 0 {
		t.Fatal("creation", f.session.Receipts)
	}
	return g
}

func (g *centerGame) send(who string, c Command, reject bool) {
	g.Helper()
	s, ss, sc := g.server, g.session, g.sceneA
	c.Client = "point-" + c.Type
	key := who + ":" + c.Client
	c.Seq = ss.Receipts[key].Seq + 1
	c.SceneID, c.BattleContext = sc.ID, ss.combatContext()
	token := "token-a"
	if who == "alice" {
		token = "victim"
	}
	p := dndPeer(ss, sc, who, token)
	s.command(ss, p, c)
	s.command(ss, p, c)
	if got := ss.Receipts[key]; got.Seq != c.Seq || (got.Error != "") != reject {
		for len(p.out) > 0 {
			if msg, ok := (<-p.out).(map[string]any); ok && msg["type"] != "snapshot" {
				g.Log(msg["type"], msg["message"])
			}
		}
		g.Fatalf("%s (%v) reject=%t: %+v", c.Type, c.Action, reject, got)
	}
}
func (g *centerGame) act(who, id string, x float64, reject bool) {
	g.Helper()
	sc := g.sceneA
	r := &ActionExecutionRequest{ActionID: id, ActorTokenID: "token-a", CharacterID: "djinni"}
	if x != 0 {
		r.ModeID = "use"
		r.Point = &ActionMapPoint{FloorID: firstFloorID(sc), ScenePoint: geom.ScenePoint{X: x, Y: 50}}
	}
	if id == "whirlwind_move" {
		r.AreaID, r.AreaRevision, r.TurnID, r.TurnVersion = sc.Areas[0].ID, sc.Areas[0].GeometryRevision, sc.Initiative.TurnID, sc.Initiative.WindowVersion
	}
	g.send(who, dndActionCommand(g.session, sc, "point", 1, r), reject)
}
func (g *centerGame) next() {
	g.Helper()
	v := g.sceneA.Initiative
	g.send("gm", Command{Type: "initiativeUpdate", InitiativeCommand: &maptools.InitiativeCommand{Operation: "next", TokenID: v.Active, Round: v.Round, TurnID: v.TurnID}}, false)
}
func (g *centerGame) answer(who, choice string, die int) {
	g.Helper()
	m := g.sceneA.Maneuver
	if m == nil {
		g.Fatal("missing answer", choice, g.session.Receipts)
	}
	n := g.rng.next
	g.rng.values = []int{die}
	g.send(who, Command{Type: "maneuverAnswer", ManeuverAnswer: &maneuverAnswer{ID: m.ID, Version: m.Version, Step: m.step(), Choice: choice}}, false)
	if choice == "" {
		n++
	}
	if g.rng.next != n {
		g.Fatal("unexpected number of dice", g.rng.next, n)
	}
}
func (g *centerGame) walk(who, token string, x float64, reject bool) {
	g.Helper()
	c := movementCommand(g.sceneA, g.sceneA.Tokens[token], 1, x, 50)
	c.CombatMove.Turn = combatMovementTurn(g.sceneA)
	g.send(who, c, reject)
}
func (g *centerGame) held() bool {
	return g.session.incomingFollower(g.sceneA, g.sceneA.Tokens["victim"], func(id string) CharacterInstance { return g.session.CharacterInstances[id] }).ID != ""
}

func TestMovingAreaGame(t *testing.T) {
	for _, test := range []string{"success", "failure", "chord", "delete", "concentration", "two", "end", "source", "wall", "overlap", "exit", "early", "damage"} {
		t.Run(test, func(t *testing.T) {
			x, y := 175., 50.
			if test == "chord" {
				x, y = 160, 69
			}
			if test == "end" {
				x = 190
			}
			g := newCenterGame(t, x, y)
			sc := g.sceneA
			g.act("gm", "whirlwind_move", 170, true)
			g.next()
			g.act("gm", "whirlwind_move", 170, true)
			g.next()
			if test == "two" {
				placeConditionToken(g.diceCommandFixture, "other", "iska", "gm", 175, 52)
				setupConditionMap(g.diceCommandFixture)
			}
			g.act("alice", "whirlwind_move", 170, true)
			if test == "early" {
				g.walk("gm", "token-a", 52, false)
				g.act("gm", "whirlwind_move", 170, true)
				if sc.Areas[0].Center.X != 150 {
					t.Fatal("moved after opening")
				}
				return
			}
			if test == "overlap" {
				anchor := placeConditionToken(g.diceCommandFixture, "other", "iska", "gm", 192, 51)
				setupConditionMap(g.diceCommandFixture)
				batch := effectClockBatch{ss: g.session}
				if err := batch.createManualArea(sc, &manualAreaRequest{EffectID: "flumph_scent", FloorID: anchor.FloorID, AnchorTokenID: anchor.ID, RadiusMeters: 1.524, DurationMS: -1, Color: "#e2a36e", Visible: true, Aura: &auraRule{Trigger: "inside", Targets: "all"}}, anchor.FloorID, time.Now()); err != nil {
					t.Fatal(err)
				}
			}
			if test == "wall" {
				sc.ObstacleSettings.Collisions = true
				floor := sc.Floors[firstFloorID(sc)]
				block := true
				floor.Obstacles = &board.ObstacleGeometry{Nodes: map[string]geom.ScenePoint{"n": {X: 180, Y: 45}, "s": {X: 180, Y: 55}}, Segments: map[string]board.ObstacleSegment{"wall": {A: "n", B: "s", Kind: "wall", Overrides: board.ObstacleProperties{BlocksMovement: &block}}}}
				sc.Floors[floor.ID] = floor
				sc.rebuildRuntime()
			}
			g.act("gm", "whirlwind_move", 171, true)
			g.act("gm", "whirlwind_move", 170, false)
			if sc.Maneuver == nil || sc.Maneuver.Wait == nil || sc.Maneuver.Wait.Event.Target.ID != "victim" || math.Abs(sc.Areas[0].Center.X-(x-math.Sqrt(400-(y-50)*(y-50)))) > 1e-7 || sc.Tokens["token-a"].X != 50 {
				t.Fatal("missing or misplaced contact", sc.Areas[0].Center, sc.Maneuver)
			}
			if test == "failure" {
				state, err := g.server.campaignStore().Load()
				if err != nil {
					t.Fatal(err)
				}
				g.session = state.Sessions[g.session.ID]
				g.server.sessions[g.session.ID] = g.session
				rebuildCharacterReferences(g.session)
				sc = g.session.Scenes[sc.ID]
				g.sceneA = sc
				if err := validateManeuvers(g.session); err != nil {
					t.Fatal(err)
				}
				if _, ok := sc.Maneuver.actionStillValid(g.session, sc); !ok {
					t.Fatal("invalid wait after load")
				}
			}
			fail := test != "success" && test != "chord" && test != "end"
			die := 19
			if fail {
				die = 0
			}
			g.answer("alice", "", die)
			if g.held() != fail {
				t.Fatal("hold after save", g.session.CharacterInstances["radan"].TimedEffects)
			}
			if test != "end" {
				g.answer("gm", "continue", 0)
			}
			if test == "wall" {
				if sc.Maneuver != nil || sc.Areas[0].Center.X != 155 || sc.Tokens["victim"].X != 175 || !g.held() {
					t.Fatal("passenger crossed wall", sc.Areas[0], sc.Tokens["victim"], sc.Maneuver)
				}
				return
			}
			if test == "two" {
				if sc.Maneuver == nil || sc.Maneuver.Wait == nil || sc.Maneuver.Wait.Event.Target.ID != "other" || sc.Maneuver.Wait.Responder != "" {
					t.Fatal("GM NPC wait", sc.Maneuver)
				}
				g.answer("gm", "", 0)
				g.answer("gm", "continue", 0)
				if math.Abs(sc.Tokens["other"].X-(170+math.Sqrt(396))) > 1e-6 {
					t.Fatal("second passenger", sc.Tokens["other"])
				}
			}
			expected := x
			if fail {
				expected = 190
			}
			if sc.Maneuver != nil || sc.Areas[0].Center.X != 170 || math.Abs(sc.Tokens["victim"].X-expected) > 1e-6 || sc.Tokens["token-a"].X != 50 || sc.Areas[0].Aura.Contacts["radan"].Inside != (test != "chord") {
				t.Fatal("wrong endpoint", sc.Areas[0], sc.Tokens["victim"].X, sc.Maneuver)
			}
			if _, exists := sc.Tokens[""]; exists {
				t.Fatal("point registered as a token")
			}
			g.act("gm", "whirlwind_move", 160, true)
			switch test {
			case "success":
				g.next()
				g.next()
				a := sc.Areas[0]
				g.send("gm", Command{Type: "areaGeometrySet", AreaID: a.ID, AreaGeometry: &areaGeometryPatch{Revision: a.GeometryRevision, Center: geom.ScenePoint{X: 80, Y: 50}, RadiusMeters: a.RadiusMeters, AreaSpatial: a.AreaSpatial}}, false)
				g.act("gm", "whirlwind_move", 60, false)
				if sc.Maneuver != nil || sc.Areas[0].Center.X != 60 || sc.Areas[0].Aura.Contacts["djinni"].Inside {
					t.Fatal("creator affected by own area")
				}
			case "two":
				g.next()
				g.next()
				g.answer("alice", "", 0)
				if !g.held() || len(g.session.CharacterInstances["radan"].TimedEffects) != 1 {
					t.Fatal("failed escape duplicated the hold")
				}
				g.next()
				g.act("gm", "whirlwind_move", 160, false)
				if sc.Maneuver != nil || sc.Tokens["victim"].X != 180 || math.Abs(sc.Tokens["other"].X-(160+math.Sqrt(396))) > 1e-6 {
					t.Fatal("existing passengers moved incorrectly")
				}
				g.send("gm", Command{Type: "areaDelete", AreaID: sc.Areas[0].ID}, false)
				if g.held() || len(g.session.CharacterInstances["iska"].TimedEffects) != 0 {
					t.Fatal("not all passengers released")
				}
			case "damage":
				r1Resource(g.diceCommandFixture, "djinni", "hp", 1)
				b := effectClockBatch{ss: g.session, clockTime: time.Now()}
				if err := b.areaTickRecipients(sc, AreaEffect{ID: id(), EffectID: "swallowed"}, []string{"djinni"}); err != nil {
					t.Fatal(err)
				}
				if err := b.reconcileExpiry(); err != nil {
					t.Fatal(err)
				}
				if len(sc.Areas) != 0 || g.held() {
					t.Fatal("damage ended concentration but left the area or passenger")
				}
				b.rollback()
				if len(sc.Areas) != 1 || !g.held() {
					t.Fatal("rollback lost area or passenger")
				}
			case "overlap":
				if !slices.ContainsFunc(g.session.CharacterInstances["radan"].TimedEffects, func(e TimedEffect) bool { return e.EffectID == "flumph_scent" }) {
					t.Fatal("passenger missed a second aura")
				}
			case "exit":
				a := sc.Areas[0]
				g.send("gm", Command{Type: "areaGeometrySet", AreaID: a.ID, AreaGeometry: &areaGeometryPatch{Revision: a.GeometryRevision, Center: geom.ScenePoint{X: 140, Y: 50}, RadiusMeters: a.RadiusMeters, AreaSpatial: a.AreaSpatial}}, false)
				if g.held() || sc.Tokens["victim"].X != 190 || !sc.Areas[0].parentActive(g.session, sc) {
					t.Fatal("administrative exit did not release passenger")
				}
			case "failure":
				g.walk("gm", "token-a", 52, false)
				if sc.Areas[0].Center.X != 170 || sc.Tokens["victim"].X != 190 {
					t.Fatal("author dragged center")
				}
				before := g.session.CharacterInstances["radan"].ResourceCurrent["hp"].Integer()
				g.next()
				after := g.session.CharacterInstances["radan"].ResourceCurrent["hp"].Integer()
				if before-after < 6 || before-after > 36 {
					t.Fatal("thunder tick", before, after, g.session.CharacterInstances["radan"].TimedEffects)
				}
				g.walk("alice", "victim", 191, true)
				g.next()
				if sc.Maneuver == nil || sc.Maneuver.Phase != "turn_end" {
					t.Fatal("missing release")
				}
				g.answer("alice", "", 19)
				if g.held() {
					t.Fatal("still held after end save")
				}
			case "delete", "concentration", "source":
				switch test {
				case "delete":
					g.send("gm", Command{Type: "areaDelete", AreaID: sc.Areas[0].ID}, false)
				case "source":
					g.send("gm", Command{Type: "initiativeUpdate", InitiativeCommand: &maptools.InitiativeCommand{Operation: "remove", TokenID: "token-a"}}, false)
					h := g.session.battle
					g.send("gm", Command{Type: "delete", Token: Token{ID: "token-a"}, CombatBoundary: &combatRequest{Epoch: h.Epoch, Version: h.Version}}, false)
				default:
					g.act("gm", "focus.stop", 0, false)
				}
				if len(sc.Areas) != 0 || g.held() || len(g.session.CharacterInstances["radan"].TimedEffects) != 0 {
					t.Fatal("orphaned passenger", sc.Areas, g.session.CharacterInstances["radan"].TimedEffects)
				}
			case "chord":
				g.next()
				g.next()
				g.act("gm", "whirlwind_move", 150, false)
				if sc.Maneuver == nil || sc.Areas[0].Center.X < 166 {
					t.Fatal("reverse missed contact")
				}
				g.answer("alice", "", 19)
				g.answer("gm", "continue", 0)
				if sc.Areas[0].Center.X != 150 || sc.Areas[0].Aura.Contacts["radan"].Inside {
					t.Fatal("reverse passage")
				}
			}
		})
	}
}

func TestMovingAreaEntryLimit(t *testing.T) {
	g := newCenterGame(t, 175, 50)
	g.next()
	g.walk("alice", "victim", 169, false)
	if g.sceneA.Tokens["victim"].X != 170 || g.sceneA.Maneuver == nil {
		t.Fatal("entry")
	}
	g.answer("alice", "", 19)
	g.answer("alice", "continue", 0)
	g.walk("alice", "victim", 173, false)
	g.walk("alice", "victim", 169, false)
	if g.sceneA.Maneuver != nil || g.rng.next != 1 || !g.sceneA.Areas[0].Aura.Contacts["radan"].Inside {
		t.Fatal("limit")
	}
	g.walk("alice", "victim", 173, false)
	g.next()
	if _, kept := g.sceneA.Areas[0].Aura.Contacts["radan"]; kept {
		t.Fatal("stale interval")
	}
	g.next()
	g.walk("alice", "victim", 169, false)
	g.answer("alice", "", 0)
	if g.sceneA.Maneuver != nil || !g.held() || g.sceneA.Tokens["victim"].X != 170 {
		t.Fatal("walk continued after capture")
	}
	g.next()
	g.answer("alice", "", 19)
	if g.held() {
		t.Fatal("entry limited release")
	}
}

func TestMovingAreaCloud(t *testing.T) {
	const extra = `
[preset.wind]
name="Ветер"
kind="monster"
actions=["action.cloud","action.drift","action.jump_cloud"]
[effect.acid_cloud]
application=["area"]
kind="periodic"
apply={path="target.stat.hp.current",formula="1"}
impact={action="action.impact",amount="amount",args={kind="кислотный",critical=false}}
[action.cloud]
target="select(point)"
area={shape="circle",radius={formula="5",unit="ft"},duration=60,effect="effect.acid_cloud",aura={trigger="enter",targets="all",combat="auto",outside="off"}}
[action.drift]
target="select(point)"
movement={kind="walk",area="action.cloud",distance_m=6.096}
[action.jump_cloud]
target="select(point)"
movement={kind="place",area="action.cloud",distance_m=6.096}
`
	f := newDiceCommandFixture(t)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	r1Install(t, f, loadWorkingDND(t, f, func(src string) string { return src + extra }), "wind", "radan")
	placeConditionToken(f, "token-a", "wind", "bob", 50, 50)
	placeConditionToken(f, "victim", "radan", "alice", 80, 50)
	setupConditionMap(f)
	dndStartCombat(t, f)
	r1Resource(f, "radan", "hp", 12)
	g := &centerGame{t, f}
	sc := f.sceneA
	do := func(id string, x float64, stale bool) {
		t.Helper()
		req := &ActionExecutionRequest{ActionID: id, ActorTokenID: "token-a", CharacterID: "wind", Point: &ActionMapPoint{FloorID: firstFloorID(sc), ScenePoint: geom.ScenePoint{X: x, Y: 50}}}
		if id != "cloud" {
			req.AreaID, req.AreaRevision = sc.Areas[0].ID, sc.Areas[0].GeometryRevision
		}
		if stale {
			req.AreaRevision--
		}
		g.send("bob", dndActionCommand(f.session, sc, "cloud", 1, req), stale)
	}
	check := func(x float64, hp int64) {
		t.Helper()
		if sc.Maneuver != nil || len(sc.Areas) != 1 || sc.Areas[0].Center.X != x || sc.Tokens["victim"].X != 80 || g.held() || f.session.CharacterInstances["radan"].ResourceCurrent["hp"].Integer() != hp {
			t.Fatal("wrong cloud contact", sc.Areas, f.session.CharacterInstances["radan"].ResourceCurrent, sc.Maneuver)
		}
	}
	do("cloud", 70, false)
	check(70, 12)
	for who, want := range map[string]string{"bob": "token-a", "alice": ""} {
		p := dndPeer(f.session, sc, who, want)
		floor := firstFloorID(sc)
		areas := areasForPeer(f.session, sc, true, floor, nil, visionForPeer(f.session, sc, p, floor), p)
		if len(areas) != 1 || areas[0].Controller != want {
			t.Fatal("controller projection", who, areas)
		}
	}
	do("drift", 90, false)
	check(90, 11)
	do("drift", 70, true)
	check(90, 11)
	do("drift", 70, false)
	check(70, 10)
	do("jump_cloud", 90, false)
	check(90, 10)
	a := sc.Areas[0]
	g.send("gm", Command{Type: "areaGeometrySet", AreaID: a.ID, AreaGeometry: &areaGeometryPatch{Revision: a.GeometryRevision, Center: geom.ScenePoint{X: 70, Y: 50}, RadiusMeters: a.RadiusMeters, AreaSpatial: a.AreaSpatial}}, false)
	check(70, 10)
	do("jump_cloud", 80, false)
	check(80, 9)
	g.send("gm", Command{Type: "initiativeUpdate", InitiativeCommand: &maptools.InitiativeCommand{Operation: "end"}}, false)
	do("drift", 70, false)
	do("drift", 90, false)
	check(90, 9) // outside=off keeps the geometry movable without consequences.
	do("cloud", 90, false)
	if len(sc.Areas) != 2 || sc.Areas[0].Center != sc.Areas[1].Center {
		t.Fatal("expected overlapping clouds", sc.Areas)
	}
	second := sc.Areas[1]
	g.execute("bob", &ActionExecutionRequest{ActionID: "drift", ActorTokenID: "token-a", CharacterID: "wind",
		AreaID: second.ID, AreaRevision: second.GeometryRevision, Point: &ActionMapPoint{FloorID: firstFloorID(sc), ScenePoint: geom.ScenePoint{X: 80, Y: 50}}}, false)
	if sc.Areas[0].Center.X != 90 || sc.Areas[1].Center.X != 80 {
		t.Fatal("moved wrong cloud", sc.Areas)
	}
}

func TestMovingAreaSimultaneous(t *testing.T) {
	for _, dice := range [][2]int{{0, 19}, {19, 0}, {0, 0}} {
		g := newCenterGame(t, 175, 48)
		g.next()
		g.next()
		placeConditionToken(g.diceCommandFixture, "other", "iska", "bob", 175, 52)
		setupConditionMap(g.diceCommandFixture)
		g.server.dirty = true
		if err := g.server.saveLocked(); err != nil {
			t.Fatal(err)
		}
		g.act("gm", "whirlwind_move", 170, false)
		first := g.sceneA.Maneuver.Wait.Event.Target.ID
		if first != "other" {
			t.Fatal("unstable order", first)
		}
		for i, die := range dice {
			m := g.sceneA.Maneuver
			if m == nil || m.Wait == nil || i == 1 && m.Wait.Event.Target.ID == first || math.Abs(g.sceneA.Areas[0].Center.X-(175-math.Sqrt(396))) > 1e-7 {
				t.Fatal(first, i, m, g.sceneA.Areas[0].Center)
			}
			who := map[string]string{"victim": "alice", "other": "bob"}[m.Wait.Event.Target.ID]
			g.answer(who, "", die)
			if i == 0 {
				g.reload()
			}
			if m := g.sceneA.Maneuver; m != nil && m.Choice {
				if i == 0 {
					t.Fatal("continuation before second contact")
				}
				g.answer("gm", "continue", 0)
			}
		}
		if g.sceneA.Maneuver != nil || g.rng.next != 2 || g.sceneA.Areas[0].Center.X != 170 {
			t.Fatal("extra wait", g.sceneA.Maneuver, g.rng.next)
		}
		for id, y := range map[string]float64{"victim": 48, "other": 52} {
			i := 1
			if id == first {
				i = 0
			}
			x := 175.
			if dice[i] == 0 {
				x = 170 + math.Sqrt(396)
			}
			if tok := g.sceneA.Tokens[id]; math.Abs(tok.X-x) > 1e-7 || tok.Y != y {
				t.Fatal(id, tok.X, tok.Y, x, y)
			}
		}
	}
}

func TestMovingAreaConcentrationDuration(t *testing.T) {
	g := newCenterGame(t, 175, 50)
	g.next()
	g.next()
	g.act("gm", "whirlwind_move", 170, false)
	g.answer("alice", "", 0)
	g.answer("gm", "continue", 0)
	c := g.session.CharacterInstances["radan"]
	c.Materialized.Stats["hits"] = defs.IntegerStatValue(500)
	g.session.CharacterInstances[c.ID] = c
	r1Resource(g.diceCommandFixture, c.ID, "hp", 500)
	before := g.sceneA.Initiative.ElapsedMS
	for i := 0; i < 11; i++ {
		g.next()
		g.next()
		g.answer("alice", "", 0)
		g.next()
	}
	if g.sceneA.Initiative.ElapsedMS-before <= 60000 || !g.held() || len(g.sceneA.Areas) != 1 || !g.has("djinni", "ward_focus") {
		t.Fatal(g.sceneA.Initiative.ElapsedMS, g.sceneA.Areas)
	}
	g.act("gm", "djinni_whirlwind", 100, false)
	if len(g.sceneA.Areas) != 1 || g.held() || g.sceneA.Areas[0].Center.X != 100 {
		t.Fatal("replacement", g.sceneA.Areas)
	}
}

func TestMovingAreaStrength(t *testing.T) {
	for _, tc := range []struct {
		edge  int64
		dice  []int
		total int64
	}{{0, []int{15}, 16}, {0, []int{16}, 17}, {1, []int{15, 16}, 17}, {-1, []int{16, 15}, 16}} {
		g := newCenterGame(t, 175, 50)
		g.next()
		g.next()
		stats := g.session.CharacterInstances["radan"].Materialized.Stats
		stats["str"], stats["trained_str"], stats["edge"] = defs.IntegerStatValue(10), defs.IntegerStatValue(0), defs.IntegerStatValue(tc.edge)
		g.act("gm", "whirlwind_move", 170, false)
		m := g.sceneA.Maneuver
		g.rng.values = tc.dice
		g.send("alice", Command{Type: "maneuverAnswer", ManeuverAnswer: &maneuverAnswer{ID: m.ID, Version: m.Version, Step: m.step()}}, false)
		last := g.session.ActionHistory[len(g.session.ActionHistory)-1]
		if g.held() != (tc.total < 17) || last.Roll == nil || int64(last.Roll.Total) != tc.total || g.rng.next != len(tc.dice) || g.session.CharacterInstances["radan"].Materialized.Stats["edge"].Integer() != 0 {
			t.Fatal(tc, last.Roll, g.rng.next, g.held())
		}
	}
}

func TestMovingAreaHeldChecks(t *testing.T) {
	g := newCenterGame(t, 175, 50)
	g.next()
	g.next()
	ss, sc := g.session, g.sceneA
	stale := g.request("whirlwind_move")
	stale.AreaID, stale.AreaRevision = sc.Areas[0].ID, sc.Areas[0].GeometryRevision+1
	stale.Point = &ActionMapPoint{FloorID: firstFloorID(sc), ScenePoint: geom.ScenePoint{X: 170, Y: 50}}
	g.execute("gm", stale, true)
	g.act("gm", "whirlwind_move", 170, false)
	g.answer("alice", "", 0)
	hidden := sc.Tokens["victim"]
	hidden.Hidden = true
	sc.Tokens["victim"] = hidden
	if len(sc.Maneuver.visiblePassengers(ss, sc, dndPeer(ss, sc, "bob", "token-a"), nil, false)) != 0 {
		t.Fatal("hidden passenger")
	}
	hidden.Hidden = false
	sc.Tokens["victim"] = hidden
	g.answer("gm", "continue", 0)
	for _, tc := range []struct{ from, to, flag string }{{"token-a", "victim", "adv"}, {"victim", "token-a", "dis"}} {
		req := ActionExecutionRequest{ActionID: "attack_position", ActorTokenID: tc.from, CharacterID: sc.Tokens[tc.from].CharacterInstanceID, TargetTokenID: tc.to, Target: &ActionInstanceRef{CharacterID: sc.Tokens[tc.to].CharacterInstanceID}}
		ctx := &actionCallContext{child: true, limits: &actionCompoundState{}, params: map[string]actionStepValue{"distance": {Type: exprText, Text: "melee"}}}
		out, err := executeActionFrame(ss, sc.ID, ss.Members["gm"], req, g.rng, nil, nil, ctx)
		if err != nil || out.outputs[tc.flag].Text != "true" {
			t.Fatal(tc, err, out.outputs)
		}
	}
	g.next()
	g.rng.values = []int{2, 18}
	before := g.rng.next
	g.execute("alice", g.request("saves.save_dex"), false)
	if g.rng.next != before+2 {
		t.Fatal("no disadvantage")
	}
}

package server

import (
	"encoding/json"
	"math"
	"os"
	"strings"
	"testing"
	"time"

	defs "planar/internal/definition"
	"planar/internal/maptools"
)

func maneuverFixture(t *testing.T, block bool) (*Session, *Scene, *Member) {
	t.Helper()
	ss, sc, member := movementFixture(t)
	data, err := os.ReadFile("examples/definitions/ruleset-v05-movement.toml")
	if err != nil {
		t.Fatal(err)
	}
	// The check changes a saved resource so an ordinary state rule can stop
	// the mover immediately. No initiative-specific state evaluator is needed.
	rs, err := ParseRulesetTOML(append(data, []byte(`
[action.aura_check]
name = "Проверка"
target = "self"
call_only = true
roll = "1d20"
apply = { path = "target.stat.movement.current", formula = "value - 1" }
`)...))
	if err != nil {
		t.Fatal(err)
	}
	ss.Ruleset = rs
	source := sc.Tokens["a"]
	source.ID, source.X, source.OwnerIDs, source.CharacterInstanceID = "source", 50, nil, "other"
	sc.Tokens[source.ID] = source
	sc.rebuildRuntime()
	ss.CharacterInstances["other"] = NewCharacterInstance("other", nil)
	rebuildCharacterReferences(ss)
	aura := auraRule{Trigger: "enter", Combat: "manual", Action: "aura_check"}
	sc.Areas = []AreaEffect{{ID: "aura", FloorID: source.FloorID, Center: auraPoint(source), RadiusMeters: 1, RemainingMS: -1, Source: ActionInstanceRef{CharacterID: "other"}, Color: "#e2a36e", Visible: true, Aura: &auraBinding{auraRule: aura, TokenID: "source", CharacterID: "other"}, anchor: time.Now()}}
	if block {
		ss.CombatSettings = maptools.CombatSettings{Revision: 1, TokenStates: []maptools.TokenStateRule{{
			ID: "stop", StatID: "movement", Operator: "<=", Value: tokenStateTestValue(defs.IntegerStatValue(5143)), Label: "Стоп", Color: "#ffff00", Block: true,
		}}}
	}
	ss.MovementPolicy.SingleSegment = true
	return ss, sc, member
}

func TestManeuverPauseAnswerAndReliableReplay(t *testing.T) {
	for _, block := range []bool{false, true} {
		ss, sc, member := maneuverFixture(t, block)
		movementTurn(t, ss, sc, "start")
		s := testServer(t, t.TempDir())
		rng := &deterministicDiceRNG{values: []int{8}, failAt: -1}
		s.rollService = NewRollService(rng)
		s.sessions[ss.ID] = ss
		token := sc.Tokens["a"]
		p := &peer{member: member, session: ss.ID, sceneID: sc.ID, activeTokenID: token.ID, floorID: token.FloorID, out: make(chan any, 64)}
		cmd := movementCommand(sc, token, 1, 80, 0)
		s.command(ss, p, cmd)
		if sc.Maneuver == nil || sc.Tokens["a"].X != 40 || rng.next != 0 || sc.Maneuver.Paid != 4000 {
			t.Fatalf("first prefix: x=%v, pending=%+v, rolls=%d", sc.Tokens["a"].X, sc.Maneuver, rng.next)
		}
		s.command(ss, p, cmd)
		if len(sc.Initiative.MovementUsed) != 1 || sc.Maneuver.Paid != 4000 {
			t.Fatal("replayed move charged again")
		}
		oldTurn := sc.Initiative.TurnID
		s.command(ss, p, Command{Type: "initiativeUpdate", Client: "turn", Seq: 1, SceneID: sc.ID, InitiativeCommand: &maptools.InitiativeCommand{Operation: "next", TokenID: "a", Round: sc.Initiative.Round, TurnID: oldTurn}})
		if sc.Initiative.TurnID != oldTurn {
			t.Fatal("turn advanced before mandatory roll")
		}
		wire, err := json.Marshal(sc.Maneuver)
		if err != nil {
			t.Fatal(err)
		}
		var loaded combatManeuver
		if err = json.Unmarshal(wire, &loaded); err != nil {
			t.Fatal(err)
		}
		sc.Maneuver = &loaded
		answer := Command{Type: "maneuverAnswer", Client: "movement", Seq: 2, SceneID: sc.ID, ManeuverAnswer: &maneuverAnswer{ID: loaded.ID, Version: loaded.Version, Step: "roll"}}
		foreign := &peer{member: &Member{ID: "foreign"}, sceneID: sc.ID, floorID: token.FloorID}
		b := effectClockBatch{ss: ss}
		if _, err := b.answerManeuver(sc, foreign, answer, rng); err == nil {
			t.Fatal("wrong respondent accepted")
		}
		s.command(ss, p, answer)
		s.command(ss, p, answer)
		answer.Seq++
		s.command(ss, p, answer)
		x, remaining := 80.0, int64(1143)
		if block {
			x, remaining = 40, 5143
		}
		if got := ss.CharacterInstances["runner"].ResourceCurrent["movement"].Integer(); got != remaining || sc.Tokens["a"].X != x || sc.Maneuver != nil || rng.next != 1 {
			t.Fatalf("block=%v x=%v remaining=%v rolls=%v paused=%v, receipt=%+v", block, sc.Tokens["a"].X, got, rng.next, sc.Maneuver != nil, ss.Receipts[member.ID+":movement"])
		}
	}
}

func TestManeuverRoundsTotalPriceOnce(t *testing.T) {
	ss, sc, _ := movementFixture(t)
	movementTurn(t, ss, sc, "start")
	old := sc.Tokens["a"]
	to := old
	to.X = 1.003
	b := effectClockBatch{ss: ss, maneuver: &combatManeuver{Path: auraPath{old, to}, Resource: "movement", RawCost: "0"}}
	for _, f := range []float64{.12, .33, .79, 1} {
		from := b.maneuver.Path.at(b.maneuver.Fraction)
		if got, err := b.payManeuver(sc, from, f); err != nil || got != f {
			t.Fatalf("paid fraction %v, %v", got, err)
		}
	}
	want, _ := movementCost(sc.MapTools.Calibration, auraPoint(old), auraPoint(to))
	if b.maneuver.Paid != want {
		t.Fatalf("split price %d, want %d", b.maneuver.Paid, want)
	}
}

func TestRealtimeAuraStartsCombatAtContact(t *testing.T) {
	ss, sc, member := maneuverFixture(t, false)
	sc.Areas[0].Aura.Outside = "start_combat"
	s := testServer(t, t.TempDir())
	rng := &deterministicDiceRNG{values: []int{8}, failAt: -1}
	s.rollService = NewRollService(rng)
	s.sessions[ss.ID] = ss
	old := sc.Tokens["a"]
	p := &peer{member: member, session: ss.ID, sceneID: sc.ID, activeTokenID: old.ID, floorID: old.FloorID, out: make(chan any, 64)}
	revision := old.TransitionRevision
	final := Command{Type: "final", Client: "path", Seq: 1, SceneID: sc.ID, ExpectedTransitionRevision: &revision,
		Token: Token{ID: old.ID, FloorID: old.FloorID, X: 80}}
	s.command(ss, p, final)
	waiting := sc.Maneuver
	if ss.CombatSceneID != sc.ID || sc.Tokens["a"].X != 40 || waiting == nil || waiting.Phase != "contact" || rng.next != 0 {
		t.Fatalf("combat=%q, x=%v, waiting=%+v, rolls=%v", ss.CombatSceneID, sc.Tokens["a"].X, waiting, rng.next)
	}
	s.command(ss, p, final)
	final.Seq = 2
	s.command(ss, p, final)
	if sc.Maneuver != waiting || sc.Tokens["a"].X != 40 {
		t.Fatal("late sample continued through a contact")
	}
	s.command(ss, p, Command{Type: "maneuverAnswer", Client: "path", Seq: 3, SceneID: sc.ID, ManeuverAnswer: &maneuverAnswer{
		ID: waiting.ID, Version: waiting.Version, Step: "roll",
	}})
	if sc.Maneuver != nil || sc.Tokens["a"].X != 40 || rng.next != 1 {
		t.Fatal("initial contact did not resolve exactly once")
	}
	movementTurn(t, ss, sc, "end")
	final.Seq = 4
	s.command(ss, p, final)
	if sc.Tokens["a"].X != 40 || ss.Receipts[member.ID+":path"].Error == "" {
		t.Fatal("a pre-combat final survived the combat transition")
	}
}

func TestManeuverRepricesAfterCrossingAnAura(t *testing.T) {
	ss, sc, member := maneuverFixture(t, false)
	data, err := os.ReadFile("examples/definitions/ruleset-v05-movement.toml")
	if err != nil {
		t.Fatal(err)
	}
	data = []byte(strings.Replace(string(data), "movement = true", "movement = true\ncost_multiplier = 1", 1))
	rs, err := ParseRulesetTOML(append(data, []byte(`
[effect.aura_slow]
name = "Замедление"
application = ["area"]
kind = "modifier"
target = "stat.movement.cost_multiplier"
formula = "target * 2"
`)...))
	if err != nil {
		t.Fatal(err)
	}
	ss.Ruleset = rs
	sc.Areas[0].EffectID = "aura_slow"
	sc.Areas[0].Aura.Action = ""
	sc.Areas[0].Aura.Combat = "auto"
	sc.Areas[0].Aura.GrantSeconds = 6
	movementTurn(t, ss, sc, "start")
	old := sc.Tokens["a"]
	p := &peer{member: member, session: ss.ID, sceneID: sc.ID, activeTokenID: old.ID, floorID: old.FloorID}
	cmd := movementCommand(sc, old, 1, 80, 0)
	path := maneuverPath(old, cmd)
	b := effectClockBatch{ss: ss, clockTime: time.Unix(1000, 0)}
	next, err := b.beginManeuver(sc, p, cmd, path, ss.auraEvents(sc, &path, "move"))
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(next.X-65.72) > 1e-8 || b.maneuver.Paid != 9144 || b.maneuver.Wait != nil {
		t.Fatalf("slowed prefix: x=%v paid=%v wait=%v", next.X, b.maneuver.Paid, b.maneuver.Wait != nil)
	}
}

func TestAuraTurnEndPausesBeforeChangingTurn(t *testing.T) {
	ss, sc, member := maneuverFixture(t, false)
	source := sc.Tokens["source"]
	source.X = 5
	sc.Tokens[source.ID] = source
	sc.rebuildRuntime()
	sc.Areas[0].Aura.Trigger = "turn_end"
	sc.Areas[0].Aura.Limit = "round"
	now := time.Unix(1000, 0)
	b := effectClockBatch{ss: ss, clockTime: now}
	first, err := b.initiativeWithAuras(sc, &maptools.InitiativeCommand{Operation: "start"}, now)
	if err != nil {
		t.Fatal(err)
	}
	sc.Initiative = first
	nextCmd := &maptools.InitiativeCommand{Operation: "next"}
	b = effectClockBatch{ss: ss, clockTime: now}
	held, err := b.initiativeWithAuras(sc, nextCmd, now)
	if err != nil || held.TurnID != first.TurnID || sc.Maneuver == nil {
		t.Fatalf("turn did not wait: %v, %v", held.TurnID, err)
	}
	saved := sc.Maneuver
	rng := &deterministicDiceRNG{values: []int{8}, failAt: -1}
	p := &peer{member: member, session: ss.ID, sceneID: sc.ID}
	b = effectClockBatch{ss: ss, clockTime: now}
	if _, err := b.answerManeuver(sc, p, Command{Seq: 1, ManeuverAnswer: &maneuverAnswer{ID: saved.ID, Version: saved.Version, Step: "roll"}}, rng); err != nil {
		t.Fatal(err)
	}
	if b.maneuver.Wait != nil || rng.next != 1 {
		t.Fatal("turn-end check repeated")
	}
	sc.Maneuver = nil
	b = effectClockBatch{ss: ss, clockTime: now}
	next, err := b.initiativeWithAuras(sc, nextCmd, now)
	if err != nil || next.TurnID == first.TurnID || sc.Maneuver != nil || rng.next != 1 {
		t.Fatalf("turn did not advance after response: %v, %v", next.TurnID, err)
	}
}

func TestPreparedTurnEndsAutomaticallyAfterRequiredCheck(t *testing.T) {
	ss, scene, member := maneuverFixture(t, false)
	source := scene.Tokens["source"]
	source.X = 5
	scene.Tokens[source.ID] = source
	scene.Areas[0].Aura.Trigger = "turn_end"
	scene.Initiative.Entries = append(scene.Initiative.Entries, maptools.InitiativeEntry{TokenID: source.ID, Score: 1})
	scene.rebuildRuntime()
	now := time.Now()
	batch := &effectClockBatch{ss: ss, clockTime: now}
	first, err := batch.initiativeWithAuras(scene, &maptools.InitiativeCommand{Operation: "start"}, now)
	if err != nil {
		t.Fatal(err)
	}
	scene.Initiative = first
	if err := batch.endPreparedTurn(scene); err != nil {
		t.Fatal(err)
	}
	saved := scene.Maneuver
	if scene.Initiative.TurnID != first.TurnID || saved == nil || !saved.EndTurnAfterChecks {
		t.Fatal("a mandatory end-of-turn check must delay initiative")
	}
	s := testServer(t, t.TempDir())
	s.sessions[ss.ID] = ss
	rng := &deterministicDiceRNG{values: []int{8}, failAt: -1}
	s.rollService = NewRollService(rng)
	p := &peer{member: member, session: ss.ID, sceneID: scene.ID, floorID: source.FloorID, activeTokenID: first.Active, out: make(chan any, 64)}
	command := Command{Type: "maneuverAnswer", SceneID: scene.ID, Client: "end-turn", Seq: 1,
		ManeuverAnswer: &maneuverAnswer{ID: saved.ID, Version: saved.Version, Step: "roll"}}
	s.command(ss, p, command)
	advanced := scene.Initiative.TurnID
	s.command(ss, p, command)
	if scene.Initiative.Active != source.ID || advanced == first.TurnID || scene.Initiative.TurnID != advanced ||
		scene.Maneuver != nil || rng.next != 1 {
		t.Fatal("answering the check should advance initiative exactly once")
	}
}

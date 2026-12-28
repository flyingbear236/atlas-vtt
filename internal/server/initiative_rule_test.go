package server

import (
	"os"
	"slices"
	"strings"
	"testing"

	"planar/internal/maptools"
)

const cycleExample = "testdata/initiative/cycles.toml"

func installCycle(t *testing.T, f diceCommandFixture, source string) EffectiveRegistry {
	t.Helper()
	reg := r1Install(t, f, r1Import(t, source), "leader", "guard")
	for i, name := range []string{"leader", "guard", "scout"} {
		token := placeConditionToken(f, []string{"token-a", "victim", "third"}[i], name, []string{"alice", "bob", ""}[i], float64(300+80*i), 200)
		if i == 2 {
			token.OwnerIDs = nil
		}
		token.Size = 50
		f.sceneA.Tokens[token.ID] = token
		f.sceneA.Initiative.Entries = append(f.sceneA.Initiative.Entries, maptools.InitiativeEntry{TokenID: token.ID})
	}
	setupConditionMap(f)
	f.session.rebuildBoundaryRefills()
	f.rng.values = []int{18, 13, 7, 0, 16, 11}
	return reg
}

func cycleCommand(t *testing.T, f diceCommandFixture, who string, cmd maptools.InitiativeCommand, reject bool) Command {
	t.Helper()
	sc, ss := f.sceneA, f.session
	if cmd.Operation == "next" {
		cmd.TokenID, cmd.Round, cmd.TurnID = sc.Initiative.Active, sc.Initiative.Round, sc.Initiative.TurnID
	}
	key := who + ":order"
	c := Command{Type: "initiativeUpdate", SceneID: sc.ID, Client: "order", Seq: ss.Receipts[key].Seq + 1, BattleContext: ss.combatContext(), InitiativeCommand: &cmd}
	p := dndPeer(ss, sc, who, cmd.TokenID)
	f.server.command(ss, p, c)
	if got := ss.Receipts[key]; got.Seq != c.Seq || (got.Error != "") != reject {
		t.Fatalf("%s %s: %d / %d %q", who, cmd.Operation, got.Seq, c.Seq, got.Error)
	}
	return c
}

func cycleRoll(t *testing.T, f diceCommandFixture, who, token string) Command {
	t.Helper()
	ss, sc := f.session, f.sceneA
	p := dndPeer(ss, sc, who, token)
	views := turnActionViews(ss, sc, p)
	if len(views) != 1 || !views[0].CanContinue || views[0].ActorTokenID != token || !views[0].BlocksTurn {
		t.Fatalf("missing roll for %s: %+v %+v", who, views, sc.Initiative)
	}
	cmd := dndActionCommand(ss, sc, "roll-order", ss.Receipts[who+":roll-order"].Seq+1, nil)
	cmd.ActionStep = &actionStepRequest{ExecutionID: views[0].ID, StepID: views[0].StepID, Version: 1}
	before := f.rng.next
	f.server.command(ss, p, cmd)
	f.server.command(ss, p, cmd)
	if got := ss.Receipts[who+":roll-order"]; got.Error != "" || got.Seq != cmd.Seq || f.rng.next != before+1 {
		t.Fatalf("roll: %s %d -> %d %q", who, before, f.rng.next, got.Error)
	}
	return cmd
}

func TestInitiativeCycles(t *testing.T) {
	f := newDiceCommandFixture(t)
	s, ss, sc := f.server, f.session, f.sceneA
	s.mu.Lock()
	defer s.mu.Unlock()
	source := strings.Replace(r1Read(t, cycleExample), "actions = [", `actions = ["action.mark", `, 1)
	source = strings.Replace(source, `name = "Вера"`+"\nactions = [", `name = "Вера"
actions = ["action.ready", `, 1)
	reg := installCycle(t, f, source+`
[stat.mark]
default = false
[effect.mark]
name = "До конца раунда"
application = ["action"]
target = "stat.mark"
formula = "true"
[action.mark]
name = "Отметить"
grant = {effect="effect.mark", expires={at="round_end"}}
[action.ready]
name = "Подготовить ответ"
target = "select(character)"
roll = "1d20"
reaction = {trigger="enter", radius=1, angle=360, only=true}
`)
	resource := func(who, stat string, want int64) {
		t.Helper()
		if got := mustEffectiveCharacter(t, ss.CharacterInstances[who], nil, reg).Resources[stat].Current.Integer(); got != want {
			t.Fatalf("%s %s = %d, want %d", who, stat, got, want)
		}
	}
	next := func() {
		t.Helper()
		c := cycleCommand(t, f, "gm", maptools.InitiativeCommand{Operation: "next"}, false)
		s.command(ss, dndPeer(ss, sc, "gm", "token-a"), c)
	}
	cycleCommand(t, f, "gm", maptools.InitiativeCommand{Operation: "start"}, false)
	cycleCommand(t, f, "gm", maptools.InitiativeCommand{Operation: "next"}, true)
	if !sc.Initiative.Rolling || sc.Initiative.TurnID != "" || sc.Initiative.Active != "" {
		t.Fatal(sc.Initiative)
	}
	cycleRoll(t, f, "alice", "token-a")
	cycleRoll(t, f, "bob", "victim")
	cycleRoll(t, f, "gm", "third")
	cycleCommand(t, f, "alice", maptools.InitiativeCommand{Operation: "next"}, true)
	next()
	turns := map[string]bool{}
	for i, want := range []string{"token-a", "victim", "third", "token-a", "victim", "token-a"} {
		v := sc.Initiative
		round := []int{1, 1, 1, 2, 2, 3}[i]
		if v.Active != want || v.Round != round || v.TurnID == "" || turns[v.TurnID] || v.Rolling {
			t.Fatalf("turn %d: %+v", i, v)
		}
		turns[v.TurnID] = true
		for j, initial := range []float64{23, 14, 8} {
			if v.Entries[j].Score != initial-float64(10*(round-1)) {
				t.Fatal(v)
			}
		}
		cid := sc.Tokens[want].CharacterInstanceID
		resource(cid, "actions", 3)
		resource(cid, "reaction", 1)
		stage81Grant(t, f, sc, want, "act", "act", uint64(i+1))
		resource(cid, "actions", 2)
		if i == 0 {
			stage81Grant(t, f, sc, want, "talent", "talent", 1)
		}
		if i == 2 {
			prepare := Command{Type: "prepareReaction", SceneID: sc.ID, Client: "prep", Seq: 1, BattleContext: ss.combatContext(), Preparation: &preparationCommand{TurnID: v.TurnID, Request: ActionExecutionRequest{CharacterID: "scout", ActorTokenID: want, ActionID: "ready"}}}
			s.command(ss, dndPeer(ss, sc, "gm", want), prepare)
			if len(sc.Preparations) != 1 || sc.Initiative.TurnID != v.TurnID || !slices.Equal(sc.Initiative.Entries, v.Entries) {
				t.Fatal("preparation", ss.Receipts["gm:prep"].Error)
			}
		}
		if i == 3 {
			stage81Grant(t, f, sc, "third", "respond", "react", 1)
			stage81Grant(t, f, sc, want, "mark", "mark", 1)
		}
		if i >= 3 {
			resource("scout", "reaction", 0)
			if len(sc.Preparations) != 1 || (len(ss.CharacterInstances["leader"].TimedEffects) == 1) != (i < 5) {
				t.Fatal("personal vs global expiry", i)
			}
		}
		resource("leader", "talent", 0)
		next()
	}
	v := sc.Initiative
	if !v.Rolling || v.Active != "" || v.TurnID != "" || v.ElapsedMS != 18000 || v.Round != 4 || f.rng.next != 3 {
		t.Fatal("wrong cycle boundary", v)
	}
	for i, score := range []float64{-7, -16, -22} {
		if v.Entries[i].Score != score || v.Entries[i].PendingRoll == "" {
			t.Fatal(v)
		}
	}
	resource("leader", "talent", 0)
	cycleRoll(t, f, "alice", "token-a")
	cycleRoll(t, f, "bob", "victim")
	cycleRoll(t, f, "gm", "third")
	if f.rng.next != 6 || sc.Initiative.Active != "" {
		t.Fatal(sc.Initiative)
	}
	for i, token := range []string{"victim", "third", "token-a"} {
		next()
		if sc.Initiative.Active != token || sc.Initiative.Round != 4 || sc.Initiative.ElapsedMS != 18000 || sc.Initiative.Entries[i].Score != []float64{17, 12, 5}[i] {
			t.Fatal(sc.Initiative)
		}
		resource("leader", "talent", 1)
		if i == 0 {
			resource("scout", "reaction", 0)
			if len(sc.Preparations) != 1 {
				t.Fatal("cycle expired preparation")
			}
		} else {
			resource("scout", "reaction", 1)
			if len(sc.Preparations) != 0 {
				t.Fatal("preparation outlived personal turn")
			}
		}
	}
}

func TestInitiativeVariant(t *testing.T) {
	src := strings.Replace(r1Read(t, cycleExample), "score - 10", "score - 5", 1)
	for _, phase := range []string{"cycle_start", "round_start"} {
		t.Run(phase, func(t *testing.T) {
			f := newDiceCommandFixture(t)
			f.server.mu.Lock()
			defer f.server.mu.Unlock()
			reg := installCycle(t, f, strings.Replace(src, "cycle_start", phase, 1))
			sc := f.sceneA
			sc.Initiative.Entries = sc.Initiative.Entries[:2]
			f.rng.values = []int{6, 4}
			cycleCommand(t, f, "gm", maptools.InitiativeCommand{Operation: "start"}, false)
			cycleRoll(t, f, "alice", "token-a")
			cycleRoll(t, f, "bob", "victim")
			for i, want := range []string{"token-a", "victim", "token-a", "token-a", ""} {
				cycleCommand(t, f, "gm", maptools.InitiativeCommand{Operation: "next"}, false)
				if sc.Initiative.Active != want || sc.Initiative.Rolling != (i == 4) || f.rng.next != 2 {
					t.Fatal(sc.Initiative)
				}
				if i == 0 {
					stage81Grant(t, f, sc, want, "talent", "talent", 1)
				}
				state := mustEffectiveCharacter(t, f.session.CharacterInstances["leader"], nil, reg)
				if (state.Resources["talent"].Current.Integer() == 1) != (i >= 2 && phase == "round_start") {
					t.Fatal(i, state.Resources["talent"])
				}
			}
		})
	}
}

func TestInitiativeAccessAndRestart(t *testing.T) {
	f := newDiceCommandFixture(t)
	s, ss, sc := f.server, f.session, f.sceneA
	var other string
	func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		src := strings.Replace(r1Read(t, cycleExample), "[action.order]", "[action.order]\noff_turn=true\ncost={talent=1}", 1)
		installCycle(t, f, src)
		hidden := sc.Tokens["third"]
		hidden.Hidden = true
		sc.Tokens[hidden.ID] = hidden
		cycleCommand(t, f, "gm", maptools.InitiativeCommand{Operation: "start"}, false)
		a, b := dndPeer(ss, sc, "alice", "token-a"), dndPeer(ss, sc, "bob", "victim")
		av := projectInitiativeForPeer(ss, sc, a, true, nil)
		if len(av.Entries) != 2 || len(av.TurnActions) != 1 || av.TurnActions[0].ActorTokenID != "token-a" || av.Entries[1].PendingRoll != "" {
			t.Fatal(av)
		}
		bad := dndActionCommand(ss, sc, "foreign", 1, nil)
		bad.ActionStep = &actionStepRequest{ExecutionID: av.TurnActions[0].ID, StepID: "turn-prompt", Version: 1}
		s.command(ss, b, bad)
		direct := dndActionCommand(ss, sc, "direct", 1, &ActionExecutionRequest{ActionID: "order", ActorTokenID: "token-a", CharacterID: "leader", Target: &ActionInstanceRef{CharacterID: "guard"}, TargetTokenID: "victim"})
		s.command(ss, a, direct)
		if ss.Receipts["bob:foreign"].Error == "" || ss.Receipts["alice:direct"].Error == "" || f.rng.next != 0 || len(ss.ActionHistory) != 0 {
			t.Fatal("forged roll", ss.Receipts)
		}
		original := sc.Tokens["token-a"]
		transferred := original
		transferred.OwnerIDs = []string{"bob"}
		sc.Tokens[original.ID] = transferred
		s.command(ss, a, bad)
		if ss.Receipts["alice:foreign"].Error == "" || f.rng.next != 0 || len(turnActionViews(ss, sc, a)) != 0 {
			t.Fatal("old owner could answer")
		}
		sc.Tokens[original.ID] = original
		r1Resource(f, "leader", "talent", 0)
		bad.Seq++
		s.command(ss, a, bad)
		if view := turnActionViews(ss, sc, a); len(view) != 1 || view[0].CanContinue || view[0].Reason == "" || ss.Receipts["alice:foreign"].Error == "" || f.rng.next != 0 {
			t.Fatal("price not rechecked", view, ss.Receipts)
		}
		r1Resource(f, "leader", "talent", 1)
		first := cycleRoll(t, f, "alice", "token-a")
		stale := first
		stale.Seq++
		s.command(ss, a, stale)
		if ss.Receipts["alice:roll-order"].Error == "" || f.rng.next != 1 || ss.CharacterInstances["leader"].ResourceCurrent["talent"].Integer() != 0 {
			t.Fatal("duplicate payment")
		}
		other = turnActionViews(ss, sc, b)[0].ID
	}()
	if err := s.stop(); err != nil {
		t.Fatal(err)
	}
	loaded := testServer(t, f.root)
	loaded.mu.Lock()
	defer loaded.mu.Unlock()
	loaded.rollService = s.rollService
	f.server, f.session = loaded, loaded.sessions[ss.ID]
	f.sceneA = f.session.Scenes[sc.ID]
	ss, sc = f.session, f.sceneA
	if got := turnActionViews(ss, sc, dndPeer(ss, sc, "bob", "victim")); len(got) != 1 || got[0].ID != other || len(turnActionViews(ss, sc, dndPeer(ss, sc, "alice", "token-a"))) != 0 || sc.Initiative.Entries[0].Score != 23 {
		t.Fatal("restart", sc.Initiative)
	}
	cycleRoll(t, f, "bob", "victim")
	cycleRoll(t, f, "gm", "third")
	page, _ := actionHistoryPageForPeer(ss, dndPeer(ss, sc, "alice", "token-a"), 0)
	if len(page) == 0 || slices.ContainsFunc(page, func(e ActionEvent) bool { return e.CharacterID == "scout" || e.Trace != nil }) {
		t.Fatalf("private history: %+v", page)
	}
	cycleCommand(t, f, "gm", maptools.InitiativeCommand{Operation: "next"}, false)
	if sc.Initiative.Active != "token-a" || f.rng.next != 3 {
		t.Fatal(sc.Initiative)
	}
}

func TestInitiativeRoster(t *testing.T) {
	f := newDiceCommandFixture(t)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	installCycle(t, f, r1Read(t, cycleExample))
	sc := f.sceneA
	run := func(c maptools.InitiativeCommand) { t.Helper(); cycleCommand(t, f, "gm", c, false) }
	run(maptools.InitiativeCommand{Operation: "start"})
	old := sc.Initiative.Entries[2].PendingRoll
	run(maptools.InitiativeCommand{Operation: "remove", TokenID: "third"})
	cycleCommand(t, f, "gm", maptools.InitiativeCommand{Operation: "set", TokenID: "third", TurnID: old, Score: 25}, true)
	run(maptools.InitiativeCommand{Operation: "add", TokenID: "third"})
	cycleCommand(t, f, "gm", maptools.InitiativeCommand{Operation: "set", TokenID: "third", TurnID: old, Score: 25}, true)
	for _, e := range slices.Clone(sc.Initiative.Entries) {
		run(maptools.InitiativeCommand{Operation: "set", TokenID: e.TokenID, TurnID: e.PendingRoll, Score: -1})
	}
	cycleCommand(t, f, "gm", maptools.InitiativeCommand{Operation: "next"}, true)
	if sc.Initiative.ElapsedMS != 0 || !sc.Initiative.Rolling {
		t.Fatal(sc.Initiative)
	}
	for i, id := range []string{"token-a", "victim", "third"} {
		run(maptools.InitiativeCommand{Operation: "set", TokenID: id, Score: float64(10 - i)})
	}
	run(maptools.InitiativeCommand{Operation: "move", TokenID: "token-a", TargetTokenID: "victim", After: true})
	if sc.Initiative.Active != "" || sc.Initiative.TurnID != "" || sc.Initiative.Entries[1].Score != 10 {
		t.Fatal(sc.Initiative)
	}
	run(maptools.InitiativeCommand{Operation: "next"})
	if sc.Initiative.Active != "victim" {
		t.Fatal(sc.Initiative)
	}
	run(maptools.InitiativeCommand{Operation: "remove", TokenID: "victim"})
	if sc.Initiative.Active != "token-a" {
		t.Fatal(sc.Initiative)
	}
	run(maptools.InitiativeCommand{Operation: "add", TokenID: "victim"})
	run(maptools.InitiativeCommand{Operation: "next"})
	if sc.Initiative.Active != "third" {
		t.Fatal(sc.Initiative)
	}
}

func TestInitiativeEmptyStart(t *testing.T) {
	f := newDiceCommandFixture(t)
	s, ss, sc := f.server, f.session, f.sceneA
	s.mu.Lock()
	defer s.mu.Unlock()
	installCycle(t, f, r1Read(t, cycleExample)+`
[stat.movement]
type = "integer"
resource = true
movement = true
default = 9000
`)
	sc.Initiative.Entries = nil
	r1Resource(f, "leader", "movement", 0)
	run := func(c maptools.InitiativeCommand) { t.Helper(); cycleCommand(t, f, "gm", c, false) }
	run(maptools.InitiativeCommand{Operation: "start"})
	run(maptools.InitiativeCommand{Operation: "set", TokenID: "token-a", Score: 5})
	if !sc.Initiative.Rolling || sc.Initiative.Entries[0].PendingRoll != "" || combatMovementTurn(sc) != "" || ss.CharacterInstances["leader"].ResourceCurrent["movement"].Integer() != 0 {
		t.Fatal("manual score opened movement or asked twice", sc.Initiative)
	}
	run(maptools.InitiativeCommand{Operation: "next"})
	if combatMovementTurn(sc) == "" || sc.Initiative.Active != "token-a" {
		t.Fatal(sc.Initiative)
	}
	run(maptools.InitiativeCommand{Operation: "next"})
	if combatMovementTurn(sc) != "" || !sc.Initiative.Rolling || len(sc.Initiative.MovementReady) != 0 {
		t.Fatal("movement between cycles", sc.Initiative)
	}
	run(maptools.InitiativeCommand{Operation: "end"})
	if sc.Initiative.Rolling || sc.Initiative.Entries[0].PendingRoll != "" {
		t.Fatal(sc.Initiative)
	}
}

func TestInitiativeSharedCharacter(t *testing.T) {
	f := newDiceCommandFixture(t)
	s, ss, sc := f.server, f.session, f.sceneA
	s.mu.Lock()
	defer s.mu.Unlock()
	installCycle(t, f, r1Read(t, cycleExample))
	alias := sc.Tokens["third"]
	alias.CharacterInstanceID = "leader"
	alias.Hidden = true
	sc.Tokens[alias.ID] = alias
	sc.rebuildRuntime()
	rebuildCharacterReferences(ss)
	cycleCommand(t, f, "gm", maptools.InitiativeCommand{Operation: "start"}, false)
	owner := dndPeer(ss, sc, "alice", "token-a")
	card := turnActionViews(ss, sc, owner)[0]
	cycleRoll(t, f, "gm", "third")
	stale := dndActionCommand(ss, sc, "lost", 1, nil)
	stale.ActionStep = &actionStepRequest{ExecutionID: card.ID, StepID: card.StepID, Version: 1}
	s.command(ss, owner, stale)
	page, _ := actionHistoryPageForPeer(ss, owner, 0)
	if ss.Receipts["alice:lost"].Error == "" || f.rng.next != 1 || len(turnActionViews(ss, sc, owner)) != 0 || len(page) != 0 {
		t.Fatal("duplicate roll or private history", page, sc.Initiative)
	}
	cycleRoll(t, f, "bob", "victim")
	for _, want := range []string{"token-a", "victim", "token-a"} {
		cycleCommand(t, f, "gm", maptools.InitiativeCommand{Operation: "next"}, false)
		if sc.Initiative.Active != want {
			t.Fatal(sc.Initiative)
		}
	}
	if sc.Initiative.Round != 2 {
		t.Fatal(sc.Initiative)
	}
}

func TestInitiativeUndoRedo(t *testing.T) {
	f := newDiceCommandFixture(t)
	s, ss, sc := f.server, f.session, f.sceneA
	s.mu.Lock()
	defer s.mu.Unlock()
	src := strings.Replace(r1Read(t, cycleExample), "[action.order]", "[action.order]\noff_turn=true\ncost={talent=1}", 1)
	reg := installCycle(t, f, src)
	cycleCommand(t, f, "gm", maptools.InitiativeCommand{Operation: "start"}, false)
	pending := sc.Initiative.Entries[0].PendingRoll
	cycleRoll(t, f, "alice", "token-a")
	gm := dndPeer(ss, sc, "gm", "token-a")
	for i, redo := range []bool{false, true} {
		s.command(ss, gm, combatTestRequest(t, ss, redo, "undo", uint64(i+1)))
		e := sc.Initiative.Entries[0]
		left := mustEffectiveCharacter(t, ss.CharacterInstances["leader"], nil, reg).Resources["talent"].Current.Integer()
		if e.PendingRoll != []string{pending, ""}[i] || e.Score != []float64{0, 23}[i] || left != int64(1-i) || f.rng.next != 1 {
			t.Fatal("history", redo, e, left, ss.Receipts["gm:undo"].Error)
		}
	}
}

func TestInitiativeRoundStat(t *testing.T) {
	f := newDiceCommandFixture(t)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	installCycle(t, f, strings.Replace(r1Read(t, cycleExample), "score - 10", "score - stat.speed", 1))
	sc := f.sceneA
	sc.Initiative.Entries = sc.Initiative.Entries[:1]
	cycleCommand(t, f, "gm", maptools.InitiativeCommand{Operation: "start"}, false)
	cycleRoll(t, f, "alice", "token-a")
	for range 2 {
		cycleCommand(t, f, "gm", maptools.InitiativeCommand{Operation: "next"}, false)
	}
	if sc.Initiative.Round != 2 || sc.Initiative.Entries[0].Score != 19 || f.rng.next != 1 {
		t.Fatal(sc.Initiative)
	}
}

func TestInitiativeValidation(t *testing.T) {
	src := r1Read(t, cycleExample)
	for _, change := range [][2]string{
		{"score > 0", "score + 1"},
		{"score > 0", "stat.speed > 0"},
		{"[action.order]", "[action.order]\ntarget=\"select(character)\""},
		{"[action.order]", "[action.order]\nturn_prompt=\"check\""},
		{"[action.order]", "[action.order]\ncost={talent=1}"},
		{"turn_order =", "turn_order = { round=\"score\", eligible=\"score > 0\" }\n[action.duplicate]\nroll=\"1d20\"\nturn_order ="},
	} {
		if _, err := ParseRulesetTOML([]byte(strings.Replace(src, change[0], change[1], 1))); err == nil {
			t.Fatalf("accepted %q", change[1])
		}
	}
	for _, invalid := range []string{"1d6", "target.stat.speed", "roll", "false"} {
		if _, err := ParseRulesetTOML([]byte(strings.Replace(src, "score - 10", invalid, 1))); err == nil {
			t.Fatalf("accepted %q", invalid)
		}
	}
}

func TestInitiativeBrowser(t *testing.T) {
	chrome := os.Getenv("ATLAS_CHROME")
	if chrome == "" {
		t.Skip("set ATLAS_CHROME for real browser checks")
	}
	f := newDiceCommandFixture(t)
	func() {
		f.server.mu.Lock()
		defer f.server.mu.Unlock()
		installCycle(t, f, strings.Replace(r1Read(t, cycleExample), "Альва", "Альва у дальних северных ворот сторожевой башни", 1))
		f.rng.values = []int{18, 7}
	}()
	run, capture := impactBrowserTools(t)
	gm, _, closeGM := openRulesetBrowser(t, chrome, f.host.URL, f.gm)
	defer closeGM()
	player, _, closePlayer := openRulesetBrowser(t, chrome, f.host.URL, f.alice)
	defer closePlayer()
	run(player, impactBrowserSetup)
	run(gm, impactBrowserSetup+`
 await click('[data-mode=game]');
 await click('[data-initiative-toggle]');
 const button=text=>[...document.querySelectorAll('.map-initiative button')].find(b=>b.textContent===text&&b.checkVisibility());
 (await wait(()=>button('Начать бой'),'start battle')).click();
 await wait(()=>primary()&&q('.rollbox').innerText.includes('Вера')&&!q('.combat-hud.intro-running'),'GM roll');
 if(!q('.combat-hud-end').disabled||!button('Начать раунд')?.disabled)throw Error('premature start');
 `)
	capture(gm, "cycle-gm")
	run(gm, `
 const field=impactUI.q('.combat-person[data-token="victim"] input');
 field.focus();field.value='1';
 `)
	run(player, `
 const {q,click,wait,primary}=impactUI;
 await wait(()=>primary()&&q('.rollbox').innerText.includes('Альва'),'owner roll');
 if(!q('#characterPanel').hidden||q('.rollbox').innerText.includes('Вера')||!q('.rollbox').innerText.includes('цикла')||!q('.rollbox').innerText.includes('Без затрат'))throw Error(q('.rollbox').innerText);
 `)
	capture(player, "cycle-player")
	player.call("Emulation.setDeviceMetricsOverride", map[string]any{"width": 760, "height": 780, "deviceScaleFactor": 1, "mobile": false})
	run(player, `
 const {q,click,wait,primary}=impactUI;
 await click('.combat-hud-toggle');
 await click('.rollbox header button');
 if(primary())throw Error('folded roll');
 await click('.rollbox header button');
 const b=await wait(primary,'roll'),r=b.getBoundingClientRect();
 if(!b.contains(document.elementFromPoint(r.left+r.width/2,r.top+r.height/2)))throw Error('obscured roll');
 `)
	capture(player, "cycle-narrow")
	run(player, `
 const {q,wait,primary}=impactUI;
 primary().click();
 await wait(()=>!primary()&&q('.combat-hud-turn').textContent.includes('ждём'),'roll accepted');
 `)
	run(gm, `
 const {q,wait,click,primary}=impactUI;
 const score=id=>q('.combat-person[data-token="'+id+'"] input');
 await wait(()=>score('token-a').value==='23','incoming 23');
 const field=score('victim');
 if(field.value!=='1'||field!==document.activeElement)throw Error('lost manual entry');
 field.value='14';field.dispatchEvent(new Event('change'));
 await wait(()=>score('victim')!==field&&score('victim').value==='14','manual score');
 primary().click();
 await wait(()=>score('third').value==='8'&&!q('.combat-hud-end').disabled,'GM score');
 q('.combat-grip').dispatchEvent(new KeyboardEvent('keydown',{key:'ArrowDown',bubbles:true,cancelable:true}));
 await wait(()=>q('.combat-person').dataset.token==='victim'&&!q('.combat-person.active'),'reorder before turn');
 await click('.combat-hud-end');
 await wait(()=>q('.combat-person.active')?.dataset.token==='victim','manual priority');
 await click('.combat-hud-end:not(:disabled)');
 await wait(()=>q('.combat-person.active')?.dataset.token==='token-a','second actor');
 `)
	run(player, `
 const {q,click,wait}=impactUI;
 await click('.combat-hud-toggle');
 await wait(()=>q('.combat-hud-turn')?.innerText.includes('Твой ход')&&!q('.combat-hud-end').disabled,'own turn');
 await click('.combat-hud-end');
 `)
	run(gm, `
 const {q,click,wait}=impactUI;
 await wait(()=>q('.combat-person.active')?.dataset.token==='third','third actor');
 await click('.combat-hud-end:not(:disabled)');
 await wait(()=>q('.combat-person.active')?.dataset.token==='token-a'&&q('.combat-actor-score').value==='13','round two');
 `)
	capture(gm, "cycle-round")
	run(gm, `
 const {q,click,wait,primary}=impactUI;
 for (const [id,score] of [['victim','4'],['token-a','3']]){
  await click('.combat-hud-end:not(:disabled)');
  await wait(()=>q('.combat-person.active')?.dataset.token===id&&q('.combat-person.active input').value===score,'round progression');
 }
 await click('.combat-hud-end:not(:disabled)');
 await wait(()=>primary()&&!q('.combat-person.active')&&q('.combat-hud-end').disabled,'new cycle');
 const field=id=>q('.combat-person[data-token="'+id+'"] input');
 for(const id of ['token-a','victim','third']){
  const input=field(id);
  input.value='0';input.dispatchEvent(new Event('change'));
  await wait(()=>field(id)!==input&&field(id).value==='0','manual zero');
 }
 await wait(()=>q('.combat-hud-end').disabled&&q('.combat-hud-turn').innerText.includes('Нет допущенных'),'no empty round');
 `)
	capture(gm, "cycle-zero")
	run(gm, `
 const {q,click,wait}=impactUI;
 for(const [id,value] of [['token-a','5'],['victim','17'],['third','12']]){
  const field=()=>q('.combat-person[data-token="'+id+'"] input'),input=field();
  input.value=value;input.dispatchEvent(new Event('change'));
  await wait(()=>field()!==input&&field().value===value,'correct score');
 }
 await click('.combat-hud-end:not(:disabled)');
 for(const id of ['victim','third','token-a']){
  if(id!=='victim')await click('.combat-hud-end:not(:disabled)');
  await wait(()=>q('.combat-person.active')?.dataset.token===id&&q('.combat-hud-mode').innerText.includes('4'),'new order');
 }
 `)
}

func TestInitiativeWorkingDNDBrowser(t *testing.T) {
	chrome := os.Getenv("ATLAS_CHROME")
	if chrome == "" {
		t.Skip("set ATLAS_CHROME for real browser checks")
	}
	f := newDiceCommandFixture(t)
	s, ss, sc := f.server, f.session, f.sceneA
	func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		r1Install(t, f, loadWorkingDND(t, f), "radan", "iska")
		for i, cid := range []string{"radan", "iska", "troll", "mira"} {
			token := placeConditionToken(f, []string{"token-a", "victim", "third", "fourth"}[i], cid, []string{"alice", "alice", "", "bob"}[i], float64(230+130*i), 200)
			if cid == "troll" {
				token.OwnerIDs = nil
			}
			token.Size = 52
			sc.Tokens[token.ID] = token
			sc.Initiative.Entries = append(sc.Initiative.Entries, maptools.InitiativeEntry{TokenID: token.ID, Score: float64(20 - 5*i)})
		}
		setupConditionMap(f)
		ss.rebuildBoundaryRefills()
		r1Resource(f, "radan", "movement", 0)
	}()
	run, capture := impactBrowserTools(t)
	gm, _, closeGM := openRulesetBrowser(t, chrome, f.host.URL, f.gm)
	defer closeGM()
	run(gm, impactBrowserSetup+`
 await click('[data-mode=game]');
 await click('[data-initiative-toggle]');
 const grip=await wait(()=>q('.combat-grip:enabled'),'grip');
 grip.focus();
 grip.dispatchEvent(new KeyboardEvent('keydown',{key:'ArrowDown',bubbles:true,cancelable:true}));
 await wait(()=>q('.combat-person')?.dataset.token==='victim','Иска первая');
 `)
	s.mu.Lock()
	if sc.Initiative.Active != "" || sc.Initiative.TurnID != "" || sc.Initiative.MovementTurn != "" || ss.CharacterInstances["radan"].ResourceCurrent["movement"].Integer() != 0 {
		s.mu.Unlock()
		t.Fatal("reorder started a turn")
	}
	s.mu.Unlock()
	run(gm, `
 const {q,click,wait,primary}=impactUI;
 await click('.combat-footer .primary');
 await wait(()=>q('.combat-hud-turn')?.innerText.includes('Иска')&&!q('.combat-hud.intro-running'),'Иска');
 if(primary()||q('.combat-hud-end').disabled)throw Error('unexpected roll');
 `)
	s.mu.Lock()
	turn := sc.Initiative.TurnID
	roster := slices.Clone(sc.Initiative.Entries)
	s.mu.Unlock()
	player, _, closePlayer := openRulesetBrowser(t, chrome, f.host.URL, f.bob)
	defer closePlayer()
	run(player, impactBrowserSetup+`
 await select('Мира');
 const use=await wait(()=>{
  const control=q('[data-action-id="common.react"] .character-source-roll-content');
  if(control)return control;
  const tab=[...document.querySelectorAll('.character-action-section-tabs [role="tab"]')].find(t=>t.textContent.includes('Тактика'));
  if(tab?.getAttribute('aria-selected')==='false')tab.click();
 },'реакция');
 use.click();
 await click('#characterClose');await click('#diceJournalToggle');
 await wait(()=>q('#diceJournal')?.textContent.includes('использует реакцию'),'расход реакции');
 `)
	s.mu.Lock()
	if ss.CharacterInstances["mira"].ResourceCurrent["reaction"].Integer() != 0 || sc.Initiative.TurnID != turn || !slices.Equal(roster, sc.Initiative.Entries) {
		s.mu.Unlock()
		t.Fatal("reaction changed initiative")
	}
	s.mu.Unlock()
	run(gm, `
 const {q,click,wait,primary}=impactUI;
 for(const name of ['Радан','Тролль','Мира','Иска']){
  await click('.combat-hud-end:not(:disabled)');
  await wait(()=>q('.combat-hud-turn')?.innerText.includes(name),name);
  if(primary())throw Error('unexpected check');
 }
 if(!q('.combat-hud-mode').innerText.includes('2'))throw Error('round');
 `)
	capture(gm, "ordinary-dnd")
	s.mu.Lock()
	defer s.mu.Unlock()
	if ss.CharacterInstances["mira"].ResourceCurrent["reaction"].Integer() != 1 || sc.Initiative.Round != 2 || sc.Initiative.Rolling || !slices.Equal(roster, sc.Initiative.Entries) {
		t.Fatal(sc.Initiative)
	}
}

package server

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	defs "planar/internal/definition"
	"planar/internal/maptools"
)

func checkExample(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile("examples/definitions/atlas-rolls-v3.toml")
	if err != nil {
		t.Fatal(err)
	}
	return strings.ReplaceAll(string(raw), "\r\n", "\n")
}

func checkFixture(t *testing.T, src string, manual bool, values ...int) diceCommandFixture {
	t.Helper()
	rs, err := ParseRulesetTOML([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	reg, err := MergeDefinitionRegistries(DefinitionRegistries{Ruleset: rs.Registry})
	if err != nil {
		t.Fatal(err)
	}
	chars, err := seedRulesetCharacters(nil, nil, rs, reg)
	if err != nil {
		t.Fatal(err)
	}
	f := newDiceCommandFixture(t)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	f.session.Ruleset, f.session.CharacterInstances = rs, chars
	if manual {
		f.session.CombatSettings.ActionRollMode = "manual"
	}
	hero := f.sceneA.Tokens["token-a"]
	hero.Name = "Рен"
	f.sceneA.Tokens[hero.ID] = hero
	guard := hero
	guard.ID, guard.CharacterInstanceID, guard.Name, guard.OwnerIDs, guard.X = "guard", "goblin", "Страж", []string{"bob"}, 170
	f.sceneA.Tokens[guard.ID] = guard
	f.sceneA.rebuildRuntime()
	rebuildCharacterReferences(f.session)
	f.rng.values = values
	f.server.dirty = true
	if err = f.server.saveLocked(); err != nil {
		t.Fatal(err)
	}
	return f
}

func checkRequest(action string) *ActionExecutionRequest {
	return &ActionExecutionRequest{CharacterID: "hero", ActorTokenID: "token-a", ActionID: action, Target: &ActionInstanceRef{CharacterID: "goblin"}, TargetTokenID: "guard"}
}

func checkCommand(t *testing.T, f diceCommandFixture, who string, req *ActionExecutionRequest, in *actionStepRequest) *actionProgress {
	t.Helper()
	p := &peer{sceneID: f.sceneA.ID, member: f.session.Members[who]}
	c := Command{Type: "actionExecute", SceneID: p.sceneID, Action: req, ActionStep: in, Seq: 1, at: time.Now()}
	m, err := f.server.prepareAction(f.session, p, c, who+":test", strings.Repeat("a", 64))
	if err != nil {
		t.Fatal(err)
	}
	m.apply(f.session)
	if m.progress.Status == "interrupted" {
		t.Fatalf("interrupted: %+v", m.progress)
	}
	return m.progress
}
func checkViewFor(f diceCommandFixture, p *actionProgress, who string) *actionProgressView {
	return projectActionProgress(f.session, audienceForAction(f.session, &peer{sceneID: f.sceneA.ID, member: f.session.Members[who]}), p)
}
func checkReply(t *testing.T, v *actionProgressView, role, choice string) *actionStepRequest {
	t.Helper()
	if v == nil || !v.CanContinue {
		t.Fatalf("cannot answer %s: %+v", role, v)
	}
	in := &actionStepRequest{ExecutionID: v.ID, Version: v.Version, StepID: v.StepID, ChoiceID: choice}
	if role == "" {
		return in
	}
	for _, s := range v.Check.Sides {
		if s.Role == role && s.RequestID != "" {
			in.RequestID = s.RequestID
			return in
		}
	}
	t.Fatalf("no response for %s: %+v", role, v.Check)
	return nil
}

func TestRollCheckDuel(t *testing.T) {
	for _, reverse := range []bool{false, true} {
		for _, retry := range []bool{false, true} {
			values := []int{12, 11, 4}
			if reverse {
				values[0], values[1] = values[1], values[0]
			}
			if retry {
				values[2] = 15
			}
			f := checkFixture(t, checkExample(t), true, values...)
			ss := f.session
			ss.Members["watch"] = &Member{ID: "watch", Role: "player"}
			p := checkCommand(t, f, "alice", checkRequest("duel"), nil)
			a, b := checkReply(t, checkViewFor(f, p, "alice"), "actor", ""), checkReply(t, checkViewFor(f, p, "bob"), "target", "")
			for _, who := range []string{"alice", "bob", "watch"} {
				v := checkViewFor(f, p, who)
				for _, side := range v.Check.Sides {
					mine := who == "alice" && side.Role == "actor" || who == "bob" && side.Role == "target"
					if side.Ready || side.Result != nil || (side.RequestID != "") != mine || (len(side.Parts) > 0) != mine {
						t.Fatalf("private side visible to %s: %+v", who, side)
					}
				}
			}
			first, second := "alice", "bob"
			if reverse {
				a, b = b, a
				first, second = second, first
			}
			bad := func(who string, in *actionStepRequest) {
				t.Helper()
				_, err := f.server.prepareAction(ss, &peer{sceneID: f.sceneA.ID, member: ss.Members[who]}, Command{SceneID: f.sceneA.ID, ActionStep: in}, "", "")
				if err == nil {
					t.Fatal("accepted wrong/duplicate response")
				}
			}
			bad(second, a)
			p = checkCommand(t, f, first, nil, a)
			bad(first, a)
			if f.rng.next != 1 || len(p.Results) != 0 || len(p.Rolls) != 0 {
				t.Fatal("early resolution")
			}
			for _, who := range []string{"alice", "bob", "watch", "gm"} {
				v := checkViewFor(f, p, who)
				if v == nil || v.Check == nil || who == "watch" && v.CanContinue {
					t.Fatalf("wrong audience %s: %+v", who, v)
				}
				raw, _ := json.Marshal(v)
				if strings.Contains(string(raw), "modifier") || strings.Contains(string(raw), "total") || strings.Contains(string(raw), "first\"") {
					t.Fatalf("early reveal: %s", raw)
				}
			}
			if err := validatePendingActions(ss); err != nil {
				t.Fatal(err)
			}
			raw, _ := json.Marshal(ss.PendingActions)
			ss.PendingActions = nil
			if err := json.Unmarshal(raw, &ss.PendingActions); err != nil {
				t.Fatal(err)
			}
			ss.CombatSettings.ActionRollMode = "automatic"
			p = checkCommand(t, f, second, nil, b)
			bad(second, b)
			if f.rng.next != 2 || p.Check == nil || !p.Check.Retry || p.Check.Sides[0].Die.Total != 17 || p.Check.Sides[1].Die.Total != 15 {
				t.Fatalf("wrong preliminary comparison %+v", p.Check)
			}
			for _, who := range []string{"alice", "bob", "watch"} {
				v := checkViewFor(f, p, who)
				buf, err := json.Marshal(v)
				if err != nil || v.CanContinue != (who == "bob") || (v.Check.Cost != nil) != (who == "bob") || !strings.Contains(string(buf), `"total":17`) || !strings.Contains(string(buf), `"total":15`) || v.Check.Winner != "actor" {
					t.Fatalf("bad reveal %s: %s", who, buf)
				}
			}
			choice := "keep"
			if retry {
				choice = "reroll"
			}
			in := checkReply(t, checkViewFor(f, p, "bob"), "target", choice)
			bad("alice", in)
			p = checkCommand(t, f, "bob", nil, in)
			bad("bob", in)
			if retry {
				d := p.Rolls[0].Check.Sides[1]
				if p.Status != "completed" || d.Total != 19 || d.Second != 16 || ss.CharacterInstances["goblin"].ResourceCurrent["luck"].Integer() != 0 {
					t.Fatalf("bad parry: %+v", d)
				}
			} else {
				if p.StepID != "damage" || f.rng.next != 2 {
					t.Fatal("expected one manual damage roll")
				}
				if waiting := checkViewFor(f, p, "bob"); waiting == nil || waiting.CanContinue || waiting.StepName != "Урон" || waiting.Rolls[0].Check.Winner != "actor" || waiting.SourceID != "" {
					t.Fatal("defender cannot see the next step safely")
				}
				p = checkCommand(t, f, "alice", nil, checkReply(t, checkViewFor(f, p, "alice"), "", ""))
				if ss.CharacterInstances["goblin"].ResourceCurrent["hp"].Integer() != 15 {
					t.Fatal("damage")
				}
			}
			if p.Status != "completed" || f.rng.next != 3 || len(p.Payment) != 1 || len(ss.PendingActions) != 0 {
				t.Fatal("duplicate execution")
			}
		}
	}
}

func TestRollCheckAutomaticAndVoluntary(t *testing.T) {
	for _, tc := range []struct {
		mode          string
		first, second int
		choice        string
		want          int64
	}{
		{"best", 4, 17, "reroll", 21}, {"replace", 17, 4, "reroll", 8}, {"worst", 4, 17, "reroll", 8}, {"best", 17, 4, "reroll", 21}, {"worst", 4, 4, "reroll", 8}, {"best", 4, 17, "keep", 8},
	} {
		f := checkFixture(t, strings.ReplaceAll(checkExample(t), `mode = "best"`, `mode = "`+tc.mode+`"`), false, tc.first-1, tc.second-1, 4)
		p := checkCommand(t, f, "alice", checkRequest("lucky"), nil)
		if p.Check == nil || !p.Check.Retry || f.rng.next != 1 {
			t.Fatal("missing explicit choice")
		}
		p = checkCommand(t, f, "alice", nil, checkReply(t, checkViewFor(f, p, "alice"), "actor", tc.choice))
		d := p.Rolls[0].Check.Sides[0]
		if d.Total != tc.want || p.Status != "completed" || (tc.choice == "keep") != (d.Paid == nil) {
			t.Fatalf("bad selection: %+v", d)
		}
	}
	f := checkFixture(t, checkExample(t), true, 12, 11, 15)
	p := checkCommand(t, f, "alice", checkRequest("lucky"), nil)
	p = checkCommand(t, f, "alice", nil, checkReply(t, checkViewFor(f, p, "alice"), "actor", ""))
	hero := f.session.CharacterInstances["hero"]
	hero.ResourceCurrent = map[string]defs.StatValue{"luck": defs.IntegerStatValue(0)}
	f.session.CharacterInstances["hero"] = hero
	p = checkCommand(t, f, "alice", nil, checkReply(t, checkViewFor(f, p, "alice"), "actor", "reroll"))
	if f.rng.next != 1 || p.Rolls[0].Total != "17" {
		t.Fatal("rerolled with no luck")
	}
}

func TestRollCheckValidation(t *testing.T) {
	for _, bad := range [][2]string{{`tie = "target"`, `tie = ""`}, {`role = "target"`, `role = "other"`}, {`target.stat.parry`, `result.attack`}, {`1d20 + stat.attack`, `2d20 + stat.attack`}, {`resource = "luck"`, `resource = "missing"`}, {`next = "compare"`, `next = "attack"`}} {
		if _, err := ParseRulesetTOML([]byte(strings.Replace(checkExample(t), bad[0], bad[1], 1))); err == nil {
			t.Fatalf("accepted %v", bad)
		}
	}
}

func TestRollCheckNoLuckAndAutomaticDefense(t *testing.T) {
	f := checkFixture(t, checkExample(t), false, 12, 11, 4)
	f.session.CharacterInstances["goblin"] = WithResourceCurrent(f.session.CharacterInstances["goblin"], "luck", defs.IntegerStatValue(0))
	p := checkCommand(t, f, "alice", checkRequest("duel"), nil)
	if p.Status != "completed" || p.Check != nil || f.rng.next != 3 || f.session.CharacterInstances["goblin"].ResourceCurrent["hp"].Integer() != 15 {
		t.Fatalf("unaffordable retry: %+v", p)
	}
	e := f.session.ActionHistory[len(f.session.ActionHistory)-1]
	view := audienceForAction(f.session, &peer{sceneID: f.sceneA.ID, member: f.session.Members["bob"]})
	if event, ok := view.project(&e); !ok || event.Portraits["target"] != "guard" || event.NamedRolls[0].Check.Sides[1].Second != 0 {
		t.Fatal("automatic comparison")
	}
	tok := f.sceneA.Tokens["guard"]
	tok.Hidden = true
	f.sceneA.Tokens["guard"] = tok
	if _, ok := view.project(&e); ok {
		t.Fatal("hidden defender in replay")
	}
}

func TestRollCheckControlAndExpiry(t *testing.T) {
	for _, tc := range []struct {
		tie     string
		defense int
		want    string
	}{{"target", 14, "target"}, {"actor", 14, "actor"}, {"actor", 16, "target"}} {
		src := strings.Replace(checkExample(t), `tie = "target"`, `tie = "`+tc.tie+`"`, 1)
		f := checkFixture(t, src, true, 12, tc.defense-1)
		p := checkCommand(t, f, "alice", checkRequest("duel"), nil)
		v := checkViewFor(f, p, "gm")
		p = checkCommand(t, f, "gm", nil, checkReply(t, v, "actor", ""))
		p = checkCommand(t, f, "gm", nil, checkReply(t, v, "target", ""))
		if p.Check != nil && p.Check.Retry {
			p = checkCommand(t, f, "bob", nil, checkReply(t, checkViewFor(f, p, "bob"), "target", "keep"))
		}
		if p.OwnerID != "alice" || p.Rolls[0].Check.Winner != tc.want || p.Rolls[0].Check.Sides[1].By != "Game Master" || (p.StepID == "damage") != (tc.want == "actor") {
			t.Fatalf("proxy or tie: %+v", p)
		}
	}
	f := checkFixture(t, checkExample(t), true, 12, 11)
	p := checkCommand(t, f, "alice", checkRequest("duel"), nil)
	b := checkReply(t, checkViewFor(f, p, "bob"), "target", "")
	p = checkCommand(t, f, "alice", nil, checkReply(t, checkViewFor(f, p, "alice"), "actor", ""))
	late := time.Now().Add(61 * time.Second)
	if _, err := f.server.prepareActionStep(f.session, &peer{sceneID: p.SceneID, member: f.session.Members["bob"]}, Command{SceneID: p.SceneID, ActionStep: b, at: late}, "", ""); err == nil {
		t.Fatal("late roll accepted")
	}
	f.server.expireSessionActions(f.session, late)
	after := f.session.PendingActions[p.ID]
	if after == nil || after.Check == nil || !after.Check.Retry || after.Check.Sides[1].Die.By != "server" {
		t.Fatalf("automatic roll missing: %+v", after)
	}
	f.server.expireSessionActions(f.session, late.Add(61*time.Second))
	after = f.session.PendingActions[p.ID]
	if after == nil || after.StepID != "damage" || f.rng.next != 2 || after.Rolls[0].Check.Sides[1].Paid != nil {
		t.Fatalf("retry deadline: %+v", after)
	}
	if err := validateActionJournal(f.session); err != nil {
		t.Fatal(err)
	}
	if err := validatePendingActions(f.session); err != nil {
		t.Fatal(err)
	}
}

func TestRollCheckSavesAndChanges(t *testing.T) {
	for _, npc := range []bool{false, true} {
		f := checkFixture(t, checkExample(t), true, 9)
		if npc {
			f.sceneA.NPCBehavior = &npcBehavior{Actors: map[string]npcActor{"guard": {Enabled: true}}}
		}
		p := checkCommand(t, f, "alice", checkRequest("voice"), nil)
		if !npc {
			if checkViewFor(f, p, "alice").CanContinue {
				t.Fatal("caster may not roll a save")
			}
			p = checkCommand(t, f, "bob", nil, checkReply(t, checkViewFor(f, p, "bob"), "target", ""))
		}
		if p.Status != "completed" || p.Results["saved"].Text != "true" || f.rng.next != 1 {
			t.Fatalf("save: %+v", p)
		}
	}
	f := checkFixture(t, checkExample(t), true, 12, 15)
	p := checkCommand(t, f, "alice", checkRequest("duel"), nil)
	p = checkCommand(t, f, "alice", nil, checkReply(t, checkViewFor(f, p, "alice"), "actor", ""))
	before := checkReply(t, checkViewFor(f, p, "bob"), "target", "")
	guard := f.sceneA.Tokens["guard"]
	guard.OwnerIDs = []string{"alice"}
	f.sceneA.Tokens["guard"] = guard
	if checkViewFor(f, p, "bob").CanContinue || checkReply(t, checkViewFor(f, p, "alice"), "target", "").RequestID != before.RequestID {
		t.Fatal("stale ownership")
	}
	delete(f.sceneA.Tokens, "guard")
	f.server.expireSessionActions(f.session, time.Now())
	if len(f.session.PendingActions) > 0 || f.rng.next != 1 {
		t.Fatal("lost target still pending")
	}
}

func TestRollCheckChainAndAutomatic(t *testing.T) {
	for _, tc := range []struct {
		roll, armor, damage int
		manual              bool
	}{{13, 2, 5, true}, {6, 2, 0, true}, {13, 8, 0, true}, {13, 2, 5, false}} {
		src := strings.Replace(checkExample(t), "default = 2\n", "default = "+strconv.Itoa(tc.armor)+"\n", 1)
		f := checkFixture(t, src, tc.manual, tc.roll-1, 4)
		p := checkCommand(t, f, "alice", checkRequest("chain"), nil)
		if tc.manual {
			v := checkViewFor(f, p, "alice")
			if v.Threshold == nil || *v.Threshold != 15 || v.NextRoll != "Урон" || len(v.NextParts) != 2 {
				t.Fatalf("chain preview: %+v", v)
			}
		}
		for p.Status == "waiting" && f.rng.next < 2 {
			p = checkCommand(t, f, "alice", nil, checkReply(t, checkViewFor(f, p, "alice"), "", ""))
		}
		want := 2
		if tc.roll < 11 {
			want = 1
		}
		hp, changed := f.session.CharacterInstances["goblin"].ResourceCurrent["hp"]
		if p.Status != "completed" || f.rng.next != want || !changed && tc.damage > 0 || changed && hp.Integer() != int64(22-tc.damage) {
			t.Fatalf("chain: %+v %+v", p, hp)
		}
	}
	for _, trial := range []struct {
		mode                string
		first, second, want int
	}{
		{"best", 17, 4, 19}, {"best", 4, 17, 19}, {"best", 4, 4, 6},
		{"worst", 17, 4, 6}, {"worst", 4, 17, 6}, {"worst", 4, 4, 6},
		{"replace", 17, 4, 6}, {"original", 17, 4, 19},
	} {
		mode := trial.mode
		src := strings.ReplaceAll(checkExample(t), `mode = "best", resource = "luck", amount = 1`, `mode = "`+mode+`", automatic = true`)
		src = strings.Replace(src, "default = 4", "default = 2", 1)
		f := checkFixture(t, src, false, trial.first-1, trial.second-1, 4)
		p := checkCommand(t, f, "alice", checkRequest("lucky"), nil)
		if p.Status != "completed" || p.Rolls[0].Total != strconv.Itoa(trial.want) || p.Rolls[0].Check.Sides[0].Mode != mode {
			t.Fatalf("automatic %s: %+v", mode, p)
		}
	}
}

func TestRollCheckChosenResultSurvivesDamagePause(t *testing.T) {
	src := checkExample(t)
	// The message, branch and damage expression all depend on the accepted
	// result after a pause. The first attempt alone would have missed.
	i := strings.Index(src, "[action.lucky]")
	src = src[:i] + strings.Replace(src[i:], `kind = "apply", apply = { path = "target.stat.hp.current", formula = "max(0, value - result.damage)" }`, `kind = "apply", message = "Итог {result.aim}", apply = { path = "target.stat.hp.current", formula = "max(0, value - result.damage - if(result.aim == 21, 1, 0))" }`, 1)
	f := checkFixture(t, src, true, 3, 16, 4)
	p := checkCommand(t, f, "alice", checkRequest("lucky"), nil)
	p = checkCommand(t, f, "alice", nil, checkReply(t, checkViewFor(f, p, "alice"), "actor", ""))
	p = checkCommand(t, f, "alice", nil, checkReply(t, checkViewFor(f, p, "alice"), "actor", "reroll"))
	if p.StepID != "damage" || p.Results["aim"].Text != "21" || f.rng.next != 2 {
		t.Fatalf("missing damage: %+v", p)
	}
	raw, err := json.Marshal(f.session.PendingActions)
	if err != nil {
		t.Fatal(err)
	}
	f.session.PendingActions = nil
	if err = json.Unmarshal(raw, &f.session.PendingActions); err != nil {
		t.Fatal(err)
	}
	p = f.session.PendingActions[p.ID]
	p = checkCommand(t, f, "alice", nil, checkReply(t, checkViewFor(f, p, "alice"), "", ""))
	last := f.session.ActionHistory[len(f.session.ActionHistory)-1]
	if f.rng.next != 3 || p.Status != "completed" || f.session.CharacterInstances["goblin"].ResourceCurrent["hp"].Integer() != 14 || len(last.Messages) != 1 || last.Messages[0] != "Итог 21" {
		t.Fatalf("stale value: %+v %v", p, last.Messages)
	}
}

func TestRollCheckNestedSum(t *testing.T) {
	src := strings.Replace(executorRules+compoundRules, `name = "Урон", formula = "1d8", next = "impact"`, `name = "Урон", formula = "1d8", check = {role="target", threshold="5", success="won"}, next = "impact"`, 1)
	f := newActionFixture(t)
	rs, err := ParseRulesetTOML([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	f.session.Ruleset = rs
	f.session.CharacterInstances["hero"] = WithActionAdded(f.session.CharacterInstances["hero"], "combined")
	f.session.CombatSettings.ActionRollMode = "manual"
	f.rng.values = []int{7, 6}
	req := checkRequest("combined")
	req.TargetTokenID = "token-goblin"
	p := checkCommand(t, f, "alice", req, nil)
	for i := 0; i < 2; i++ {
		if err := validatePendingActions(f.session); err != nil {
			t.Fatal(err)
		}
		if f.session.CharacterInstances["goblin"].ResourceCurrent["hp"].Integer() != 27 {
			t.Fatal("early write")
		}
		p = checkCommand(t, f, "gm", nil, checkReply(t, checkViewFor(f, p, "gm"), "target", ""))
	}
	if p.Status != "completed" || f.rng.next != 2 || f.session.CharacterInstances["goblin"].ResourceCurrent["hp"].Integer() != 17 {
		t.Fatalf("nested: %+v", p)
	}
}

// Probe the existing call boundary. The shot owns its payment, so a failed
// gate never pays. There is no global interception of unrelated attacks.
func TestRollCheckSanctuary(t *testing.T) {
	src := strings.Replace(checkExample(t), `"action.lucky"]`, `"action.lucky","action.gate"]`, 1) + `
[stat.ammo]
name="Патрон"
default=1
resource=true
cost_scope="always"
[action.gate]
name="Святилище"
target="select(character)"
steps=[
 {id="target",kind="target",next="will"},
 {id="will",kind="roll",name="Проверка воли",formula="1d20 + 2",next="gate"},
 {id="gate",kind="branch",cases=[{id="yes",name="Допуск",when="result.will >= 13",next="shot"}],otherwise={id="no",name="Отказ",next="done"}},
 {id="shot",kind="call",name="Выстрел",source="none",target="same",commit="each",candidates=[{id="fire",action="action.fire"}],next="done"},
 {id="done",kind="finish"}
]
[action.fire]
name="Выстрел"
call_only=true
target="select(character)"
cost={effort=1,ammo=1}
roll="1d20 + stat.attack"
outcomes=[
 {id="hit",name="Попадание",when="roll >= 15",message="Попадание"},
 {id="miss",name="Промах",message="Промах"}
]
`
	for _, allow := range []bool{false, true} {
		n := 0
		if allow {
			n = 10
		}
		f := checkFixture(t, src, true, n, 0)
		p := checkCommand(t, f, "alice", checkRequest("gate"), nil)
		p = checkCommand(t, f, "alice", nil, checkReply(t, checkViewFor(f, p, "alice"), "", ""))
		if p.Status != "completed" || (f.rng.next == 2) != allow || allow && p.Compound.History[0].Outcome.ID != "miss" {
			t.Fatalf("gate: %+v", p)
		}
		for _, k := range []string{"effort", "ammo"} {
			v, set := f.session.CharacterInstances["hero"].ResourceCurrent[k]
			if allow && (!set || v.Integer() != 0) || !allow && set && v.Integer() != 1 {
				t.Fatalf("%s payment: %v", k, v)
			}
		}
	}
}

func TestRollCheckConcurrent(t *testing.T) {
	f := checkFixture(t, checkExample(t), true, 12, 12, 15)
	a, b := actionConnection(t, f, f.alice), actionConnection(t, f, f.bob)
	start := actionCommandWire{Type: "actionExecute", SceneID: f.sceneA.ID, Client: "simultaneous", Seq: 1, Action: checkRequest("duel")}
	sendCommand(t, a, start)
	id := actionACK(t, a, false).WorkflowID
	f.server.mu.Lock()
	p := f.session.PendingActions[id]
	av, bv := checkViewFor(f, p, "alice"), checkViewFor(f, p, "bob")
	f.server.mu.Unlock()
	one, two := start, start
	one.Action, two.Action = nil, nil
	one.Seq = 2
	one.ActionStep, two.ActionStep = checkReply(t, av, "actor", ""), checkReply(t, bv, "target", "")
	sendCommand(t, a, one)
	sendCommand(t, b, two)
	actionACK(t, a, false)
	actionACK(t, b, false)
	sendCommand(t, a, one)
	sendCommand(t, b, two)
	actionACK(t, a, true)
	actionACK(t, b, true)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	p = f.session.PendingActions[id]
	if p == nil || p.Version != 3 || !p.Check.Retry || f.rng.next != 2 || len(p.Payment) != 1 {
		t.Fatalf("racing replies: %+v", p)
	}
}

func TestRollCheckFreezesWithScene(t *testing.T) {
	f := checkFixture(t, checkExample(t), true, 11, 12)
	scene := f.sceneA
	start := time.Now()
	f.session.sim = &simulationState{active: map[string]*Scene{scene.ID: scene}}
	scene.gameAnchor = start
	p := checkCommand(t, f, "alice", checkRequest("duel"), nil)
	deadline := p.Check.Deadline
	delete(f.session.sim.active, scene.ID)
	scene.GameMS = scene.gameMS(start.Add(5 * time.Second))
	scene.gameAnchor = time.Time{}
	f.server.expireSessionActions(f.session, start.Add(time.Hour))
	if view := checkViewFor(f, p, "bob"); !view.Check.Frozen || view.CanContinue || p.Check.Deadline != deadline || f.rng.next != 0 {
		t.Fatal("frozen request advanced")
	}
	f.session.sim.active[scene.ID] = scene
	scene.gameAnchor = time.Now()
	v := checkViewFor(f, p, "bob")
	if !v.CanContinue || v.Check.Frozen || v.Check.Deadline-v.Check.ServerTime > 55100 || v.Check.Deadline-v.Check.ServerTime < 54000 {
		t.Fatal("lost remaining time")
	}
}

func TestRollCheckCombat(t *testing.T) {
	f := checkFixture(t, checkExample(t), true, 12, 11, 4)
	s, ss, scene := f.server, f.session, f.sceneA
	s.mu.Lock()
	defer s.mu.Unlock()
	scene.Initiative.Entries = []maptools.InitiativeEntry{{TokenID: "token-a", Score: 20}, {TokenID: "guard", Score: 10}}
	send := func(who string, c Command) {
		t.Helper()
		viewer := &peer{session: ss.ID, member: ss.Members[who], sceneID: scene.ID, out: make(chan any, 64)}
		c.SceneID, c.BattleContext, c.ActionGeneration = scene.ID, ss.combatContext(), ss.ActionGeneration
		s.command(ss, viewer, c)
		if receipt := ss.Receipts[who+":"+c.Client]; receipt.Error != "" || receipt.Seq != c.Seq {
			t.Fatalf("combat receipt: %+v", receipt)
		}
	}
	send("gm", Command{Type: "initiativeUpdate", Client: "turn", Seq: 1, InitiativeCommand: &maptools.InitiativeCommand{Operation: "start"}})
	send("alice", Command{Type: "actionExecute", Client: "act", Seq: 1, Action: checkRequest("duel")})
	root := ss.battle.Open
	if root == "" {
		t.Fatal("no combat lock")
	}
	answer := func(who, role, choice string, seq uint64) {
		t.Helper()
		view := checkViewFor(f, ss.PendingActions[root], who)
		if !view.BlocksTurn {
			t.Fatal("turn not blocked")
		}
		send(who, Command{Type: "actionExecute", Client: "act", Seq: seq, ActionStep: checkReply(t, view, role, choice)})
	}
	answer("alice", "actor", "", 2)
	answer("bob", "target", "", 1)
	answer("bob", "target", "keep", 2)
	answer("alice", "", "", 3)
	if ss.battle.Open != "" || ss.CharacterInstances["goblin"].ResourceCurrent["hp"].Integer() != 15 || ss.CharacterInstances["hero"].ResourceCurrent["effort"].Integer() != 0 || len(ss.battle.Order) != 1 {
		t.Fatal("combat history not atomic")
	}
}

func TestRollCheckSocketReplayAndRestart(t *testing.T) {
	f := checkFixture(t, checkExample(t), true, 12)
	a, b := actionConnection(t, f, f.alice), actionConnection(t, f, f.bob)
	start := actionCommandWire{Type: "actionExecute", SceneID: f.sceneA.ID, Client: "alpha", Seq: 1, Action: checkRequest("duel")}
	sendCommand(t, a, start)
	event := actionACK(t, a, false)
	id := event.WorkflowID
	view := func(who string) *actionProgressView {
		f.server.mu.Lock()
		defer f.server.mu.Unlock()
		return checkViewFor(f, f.session.PendingActions[id], who)
	}
	reply := func(client string, seq uint64, in *actionStepRequest) actionCommandWire {
		return actionCommandWire{Type: "actionExecute", SceneID: f.sceneA.ID, Client: client, Seq: seq, ActionStep: in}
	}
	one := reply("alpha", 2, checkReply(t, view("alice"), "actor", ""))
	two := reply("bravo", 1, checkReply(t, view("bob"), "target", ""))
	sendCommand(t, a, one)
	first := actionACK(t, a, false)
	if first.Roll != nil || len(first.NamedRolls) > 0 {
		t.Fatal("early dice event")
	}
	a.Close()
	b.Close()
	f.host.Close()
	restart := func(values ...int) {
		f.server = testServer(t, f.root)
		f.session = f.server.sessions[f.session.ID]
		f.sceneA = f.session.Scenes["scene-a"]
		f.rng = &deterministicDiceRNG{values: values, failAt: -1}
		f.server.rollService = NewRollService(f.rng)
		f.host = httptest.NewServer(f.server.routes())
		t.Cleanup(f.host.Close)
	}
	restart(11, 15, 15)
	b = actionConnection(t, f, f.bob)
	tab := actionConnection(t, f, f.bob)
	sendCommand(t, b, two)
	actionACK(t, b, false)
	sendCommand(t, tab, reply("other", 1, two.ActionStep))
	if ack := read(t, tab, "ack"); string(ack["error"]) == `""` {
		t.Fatal("duplicate tab")
	}
	retry := reply("bravo", 2, checkReply(t, view("bob"), "target", "reroll"))
	if err := setWriteFailure(f.root, true); err != nil {
		t.Fatal(err)
	}
	sendCommand(t, b, retry)
	read(t, b, "saveError")
	if err := setWriteFailure(f.root, false); err != nil {
		t.Fatal(err)
	}
	if checkReply(t, view("bob"), "target", "reroll").RequestID != retry.ActionStep.RequestID {
		t.Fatal("lost decision on rollback")
	}
	sendCommand(t, b, retry)
	last := actionACK(t, b, false)
	if last.NamedRolls[0].Check.Sides[1].Total != 19 {
		t.Fatal("retry after rollback")
	}
	b.Close()
	tab.Close()
	f.host.Close()
	restart()
	b = actionConnection(t, f, f.bob)
	sendCommand(t, b, retry)
	if got := actionACK(t, b, true); got.ExecutionID != last.ExecutionID || f.rng.next != 0 || len(f.session.PendingActions) != 0 || f.session.CharacterInstances["goblin"].ResourceCurrent["luck"].Integer() != 0 {
		t.Fatal("not idempotent after restart")
	}
}

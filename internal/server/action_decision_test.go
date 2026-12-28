package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	defs "planar/internal/definition"
)

const opposingExample = `
[stat.hp]
name = "Устойчивость"
default = 20
resource = true

[action.debate]
name = "Спор"
target = "select(character)"
spatial = false
steps = [
 {id="target", kind="target", next="roll"},
 {id="roll", kind="roll", name="Довод", formula="1d20", roll_info={kind="social",tags=["persuasion"],face=true}, check={role="actor",versus="1d20",opponent="Ответ",tie="target",reveal="together",success="won",opponent_result="defense"}, next="compare"},
 {id="compare",kind="branch",locals={margin={type="number",formula="result.roll - result.defense"}},cases=[{id="win",name="Победа",when="result.won AND local.margin > 0",next="apply_win"}, {id="loss",name="Ответ сильнее",when="local.margin < 0",next="apply_loss"}],otherwise={id="tie",name="Равенство",next="apply_tie"}},
 {id="apply_win", kind="apply",apply={path="target.stat.hp.current",formula="value - local.margin"},next="done"},
 {id="apply_loss",kind="apply",apply={path="actor.stat.hp.current",formula="value + local.margin"},next="done"},
 {id="apply_tie",kind="apply",apply=[{path="actor.stat.hp.current",formula="value - 1"},{path="target.stat.hp.current",formula="value - 1"}],next="done"},
 {id="done",kind="finish"}
]

[character.hero]
name = "Инициатор"
actions = ["action.debate"]

[character.goblin]
name = "Собеседник"
`

func unplaceOpponents(f diceCommandFixture) {
	for _, c := range []struct{ id, owner string }{{"hero", "alice"}, {"goblin", "bob"}} {
		instance := f.session.CharacterInstances[c.id]
		instance.UnplacedOwnerIDs = []string{c.owner}
		f.session.CharacterInstances[c.id] = instance
	}
	for _, scene := range f.session.Scenes {
		for tokenID, token := range scene.Tokens {
			if token.CharacterInstanceID == "hero" || token.CharacterInstanceID == "goblin" {
				delete(scene.Tokens, tokenID)
			}
		}
		scene.rebuildRuntime()
	}
	rebuildCharacterReferences(f.session)
}

func TestActionOpposingResultsWithoutTokens(t *testing.T) {
	for _, tc := range []struct {
		actor, target         int
		actorLoss, targetLoss int64
	}{
		{18, 13, 0, 5}, {18, 19, 1, 0}, {18, 18, 1, 1},
		{5, 3, 0, 2}, {3, 5, 2, 0}, {3, 3, 1, 1},
	} {
		for _, bilateral := range []bool{false, true} {
			t.Run(fmt.Sprintf("%d_%d_%v", tc.actor, tc.target, bilateral), func(t *testing.T) {
				src := opposingExample
				if !bilateral {
					src = strings.Replace(src, `next="apply_loss"`, `next="no_reply"`, 1)
					src = strings.Replace(src, `{id="apply_loss",kind="apply",apply={path="actor.stat.hp.current",formula="value + local.margin"},next="done"},`, `{id="no_reply",kind="finish"},`, 1)
					src = strings.Replace(src, `{id="apply_tie",kind="apply",apply=[{path="actor.stat.hp.current",formula="value - 1"},{path="target.stat.hp.current",formula="value - 1"}],next="done"},`, `{id="apply_tie",kind="finish"},`, 1)
				}
				f := checkFixture(t, src, true, tc.actor-1, tc.target-1)
				unplaceOpponents(f)
				req := checkRequest("debate")
				req.ActorTokenID, req.TargetTokenID = "", ""
				p := checkCommand(t, f, "alice", req, nil)
				p = checkCommand(t, f, "alice", nil, checkReply(t, checkViewFor(f, p, "alice"), "actor", ""))
				if len(p.Results) != 0 || checkViewFor(f, p, "bob").Check.Sides[0].Result != nil {
					t.Fatal("the first reply published unfinished totals")
				}
				p = checkCommand(t, f, "bob", nil, checkReply(t, checkViewFor(f, p, "bob"), "target", ""))
				if p.Results["roll"].Text != fmt.Sprint(tc.actor) || p.Results["defense"].Text != fmt.Sprint(tc.target) ||
					p.Locals["margin"].Text != fmt.Sprint(tc.actor-tc.target) || p.Rolls[0].Check.Sides[0].Info.Natural != tc.actor {
					t.Fatal(p.Results, p.Locals, p.Rolls)
				}
				losses := []int64{tc.actorLoss, tc.targetLoss}
				if !bilateral {
					losses[0] = 0
					if tc.actor == tc.target {
						losses[1] = 0
					}
				}
				for i, id := range []string{"hero", "goblin"} {
					hp := f.session.CharacterInstances[id].ResourceCurrent["hp"]
					if losses[i] != 0 && hp.Integer() != 20-losses[i] || losses[i] == 0 && hp.Type() != "" {
						t.Fatal(id, hp, losses)
					}
				}
			})
		}
	}
}

func TestActionOpposingResultsWithoutTokensOverSocket(t *testing.T) {
	f := checkFixture(t, opposingExample, true, 4, 2)
	f.server.mu.Lock()
	unplaceOpponents(f)
	f.server.dirty = true
	err := f.server.saveLocked()
	f.server.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	a, b := actionConnection(t, f, f.alice), actionConnection(t, f, f.bob)
	defer a.Close()
	defer b.Close()
	req := checkRequest("debate")
	req.ActorTokenID, req.TargetTokenID = "", ""
	cmd := actionCommandWire{Type: "actionExecute", SceneID: f.sceneA.ID, Client: "debate-actor", Seq: 1, Action: req}
	sendCommand(t, a, cmd)
	start := actionACK(t, a, false)
	view := func(who string) *actionProgressView {
		f.server.mu.Lock()
		defer f.server.mu.Unlock()
		return checkViewFor(f, f.session.PendingActions[start.WorkflowID], who)
	}
	cmd.Seq, cmd.Action, cmd.ActionStep = 2, nil, checkReply(t, view("alice"), "actor", "")
	sendCommand(t, a, cmd)
	if first := actionACK(t, a, false); len(first.NamedRolls) != 0 {
		t.Fatal("first reply disclosed the dice")
	}
	cmd.Client, cmd.Seq, cmd.ActionStep = "debate-target", 1, checkReply(t, view("bob"), "target", "")
	sendCommand(t, b, cmd)
	end := actionACK(t, b, false)
	if len(end.NamedRolls) != 1 || end.NamedRolls[0].Check.Sides[0].Total != 5 || end.NamedRolls[0].Check.Sides[1].Total != 3 {
		t.Fatal("comparison missing from journal", end)
	}
	sendCommand(t, b, cmd)
	if replay := actionACK(t, b, true); replay.ExecutionID != end.ExecutionID {
		t.Fatal("reply was repeated")
	}
}

func TestActionAcceptedFaceReplacement(t *testing.T) {
	for _, tc := range []struct {
		formula, mode, choice string
		draws                 []int
		want, index           int
	}{
		{"1d20 + 5", "replace", "reroll", []int{7, 13}, 19, 1},
		{"1d20 + 5", "replace", "keep", []int{7, 13}, 13, 1},
		{"min(1d20, 1d20) + 5", "replace", "reroll", []int{12, 7, 3}, 9, 2},
	} {
		src := strings.Replace(opposingExample, `formula="1d20", roll_info`, `formula="`+tc.formula+`", roll_info`, 1)
		src = strings.Replace(src, `opponent_result="defense"`, `opponent_result="defense", reroll={role="actor",mode="`+tc.mode+`",when="always"}`, 1)
		f := checkFixture(t, src, true, append(append([]int{}, tc.draws[:len(tc.draws)-1]...), append([]int{5}, tc.draws[len(tc.draws)-1])...)...)
		p := checkCommand(t, f, "alice", checkRequest("debate"), nil)
		p = checkCommand(t, f, "alice", nil, checkReply(t, checkViewFor(f, p, "alice"), "actor", ""))
		p = checkCommand(t, f, "bob", nil, checkReply(t, checkViewFor(f, p, "bob"), "target", ""))
		if p.Results["roll"].Text != "" {
			t.Fatal("preliminary total published")
		}
		p = checkCommand(t, f, "alice", nil, checkReply(t, checkViewFor(f, p, "alice"), "actor", tc.choice))
		side := p.Rolls[0].Check.Sides[0]
		if side.Total != int64(tc.want) || side.Info.Index != tc.index || side.Info.Modifier != 5 ||
			p.Locals["margin"].Text != fmt.Sprint(tc.want-6) {
			t.Fatal(side, p.Locals)
		}
		if err := side.acceptReplacement(20, "replace"); err == nil && tc.choice != "keep" {
			t.Fatal("second replacement accepted")
		}
	}
}

func TestWorkingDNDForeignAttack(t *testing.T) {
	base := newDiceCommandFixture(t)
	rs := loadWorkingDND(t, base)
	for _, tc := range []struct {
		actor, action string
		dice          []int
		hp            int64
		npc, miss     bool
	}{
		{"mira", "bolt", []int{9, 3, 3, 4, 4}, 20, false, false},
		{"mira", "bolt", []int{9, 3, 3, 4, 4}, 20, true, false},
		{"mira", "bolt", []int{0}, 38, false, true},
		{"wolf", "bite", []int{14, 2}, 33, false, false},
		{"zombie", "slam", []int{14, 2}, 34, false, false},
		{"harpy", "claw", []int{14, 2, 2}, 31, false, false},
	} {
		t.Run(tc.action, func(t *testing.T) {
			f := newDiceCommandFixture(t)
			s, ss, sc := f.server, f.session, f.sceneA
			s.mu.Lock()
			defer s.mu.Unlock()
			ss.AppearancePacks = base.session.AppearancePacks
			reg := r1Install(t, f, rs, tc.actor, "harpy")
			preset := reg.Presets["harpy"]
			foe, err := reg.newCharacterInstance("foe", &preset)
			if err != nil {
				t.Fatal(err)
			}
			ss.CharacterInstances["foe"] = foe
			token := sc.Tokens["victim"]
			token.CharacterInstanceID, token.OwnerIDs = "foe", []string{"bob"}
			if tc.npc {
				token.OwnerIDs = nil
			}
			token.X = sc.Tokens["token-a"].X + 5
			sc.Tokens[token.ID] = token
			sc.rebuildRuntime()
			rebuildCharacterReferences(ss)
			dndStartCombat(t, f)
			f.rng.values = tc.dice
			req := &ActionExecutionRequest{ActionID: tc.action, ModeID: "use", CharacterID: tc.actor, ActorTokenID: "token-a", TargetTokenID: "victim", Target: &ActionInstanceRef{CharacterID: "foe"}}
			actor := dndPeer(ss, sc, "alice", "token-a")
			if !tc.miss {
				for _, forge := range []func(*ActionExecutionRequest){
					func(r *ActionExecutionRequest) { r.ActorTokenID = "victim" },
					func(r *ActionExecutionRequest) { r.TargetTokenID = "token-a" },
					func(r *ActionExecutionRequest) { r.Target = &ActionInstanceRef{CharacterID: "harpy"} },
					func(r *ActionExecutionRequest) { r.SourceID = "mace_one" },
				} {
					bad := *req
					forge(&bad)
					if m, err := r1Prepare(f, "alice", &bad, nil); m != nil || err == nil || f.rng.next != 0 || len(ss.ActionHistory) != 0 {
						t.Fatalf("forged request reached a roll or payment: %+v", bad)
					}
				}
			}
			cmd := dndActionCommand(ss, sc, "foreign", 1, req)
			s.command(ss, actor, cmd)
			s.command(ss, actor, cmd)
			check := func(live *Session) {
				t.Helper()
				if len(live.ActionHistory) < 2 {
					t.Fatal(live.Receipts)
				}
				last := live.ActionHistory[len(live.ActionHistory)-1]
				wantEntries := 2 // payment and result
				if tc.action != "bolt" {
					wantEntries++ // the public action also acknowledges its completed each call
					hit := live.ActionHistory[1]
					if hit.ActionID != "natural_strike" || hit.CallStep != "attack" ||
						hit.WorkflowID != last.WorkflowID || hit.WorkflowState != "completed" || len(hit.Messages) != 1 ||
						len(hit.NamedRolls) != 2 || last.Roll != nil || len(last.Messages) != 0 || last.ActionID != tc.action {
						t.Fatal("expected one result in the shared attack body", hit.ActionID, hit.Messages)
					}
				}
				paid := live.CharacterInstances[tc.actor].ResourceCurrent
				victim := live.CharacterInstances["foe"]
				state := mustEffectiveCharacter(t, victim, &preset, reg)
				guiding := state.Stats["guiding"].Boolean()
				wantMark := tc.action == "bolt" && !tc.miss
				if len(live.ActionHistory) != wantEntries || last.WorkflowState != "completed" || f.rng.next != len(tc.dice) || paid["act"].Integer() != 0 || len(live.PendingActions) != 0 ||
					guiding != wantMark || victim.hasAddressedEffect("bolt_mark", ActionInstanceRef{CharacterID: tc.actor}) != wantMark ||
					len(victim.TimedEffects) > 1 || state.Stats["prone"].Boolean() != (tc.action == "bite") ||
					state.Resources["hp"].Current.Integer() != tc.hp || live.CharacterInstances["harpy"].ResourceCurrent["hp"].Type() != "" {
					t.Errorf("unexpected attack result: %v %v", last.WorkflowNote, last.Messages)
				}
				if tc.action == "bolt" {
					first := live.ActionHistory[0]
					var payment actionDetails
					if json.Unmarshal(first.Details, &payment) != nil || first.WorkflowState != "checkpoint" || first.WorkflowID != last.WorkflowID ||
						len(payment.Changes) != 2 || payment.Changes[0].Field != "stat.act.current" || payment.Changes[0].Before.Integer() != 1 ||
						payment.Changes[1].Field != "stat.slots.current" || payment.Changes[1].Before.Integer() != 2 ||
						paid["slots"].Integer() != 1 || !tc.miss && !strings.Contains(strings.Join(last.Messages, " "), "Атака 15, лучистый урон 18") {
						t.Error("wrong spell cost or damage", last.Messages)
					}
				}
			}
			check(ss)
			if !tc.miss {
				check(testServer(t, f.root).sessions[ss.ID])
			}
		})
	}
}

func TestWorkingDNDEmpyreanDecision(t *testing.T) {
	for _, choice := range []string{"shocked", "extra", "resistance", "timeout", "transfer", "nested", "manual_range", "stable_target", "stable_close"} {
		t.Run(choice, func(t *testing.T) {
			f := newDiceCommandFixture(t)
			action := "empyrean_strike"
			rs := loadWorkingDND(t, f, func(source string) string {
				if choice != "nested" {
					return source
				}
				action = "empyrean_wrapper"
				start := strings.Index(source, "[action.empyrean_strike]")
				source = source[:start] + strings.Replace(source[start:], "cost={act=1}", "cost={}", 1)
				source = strings.Replace(source, `actions = ["action.empyrean_strike"]`, `actions = ["action.empyrean_strike","action.empyrean_wrapper"]`, 1)
				return source + `
[action.empyrean_wrapper]
name = "Удар"
target = "select(character)"
range = {formula="10", unit="ft"}
spatial_category = "melee"
modes.use = {name="Выполнить", cost={act=1}}
steps = [
 {id="target", kind="target", next="strike"},
 {id="strike", kind="call", name="Удар", source="none", target="same", commit="each", candidates=[{id="run", action="action.empyrean_strike", mode="use"}], next="done"},
 {id="done", kind="finish"}
]
`
			})
			reg := r1Install(t, f, rs, "empyrean", "empyrean")
			preset := reg.Presets["empyrean"]
			foe, err := reg.newCharacterInstance("foe", &preset)
			if err != nil {
				t.Fatal(err)
			}
			f.session.CharacterInstances[foe.ID] = foe
			target := f.sceneA.Tokens["victim"]
			target.CharacterInstanceID, target.OwnerIDs = "foe", []string{"bob"}
			actor := f.sceneA.Tokens["token-a"]
			target.X, target.Y = actor.X+1, actor.Y
			stable := choice == "stable_target" || choice == "stable_close"
			if choice == "stable_target" {
				target.X = actor.X + 8
			}
			f.sceneA.Tokens[target.ID] = target
			f.sceneA.rebuildRuntime()
			rebuildCharacterReferences(f.session)
			if stable {
				foe = WithStatOverride(MaterializeCharacter(foe, &preset, reg), "level", defs.IntegerStatValue(1))
				f.session.CharacterInstances[foe.ID] = WithStatOverride(foe, "good", defs.IntegerStatValue(3))
				r1Resource(f, foe.ID, "hp", 0)
			}
			dndStartCombat(t, f)
			f.rng.values = []int{14, 4, 4, 4, 5}
			if choice == "stable_close" {
				// Advantage and a close critical hit. Eight damage dice total 21.
				f.rng.values = []int{0, 14, 0, 0, 0, 0, 3, 3, 3, 4}
			}
			req := &ActionExecutionRequest{ActionID: action, CharacterID: "empyrean", ModeID: "use", ActorTokenID: "token-a", Target: &ActionInstanceRef{CharacterID: "foe"}, TargetTokenID: "victim"}
			if choice == "manual_range" {
				testDNDEmpyreanManualRange(t, f, req, actor, target)
				return
			}
			p := checkCommand(t, f, "alice", req, nil)
			if stable {
				distance := "beyond"
				if choice == "stable_close" {
					distance = "clear"
				}
				p = checkCommand(t, f, "alice", nil, checkReply(t, checkViewFor(f, p, "alice"), "", distance))
			}
			view := checkViewFor(f, p, "bob")
			observer := checkViewFor(f, p, "alice")
			active := activeActionProgress(p)
			if active.Decision == nil || active.Rolls[len(active.Rolls)-1].Total != "31" || view == nil || len(view.Options) != 2 ||
				observer.CanContinue || len(observer.Options) != 0 || f.session.CharacterInstances["empyrean"].ResourceCurrent["act"].Integer() != 0 {
				t.Fatal("invalid address or payment", p, view, observer)
			}
			in := checkReply(t, view, "", "extra")
			if _, err := r1Prepare(f, "alice", nil, in); err == nil {
				t.Fatal("initiator answered")
			}
			data, _ := json.Marshal(p)
			var restored actionProgress
			if err := json.Unmarshal(data, &restored); err != nil {
				t.Fatal(err)
			}
			f.session.PendingActions[p.ID] = &restored
			if err := validatePendingActions(f.session); err != nil {
				t.Fatal(err)
			}
			switch choice {
			case "timeout":
				restored.Decision.Deadline = time.Now().Add(-time.Second)
				f.server.expireSessionActions(f.session, time.Now())
			case "transfer":
				target.OwnerIDs = []string{"alice"}
				f.sceneA.Tokens[target.ID] = target
				if _, err := r1Prepare(f, "bob", nil, in); err == nil {
					t.Fatal("former owner answered")
				}
				p = checkCommand(t, f, "alice", nil, checkReply(t, checkViewFor(f, &restored, "alice"), "", "shocked"))
			default:
				selected := choice
				switch selected {
				case "nested":
					selected = "shocked"
				case "resistance":
					// The defender gains resistance while choosing. Round once on 31 + 21.
					f.session.CharacterInstances[foe.ID] = WithStatOverride(MaterializeCharacter(foe, &preset, reg), "damage_resistance", defs.StringStatValue("дробящий"))
					selected = "extra"
				case "stable_target", "stable_close":
					selected = "extra"
				}
				p = checkCommand(t, f, "bob", nil, checkReply(t, checkViewFor(f, &restored, "bob"), "", selected))
			}
			if _, err := r1Prepare(f, "bob", nil, in); err == nil {
				t.Fatal("second tab repeated the choice")
			}
			foe = f.session.CharacterInstances["foe"]
			want := int64(282)
			if choice == "extra" {
				want = 261
			} else if choice == "resistance" {
				want = 287
			}
			if stable {
				want = 0
				failures := int64(1)
				if choice == "stable_close" {
					failures = 2
				}
				state := mustEffectiveCharacter(t, foe, &preset, reg)
				if state.Stats["stable"].Boolean() || state.Stats["good"].Integer() != 0 || state.Stats["bad"].Integer() != failures {
					t.Fatal("damage did not clear stability and add a death-save failure", state.Stats)
				}
			}
			if foe.ResourceCurrent["hp"].Integer() != want || (len(foe.TimedEffects) == 1) != (choice != "extra" && choice != "resistance" && !stable) ||
				f.session.CharacterInstances["empyrean"].ResourceCurrent["act"].Integer() != 0 ||
				f.rng.next != len(f.rng.values) || len(f.session.PendingActions) != 0 {
				t.Fatal(choice, foe.ResourceCurrent, foe.TimedEffects, f.rng.next, p.Status)
			}
			if choice == "shocked" {
				now := time.Now()
				for i, wantEffects := range []int{1, 1, 0} {
					if err := stage81Initiative(t, f, "gm", f.sceneA, "shock-expiry", uint64(i+1), "next", "", now); err != "" {
						t.Fatal(err)
					}
					if got := len(f.session.CharacterInstances[foe.ID].TimedEffects); got != wantEffects {
						t.Fatalf("after transition %d: effects = %d, want %d", i+1, got, wantEffects)
					}
				}
			}
		})
	}
}

func testDNDEmpyreanManualRange(t *testing.T, f diceCommandFixture, req *ActionExecutionRequest, actor, target Token) {
	t.Helper()
	f.session.CombatSettings.ActionRollMode = "manual"
	setDistance := func(feet float64) {
		target.X = actor.X + feet
		f.sceneA.Tokens[target.ID] = target
		f.sceneA.rebuildRuntime()
	}
	setDistance(24.94)
	if commit, err := r1Prepare(f, "alice", req, nil); err != errActionOutOfRange || commit != nil ||
		f.rng.next != 0 || f.session.CharacterInstances[req.CharacterID].ResourceCurrent["act"].Integer() != 1 {
		t.Fatalf("out-of-range strike was not rejected before spending or rolling: %v", err)
	}
	setDistance(10)
	p := checkCommand(t, f, "alice", req, nil)
	p = checkCommand(t, f, "alice", nil, checkReply(t, checkViewFor(f, p, "alice"), "", ""))
	if p.StepID != "damage" || f.rng.next != 1 {
		t.Fatal("strike at 10 feet did not reach the manual damage roll", p.StepID, f.rng.next)
	}
	view := checkViewFor(f, p, "alice")
	if view.TargetTokenID != req.TargetTokenID || view.TargetName != "Эмпиреец" {
		t.Fatal("incorrect locked target in the damage HUD", view.TargetTokenID, view.TargetName)
	}
	setDistance(24.94)
	commit, err := r1Prepare(f, "alice", nil, checkReply(t, checkViewFor(f, p, "alice"), "", ""))
	if err != nil || commit == nil || commit.progress.Status != "interrupted" || commit.entry.WorkflowNote != errActionOutOfRange.Error() || f.rng.next != 1 {
		t.Fatalf("hit continued into damage after target moved out of range: %v, %v", commit, err)
	}
}

func TestActionOpponentResultValidation(t *testing.T) {
	for _, substitution := range [][2]string{
		{`opponent_result="defense"`, `opponent_result="won"`},
		{`opponent_result="defense"`, `opponent_result="roll"`},
		{`result.defense`, `result.missing`},
		{`next="roll"},`, `next="compare"},`},
		{`versus="1d20",opponent="Ответ",tie="target",reveal="together"`, `threshold="10"`},
		{`formula="1d20", roll_info=`, `formula="2d20", roll_info=`},
	} {
		source := strings.Replace(opposingExample, substitution[0], substitution[1], 1)
		if source == opposingExample {
			t.Fatal("test did not change formula", substitution)
		}
		if _, err := ParseRulesetTOML([]byte(source)); err == nil {
			t.Fatal("accepted invalid expression", substitution)
		}
	}
}

func TestWorkingDNDTargetAdmission(t *testing.T) {
	f := newDiceCommandFixture(t)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	rs := loadWorkingDND(t, f)
	reg := r1Install(t, f, rs, "mira", "iska")
	foe := f.sceneA.Tokens["victim"]
	foe.OwnerIDs = []string{"bob"}
	actor := f.sceneA.Tokens["token-a"]
	foe.X, foe.Y = actor.X+1, actor.Y
	f.sceneA.Tokens[foe.ID] = foe
	other := foe
	other.ID, other.CharacterInstanceID, other.X = "other", "radan", actor.X+2
	f.sceneA.Tokens[other.ID] = other
	far := foe
	far.ID, far.X = "far", actor.X+6
	f.sceneA.Tokens[far.ID] = far
	f.sceneA.rebuildRuntime()
	rebuildCharacterReferences(f.session)
	dndStartCombat(t, f)
	f.rng.values = []int{14, 2, 4}
	ss := f.session
	peer := dndPeer(ss, f.sceneA, "alice", "token-a")
	req := &ActionExecutionRequest{ActionID: "heroes.aid", CharacterID: "mira", ActorTokenID: "token-a", ModeID: "use"}
	checkTargets := func(want string) {
		t.Helper()
		ids, _ := checkPicker(t, f.server, ss, peer, Command{SceneID: f.sceneA.ID, Action: req})
		if want == "" && len(ids) != 0 || want != "" && (len(ids) != 1 || ids[0] != want) {
			t.Fatalf("expected only %q, got %v", want, ids)
		}
	}
	checkTargets("")
	r1Resource(f, "radan", "hp", 0)
	checkTargets("other")
	r1Resource(f, "radan", "hp", 1)
	r1Resource(f, "iska", "hp", 0)
	checkTargets("victim")
	aid := *req
	aid.Target, aid.TargetTokenID = &ActionInstanceRef{CharacterID: "iska"}, "far"
	if _, err := r1Prepare(f, "alice", &aid, nil); err == nil || f.rng.next != 0 || ss.CharacterInstances["mira"].ResourceCurrent["act"].Integer() != 1 {
		t.Fatal("distant token consumed action or rolled", err)
	}
	aid.TargetTokenID = "victim"
	// A preview cannot reserve the actor's action or the target's eligibility.
	r1Resource(f, "mira", "act", 0)
	if _, err := r1Prepare(f, "alice", &aid, nil); err == nil || f.rng.next != 0 || ss.CharacterInstances["mira"].ResourceCurrent["act"].Integer() != 0 {
		t.Fatal("stale price", err)
	}
	r1Resource(f, "mira", "act", 1)
	r1Resource(f, "iska", "hp", 1)
	if _, err := r1Prepare(f, "alice", &aid, nil); err == nil || f.rng.next != 0 || ss.CharacterInstances["mira"].ResourceCurrent["act"].Integer() != 1 {
		t.Fatal("stale eligibility", err)
	}
	r1Resource(f, "iska", "hp", 0)
	if p := checkCommand(t, f, "alice", &aid, nil); p.Status != "completed" || f.rng.next != 1 ||
		ss.CharacterInstances["iska"].ResourceCurrent["hp"].Integer() != 0 || ss.CharacterInstances["mira"].ResourceCurrent["act"].Integer() != 0 {
		t.Fatal("stabilization did not leave the target stable at zero hit points", p.Status)
	}
	checkTargets("")
	status := func() *CombatStatus {
		c := ss.CharacterInstances["iska"]
		preset := reg.Presets[c.PresetID]
		return combatStatusFor(ss.tokenStateRules(reg), mustEffectiveCharacter(t, c, &preset, reg))
	}
	if stable := status(); stable == nil || stable.Label != "Стабилен" {
		t.Fatal("stable condition missing at zero hit points", stable)
	}
	r1Resource(f, "iska", "hp", 1)
	if healed := status(); healed != nil && healed.Label == "Стабилен" {
		t.Fatal("stability remained visible after restoring hit points", healed)
	}
	r1Resource(f, "iska", "hp", 0)
	r1Resource(f, "mira", "act", 1)
	reject := func(id string) {
		t.Helper()
		attempt := *req
		attempt.ActionID, attempt.Target, attempt.TargetTokenID = id, &ActionInstanceRef{CharacterID: "iska"}, "victim"
		if _, err := r1Prepare(f, "alice", &attempt, nil); err == nil ||
			!strings.Contains(err.Error(), errActionTargetRejected.Error()) || f.rng.next != 1 ||
			ss.CharacterInstances["mira"].ResourceCurrent["act"].Integer() != 1 {
			t.Fatal("invalid target consumed action or rolled", id, err)
		}
	}
	reject("heroes.aid")
	reject("spare")
	ss.CharacterInstances["iska"] = WithStatOverride(ss.CharacterInstances["iska"], "bad", defs.IntegerStatValue(3))
	reject("cure")
	reject("word")
	// A manual hit point edit must not conceal three failed death saves.
	r1Resource(f, "iska", "hp", 1)
	reject("cure")
	reject("word")
	if ss.CharacterInstances["mira"].ResourceCurrent["slots"].Type() != "" {
		t.Fatal("invalid target consumed slot")
	}
	r1Resource(f, "iska", "hp", 0)
	ss.CharacterInstances["iska"] = WithStatOverride(ss.CharacterInstances["iska"], "bad", defs.IntegerStatValue(0))
	req.ActionID, req.Target, req.TargetTokenID = "cure", &ActionInstanceRef{CharacterID: "iska"}, "victim"
	p := checkCommand(t, f, "alice", req, nil)
	if p.Status != "completed" || f.rng.next != 3 || ss.CharacterInstances["iska"].ResourceCurrent["hp"].Integer() <= 0 ||
		ss.CharacterInstances["mira"].ResourceCurrent["slots"].Integer() != 1 {
		t.Fatal("valid healing did not spend exactly one slot", p, ss.CharacterInstances["mira"].ResourceCurrent)
	}
	t.Run("inspiration", func(t *testing.T) {
		testDNDInspirationAdmission(t, rs)
	})
}

func testDNDInspirationAdmission(t *testing.T, rs RulesetSnapshot) {
	f := newDiceCommandFixture(t)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	r1Install(t, f, rs, "linn", "iska")
	target := f.sceneA.Tokens["victim"]
	target.OwnerIDs = []string{"bob"}
	f.sceneA.Tokens[target.ID] = target
	f.sceneA.rebuildRuntime()
	dndStartCombat(t, f)
	r1Resource(f, "linn", "bard", 2)
	req := &ActionExecutionRequest{ActionID: "inspire", CharacterID: "linn", ModeID: "use", ActorTokenID: "token-a",
		Target: &ActionInstanceRef{CharacterID: "iska"}, TargetTokenID: "victim"}
	self := *req
	self.Target, self.TargetTokenID = &ActionInstanceRef{CharacterID: "linn"}, "token-a"
	if _, err := r1Prepare(f, "alice", &self, nil); !strings.Contains(fmt.Sprint(err), errActionTargetRejected.Error()) {
		t.Fatal("self was allowed as an inspiration target", err)
	}
	checkCommand(t, f, "alice", req, nil)
	r1Resource(f, "linn", "bonus", 1)
	if _, err := r1Prepare(f, "alice", req, nil); !strings.Contains(fmt.Sprint(err), errActionTargetRejected.Error()) ||
		f.session.CharacterInstances["linn"].ResourceCurrent["bard"].Integer() != 1 {
		t.Fatal("second inspiration was allowed or first charged incorrectly", err)
	}
}

func TestActionAddressedChoiceRequotesPrice(t *testing.T) {
	const definition = `
[stat.luck]
default = 2
resource = true

[action.consequence]
name = "Выбор последствия"
target = "select(character)"
steps = [
 {id="target",kind="target",next="choose"},
 {id="choose",kind="choice",name="Ответ",decision={role="target",fallback="free"},options=[
   {id="free",name="Обычный исход",next="done"},
   {id="pay",name="Потратить удачу",cost={luck=1},when="target.stat.hp.current > 5",next="done"},
   {id="secret",name="Скрытый исход",when="target.stat.hp.current < 0",next="done"}
 ]},
 {id="done",kind="finish"}
]
`
	source := strings.Replace(opposingExample, `actions = ["action.debate"]`, `actions = ["action.debate","action.consequence"]`, 1) + definition
	for _, stale := range []bool{false, true} {
		f := checkFixture(t, source, false)
		p := checkCommand(t, f, "alice", checkRequest("consequence"), nil)
		view := checkViewFor(f, p, "bob")
		if view == nil || len(view.Options) != 2 || len(view.Options[1].Cost) != 1 || view.Options[1].Cost[0].Amount != "1" {
			t.Fatal("incorrect visible quote", view)
		}
		input := checkReply(t, view, "", "pay")
		invalid := *input
		invalid.ChoiceID = "secret"
		if m, err := r1Prepare(f, "bob", nil, &invalid); m != nil || !errors.Is(err, errActionStepChoice) ||
			f.session.PendingActions[p.ID] != p || f.rng.next != 0 || f.session.CharacterInstances["goblin"].ResourceCurrent["luck"].Type() != "" {
			t.Fatal("an unoffered option consumed the pending choice", err)
		}
		if stale {
			r1Resource(f, "goblin", "luck", 0)
			p = checkCommand(t, f, "bob", nil, input)
			view = checkViewFor(f, p, "bob")
			if p.Status != "waiting" || len(view.Options) != 1 || view.Options[0].ID != "free" ||
				f.session.CharacterInstances["goblin"].ResourceCurrent["luck"].Integer() != 0 {
				t.Fatal("stale choice applied", p.Status, view)
			}
			p = checkCommand(t, f, "bob", nil, checkReply(t, view, "", "free"))
			if p.Results["choose"].Text != "free" {
				t.Fatal(p.Results)
			}
		} else {
			p = checkCommand(t, f, "bob", nil, input)
			if p.Results["choose"].Text != "pay" || f.session.CharacterInstances["goblin"].ResourceCurrent["luck"].Integer() != 1 {
				t.Fatal("wrong choice or payer", p.Results)
			}
		}
		if f.session.CharacterInstances["hero"].ResourceCurrent["luck"].Type() != "" {
			t.Fatal("charged initiator")
		}
	}
}

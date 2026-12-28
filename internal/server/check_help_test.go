package server

import (
	"encoding/json"
	"fmt"
	defs "planar/internal/definition"
	"strings"
	"testing"
	"time"

	"planar/internal/maptools"
)

const miraExample = `
[stat.response]
name="Реакция"
default=1
resource=true

[action.assist]
name="Помощь"
target="self"
cost={response=1}
reaction={trigger="check",only=true,targets="all",kind="attack",effect="bonus",bonus=4,early=true,radius=6,policies=["manual","ask","auto"],policy="ask",timeout=8}

[character.helper]
name="Мира"
actions=["action.assist"]
`

func helpExample(t *testing.T) string {
	source := strings.Replace(checkExample(t), `, reroll = { role = "actor", when = "always", mode = "best", resource = "luck", amount = 1 }`, "", 1)
	source = strings.ReplaceAll(source, `formula = "1d20 + stat.attack", check`, `formula = "1d20 + stat.attack", roll_info={kind="attack",face=true}, check`)
	return source + miraExample
}

func startHelpCombat(t *testing.T, f diceCommandFixture, helper, target string) {
	t.Helper()
	scene := f.sceneA
	scene.MapTools.Calibration = maptools.MapCalibration{MetersPerUnit: .1, CellSize: 5}
	token := scene.Tokens["token-a"]
	token.Name = f.session.CharacterInstances[token.CharacterInstanceID].Name
	scene.Tokens[token.ID] = token
	token.ID, token.CharacterInstanceID, token.Name, token.X, token.OwnerIDs = "seer", helper, f.session.CharacterInstances[helper].Name, token.X+8, []string{"bob"}
	scene.Tokens[token.ID] = token
	scene.rebuildRuntime()
	rebuildCharacterReferences(f.session)
	scene.Initiative.Entries = []maptools.InitiativeEntry{{TokenID: "token-a", Score: 20}, {TokenID: target, Score: 10}, {TokenID: "seer", Score: 5}}
	f.server.command(f.session, dndPeer(f.session, scene, "gm", "token-a"), Command{Type: "initiativeUpdate", Client: "turn", Seq: 1, SceneID: scene.ID, InitiativeCommand: &maptools.InitiativeCommand{Operation: "start"}})
	if scene.Initiative.Active != "token-a" {
		t.Fatal("combat", f.session.Receipts)
	}
}

func helpReply(t *testing.T, v *actionProgressView, choice string) *actionStepRequest {
	t.Helper()
	if v == nil || len(v.Help) == 0 || v.Help[0].RequestID == "" {
		t.Fatalf("missing help request %+v", v)
	}
	return &actionStepRequest{ExecutionID: v.ID, StepID: v.StepID, Version: v.Version, RequestID: v.Help[0].RequestID, ChoiceID: choice}
}

func setHelperPolicy(t *testing.T, f diceCommandFixture, action, mode string) {
	t.Helper()
	ss := f.session
	c := Command{Type: "characterReactionSet", CharacterID: f.sceneA.Tokens["seer"].CharacterInstanceID, ReactionPolicy: &reactionPolicyEdit{TokenID: "seer", ActionSource: ActionSource{ActionID: action}, Mode: mode}}
	if err := applyCharacterCommand(ss, ss.Members["bob"], f.sceneA.ID, c, newCharacterMutation(ss)); err != nil {
		t.Fatal(err)
	}
}

func TestReactionPolicies(t *testing.T) {
	for _, mode := range []string{"manual", "ask", "auto"} {
		for _, total := range []int{10, 11, 15} {
			t.Run(fmt.Sprint(mode, total), func(t *testing.T) {
				f := checkFixture(t, helpExample(t), false, total-5, 2)
				f.server.mu.Lock()
				defer f.server.mu.Unlock()
				startHelpCombat(t, f, "helper", "guard")
				setHelperPolicy(t, f, "assist", mode)
				p := checkCommand(t, f, "alice", checkRequest("lucky"), nil)
				if total == 11 && mode == "ask" {
					f.session.Members["watch"] = &Member{ID: "watch", Role: "player"}
					if checkViewFor(f, p, "watch") != nil || len(checkViewFor(f, p, "alice").Help) != 0 {
						t.Fatal("private invitation leaked")
					}
					v := checkViewFor(f, p, "bob")
					in := helpReply(t, v, "accept")
					if v.Check.Deadline-v.Check.ServerTime > 8000 || v.Help[0].Total != 11 {
						t.Fatal(v)
					}
					setHelperPolicy(t, f, "assist", "manual")
					p = checkCommand(t, f, "bob", nil, in)
					if _, err := f.server.prepareActionStep(f.session, dndPeer(f.session, f.sceneA, "bob", "seer"), Command{ActionStep: in, at: time.Now()}, "", ""); err == nil {
						t.Fatal("duplicate response")
					}
				}
				want := total
				if total == 11 && mode != "manual" {
					want = 15
				}
				if p.Status != "completed" || p.Results["aim"].Text != fmt.Sprint(want) || len(f.session.PendingActions) != 0 {
					t.Fatalf("%+v", p)
				}
				_, spent := f.session.CharacterInstances["helper"].ResourceCurrent["response"]
				if spent != (want != total) {
					t.Fatal("wrong payment", spent)
				}
			})
		}
	}
}

func TestEarlyHelp(t *testing.T) {
	for _, mode := range []string{"manual", "ask", "auto"} {
		t.Run(mode, func(t *testing.T) {
			f := checkFixture(t, helpExample(t), true, 11, 2)
			f.server.mu.Lock()
			defer f.server.mu.Unlock()
			startHelpCombat(t, f, "helper", "guard")
			setHelperPolicy(t, f, "assist", mode)
			p := checkCommand(t, f, "alice", checkRequest("lucky"), nil)
			shot := checkReply(t, checkViewFor(f, p, "alice"), "actor", "")
			for _, choice := range []string{"join", "withdraw", "join"} {
				p = checkCommand(t, f, "bob", nil, helpReply(t, checkViewFor(f, p, "bob"), choice))
				if (reservedReactionCosts(f.session, f.sceneA, "helper", "")["response"] == 1) != (choice == "join") {
					t.Fatal("reservation", choice)
				}
			}
			p = checkCommand(t, f, "alice", nil, shot)
			if p.Results["aim"].Text != "20" || len(p.Rolls[0].Check.Sides[0].Assistance) != 1 || p.StepID != "damage" {
				t.Fatal(p)
			}
		})
	}
}

func TestOracleWorkingDND(t *testing.T) {
	f := newDiceCommandFixture(t)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	rs := loadWorkingDND(t, f)
	for _, choice := range []string{"skip", "replace", "keep", "auto", "manual"} {
		r1Install(t, f, rs, "bandit", "radan")
		if f.session.CombatSceneID == "" {
			startHelpCombat(t, f, "cyclops_oracle", "victim")
		}
		f.session.CombatSettings.ActionRollMode = "automatic"
		f.rng.values = []int{7, 13, 1}
		if choice == "auto" || choice == "manual" {
			setHelperPolicy(t, f, "foresight", choice)
		}
		p := checkCommand(t, f, "alice", workingWeaponRequest(weaponCase{actor: "bandit", action: "crossbow", item: "crossbow", target: "radan"}), nil)
		if choice != "auto" && choice != "manual" {
			v := checkViewFor(f, p, "bob")
			accept := helpReply(t, v, "accept")
			if v.Help[0].Threshold != nil || v.Help[0].Face != 8 || f.rng.next != 1 {
				t.Fatal(v)
			}
			if choice == "skip" {
				accept.ChoiceID = choice
			}
			p = checkCommand(t, f, "bob", nil, accept)
			if choice != "skip" {
				after := checkViewFor(f, p, "bob")
				if after.Check.Deadline != v.Check.Deadline || after.Help[0].Alternative != 14 || f.rng.next != 2 {
					t.Fatal(after)
				}
				if err := validatePendingActions(f.session); err != nil {
					t.Fatal(err)
				}
				p = checkCommand(t, f, "bob", nil, helpReply(t, after, choice))
			}
		}
		if p.Status != "completed" {
			t.Fatal(choice, p)
		}
		paid := f.session.CharacterInstances["cyclops_oracle"].ResourceCurrent
		if _, ok := paid["reaction"]; ok != (choice != "manual" && choice != "skip") {
			t.Fatal(choice, paid)
		}
		found := false
		for _, e := range f.session.ActionHistory {
			for _, roll := range e.NamedRolls {
				if roll.Check != nil {
					d := roll.Check.Sides[0]
					if (d.Selected == 14) != (choice == "replace" || choice == "auto") || d.Total != int64(d.Selected)+d.Modifier {
						t.Fatal(choice, d)
					}
					found = true
				}
			}
		}
		if !found {
			t.Fatal("missing comparison")
		}
	}
}

func TestHelpValidation(t *testing.T) {
	for _, bad := range []string{
		`policy="once"`, `policy="ask",auto=true`, `policy="ask",modifier="1d6"`, `policy="ask",timeout=0`,
	} {
		src := strings.Replace(helpExample(t), `policy="ask",timeout=8`, bad, 1)
		if _, err := ParseRulesetTOML([]byte(src)); err == nil || !strings.Contains(err.Error(), "reaction") {
			t.Fatal(bad, err)
		}
	}
	src := strings.Replace(helpExample(t), `effect="bonus",bonus=4`, `effect="choose_die",sides=20`, 1)
	if _, err := ParseRulesetTOML([]byte(src)); err == nil || !strings.Contains(err.Error(), "strategy") {
		t.Fatal(err)
	}
	src = strings.Replace(helpExample(t), `,policy="ask"`, "", 1)
	if rs := r1Import(t, src); rs.actionPlans["assist"].reaction.Policy != "manual" {
		t.Fatal("missing manual default")
	}
}

func TestOracleKeptFace(t *testing.T) {
	for _, tc := range []struct {
		name, order   string
		dice          []int
		before, after int64
		selected      int
	}{
		{"zero", "", []int{7, 5, 1}, 0, -2, 6},
		{"higher", "1", []int{7, 5, 1}, 12, 10, 6},
		{"lower", "-1", []int{5, 7, 13}, 10, 12, 8},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := strings.Replace(helpExample(t), `effect="bonus",bonus=4`, `effect="choose_die",sides=20,strategy="higher"`, 1)
			if tc.order == "" {
				src = strings.Replace(src, "default = 4", "default = -8", 1)
			} else {
				src = strings.ReplaceAll(src, `formula = "1d20 + stat.attack", roll_info=`, `formula = "keep_die(1d20,`+tc.order+`) + stat.attack", roll_info=`)
			}
			f := checkFixture(t, src, false, tc.dice...)
			f.server.mu.Lock()
			defer f.server.mu.Unlock()
			startHelpCombat(t, f, "helper", "guard")
			p := checkCommand(t, f, "alice", checkRequest("lucky"), nil)
			p = checkCommand(t, f, "bob", nil, helpReply(t, checkViewFor(f, p, "bob"), "accept"))
			v := checkViewFor(f, p, "bob")
			h := v.Help[0]
			wire, err := json.Marshal(h)
			if err != nil || !strings.Contains(string(wire), fmt.Sprintf(`"total":%d`, tc.before)) ||
				h.AlternativeTotal == nil || *h.AlternativeTotal != tc.after || h.AlternativeSelected != tc.selected {
				t.Fatal("incorrect preview", string(wire), err)
			}
			p = checkCommand(t, f, "bob", nil, helpReply(t, v, "replace"))
			d := p.Rolls[0].Check.Sides[0]
			if d.Total != tc.after || d.Selected != tc.selected || d.Info.Natural != tc.selected ||
				tc.order != "" && d.Info.Index != 2 || d.Assistance[0].Before != tc.before || d.Assistance[0].Accepted != tc.after {
				t.Fatal("preview and actual result differ", d)
			}
		})
	}
}

func TestOracleEmpyrean(t *testing.T) {
	f := newDiceCommandFixture(t)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	r1Install(t, f, loadWorkingDND(t, f), "empyrean", "radan")
	victim := f.sceneA.Tokens["victim"]
	victim.X, victim.OwnerIDs = f.sceneA.Tokens["token-a"].X+10, []string{"alice"}
	f.sceneA.Tokens[victim.ID] = victim
	startHelpCombat(t, f, "cyclops_oracle", "victim")
	f.session.CombatSettings.ActionRollMode = "automatic"
	f.rng.values = []int{0, 14, 4, 4, 4, 5}
	req := &ActionExecutionRequest{ActionID: "empyrean_strike", CharacterID: "empyrean", ModeID: "use", ActorTokenID: "token-a", Target: &ActionInstanceRef{CharacterID: "radan"}, TargetTokenID: "victim"}
	p := checkCommand(t, f, "alice", req, nil)
	for _, choice := range []string{"accept", "replace"} {
		p = checkCommand(t, f, "bob", nil, helpReply(t, checkViewFor(f, p, "bob"), choice))
	}
	if v := checkViewFor(f, p, "bob"); p.Decision == nil || p.Rolls[0].Check.Sides[0].Selected != 15 || p.Rolls[1].Total != "31" || v != nil && v.CanContinue {
		t.Fatal("wrong strike or addressee", p)
	}
	p = checkCommand(t, f, "alice", nil, checkReply(t, checkViewFor(f, p, "alice"), "", "shocked"))
	if p.Status != "completed" || f.rng.next != 6 || len(f.session.CharacterInstances["radan"].TimedEffects) != 1 ||
		f.session.CharacterInstances["cyclops_oracle"].ResourceCurrent["reaction"].Integer() != 0 {
		t.Fatal("wrong consequence or price", p)
	}
}

func TestOracleChoice(t *testing.T) {
	source := strings.Replace(helpExample(t), `effect="bonus",bonus=4`, `effect="choose_die",sides=20,strategy="higher",self=true`, 1)
	source = strings.Replace(source, "default = 4", "default = 5", 1)
	source = strings.Replace(source, `name="Мира"`, `name="Оракул"
stat.attack.base=2`, 1)
	for _, tc := range []struct {
		choice       string
		second, want int
	}{{"keep", 14, 13}, {"replace", 14, 19}, {"replace", 3, 8}, {"timeout", 14, 13}} {
		t.Run(fmt.Sprint(tc), func(t *testing.T) {
			f := checkFixture(t, source, false, 7, tc.second-1, 2)
			f.server.mu.Lock()
			defer f.server.mu.Unlock()
			startHelpCombat(t, f, "helper", "guard")
			p := checkCommand(t, f, "alice", checkRequest("lucky"), nil)
			v := checkViewFor(f, p, "bob")
			in := helpReply(t, v, "accept")
			p = checkCommand(t, f, "bob", nil, in)
			view := checkViewFor(f, p, "bob")
			if view.Help[0].Face != 8 || view.Help[0].Total != 13 || view.Check.Deadline != v.Check.Deadline || view.Help[0].Alternative != tc.second {
				t.Fatal(view)
			}
			if tc.choice == "timeout" {
				f.server.expireSessionActions(f.session, p.Check.Deadline.Add(time.Millisecond))
				if len(f.session.PendingActions) != 0 {
					t.Fatal("timeout")
				}
				if got := f.session.ActionHistory[len(f.session.ActionHistory)-1].NamedRolls[0].Check.Sides[0].Total; got != 13 {
					t.Fatal(got)
				}
			} else {
				p = checkCommand(t, f, "bob", nil, helpReply(t, view, tc.choice))
				if p.Results["aim"].Text != fmt.Sprint(tc.want) {
					t.Fatal(p.Results)
				}
			}
			if f.session.CharacterInstances["helper"].ResourceCurrent["response"].Integer() != 0 {
				t.Fatal("refund")
			}
		})
	}
}

func TestSeerCheck(t *testing.T) {
	source := strings.Replace(helpExample(t), `kind="attack",effect="bonus",bonus=4,early=true`, `kind="save",tag="sound",effect="best_total",sides=20,modifier="stat.attack"`, 1)
	source = strings.Replace(source, `formula = "1d20 + target.stat.parry", check = { role = "target", threshold = "13", success = "saved" }`, `formula = "1d20 + target.stat.parry", roll_info={kind="save",face=true,tags=["sound"]}, check = { role = "target", threshold = "15", success = "saved",reroll={role="target",when="loss",mode="replace",resource="luck",amount=1} }`, 1)
	for _, tc := range []struct {
		choice    string
		die, want int
	}{{"accept", 13, 17}, {"accept", 5, 11}, {"accept", 7, 11}, {"skip", 13, 11}, {"personal", 12, 15}, {"far", 13, 11}, {"other", 13, 11}} {
		src := source
		if tc.choice == "other" {
			src = strings.Replace(src, `tags=["sound"]`, `tags=["fire"]`, 1)
		}
		t.Run(fmt.Sprint(tc), func(t *testing.T) {
			f := checkFixture(t, src, false, 7, tc.die-1)
			f.server.mu.Lock()
			defer f.server.mu.Unlock()
			startHelpCombat(t, f, "helper", "guard")
			token := f.sceneA.Tokens["seer"]
			if tc.choice != "far" {
				token.X = f.sceneA.Tokens["guard"].X + 5
			} else {
				token.X = f.sceneA.Tokens["guard"].X + 62
			}
			token.OwnerIDs = []string{"alice"}
			f.sceneA.Tokens[token.ID] = token
			f.sceneA.rebuildRuntime()
			p := checkCommand(t, f, "alice", checkRequest("voice"), nil)
			choice := "keep"
			if tc.choice == "personal" {
				choice = "reroll"
			}
			p = checkCommand(t, f, "bob", nil, checkReply(t, checkViewFor(f, p, "bob"), "target", choice))
			if tc.choice == "accept" || tc.choice == "skip" {
				if f.rng.next != 1 {
					t.Fatal("premature helper roll")
				}
				p = checkCommand(t, f, "alice", nil, helpReply(t, checkViewFor(f, p, "alice"), tc.choice))
			}
			_, spent := f.session.CharacterInstances["helper"].ResourceCurrent["response"]
			if p.Results["save"].Text != fmt.Sprint(tc.want) || spent != (tc.choice == "accept") {
				t.Fatal(tc, p.Results, spent)
			}
		})
	}
}

func TestHelpTimeoutAndOrder(t *testing.T) {
	src := helpExample(t) + "\n[character.second]\nname=\"Другой\"\nactions=[\"action.assist\"]\n"
	f := checkFixture(t, src, false, 10, 1, 6, 6, 6, 2)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	startHelpCombat(t, f, "helper", "guard")
	ss := f.session
	if p := checkCommand(t, f, "alice", checkRequest("lucky"), nil); p.Status != "completed" {
		t.Fatal("unnecessary prompt")
	}
	p := checkCommand(t, f, "alice", checkRequest("lucky"), nil)
	checkCommand(t, f, "bob", nil, helpReply(t, checkViewFor(f, p, "bob"), "skip"))
	p = checkCommand(t, f, "alice", checkRequest("lucky"), nil)
	late := helpReply(t, checkViewFor(f, p, "bob"), "accept")
	deadline := p.Check.Deadline
	if _, err := f.server.prepareActionStep(ss, dndPeer(ss, f.sceneA, "bob", "seer"), Command{ActionStep: late, at: deadline}, "", ""); err == nil {
		t.Fatal("late answer")
	}
	f.server.expireSessionActions(ss, deadline)
	count := len(ss.ActionHistory)
	f.server.expireSessionActions(ss, deadline)
	if len(ss.PendingActions) != 0 || len(ss.ActionHistory) != count || f.rng.next != 4 {
		t.Fatal("double timeout", len(ss.PendingActions), f.rng.next)
	}
	second := f.sceneA.Tokens["seer"]
	second.ID, second.CharacterInstanceID, second.OwnerIDs = "two", "second", nil
	f.sceneA.Tokens[second.ID] = second
	f.sceneA.Initiative.Entries = append(f.sceneA.Initiative.Entries, maptools.InitiativeEntry{TokenID: "two", Score: 2})
	f.sceneA.rebuildRuntime()
	rebuildCharacterReferences(ss)
	p = checkCommand(t, f, "alice", checkRequest("lucky"), nil)
	first := checkViewFor(f, p, "bob")
	p = checkCommand(t, f, "bob", nil, helpReply(t, first, "skip"))
	next := checkViewFor(f, p, "gm")
	if next.Check.Deadline != first.Check.Deadline || len(next.Help) != 1 {
		t.Fatal(next)
	}
	p = checkCommand(t, f, "gm", nil, helpReply(t, next, "accept"))
	if p.Results["aim"].Text != "15" || f.rng.next != 6 {
		t.Fatal(p.Results)
	}
	count = len(ss.ActionHistory)
	f.server.expireSessionActions(ss, p.Deadline.Add(time.Second))
	if len(ss.ActionHistory) != count || f.rng.next != 6 {
		t.Fatal("timeout repeated an accepted answer")
	}
}

func TestHelpUsefulAfterReservation(t *testing.T) {
	src := helpExample(t) + "\n[character.second]\nname=\"Другой\"\nactions=[\"action.assist\"]\n"
	f := checkFixture(t, src, true, 2, 1)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	startHelpCombat(t, f, "helper", "guard")
	second := f.sceneA.Tokens["seer"]
	second.ID, second.CharacterInstanceID, second.OwnerIDs = "two", "second", nil
	f.sceneA.Tokens[second.ID] = second
	f.sceneA.Initiative.Entries = append(f.sceneA.Initiative.Entries, maptools.InitiativeEntry{TokenID: "two", Score: 2})
	f.sceneA.rebuildRuntime()
	rebuildCharacterReferences(f.session)
	p := checkCommand(t, f, "alice", checkRequest("lucky"), nil)
	shot := checkReply(t, checkViewFor(f, p, "alice"), "actor", "")
	checkCommand(t, f, "bob", nil, helpReply(t, checkViewFor(f, p, "bob"), "join"))
	p = checkCommand(t, f, "alice", nil, shot)
	v := checkViewFor(f, p, "gm")
	if v == nil || len(v.Help) != 1 || v.Help[0].Total != 11 {
		t.Fatal("7 plus a reserved 4 should qualify for another 4")
	}
	p = checkCommand(t, f, "gm", nil, helpReply(t, v, "accept"))
	if p.Results["aim"].Text != "15" || len(p.Rolls[0].Check.Sides[0].Assistance) != 2 || f.rng.next != 1 {
		t.Fatal("wrong assistance after reservation", p.Results)
	}
}

func TestHiddenHelpDoesNotSignalFailure(t *testing.T) {
	for _, mode := range []string{"ask", "auto"} {
		for _, effect := range []string{`effect="bonus",bonus=4`, `effect="best_total",sides=20,modifier="stat.attack"`} {
			t.Run(mode+"/"+effect, func(t *testing.T) {
				src := strings.Replace(helpExample(t), `threshold = "15"`, `threshold = "15", hide_threshold=true`, 1)
				src = strings.Replace(src, `effect="bonus",bonus=4,early=true`, effect, 1)
				f := checkFixture(t, src, false, 6, 13, 2)
				f.server.mu.Lock()
				defer f.server.mu.Unlock()
				startHelpCombat(t, f, "helper", "guard")
				setHelperPolicy(t, f, "assist", mode)
				p := checkCommand(t, f, "alice", checkRequest("lucky"), nil)
				if p.Status != "completed" || p.Results["aim"].Text != "11" || p.Rolls[0].Check.Threshold != nil ||
					f.rng.next != 1 || f.session.CharacterInstances["helper"].ResourceCurrent["response"].Type() != "" {
					t.Fatal("a request or payment would disclose the hidden failure")
				}
			})
		}
	}
}

func TestHiddenHelpAfterReservation(t *testing.T) {
	for _, dc := range []int{10, 15, 16} {
		t.Run(fmt.Sprint(dc), func(t *testing.T) {
			src := strings.Replace(helpExample(t), `threshold = "15"`, fmt.Sprintf(`threshold = "%d", hide_threshold=true`, dc), 1)
			f := checkFixture(t, src+`
[action.oracle]
target="self"
cost={response=1}
reaction={trigger="check",only=true,targets="all",kind="attack",effect="choose_die",sides=20,radius=6,policies=["manual","ask"],policy="ask",timeout=8}
[character.other]
name="Оракул"
actions=["action.oracle"]
`, true, 2)
			f.server.mu.Lock()
			defer f.server.mu.Unlock()
			startHelpCombat(t, f, "helper", "guard")
			second := f.sceneA.Tokens["seer"]
			second.ID, second.CharacterInstanceID = "two", "other"
			f.sceneA.Tokens[second.ID] = second
			f.sceneA.Initiative.Entries = append(f.sceneA.Initiative.Entries, maptools.InitiativeEntry{TokenID: "two", Score: 2})
			f.sceneA.rebuildRuntime()
			rebuildCharacterReferences(f.session)
			p := checkCommand(t, f, "alice", checkRequest("lucky"), nil)
			shot := checkReply(t, checkViewFor(f, p, "alice"), "actor", "")
			checkCommand(t, f, "bob", nil, helpReply(t, checkViewFor(f, p, "bob"), "join"))
			p = checkCommand(t, f, "alice", nil, shot)
			if p.Help != nil || p.Results["aim"].Text != "11" || p.Rolls[0].Check.Threshold != nil ||
				len(p.Rolls[0].Check.Sides[0].Assistance) != 1 || f.rng.next != 1 {
				t.Fatal("a second invitation would disclose the result of the paid +4")
			}
		})
	}
}

func TestHelpUsefulBeforeLimit(t *testing.T) {
	for _, n := range []int{31, 32, 40, 100} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			// Different actions on the same carrier are alternatives, not extra turns.
			var actions, grants strings.Builder
			for i := range n {
				fmt.Fprintf(&grants, `"action.weak%d",`, i)
				fmt.Fprintf(&actions, `
[action.weak%d]
name="Слабая помощь"
target="self"
cost={response=1}
reaction={trigger="check",only=true,targets="all",kind="attack",priority=1,effect="bonus",bonus=1,early=true,radius=6,policies=["manual","ask","auto"],policy="ask",timeout=8}
`, i)
			}
			src := strings.Replace(helpExample(t), `"action.assist"`, grants.String()+`"action.assist"`, 1) + actions.String()
			manual := n == 40
			f := checkFixture(t, src, manual, 6, 2)
			f.server.mu.Lock()
			defer f.server.mu.Unlock()
			startHelpCombat(t, f, "helper", "guard")
			p := checkCommand(t, f, "alice", checkRequest("lucky"), nil)
			if manual {
				if p.Help == nil || len(p.Help.Options) != maxCheckHelpers || p.Help.Options[0].ActionID != "weak0" || p.Help.Options[31].ActionID != "weak31" {
					t.Fatal("unstable or unbounded early offers")
				}
				p = checkCommand(t, f, "alice", nil, checkReply(t, checkViewFor(f, p, "alice"), "actor", ""))
			}
			if p.Help == nil || !p.Help.Waiting || len(p.Help.Options) > maxCheckHelpers {
				t.Fatal("useful invitation lost", p.Status)
			}
			v := checkViewFor(f, p, "bob")
			if v == nil || len(v.Help) != 1 || v.Help[0].Bonus != 4 || v.Help[0].Total != 11 {
				t.Fatal("wrong alternatives", v)
			}
			p = checkCommand(t, f, "bob", nil, helpReply(t, v, "accept"))
			if manual {
				p = checkCommand(t, f, "alice", nil, checkReply(t, checkViewFor(f, p, "alice"), "", ""))
			}
			_, spent := f.session.CharacterInstances["helper"].ResourceCurrent["response"]
			if !spent || p.Status != "completed" || p.Results["aim"].Text != "15" || f.rng.next != 2 {
				t.Fatal("wrong result", p.Status, p.Results)
			}
		})
	}
}

func TestHelpCampaignDeadline(t *testing.T) {
	if testing.Short() {
		t.Skip("real eight-second response window")
	}
	f := checkFixture(t, helpExample(t), false, 6, 2)
	startHelpCombat(t, f, "helper", "guard")
	f.session.Simulation = simulationSettings{Activity: "always", Scope: "all"}
	f.server.dirty = true
	if err := f.server.save(); err != nil {
		t.Fatal(err)
	}
	h := startTestActors(t, f.server)
	a, err := h.acquire(f.session.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer a.release()
	s := a.local
	ss := s.sessions[f.session.ID]
	scene := ss.Scenes[f.sceneA.ID]
	var deadline time.Time
	resumed := make(chan time.Time, 1)
	if err := a.call(1, func() {
		s.rollService = NewRollService(f.rng)
		cmd := dndActionCommand(ss, scene, "shot", 1, checkRequest("lucky"))
		s.command(ss, dndPeer(ss, scene, "alice", "token-a"), cmd)
		for _, p := range ss.PendingActions {
			if p.Help != nil && p.Help.Waiting {
				deadline = scene.gameAnchor.Add(p.Check.Deadline.Sub(time.UnixMilli(scene.GameMS)))
			}
		}
		// Observe the next journal entry without sending another command.
		s.rollService.now = func() time.Time {
			now := time.Now()
			select {
			case resumed <- now:
			default:
			}
			return now
		}
	}); err != nil || deadline.IsZero() {
		t.Fatal("no invitation", err, ss.Receipts)
	}
	select {
	case at := <-resumed:
		delay := at.Sub(deadline)
		t.Logf("server continuation after deadline: %v", delay)
		if delay < 0 || delay > time.Second {
			t.Errorf("late or premature continuation: %v", delay)
		}
	case <-time.After(11 * time.Second):
		t.Fatal("campaign did not wake up")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(ss.PendingActions) != 0 || len(ss.ActionHistory) != 2 || ss.ActionHistory[1].WorkflowState != "completed" || f.rng.next != 1 {
		t.Fatal("expected exactly one continuation", len(ss.ActionHistory), f.rng.next)
	}
}

func TestOracleReplay(t *testing.T) {
	f := newDiceCommandFixture(t)
	s, ss, sc := f.server, f.session, f.sceneA
	s.mu.Lock()
	defer s.mu.Unlock()
	r1Install(t, f, loadWorkingDND(t, f), "bandit", "skeleton")
	startHelpCombat(t, f, "cyclops_oracle", "victim")
	ss.CombatSettings.ActionRollMode = "manual"
	f.rng.values = []int{7, 13, 1}
	s.dirty = true
	if err := s.saveLocked(); err != nil {
		t.Fatal(err)
	}
	req := workingWeaponRequest(weaponCase{actor: "bandit", action: "crossbow", item: "crossbow", target: "skeleton"})
	shooter := dndPeer(ss, sc, "alice", "token-a")
	target := sc.Tokens["victim"]
	distant := target
	distant.X += 1000
	sc.Tokens[target.ID] = distant
	sc.rebuildRuntime()
	bandit := ss.CharacterInstances["bandit"]
	s.command(ss, shooter, dndActionCommand(ss, sc, "out-of-range", 1, req))
	if ss.Receipts["alice:out-of-range"].Error == "" || f.rng.next != 0 || ss.battle.Open != "" ||
		ss.CharacterInstances["bandit"].ResourceCurrent["act"] != bandit.ResourceCurrent["act"] ||
		ss.CharacterInstances["bandit"].ResourceCurrent["ammo"] != bandit.ResourceCurrent["ammo"] {
		t.Fatal("out-of-range shot did not preserve the attempt", ss.Receipts)
	}
	sc.Tokens[target.ID] = target
	sc.rebuildRuntime()
	s.command(ss, dndPeer(ss, sc, "alice", "token-a"), dndActionCommand(ss, sc, "shot", 1, req))
	root := ss.battle.Open
	if root == "" {
		t.Fatal(ss.Receipts)
	}
	attack := dndActionCommand(ss, sc, "shot", 2, nil)
	attack.ActionStep = checkReply(t, checkViewFor(f, ss.PendingActions[root], "alice"), "", "")
	s.command(ss, dndPeer(ss, sc, "alice", "token-a"), attack)
	cmd := dndActionCommand(ss, sc, "help", 1, nil)
	cmd.ActionStep = helpReply(t, checkViewFor(f, ss.PendingActions[root], "bob"), "accept")
	s.command(ss, dndPeer(ss, sc, "bob", "seer"), cmd)
	if f.rng.next != 2 {
		t.Fatal(ss.Receipts)
	}
	v := checkViewFor(f, ss.PendingActions[root], "bob")
	loaded := testServer(t, f.root)
	loaded.mu.Lock()
	defer loaded.mu.Unlock()
	loaded.rollService = s.rollService
	live := loaded.sessions[ss.ID]
	if live == nil || live.PendingActions[root] == nil {
		t.Fatal("lost paid child")
	}
	scene := live.Scenes[sc.ID]
	peer := dndPeer(live, scene, "bob", "seer")
	loaded.command(live, peer, cmd)
	restored := projectActionProgress(live, audienceForAction(live, peer), live.PendingActions[root])
	if restored.Check.Deadline != v.Check.Deadline || restored.Help[0].Alternative != 14 || restored.Help[0].RequestID != v.Help[0].RequestID ||
		restored.Name != "Лёгкий арбалет" || f.rng.next != 2 {
		t.Fatal("replayed die", restored)
	}
	cmd = dndActionCommand(live, scene, "help", 2, nil)
	cmd.ActionStep = helpReply(t, restored, "replace")
	loaded.command(live, peer, cmd)
	loaded.command(live, peer, cmd)
	shooter = dndPeer(live, scene, "alice", "token-a")
	if live.PendingActions[root] == nil {
		t.Fatal("weapon did not wait for damage", live.Receipts)
	}
	damage := projectActionProgress(live, audienceForAction(live, shooter), live.PendingActions[root])
	if damage == nil || damage.StepID != "damage" || f.rng.next != 2 {
		t.Fatal("expected a separate damage roll", damage)
	}
	finish := dndActionCommand(live, scene, "shot", 3, nil)
	finish.ActionStep = checkReply(t, damage, "", "")
	loaded.command(live, shooter, finish)
	loaded.command(live, shooter, finish)
	if len(live.PendingActions) != 0 || live.battle.Open != "" || live.CharacterInstances["bandit"].ResourceCurrent["ammo"].Integer() != 19 ||
		live.CharacterInstances["cyclops_oracle"].ResourceCurrent["reaction"].Integer() != 0 || f.rng.next != 3 ||
		live.CharacterInstances["skeleton"].ResourceCurrent["hp"].Integer() != 10 {
		t.Fatal(live.Receipts)
	}
}

func startCounterCombat(t *testing.T, f diceCommandFixture, answer string) func(string, Command) {
	t.Helper()
	ss, scene, s := f.session, f.sceneA, f.server
	scene.Initiative.Entries = []maptools.InitiativeEntry{{TokenID: "token-a", Score: 20}, {TokenID: "guard", Score: 10}}
	send := func(who string, c Command) {
		t.Helper()
		c.SceneID, c.BattleContext, c.ActionGeneration = scene.ID, ss.combatContext(), ss.ActionGeneration
		s.command(ss, dndPeer(ss, scene, who, "token-a"), c)
		if r := ss.Receipts[who+":"+c.Client]; r.Error != "" || r.Seq != c.Seq {
			t.Fatal(r)
		}
	}
	send("gm", Command{Type: "initiativeUpdate", Client: "turn", Seq: 1, InitiativeCommand: &maptools.InitiativeCommand{Operation: "start"}})
	if answer == "manual" || answer == "auto" {
		send("alice", Command{Type: "characterReactionSet", Client: "policy", Seq: 1, CharacterID: "hero", ReactionPolicy: &reactionPolicyEdit{ActionSource: ActionSource{ActionID: "counter"}, TokenID: "token-a", Mode: answer}})
	}
	send("alice", Command{Type: "prepareReaction", Client: "prepare", Seq: 1, Preparation: &preparationCommand{TurnID: scene.Initiative.TurnID, Request: ActionExecutionRequest{ActionID: "counter", CharacterID: "hero", ActorTokenID: "token-a"}}})
	if reservedReactionCosts(ss, scene, "hero", "")["luck"] != 1 {
		t.Fatal("missing reserve")
	}
	send("gm", Command{Type: "initiativeUpdate", Client: "turn", Seq: 2, InitiativeCommand: &maptools.InitiativeCommand{Operation: "next"}})

	return send
}

func TestCheckPreparationInterrupt(t *testing.T) {
	for _, answer := range []string{"accept", "decline", "timeout", "manual", "auto"} {
		t.Run(answer, func(t *testing.T) {
			source := r1Example(t, "Помощь в проверке")
			f := checkFixture(t, source, false)
			ss, scene, s := f.session, f.sceneA, f.server
			s.mu.Lock()
			defer s.mu.Unlock()
			send := startCounterCombat(t, f, answer)
			send("bob", Command{Type: "actionExecute", Client: "cast", Seq: 1, Action: &ActionExecutionRequest{ActionID: "spell", CharacterID: "goblin", ActorTokenID: "guard", Target: &ActionInstanceRef{CharacterID: "hero"}, TargetTokenID: "token-a"}})
			if answer != "manual" && answer != "auto" {
				m := scene.Maneuver
				if m == nil || m.Wait == nil || m.Wait.Reaction == nil || m.Wait.Reaction.Deadline.IsZero() {
					t.Fatal("no defense")
				}
				f.rng.values = []int{2, 3}
				f.manualRoll.CharacterInstanceID = "hero"
				other := Command{Type: "roll", Client: "other", Seq: 1, SceneID: f.sceneB.ID, Roll: &f.manualRoll}
				s.command(ss, dndPeer(ss, f.sceneB, "alice", "token-b"), other)
				if r := ss.Receipts["alice:other"]; r.Error != "" || r.Seq != 1 || scene.Maneuver != m {
					t.Fatal("unrelated roll", r)
				}
				if answer == "timeout" {
					s.expireCombatManeuver(ss, m.Wait.Reaction.Deadline.Add(time.Second))
				} else {
					send("alice", Command{Type: "maneuverAnswer", Client: "answer", Seq: 1, ManeuverAnswer: &maneuverAnswer{ID: m.ID, Version: m.Version, Step: m.step(), Choice: answer}})
				}
			}
			used := answer == "auto" || answer == "accept"
			hero := ss.CharacterInstances["hero"]
			if scene.Maneuver != nil || ss.battle.Open != "" || (len(scene.Preparations) == 0) != used || !used && hero.ResourceCurrent["hp"].Integer() != 17 || used && hero.ResourceCurrent["hp"].Integer() == 17 || len(ss.ActionHistory) != 1 {
				t.Fatal(ss.Receipts, hero.ResourceCurrent, len(ss.ActionHistory), scene.Maneuver)
			}
			if err := validateActionJournal(ss); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestCheckPreparationCS2(t *testing.T) {
	base := newDiceCommandFixture(t)
	const path = "ATLAS-CS2-v15-bestiary-folders.toml"
	files := map[string][]byte{path: []byte(r1Read(t, path))}
	for _, name := range []string{"atlas-appearance-modern-bandit-core-v3.json", "atlas-appearance-modern-soldier-core-v3.json"} {
		files["appearance/"+name] = []byte(r1Read(t, "appearance dlc/"+name))
	}
	rs, err := importWorkingDND(t, base, files)
	if err != nil {
		t.Fatal(err)
	}
	// Variant of the same AWP. Only the event changes, the weapon,
	// preparation price and payment on firing are identical.
	source := string(files[path])
	start := strings.Index(source, "[action.gun.camp_awp]")
	if start < 0 {
		t.Fatal("missing AWP")
	}
	files[path] = []byte(source[:start] + strings.Replace(source[start:], `trigger = "appearance"`, `trigger = "exit"`, 1))
	onExit, err := importWorkingDND(t, base, files)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		exit                       bool
		action, item               string
		radius, prepare, execution float64
		ammo                       int64
	}{
		{false, "gun.camp_awp", "awp_1", 15, 1, 3.5, 5},
		{true, "gun.camp_awp", "awp_1", 15, 1, 3.5, 5},
		{false, "gun.camp_awp", "awp_1", 60, 3, 3.5, 5},
		{false, "gun.riposte", "glock_2", 0, 1.5, 2, 20},
	} {
		name := fmt.Sprint(tc.action, tc.radius)
		rules := rs
		if tc.exit {
			name += "_exit"
			rules = onExit
		}
		t.Run(name, func(t *testing.T) {
			f := newDiceCommandFixture(t)
			s, ss, sc := f.server, f.session, f.sceneA
			s.mu.Lock()
			defer s.mu.Unlock()
			ss.AppearancePacks = base.session.AppearancePacks
			reg := r1Install(t, f, rules, "t_sniper", "ct_support")
			sc.MapTools.Calibration = maptools.MapCalibration{MetersPerUnit: .1, CellSize: 5}
			sc.Initiative.Entries = []maptools.InitiativeEntry{{TokenID: "token-a", Score: 20}, {TokenID: "victim", Score: 10}}
			actor, enemy := sc.Tokens["token-a"], sc.Tokens["victim"]
			actor.LookAngle = 0
			enemy.OwnerIDs = []string{"bob"}
			enemy.X, enemy.Y = actor.X+45, actor.Y
			sc.Tokens[actor.ID], sc.Tokens[enemy.ID] = actor, enemy
			sc.rebuildRuntime()
			turn := func(op string, seq uint64) {
				s.command(ss, dndPeer(ss, sc, "gm", actor.ID), Command{Type: "initiativeUpdate", Client: "turn", Seq: seq, SceneID: sc.ID, BattleContext: ss.combatContext(), InitiativeCommand: &maptools.InitiativeCommand{Operation: op}})
				if receipt := ss.Receipts["gm:turn"]; receipt.Seq != seq || receipt.Error != "" {
					t.Fatal(op, receipt)
				}
			}
			turn("start", 1)
			req := ActionExecutionRequest{ActionID: tc.action, ModeID: "standard", CharacterID: "t_sniper", SourceID: tc.item, ActorTokenID: actor.ID}
			cmd := Command{Seq: 1, Preparation: &preparationCommand{Request: req, Radius: tc.radius, TurnID: sc.Initiative.TurnID}}
			b := &effectClockBatch{ss: ss}
			owner := dndPeer(ss, sc, "alice", actor.ID)
			if err := b.prepareReaction(sc, owner, cmd); err != nil {
				t.Fatal(err)
			}
			rule := rules.actionPlans[tc.action].reaction
			if rule.Policy != "auto" || len(rule.Policies) != 1 || rule.Reserve || rule.Uses != 1 || tc.radius > 0 && (rule.Angle != 3 || rule.MinRadius != 15 || rule.Radius != 60) || tc.radius == 0 && rule.Visibility {
				t.Fatal(rule)
			}
			if err := b.prepareReaction(sc, owner, cmd); err == nil {
				t.Fatal("repeat prepare")
			}
			if got := ss.CharacterInstances["t_sniper"].ResourceCurrent["time"].Number(); got != 6-tc.prepare {
				t.Fatal(got)
			}
			turn("next", 2)
			m := &combatManeuver{ID: id(), RegistryRevision: ss.RegistryRevision, Turn: sc.Initiative.TurnID, Phase: "action", Path: auraPath{enemy, enemy}}
			b = &effectClockBatch{ss: ss, maneuver: m}
			if tc.radius != 0 {
				from := enemy
				from.Y += 20
				to := enemy
				if tc.exit {
					from, to = to, from
				}
				if len(b.reactionEvents(sc, auraPath{from, to})) != 1 || len(b.reactionEvents(sc, auraPath{enemy, enemy})) != 0 {
					t.Fatal("appearance boundary")
				}
			}
			s.dirty = true
			if err := s.saveLocked(); err != nil {
				t.Fatal(err)
			}
			restored := testServer(t, f.root)
			restored.mu.Lock()
			live := restored.sessions[ss.ID]
			if live == nil || len(live.Scenes[sc.ID].Preparations) != 1 {
				restored.mu.Unlock()
				t.Fatal("lost preparation")
			}
			defer restored.mu.Unlock()
			restored.rollService = s.rollService
			s, ss, sc = restored, live, live.Scenes[sc.ID]
			b.ss = ss
			prep := sc.Preparations[0]
			original := ss.CharacterInstances["t_sniper"]
			changed := ownCharacterInventory(original, reg)
			for i, item := range changed.Inventory {
				if item.ID != tc.item {
					continue
				}
				changed.Inventory[i].Equipped = false
				ss.CharacterInstances["t_sniper"] = changed
				if m.offerReaction(sc, ss, prep, enemy) {
					t.Fatal("lost weapon")
				}
				changed.Inventory[i].Equipped = true
				changed.Inventory[i].Fields, err = defs.NewRulesetFields(map[string]any{"stock": map[string]any{"loaded": int64(0)}})
				if err != nil {
					t.Fatal(err)
				}
				ss.CharacterInstances["t_sniper"] = changed
				if m.offerReaction(sc, ss, prep, enemy) {
					t.Fatal("empty weapon")
				}
			}
			ss.CharacterInstances["t_sniper"] = original
			if tc.radius == 0 {
				attack := reactionFrame{Request: ActionExecutionRequest{ActionID: "gun.fire", ModeID: "standard", SourceID: "famas_1", CharacterID: "ct_support", ActorTokenID: enemy.ID, Target: &ActionInstanceRef{CharacterID: "t_sniper"}, TargetTokenID: actor.ID}}
				if matched, ok := defensivePreparation(ss, sc, attack); !ok || matched.ID != prep.ID {
					t.Fatal("defensive event")
				}
				// Drive the actual declaration and its automatic response together.
				f.rng.values = []int{1, 70, 70, 0}
				fire := dndActionCommand(ss, sc, "burst", 1, &attack.Request)
				shooter := dndPeer(ss, sc, "bob", enemy.ID)
				s.command(ss, shooter, fire)
				if receipt := ss.Receipts["bob:burst"]; receipt.Seq != 1 || receipt.Error != "" {
					t.Fatal(receipt)
				}
				s.command(ss, shooter, fire)
				gunner, sniper := ss.CharacterInstances["ct_support"], ss.CharacterInstances["t_sniper"]
				ammo := func(c CharacterInstance, itemID string) int64 {
					item, _ := findInventoryItem(effectiveCharacterConfig(c, reg), itemID)
					n, _ := numericItemField(reg.itemBindings(item), []string{"stock", "loaded"})
					return n.Integer()
				}
				if sc.Maneuver != nil || len(sc.Preparations) != 0 || f.rng.next != 4 || ammo(gunner, "famas_1") != 22 || ammo(sniper, tc.item) != 19 ||
					gunner.ResourceCurrent["time"].Number() != 3.25 || sniper.ResourceCurrent["time"].Number() != 6-tc.execution || sniper.ResourceCurrent["hp"].Integer() != 58 ||
					sniper.ResourceCurrent["armor"].Integer() != 91 || len(ss.ActionHistory) != 2 || ss.ActionHistory[0].ActionID != tc.action {
					t.Fatal("declaration/response", f.rng.next, ammo(gunner, "famas_1"), ammo(sniper, tc.item), gunner.ResourceCurrent["time"].Number(), sniper.ResourceCurrent["time"].Number(), sniper.ResourceCurrent["hp"].Integer(), sniper.ResourceCurrent["armor"].Integer(), len(ss.ActionHistory))
				}
				return
			}
			from, to := enemy, enemy
			from.Y += 20
			if tc.exit {
				from, to = to, from
			}
			sc.Tokens[enemy.ID] = from
			sc.rebuildRuntime()
			f.rng.values = []int{1}
			move := movementCommand(sc, from, 1, to.X, to.Y)
			move.CombatMove.Turn = combatMovementTurn(sc)
			move.BattleContext = ss.combatContext()
			mover := dndPeer(ss, sc, "bob", enemy.ID)
			s.command(ss, mover, move)
			s.command(ss, mover, move)
			if receipt := ss.Receipts["bob:movement"]; receipt.Error != "" || sc.Maneuver != nil || sc.Tokens[enemy.ID].Y != to.Y {
				t.Fatal("AWP movement", receipt, sc.Tokens[enemy.ID].Y)
			}
			sniper := ss.CharacterInstances["t_sniper"]
			item, _ := findInventoryItem(effectiveCharacterConfig(sniper, reg), tc.item)
			loaded, _ := numericItemField(reg.itemBindings(item), []string{"stock", "loaded"})
			if tc.radius > 0 {
				movement, _ := numericItemField(reg.itemBindings(item), []string{"fire_move"})
				if sniper.ResourceCurrent["movement"].Integer() != 12000-movement.Integer()*12/10 {
					t.Fatal(sniper.ResourceCurrent["movement"].Integer(), movement.Integer())
				}
			}
			if len(sc.Preparations) != 0 || m.Wait != nil || loaded.Integer() != tc.ammo-1 || sniper.ResourceCurrent["time"].Number() != 6-tc.execution || f.rng.next != 1 || m.offerReaction(sc, ss, prep, enemy) {
				t.Fatal(sniper.ResourceCurrent, loaded.Integer(), len(sc.Preparations), f.rng.next)
			}
		})
	}
}

func TestHelpGuide(t *testing.T) {
	for _, name := range []string{"helper", "seer"} {
		t.Run(name, func(t *testing.T) {
			f := checkFixture(t, r1Example(t, "Помощь в проверке"), false, 6, 2)
			f.server.mu.Lock()
			defer f.server.mu.Unlock()
			startHelpCombat(t, f, name, "guard")
			action, step, want := "lucky", "aim", "15"
			if name == "seer" {
				action, step, want = "voice", "save", "17"
				f.rng.values = []int{7, 12}
				token := f.sceneA.Tokens["seer"]
				token.X = f.sceneA.Tokens["guard"].X + 5
				f.sceneA.Tokens[token.ID] = token
				f.sceneA.rebuildRuntime()
			}
			p := checkCommand(t, f, "alice", checkRequest(action), nil)
			if name == "seer" {
				p = checkCommand(t, f, "bob", nil, checkReply(t, checkViewFor(f, p, "bob"), "target", "keep"))
			}
			p = checkCommand(t, f, "bob", nil, helpReply(t, checkViewFor(f, p, "bob"), "accept"))
			if p.Results[step].Text != want || p.Status != "completed" {
				t.Fatal(p.Results)
			}
			f.session.Members["watch"] = &Member{ID: "watch", Role: "player"}
			for _, who := range []string{"watch", "bob", "alice", "gm"} {
				a := audienceForAction(f.session, dndPeer(f.session, f.sceneA, who, ""))
				rolls := a.projectedRolls(p.Rolls, "hero", p.Request.Target)
				help := rolls[0].Check.Sides[0].Assistance
				if who == "watch" && len(help) != 0 || who != "watch" && (len(help) != 1 || help[0].TokenID != "") {
					t.Fatal(who, help)
				}
			}
		})
	}
}

func TestHelpOpposing(t *testing.T) {
	for _, first := range []string{"actor", "target"} {
		t.Run(first, func(t *testing.T) {
			f := checkFixture(t, strings.Replace(opposingExample, "spatial = false", "", 1)+strings.Replace(miraExample, `kind="attack"`, `kind="social"`, 1), true, 13, 16)
			f.server.mu.Lock()
			defer f.server.mu.Unlock()
			startHelpCombat(t, f, "helper", "guard")
			p := checkCommand(t, f, "alice", checkRequest("debate"), nil)
			a, b := checkReply(t, checkViewFor(f, p, "alice"), "actor", ""), checkReply(t, checkViewFor(f, p, "bob"), "target", "")
			if first == "actor" {
				checkCommand(t, f, "alice", nil, a)
				p = checkCommand(t, f, "bob", nil, b)
			} else {
				f.rng.values = []int{16, 13}
				checkCommand(t, f, "bob", nil, b)
				p = checkCommand(t, f, "alice", nil, a)
			}
			p = checkCommand(t, f, "bob", nil, helpReply(t, checkViewFor(f, p, "bob"), "accept"))
			if p.Results["roll"].Text != "18" || p.Results["defense"].Text != "17" || p.Locals["margin"].Text != "1" || f.session.CharacterInstances["goblin"].ResourceCurrent["hp"].Integer() != 19 {
				t.Fatal(p.Results, p.Locals)
			}
		})
	}
}

func TestHelpItems(t *testing.T) {
	source := strings.Replace(helpExample(t), `actions=["action.assist"]`, `inventory=[{id="first",object="object.charm",equipped=true},{id="second",object="object.charm",equipped=true}]
[object.charm]
name="Амулет"
actions=["action.assist"]`, 1)
	f := checkFixture(t, source, false, 6, 6, 2)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	startHelpCombat(t, f, "helper", "guard")
	ss, sc := f.session, f.sceneA
	reg, _ := rollRegistry(ss)
	edit := &reactionPolicyEdit{TokenID: "seer", ActionSource: ActionSource{ActionID: "assist", SourceID: "first"}, Mode: "auto"}
	set := func(who string) error {
		return applyCharacterCommand(ss, ss.Members[who], sc.ID, Command{Type: "characterReactionSet", CharacterID: "helper", ReactionPolicy: edit}, newCharacterMutation(ss))
	}
	if set("alice") == nil || set("bob") != nil {
		t.Fatal("rights")
	}
	rule := ss.Ruleset.actionPlans["assist"].reaction
	token := sc.Tokens["seer"]
	if mode, ok := rule.policy(ss, token, edit.ActionSource, reg); !ok || mode != "auto" {
		t.Fatal(mode)
	}
	if mode, ok := rule.policy(ss, token, ActionSource{ActionID: "assist", SourceID: "second"}, reg); ok || mode != "ask" {
		t.Fatal(mode)
	}
	token.OwnerIDs = []string{"alice"}
	if _, ok := rule.policy(ss, token, edit.ActionSource, reg); ok {
		t.Fatal("ownership inherited")
	}
	ss.RegistryRevision++
	if _, ok := rule.policy(ss, sc.Tokens["seer"], edit.ActionSource, reg); ok {
		t.Fatal("revision inherited")
	}
	ss.RegistryRevision--
	edit.Mode = ""
	if set("bob") != nil || len(ss.CharacterInstances["helper"].ReactionPolicies) != 0 {
		t.Fatal("inherit")
	}
	for _, choice := range []string{"skip", "accept"} {
		p := checkCommand(t, f, "alice", checkRequest("lucky"), nil)
		v := checkViewFor(f, p, "bob")
		if len(v.Help) != 2 || v.Help[0].Name == v.Help[1].Name {
			t.Fatal(v.Help)
		}
		in := helpReply(t, v, choice)
		in.RequestID = v.Help[1].RequestID
		p = checkCommand(t, f, "bob", nil, in)
		if p.Status != "completed" || (p.Results["aim"].Text == "15") != (choice == "accept") {
			t.Fatal(choice, p.Results)
		}
	}
	edit.Mode = "auto"
	if err := set("bob"); err != nil {
		t.Fatal(err)
	}
	helper := ownCharacterInventory(ss.CharacterInstances["helper"], reg)
	helper.Inventory[0].Equipped = false
	ss.CharacterInstances["helper"] = helper
	if grantedReaction(helper, reg, edit.ActionSource) || set("bob") == nil {
		t.Fatal("unequipped source")
	}
	if err := applyCharacterCommand(ss, ss.Members["gm"], sc.ID, Command{Type: "characterItemRemove", CharacterID: "helper", ItemID: "first"}, newCharacterMutation(ss)); err != nil {
		t.Fatal(err)
	}
	if len(ss.CharacterInstances["helper"].ReactionPolicies) != 0 {
		t.Fatal("deleted item retained an automatic preference")
	}
}

func TestHelpLoss(t *testing.T) {
	for _, event := range []string{"owner", "hidden", "resource", "source", "gm", "cancel", "race", "free", "filter", "manual", "auto"} {
		t.Run(event, func(t *testing.T) {
			src := helpExample(t)
			if event == "filter" {
				src = strings.Replace(src, `radius=6`, `radius=6,target_when="target.stat.attack == 4 AND target.stat.hp.current * 2 < 22"`, 1)
			}
			manual := event == "cancel" || event == "race" || event == "manual" || event == "auto"
			f := checkFixture(t, src, manual, 6, 2)
			f.server.mu.Lock()
			defer f.server.mu.Unlock()
			startHelpCombat(t, f, "helper", "guard")
			ss, sc := f.session, f.sceneA
			if event == "free" {
				ss.CombatSceneID = ""
				sc.Initiative.Active = ""
			}
			if event == "manual" || event == "auto" {
				setHelperPolicy(t, f, "assist", event)
			}
			p := checkCommand(t, f, "alice", checkRequest("lucky"), nil)
			if event == "free" || event == "filter" {
				if p.Status != "completed" || p.Results["aim"].Text != "11" || p.Help != nil {
					t.Fatal(p.Status, p.Results)
				}
				return
			}
			if manual {
				v := checkViewFor(f, p, "alice")
				shot := checkReply(t, v, "actor", "")
				late := helpReply(t, checkViewFor(f, p, "bob"), "join")
				if event == "cancel" {
					p = checkCommand(t, f, "bob", nil, late)
					if v.CanCancel == nil || !*v.CanCancel {
						t.Fatal("cannot cancel")
					}
					shot.RequestID = ""
					shot.Cancel = true
				}
				checkCommand(t, f, "alice", nil, shot)
				if _, err := r1Prepare(f, "bob", nil, late); err == nil || reservedReactionCosts(ss, sc, "helper", "")["response"] != 0 {
					t.Fatal("late declaration")
				}
				if event == "cancel" {
					other := sc.Tokens["guard"]
					other.ID, other.CharacterInstanceID = "alternate", "helper"
					sc.Tokens[other.ID] = other
					sc.rebuildRuntime()
					rebuildCharacterReferences(ss)
					req := checkRequest("lucky")
					req.TargetTokenID, req.Target.CharacterID = other.ID, other.CharacterInstanceID
					fresh := checkCommand(t, f, "alice", req, nil)
					if checkViewFor(f, fresh, "bob").Help[0].Joined {
						t.Fatal("transferred reservation")
					}
				}
				return
			}
			in := helpReply(t, checkViewFor(f, p, "bob"), "accept")
			token := sc.Tokens["seer"]
			switch event {
			case "owner":
				token.OwnerIDs = []string{"alice"}
			case "hidden":
				token.Hidden = true
			case "resource":
				r1Resource(f, "helper", "response", 0)
			case "source":
				delete(ss.CharacterInstances, "helper")
			case "gm":
				v := checkViewFor(f, p, "gm")
				if !v.Help[0].SkipOnly {
					t.Fatal("GM may not pay for player")
				}
				checkCommand(t, f, "gm", nil, helpReply(t, v, "skip"))
			}
			sc.Tokens[token.ID] = token
			if _, err := r1Prepare(f, "bob", nil, in); err == nil {
				t.Fatal("accepted after loss")
			}
			f.server.expireSessionActions(ss, time.Now())
			if len(ss.PendingActions) != 0 || f.rng.next != 1 {
				t.Fatal("stalled after loss")
			}
		})
	}
}

func TestOracleSelfAndAlly(t *testing.T) {
	for _, scenario := range []string{"self", "other side", "out of reach", "dead"} {
		t.Run(scenario, func(t *testing.T) {
			f := newDiceCommandFixture(t)
			f.server.mu.Lock()
			defer f.server.mu.Unlock()
			actor, action, item := "bandit", "crossbow", "crossbow"
			if scenario == "self" {
				actor, action, item = "cyclops_oracle", "mace", "mace"
			}
			if scenario == "other side" {
				actor, action, item = "mira", "mace", "mace"
			}
			r1Install(t, f, loadWorkingDND(t, f), actor, "radan")
			helper := "cyclops_oracle"
			if scenario == "self" {
				helper = "bandit"
			}
			victim := f.sceneA.Tokens["victim"]
			victim.X = f.sceneA.Tokens["token-a"].X + 10
			f.sceneA.Tokens["victim"] = victim
			startHelpCombat(t, f, helper, "victim")
			if scenario == "out of reach" {
				seer := f.sceneA.Tokens["seer"]
				seer.X += 100
				f.sceneA.Tokens["seer"] = seer
				f.sceneA.rebuildRuntime()
			}
			if scenario == "other side" {
				seer := f.sceneA.Tokens["seer"]
				seer.OwnerIDs = nil
				f.sceneA.Tokens["seer"] = seer
				f.sceneA.rebuildRuntime()
			}
			if scenario == "dead" {
				r1Resource(f, "cyclops_oracle", "hp", 0)
			}
			f.session.CombatSettings.ActionRollMode = "automatic"
			f.rng.values = []int{7, 13, 1, 1}
			req := workingWeaponRequest(weaponCase{actor: actor, action: action, item: item, target: "radan"})
			p := checkCommand(t, f, "alice", req, nil)
			if scenario == "self" {
				for _, choice := range []string{"accept", "replace"} {
					p = checkCommand(t, f, "alice", nil, helpReply(t, checkViewFor(f, p, "alice"), choice))
				}
			}
			_, spent := f.session.CharacterInstances["cyclops_oracle"].ResourceCurrent["reaction"]
			if p.Status != "completed" || spent != (scenario == "self") {
				t.Fatal(p.Status, spent)
			}
		})
	}
}

func TestHelpNPCPolicies(t *testing.T) {
	src := strings.Replace(helpExample(t), `policy="ask"`, `policy="auto"`, 1) + "\n[character.boss]\nname=\"Главарь\"\nactions=[\"action.assist\"]\n"
	f := checkFixture(t, src, false, 6, 2, 6, 6, 2)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	startHelpCombat(t, f, "helper", "guard")
	sc, ss := f.sceneA, f.session
	tkn := sc.Tokens["seer"]
	tkn.OwnerIDs = nil
	sc.Tokens[tkn.ID] = tkn
	tkn.ID, tkn.CharacterInstanceID, tkn.Name = "z", "boss", "Главарь"
	sc.Tokens[tkn.ID] = tkn
	sc.Initiative.Entries = append(sc.Initiative.Entries, maptools.InitiativeEntry{TokenID: "z", Score: 2})
	sc.rebuildRuntime()
	rebuildCharacterReferences(ss)
	c := Command{Type: "characterReactionSet", Client: "boss", Seq: 1, SceneID: sc.ID, BattleContext: ss.combatContext(), CharacterID: "boss", ReactionPolicy: &reactionPolicyEdit{TokenID: "z", ActionSource: ActionSource{ActionID: "assist"}, Mode: "ask"}}
	f.server.command(ss, dndPeer(ss, sc, "gm", "z"), c)
	loaded := testServer(t, f.root)
	loaded.mu.Lock()
	copy := loaded.sessions[ss.ID]
	if copy == nil || copy.CharacterInstances["boss"].ReactionPolicies["assist|"].Mode != "ask" {
		loaded.mu.Unlock()
		t.Fatal("lost preference", ss.Receipts)
	}
	loaded.mu.Unlock()
	for _, response := range []string{"auto", "skip", "accept"} {
		p := checkCommand(t, f, "alice", checkRequest("lucky"), nil)
		if response != "auto" {
			v := checkViewFor(f, p, "gm")
			if v == nil || len(v.Help) != 1 || v.Help[0].Helper != "Главарь" {
				t.Fatal("wrong helper", v)
			}
			p = checkCommand(t, f, "gm", nil, helpReply(t, v, response))
		}
		if p.Status != "completed" || (p.Results["aim"].Text == "15") != (response != "skip") {
			t.Fatal(response, p.Results)
		}
	}
}

func TestHelpV5Personal(t *testing.T) {
	src := poolCheckExample(t, false) + strings.Replace(miraExample, `kind="attack",`, "", 1)
	f := checkFixture(t, src, false, 4, 4, 1, 3, 0, 8)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	startHelpCombat(t, f, "helper", "guard")
	p := checkCommand(t, f, "alice", poolRequest("social"), nil)
	if p.Help != nil || len(checkViewFor(f, p, "alice").Help) != 0 {
		t.Fatal("help on pool")
	}
	p = checkCommand(t, f, "alice", nil, poolReply(t, checkViewFor(f, p, "alice"), "actor", 2))
	if _, paid := f.session.CharacterInstances["helper"].ResourceCurrent["response"]; paid || f.session.CharacterInstances["hero"].ResourceCurrent["will"].Integer() != 0 || p.Status != "completed" {
		t.Fatal("unexpected payment")
	}
}

func TestHelpStackedDecisions(t *testing.T) {
	source := strings.Replace(helpExample(t), `effect="bonus",bonus=4`, `effect="choose_die",sides=20,strategy="higher"`, 1)
	source = strings.Replace(source, `success = "hit" }, next = "compare" },`, `success = "hit", reroll={role="actor", when="loss", mode="replace",resource="luck",amount=1},bonus={stat="inspiration",sides=8,amount=2} }, next = "compare" },`, 1)
	source += "\n[stat.inspiration]\nname=\"Поддержка\"\ndefault=2\nresource=true\n"
	f := checkFixture(t, source, false, 1, 7, 0, 13, 2)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	startHelpCombat(t, f, "helper", "guard")
	p := checkCommand(t, f, "alice", checkRequest("lucky"), nil)
	for _, choice := range []string{"reroll", "bonus"} {
		v := checkViewFor(f, p, "alice")
		if len(v.Help) > 0 || p.Help != nil && p.Help.Waiting {
			t.Fatal("crossed personal phase")
		}
		p = checkCommand(t, f, "alice", nil, checkReply(t, v, "actor", choice))
	}
	for _, choice := range []string{"accept", "replace"} {
		if err := validatePendingActions(f.session); err != nil {
			t.Fatal(err)
		}
		p = checkCommand(t, f, "bob", nil, helpReply(t, checkViewFor(f, p, "bob"), choice))
	}
	d := p.Rolls[0].Check.Sides[0]
	if p.Status != "completed" || d.Total != 19 || d.First != 2 || d.Second != 8 || d.Selected != 14 || d.Bonus != 1 || d.BonusPaid.Amount != "2" || d.Paid.Amount != "1" || len(d.Assistance) != 1 || d.Assistance[0].Price.Amount != "1" || f.rng.next != 5 {
		t.Fatal(d, p.Status, f.rng.next)
	}
}

func TestSeerCheckRecovery(t *testing.T) {
	for _, answer := range []string{"accept", "timeout"} {
		t.Run(answer, func(t *testing.T) {
			f := checkFixture(t, r1Example(t, "Помощь в проверке"), false, 7, 12)
			ss, s, sc := f.session, f.server, f.sceneA
			s.mu.Lock()
			defer s.mu.Unlock()
			startHelpCombat(t, f, "seer", "guard")
			token := sc.Tokens["seer"]
			token.X = sc.Tokens["guard"].X + 5
			sc.Tokens[token.ID] = token
			sc.rebuildRuntime()
			s.dirty = true
			if err := s.saveLocked(); err != nil {
				t.Fatal(err)
			}
			s.command(ss, dndPeer(ss, sc, "alice", "token-a"), dndActionCommand(ss, sc, "voice", 1, checkRequest("voice")))
			id := ss.battle.Open
			p := ss.PendingActions[id]
			if p == nil {
				t.Fatal(ss.Receipts)
			}
			cmd := dndActionCommand(ss, sc, "save", 1, nil)
			cmd.ActionStep = checkReply(t, checkViewFor(f, p, "bob"), "target", "keep")
			s.command(ss, dndPeer(ss, sc, "bob", "guard"), cmd)
			v := checkViewFor(f, ss.PendingActions[id], "bob")
			cmd = dndActionCommand(ss, sc, "resist", 1, nil)
			cmd.ActionStep = helpReply(t, v, "accept")
			loaded := testServer(t, f.root)
			loaded.mu.Lock()
			defer loaded.mu.Unlock()
			loaded.rollService = s.rollService
			live := loaded.sessions[ss.ID]
			if live == nil || live.PendingActions[id] == nil || live.PendingActions[id].Check.Deadline.UnixMilli() != v.Check.Deadline {
				t.Fatal("lost request")
			}
			actor := dndPeer(live, live.Scenes[sc.ID], "bob", "seer")
			if answer == "timeout" {
				loaded.expireSessionActions(live, live.PendingActions[id].Check.Deadline.Add(time.Second))
			}
			loaded.command(live, actor, cmd)
			loaded.command(live, actor, cmd)
			_, spent := live.CharacterInstances["seer"].ResourceCurrent["response"]
			if len(live.PendingActions) != 0 || spent != (answer == "accept") || f.rng.next != map[string]int{"accept": 2, "timeout": 1}[answer] {
				t.Fatal(live.Receipts, f.rng.next, spent)
			}
		})
	}
}

func TestHelpOpposingNoRuleRestart(t *testing.T) {
	// Keep the existing winner and margin calculation. Only a strictly
	// positive winning margin deals damage in this one-way version.
	src := strings.Replace(opposingExample, "spatial = false", "", 1)
	src = strings.Replace(src, `{id="loss",name="Ответ сильнее",when="local.margin < 0",next="apply_loss"}`, `{id="loss",name="Ответ сильнее",when="local.margin < 0",next="done"}`, 1)
	src = strings.Replace(src, `next="apply_tie"`, `next="done"`, 1)
	src = src[:strings.Index(src, ` {id="apply_loss"`)] + src[strings.Index(src, ` {id="done"`):]
	for _, defense := range []int{13, 18, 19} {
		for _, reverse := range []bool{false, true} {
			t.Run(fmt.Sprint(defense, reverse), func(t *testing.T) {
				values := []int{17, defense - 1}
				users := []string{"alice", "bob"}
				roles := []string{"actor", "target"}
				if reverse {
					values[0], values[1] = values[1], values[0]
					users[0], users[1] = users[1], users[0]
					roles[0], roles[1] = roles[1], roles[0]
				}
				f := checkFixture(t, src, true, values...)
				f.server.mu.Lock()
				defer f.server.mu.Unlock()
				p := checkCommand(t, f, "alice", checkRequest("debate"), nil)
				p = checkCommand(t, f, users[0], nil, checkReply(t, checkViewFor(f, p, users[0]), roles[0], ""))
				if p.Help != nil || len(p.Results) != 0 || f.rng.next != 1 {
					t.Fatal("extra phase")
				}
				last := checkReply(t, checkViewFor(f, p, users[1]), roles[1], "")
				f.server.dirty = true
				if err := f.server.saveLocked(); err != nil {
					t.Fatal(err)
				}
				loaded := testServer(t, f.root)
				loaded.mu.Lock()
				defer loaded.mu.Unlock()
				loaded.rollService = f.server.rollService
				f.server, f.session = loaded, loaded.sessions[f.session.ID]
				f.sceneA = f.session.Scenes["scene-a"]
				p = checkCommand(t, f, users[1], nil, last)
				hp := f.session.CharacterInstances["goblin"].ResourceCurrent["hp"]
				if p.Locals["margin"].Text != fmt.Sprint(18-defense) || defense == 13 && hp.Integer() != 15 || defense >= 18 && (hp.Type() != "" || p.Rolls[0].Check.Winner != "target") {
					t.Fatal(p.Locals, hp)
				}
				if _, err := r1Prepare(f, users[1], nil, last); err == nil || f.rng.next != 2 {
					t.Fatal("duplicate response")
				}
			})
		}
	}
}

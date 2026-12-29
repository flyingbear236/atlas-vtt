package server

import (
	"encoding/json"
	"errors"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	defs "planar/internal/definition"
	"planar/internal/maptools"
)

func TestRollModifiersOwnerAfterGMCheck(t *testing.T) {
	f := checkFixture(t, checkExample(t), false, 6, 13, 2)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	p := checkCommand(t, f, "gm", checkRequest("lucky"), nil)
	reply := checkReply(t, checkViewFor(f, p, "alice"), "actor", "reroll")
	for _, other := range []string{"gm", "bob"} {
		if v := checkViewFor(f, p, other); v != nil && v.CanContinue {
			t.Fatal("offered another player's payment to", other)
		}
		if _, err := r1Prepare(f, other, nil, reply); err == nil {
			t.Fatal("accepted another player's payment from", other)
		}
	}
	p = checkCommand(t, f, "alice", nil, reply)
	if p.OwnerID != "gm" || p.Rolls[0].Check.Sides[0].Selected != 14 || f.session.CharacterInstances["hero"].ResourceCurrent["luck"].Integer() != 0 {
		t.Fatal("wrong initiator, result or payment", p)
	}
	if _, err := r1Prepare(f, "alice", nil, reply); err == nil {
		t.Fatal("accepted a stale reply")
	}
}

func TestRollModifiersRestart(t *testing.T) {
	source := strings.Replace(checkExample(t), `formula = "1d20 + target.stat.parry", check = { role = "target", threshold = "13", success = "saved" }`,
		`formula = "keep_die(1d20, 1) + target.stat.parry + 1d4", roll_info={kind="save", face=true}, check={role="target", threshold="17", success="saved", face_result="natural", reroll={role="target", when="loss", mode="replace", resource="luck", amount=1}, bonus={stat="help", sides=8, amount=2}}`, 1)
	source += "\n[stat.help]\nname=\"Поддержка\"\ndefault=2\nresource=true\n"
	f := checkFixture(t, source, false, 5, 3, 1, 1)
	a := actionConnection(t, f, f.alice)
	b := actionConnection(t, f, f.bob)
	defer a.Close()
	sendCommand(t, a, actionCommandWire{Type: "actionExecute", SceneID: f.sceneA.ID, Client: "alpha", Seq: 1, Action: checkRequest("voice")})
	initial := actionACK(t, a, false)
	view := func(who string) *actionProgressView {
		f.server.mu.Lock()
		defer f.server.mu.Unlock()
		return checkViewFor(f, f.session.PendingActions[initial.WorkflowID], who)
	}
	retry := checkReply(t, view("bob"), "target", "reroll")
	sendCommand(t, b, actionCommandWire{Type: "actionExecute", SceneID: f.sceneA.ID, Client: "beta", Seq: 1, ActionStep: retry})
	actionACK(t, b, false)
	offer := view("bob")
	d := offer.Check.Sides[0].Result
	if offer.Check.BonusSides != 8 || offer.Check.Cost.Amount != "2" || d.First != 6 || d.Selected != 4 || d.Second != 2 || d.Modifier != 5 ||
		d.Total != 9 || !slices.Equal(d.Info.Faces, []int{2, 4}) || d.Info.Before != 6 ||
		len(d.Info.Extra) != 1 || d.Info.Extra[0].Results[0] != 2 || view("alice").CanContinue {
		t.Fatal(offer.Check, d)
	}
	choice := actionCommandWire{Type: "actionExecute", SceneID: f.sceneA.ID, Client: "beta", Seq: 2, ActionStep: checkReply(t, offer, "target", "bonus")}
	restart := func(values ...int) {
		b.Close()
		f.host.Close()
		f.server = testServer(t, f.root)
		f.session = f.server.sessions[f.session.ID]
		f.sceneA = f.session.Scenes[f.sceneA.ID]
		f.rng = &deterministicDiceRNG{values: values, failAt: -1}
		f.server.rollService = NewRollService(f.rng)
		f.host = httptest.NewServer(f.server.routes())
		t.Cleanup(f.host.Close)
		b = actionConnection(t, f, f.bob)
	}
	restart(7)
	if restored := view("bob"); restored.Check.Deadline != offer.Check.Deadline || restored.Check.Sides[0].RequestID != choice.ActionStep.RequestID {
		t.Fatal("request changed after reload", restored.Check)
	}
	sendCommand(t, b, choice)
	result := actionACK(t, b, false)
	check := result.NamedRolls[0].Check
	d = &check.Sides[0]
	if d.Selected != 4 || d.Bonus != 8 || d.Total != 17 || d.BonusPaid == nil || check.Winner != "target" ||
		f.session.CharacterInstances["goblin"].ResourceCurrent["luck"].Integer() != 0 ||
		f.session.CharacterInstances["goblin"].ResourceCurrent["help"].Integer() != 0 || f.rng.next != 1 {
		t.Fatal(check, d)
	}
	restart()
	defer b.Close()
	sendCommand(t, b, choice)
	if replay := actionACK(t, b, true); replay.ExecutionID != result.ExecutionID || f.rng.next != 0 {
		t.Fatal("replayed bonus", replay)
	}
}

func TestRollModifiersVersus(t *testing.T) {
	source := strings.Replace(checkExample(t), `formula = "1d20 + stat.attack", check = { role = "actor", versus = "1d20 + target.stat.parry"`,
		`formula = "keep_die(1d20, 1) + stat.attack", roll_info={kind="attack", face=true}, check = { role = "actor", versus = "keep_die(1d20, -1) + target.stat.parry"`, 1)
	f := checkFixture(t, source, true, 12, 3, 4, 13, 16)
	p := checkCommand(t, f, "alice", checkRequest("duel"), nil)
	p = checkCommand(t, f, "alice", nil, checkReply(t, checkViewFor(f, p, "alice"), "actor", ""))
	before := checkViewFor(f, p, "bob")
	if before.Check.Sides[0].Result != nil || len(p.Results) != 0 {
		t.Fatal("premature reveal", before.Check)
	}
	p = checkCommand(t, f, "bob", nil, checkReply(t, before, "target", ""))
	p = checkCommand(t, f, "bob", nil, checkReply(t, checkViewFor(f, p, "bob"), "target", "reroll"))
	result := p.Rolls[0].Check
	a, b := result.Sides[0], result.Sides[1]
	if a.Total != 17 || a.Selected != 13 || !slices.Equal(a.Info.Faces, []int{13, 4}) ||
		b.Total != 17 || b.First != 5 || b.Selected != 14 || b.Second != 17 || result.Winner != "target" ||
		p.Results["hit"].Text != "false" || f.rng.next != 5 {
		t.Fatal(result, p.Results, f.rng.next)
	}
}

func TestWorkingDNDBardDie(t *testing.T) {
	f := newDiceCommandFixture(t)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	rs := loadWorkingDND(t, f)
	for _, trial := range []struct {
		name   string
		faces  []int
		answer string
		winner string
	}{
		{"разрешить", []int{5, 5, 1}, "bonus", "actor"},
		{"отказ", []int{5}, "keep", "threshold"},
		{"молчание", []int{5}, "timeout", "threshold"},
		{"натуральная единица", []int{0}, "", "threshold"},
		{"натуральная двадцатка", []int{19, 1, 4}, "", "actor"},
		{"равенство защите", []int{8, 3}, "", "actor"},
	} {
		t.Run(trial.name, func(t *testing.T) {
			r1Install(t, f, rs, "iska", "skeleton")
			f.session.CombatSettings.ActionRollMode = "automatic"
			f.rng.values = trial.faces
			linn := f.sceneA.Tokens["token-a"]
			linn.ID, linn.CharacterInstanceID, linn.X = "bard", "linn", 60
			f.sceneA.MapTools.Calibration = maptools.MapCalibration{MetersPerUnit: .3048, CellSize: 5}
			f.sceneA.Tokens[linn.ID] = linn
			f.sceneA.rebuildRuntime()
			rebuildCharacterReferences(f.session)
			inspire := &ActionExecutionRequest{ActionID: "inspire", CharacterID: "linn", ActorTokenID: "bard", ModeID: "use",
				Target: &ActionInstanceRef{CharacterID: "iska"}, TargetTokenID: "token-a"}
			checkCommand(t, f, "alice", inspire, nil)
			p := checkCommand(t, f, "alice", workingWeaponRequest(weaponCases[0]), nil)
			if trial.answer != "" {
				view := checkViewFor(f, p, "alice")
				if view.Check == nil || view.Check.Threshold != nil || view.Check.Cost.Name != "Кость барда к6" ||
					checkViewFor(f, p, "bob").CanContinue || p.Results["natural"].Text != "" || f.rng.next != 1 {
					t.Fatal(view, f.rng.next)
				}
				stale := checkReply(t, view, "actor", trial.answer)
				stale.Version--
				if _, err := r1Prepare(f, "alice", nil, stale); !errors.Is(err, errActionProgressGone) {
					t.Fatal(err)
				}
				answer := checkReply(t, view, "actor", trial.answer)
				if trial.answer == "timeout" {
					answer.expired, answer.ChoiceID = true, "keep"
				}
				p = checkCommand(t, f, "alice", nil, answer)
			}
			if p.Status != "completed" || f.rng.next != len(trial.faces) {
				t.Fatal(p.Status, f.rng.next, p.Rolls)
			}
			var check *checkResult
			for _, e := range f.session.ActionHistory {
				for _, roll := range e.NamedRolls {
					if roll.Name == "Попадание" {
						check = roll.Check
					}
				}
			}
			if check == nil || check.Winner != trial.winner || check.Threshold != nil {
				t.Fatal(check)
			}
			if trial.answer == "timeout" && check.Sides[0].BonusAnswer != "timeout" {
				t.Fatal(check)
			}
			want := int64(1)
			if trial.answer == "bonus" {
				want = 0
				if d := check.Sides[0]; d.Selected != 6 || d.Bonus != 6 || d.Total != 17 {
					t.Fatal(d)
				}
			}
			if c := f.session.CharacterInstances["iska"]; c.Materialized.Stats["inspired"].Integer() != want {
				t.Fatal(c.Materialized.Stats["inspired"])
			}
		})
	}
	t.Run("сложность у ГМа", func(t *testing.T) {
		r1Install(t, f, rs, "linn", "iska")
		f.rng.values = []int{9, 3}
		inspire := &ActionExecutionRequest{ActionID: "inspire", CharacterID: "linn", ActorTokenID: "token-a", ModeID: "use",
			Target: &ActionInstanceRef{CharacterID: "iska"}, TargetTokenID: "victim"}
		checkCommand(t, f, "alice", inspire, nil)
		roll := func(action string) *ActionExecutionRoll {
			t.Helper()
			req := &ActionExecutionRequest{CharacterID: "iska", ActorTokenID: "victim", ActionID: action}
			if action == "common.music" {
				req.ModeID = "use"
			}
			m, err := r1Prepare(f, "bob", req, nil)
			if err != nil || m.progress != nil {
				t.Fatal(m, err)
			}
			m.apply(f.session)
			return m.entry.Roll
		}
		if skill := roll("skills.medicine"); skill.Info.Natural != 10 ||
			f.session.CharacterInstances["iska"].Materialized.Stats["inspired"].Integer() != 1 {
			t.Fatal(skill)
		}
		if manual := roll("common.music"); manual.Total != 4 ||
			f.session.CharacterInstances["iska"].Materialized.Stats["inspired"].Integer() != 0 || f.rng.next != 2 {
			t.Fatal(manual)
		}
		replayed := &ActionExecutionRequest{CharacterID: "iska", ActorTokenID: "victim", ActionID: "common.music", ModeID: "use"}
		if _, err := r1Prepare(f, "bob", replayed, nil); err == nil || f.rng.next != 2 {
			t.Fatal("stale manual command drew another bard die", err)
		}
	})
}

func TestRollModifierSystemExamples(t *testing.T) {
	t.Run("дым", func(t *testing.T) {
		f := checkFixture(t, r1Example(t, "Выбор грани и штраф в дыму"), false, 6, 13, 62, 62)
		for _, trial := range []struct {
			actor, token, action string
			total, modifier      int64
			natural              int
		}{{"hero", "token-a", "trial", 14, 0, 14}, {"hero", "token-a", "shot", 38, -25, 63},
			{"goblin", "guard", "shot", 63, 0, 63}} {
			user := "alice"
			if trial.actor == "goblin" {
				user = "bob"
			}
			m, err := r1Prepare(f, user, &ActionExecutionRequest{CharacterID: trial.actor, ActorTokenID: trial.token, ActionID: trial.action}, nil)
			if err != nil {
				t.Fatal(err)
			}
			d := m.entry.Roll
			if d.Total != trial.total || d.Info.Natural != trial.natural || d.Info.Modifier != trial.modifier || m.progress != nil {
				t.Fatal(trial, d)
			}
		}
		if f.rng.next != 4 {
			t.Fatal("extra rolls", f.rng.next)
		}
	})
	t.Run("ещё одна обычная кость", func(t *testing.T) {
		source := strings.Replace(poolCheckExample(t, false), `size="stat.persuasion"`, `size="stat.persuasion + 1"`, 1)
		f := checkFixture(t, source, false, 4, 2, 1, 3, 0, 7, 9)
		p := checkCommand(t, f, "alice", poolRequest("social"), nil)
		v := checkViewFor(f, p, "alice")
		d := v.Check.Sides[0].Result
		if len(d.Info.Faces) != 6 || d.Info.Pool.Groups[0].Count != 4 {
			t.Fatal(d)
		}
		p = checkCommand(t, f, "alice", nil, poolReply(t, v, "actor", 2))
		accepted := p.Rolls[0].Check.Sides[0].Info
		if !slices.Equal(accepted.Faces, []int{5, 10, 2, 4, 1, 8}) || f.rng.next != 7 {
			t.Fatal(accepted.Faces, f.rng.next)
		}
	})
	t.Run("кольчуга и несколько причин", func(t *testing.T) {
		f := newDiceCommandFixture(t)
		f.server.mu.Lock()
		defer f.server.mu.Unlock()
		rs := loadWorkingDND(t, f)
		r1Install(t, f, rs, "radan", "skeleton")
		f.rng.values = []int{14, 3}
		m, err := r1Prepare(f, "alice", &ActionExecutionRequest{CharacterID: "radan", ActorTokenID: "token-a", ActionID: "skills.stealth"}, nil)
		if err != nil || m.entry.Roll.Info.Natural != 4 || f.rng.next != 2 {
			t.Fatal(m, err)
		}
		r1Install(t, f, rs, "iska", "skeleton")
		c := f.session.CharacterInstances["iska"]
		c.Materialized.Stats["hide_dc"] = defs.IntegerStatValue(15)
		c.Materialized.Stats["edge"] = defs.IntegerStatValue(1)
		f.session.CharacterInstances["iska"] = c
		f.rng.values = []int{11, 0, 4}
		p := checkCommand(t, f, "alice", workingWeaponRequest(weaponCases[3]), nil)
		if p.Status != "completed" || f.rng.next != 2 {
			t.Fatal(p.Status, f.rng.next)
		}
		body, err := json.Marshal(f.session.ActionHistory)
		if err != nil || strings.Contains(string(body), "Скрытая атака?") {
			t.Fatal(err, string(body))
		}
	})
}

func TestWorkingDNDCritAndEffectDice(t *testing.T) {
	f := newDiceCommandFixture(t)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	rs := loadWorkingDND(t, f)
	for _, trial := range []struct {
		choice, damage string
		faces          []int
	}{{"add", "15", []int{19, 1, 0, 4, 3}}, {"skip", "10", []int{19, 1, 4}}} {
		for _, manual := range []bool{false, true} {
			c := workingWeaponCase(weaponCase{actor: "iska", target: "skeleton", action: "bow", item: "bow", choice: trial.choice, dice: trial.faces})
			result := observeWeapon(t, f, rs, c, manual)
			wantPauses := 1
			if manual {
				wantPauses = 3
			}
			if len(result.Pauses) != wantPauses || result.Dice != len(trial.faces) ||
				result.Rolls[0].Check.Sides[0].Selected != 20 || result.Rolls[1].Total != trial.damage {
				t.Fatal(trial.choice, manual, result)
			}
		}
	}

	rs = loadWorkingDND(t, f, func(source string) string {
		source = editDND(t, source, "action", "weapon", func(body map[string]any) {
			die := dndStep(t, body, "die")
			die["formula"] = die["formula"].(string) + " + if(stat.blessed, 1d4, 0)"
		})
		source = editDND(t, source, "action", "flame", func(body map[string]any) {
			dndStep(t, body, "test")["formula"] = "keep_die(1d20, 0) + target.stat.trained_dex.bonus + if(target.stat.blessed, 1d4, 0)"
		})
		return source + `
[stat.blessed]
default=false
[effect.bless]
application=["character"]
target="stat.blessed"
formula="true"
`
	})
	for _, trial := range []struct {
		actor, target, roll string
		faces               []int
		extra               int
	}{
		{"iska", "skeleton", "bow", []int{8, 2, 1}, 3},
		{"mira", "iska", "flame", []int{15, 3}, 4},
	} {
		r1Install(t, f, rs, trial.actor, trial.target)
		blessed := f.session.CharacterInstances["iska"]
		blessed.EffectIDs = []string{"bless"}
		f.session.CharacterInstances["iska"] = blessed
		f.session.CombatSettings.ActionRollMode = "automatic"
		f.rng.values = trial.faces
		weapon := ""
		if trial.roll == "bow" {
			weapon = "bow"
		}
		req := workingWeaponRequest(weaponCase{actor: trial.actor, target: trial.target, action: trial.roll, item: weapon})
		if weapon == "" {
			req.SourceID = ""
		}
		p := checkCommand(t, f, "alice", req, nil)
		rolls := p.Rolls
		if weapon != "" {
			rolls = nil
			for _, entry := range f.session.ActionHistory {
				rolls = append(rolls, entry.NamedRolls...)
			}
		}
		if len(rolls) == 0 || rolls[0].Check == nil {
			t.Fatal("missing accepted check", trial.roll)
		}
		d := rolls[0].Check.Sides[0]
		if p.Status != "completed" || f.rng.next != len(trial.faces) || len(d.Info.Extra) != 1 ||
			d.Info.Extra[0].Sides != 4 || d.Info.Extra[0].Results[0] != trial.extra {
			t.Fatal(trial.roll, p.Status, d.Info, f.rng.next)
		}
		if weapon != "" && (len(rolls) != 2 || rolls[1].Total != "5" || rolls[1].Check != nil) {
			t.Fatal(rolls)
		}
		m, err := r1Prepare(f, "alice", &ActionExecutionRequest{CharacterID: trial.actor, ActorTokenID: "token-a", ActionID: "skills.medicine"}, nil)
		if err != nil || len(m.entry.Roll.Info.Extra) != 0 {
			t.Fatal(m, err)
		}
	}
}

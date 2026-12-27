package server

import (
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	defs "planar/internal/definition"
	"planar/internal/dice"
	"planar/internal/maptools"
)

const dndOriginal = "ATLAS-mechanics-prompts-v4.1/reference/ATLAS-DnD-2024-v2.toml"
const dndWorking = "examples/definitions/ATLAS-DnD-2024-v2.toml"

func r1Read(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func r1Install(t *testing.T, f diceCommandFixture, rs RulesetSnapshot, actor, target string) EffectiveRegistry {
	t.Helper()
	reg, err := MergeDefinitionRegistries(DefinitionRegistries{Ruleset: rs.Registry})
	if err != nil {
		t.Fatal(err)
	}
	chars, err := seedRulesetCharacters(nil, nil, rs, reg)
	if err != nil {
		t.Fatal(err)
	}
	for id, preset := range reg.Presets {
		c, err := reg.newCharacterInstance(id, &preset)
		if err != nil {
			t.Fatal(err)
		}
		chars[id] = c
	}
	ss := f.session
	ss.CharacterSources = map[string]CharacterTOMLSource{}
	ss.Ruleset, ss.CharacterInstances, ss.ActionHistory, ss.PendingActions = rs, chars, nil, nil
	token := f.sceneA.Tokens["token-a"]
	token.CharacterInstanceID = actor
	f.sceneA.Tokens[token.ID] = token
	token.ID, token.CharacterInstanceID, token.OwnerIDs, token.X = "victim", target, []string{"alice", "bob"}, 95
	f.sceneA.Tokens[token.ID] = token
	other := f.sceneB.Tokens["token-b"]
	other.CharacterInstanceID = actor
	f.sceneB.Tokens[other.ID] = other
	f.sceneA.rebuildRuntime()
	rebuildCharacterReferences(ss)
	f.rng.next = 0
	return reg
}

type weaponCase struct {
	actor, action, item, target, choice string
	dice                                []int
}

var weaponCases = []weaponCase{
	{"iska", "bow", "bow", "skeleton", "add", []int{19, 1, 2, 3, 4}},
	{"iska", "bow", "bow", "skeleton", "skip", []int{8, 3}},
	{"iska", "bow", "bow", "skeleton", "", []int{0}},
	{"iska", "bow_far", "bow", "skeleton", "", []int{18, 13, 2}},
	{"iska", "shortsword", "shortsword", "skeleton", "add", []int{15, 4, 0}},
	{"radan", "longsword", "longsword", "skeleton", "", []int{16, 5}},
	{"mira", "mace", "mace", "skeleton", "", []int{17, 5}},
	{"linn", "throw", "dagger", "skeleton", "", []int{17, 1}},
	{"linn", "throw_far", "dagger", "skeleton", "", []int{14, 17, 1}},
	{"linn", "dagger", "dagger", "skeleton", "", []int{5}},
	{"bandit", "crossbow", "crossbow", "skeleton", "", []int{15, 3}},
	{"bandit", "crossbow_far", "crossbow", "skeleton", "", []int{19, 0}},
	{"bandit", "scimitar", "scimitar", "skeleton", "", []int{19, 1, 2}},
	{"radan", "longsword", "longsword", "zombie", "", []int{15, 2, 19}},
	{"radan", "longsword", "longsword", "zombie", "", []int{15, 2, 0}},
	{"radan", "longsword", "longsword", "zombie", "", []int{19, 2, 1}},
}

func r1Request(c weaponCase) *ActionExecutionRequest {
	return &ActionExecutionRequest{CharacterID: c.actor, ActorTokenID: "token-a", ActionID: c.action, SourceID: c.item + "_one", TargetTokenID: "victim", Target: &ActionInstanceRef{CharacterID: c.target}, ModeID: "use"}
}

type weaponObservation struct {
	Views                      []actionProgressView
	Events                     []string
	RawRolls                   []*ActionExecutionRoll
	Groups                     []dice.DiceGroup
	Pauses, Messages, Outcomes []string
	Rolls                      []actionNamedRoll
	Dice                       int
	Actor, Target              map[string]defs.StatValue
	Changes                    []ActionChange
}

func observeWeapon(t *testing.T, f diceCommandFixture, rs RulesetSnapshot, c weaponCase, manual bool) weaponObservation {
	t.Helper()
	r1Install(t, f, rs, c.actor, c.target)
	f.session.CombatSettings.ActionRollMode = "automatic"
	if manual {
		f.session.CombatSettings.ActionRollMode = "manual"
	}
	if c.target == "zombie" {
		r1Resource(f, c.target, "hp", 2)
	}
	f.rng.values = c.dice
	var o weaponObservation
	p := checkCommand(t, f, "alice", r1Request(c), nil)
	for p.Status == "waiting" {
		v := checkViewFor(f, p, "alice")
		if p.OwnerID != "alice" || v == nil || len(o.Pauses) > 6 {
			t.Fatalf("invalid pause: %+v", v)
		}
		o.Pauses = append(o.Pauses, v.StepKind+" "+v.StepName)
		snapshot := *v
		snapshot.ID, snapshot.Version, snapshot.Check = "", 0, nil // service IDs and deadlines vary per execution
		o.Views = append(o.Views, snapshot)
		role, choice := "", ""
		switch v.StepKind {
		case "choice":
			choice = c.choice
			data, err := json.Marshal(p)
			if err != nil {
				t.Fatal(err)
			}
			var restored actionProgress
			if err = json.Unmarshal(data, &restored); err != nil {
				t.Fatal(err)
			}
			f.session.PendingActions[p.ID] = &restored
			if err = validatePendingActions(f.session); err != nil {
				t.Fatal(err)
			}
		case "check":
			role = "target"
		case "reroll":
			role = "target"
			choice = "keep"
		}
		p = checkCommand(t, f, "alice", nil, checkReply(t, v, role, choice))
	}
	o.Actor = f.session.CharacterInstances[c.actor].ResourceCurrent
	o.Target = f.session.CharacterInstances[c.target].ResourceCurrent
	o.Dice = f.rng.next
	for _, e := range f.session.ActionHistory {
		o.Messages = append(o.Messages, e.Messages...)
		if len(e.Outcomes) > 0 || len(e.NamedRolls) > 0 || len(e.Messages) > 0 {
			o.Events = append(o.Events, fmt.Sprintf("%s %s:%d/%d/%d", e.ActionName, e.WorkflowState, len(e.Outcomes), len(e.NamedRolls), len(e.Messages)))
			o.RawRolls = append(o.RawRolls, e.Roll)
		}
		if e.Trace != nil {
			for _, step := range e.Trace.Steps {
				o.Groups = append(o.Groups, step.Dice...)
			}
		}
		for _, event := range e.Outcomes {
			o.Outcomes = append(o.Outcomes, event.Name+" "+event.Message)
		}
		o.Rolls = append(o.Rolls, e.NamedRolls...)
		var details actionDetails
		if len(e.Details) > 0 {
			if err := json.Unmarshal(e.Details, &details); err != nil {
				t.Fatal(err)
			}
		}
		o.Changes = append(o.Changes, details.Changes...)
	}
	return o
}

func r1Resource(f diceCommandFixture, id, key string, n int64) {
	c := f.session.CharacterInstances[id]
	if c.ResourceCurrent == nil {
		c.ResourceCurrent = map[string]defs.StatValue{}
	}
	c.ResourceCurrent[key] = defs.IntegerStatValue(n)
	f.session.CharacterInstances[id] = c
}

func r1Parse(t *testing.T, name string) RulesetSnapshot {
	t.Helper()
	return r1Import(t, r1Read(t, name))
}

func TestR1Weapons(t *testing.T) {
	rs := r1Parse(t, dndOriginal)
	working := r1Parse(t, dndWorking)
	f := newDiceCommandFixture(t)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	for _, manual := range []bool{true, false} {
		for _, c := range weaponCases {
			o := observeWeapon(t, f, rs, c, manual)
			got := observeWeapon(t, f, working, c, manual)
			if c.action == "bow" {
				text := strings.Join(got.Messages, " ")
				if c.choice == "add" && !strings.Contains(text, "Атака 25, колющий урон 17.") || c.choice == "skip" && !strings.Contains(text, "Атака 14, колющий урон 7.") || c.choice == "" && !strings.Contains(text, "Промах, на кости 1") {
					t.Fatal(text)
				}
			}
			if len(o.Groups) == 0 || len(o.Rolls) == 0 || o.Dice != len(c.dice) || !reflect.DeepEqual(o, got) {
				t.Fatalf("%s %s manual=%v before %+v\nafter %+v", c.actor, c.action, manual, o, got)
			}
		}
	}
}

func r1Sheets(t *testing.T, f diceCommandFixture, rs RulesetSnapshot) map[string]characterSnapshot {
	reg := r1Install(t, f, rs, "iska", "skeleton")
	out := map[string]characterSnapshot{}
	for id, n := range map[string]int{"radan": 49, "iska": 51, "mira": 55, "linn": 57, "goblin": 45, "minion": 45, "wolf": 41, "bandit": 43, "skeleton": 43, "zombie": 41, "harpy": 44} {
		sheet, err := buildCharacterSheet(f.session, f.session.Members["alice"], f.session.CharacterInstances[id], reg, 1, false, nil, false)
		if err != nil || len(sheet.ActionPreviews) != n {
			t.Fatalf("%s previews %d: %v", id, len(sheet.ActionPreviews), err)
		}
		for _, p := range sheet.ActionPreviews {
			if rs.actionPlans[p.ActionID].callOnly {
				t.Fatal("internal action exposed", p.ActionID)
			}
			// Formula source is different. Compare the rendered dice, modifiers,
			// notes and phase labels, including conditional and paid modes.
			for j := range p.Phases {
				p.Phases[j].Formula = ""
			}
		}
		out[id] = sheet
	}
	return out
}

func TestR1Sheets(t *testing.T) {
	f := newDiceCommandFixture(t)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	before, after := r1Parse(t, dndOriginal), r1Parse(t, dndWorking)
	for idx, rs := range []RulesetSnapshot{before, after} {
		public, internal := 0, 0
		for id, plan := range rs.actionPlans {
			if plan.callOnly {
				internal++
				continue
			}
			public++
			b, a := before.Registry.Actions[id], after.Registry.Actions[id]
			if b.Name != a.Name || b.Description != a.Description || !reflect.DeepEqual(b.Tags, a.Tags) {
				t.Fatal(id, "public definition changed")
			}
			for _, key := range []string{"ui", "modes", "target", "spatial_category", "range", "threat"} {
				if !reflect.DeepEqual(b.V04.Values()[key], a.V04.Values()[key]) {
					t.Fatal(id, key)
				}
			}
		}
		reg := rs.Registry
		if public != 92 || internal != 4-2*idx || len(reg.Objects) != 14 || len(reg.Presets) != 7 || len(reg.Effects) != 5 || len(reg.Stats) != 79 {
			t.Fatalf("D&D registry changed: %d public, %d internal", public, internal)
		}
	}
	old, now := r1Sheets(t, f, before), r1Sheets(t, f, after)
	for id, b := range old {
		a := now[id]
		if !reflect.DeepEqual(a.Effective.ActionSources, b.Effective.ActionSources) || !reflect.DeepEqual(a.SheetEntries, b.SheetEntries) || !reflect.DeepEqual(a.ActionSelectors, b.ActionSelectors) || !reflect.DeepEqual(a.InactiveActionSources, b.InactiveActionSources) || !reflect.DeepEqual(a.ActionGroups, b.ActionGroups) {
			t.Fatalf("%s sheet changed", id)
		}
		for i, p := range b.ActionPreviews {
			if !reflect.DeepEqual(p, a.ActionPreviews[i]) {
				t.Fatalf("%s %s\n%+v\n%+v", id, p.ActionID, p, a.ActionPreviews[i])
			}
		}
	}
}

func r1Prepare(f diceCommandFixture, who string, req *ActionExecutionRequest, reply *actionStepRequest) (*actionCommit, error) {
	p := &peer{sceneID: f.sceneA.ID, member: f.session.Members[who]}
	return f.server.prepareAction(f.session, p, Command{Type: "actionExecute", SceneID: p.sceneID, Action: req, ActionStep: reply, Seq: 1, at: time.Now()}, who+":test", strings.Repeat("a", 64))
}

func TestR1PauseGuards(t *testing.T) {
	f := newDiceCommandFixture(t)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	for _, name := range []string{dndOriginal, dndWorking} {
		rs := r1Parse(t, name)
		for _, test := range []string{"empty", "wrong", "cancel", "unequip", "move", "foreign"} {
			c := weaponCases[0]
			r1Install(t, f, rs, c.actor, c.target)
			f.session.CombatSettings.ActionRollMode = "manual"
			f.rng.values = c.dice
			req := r1Request(c)
			switch test {
			case "empty":
				r1Resource(f, c.actor, "ammo", 0)
			case "wrong":
				req.SourceID = "shortsword_one"
			case "foreign":
				token := f.sceneA.Tokens["victim"]
				token.OwnerIDs = []string{"bob"}
				f.sceneA.Tokens[token.ID] = token
				f.sceneA.rebuildRuntime()
				f.session.CombatSettings.ActionRollMode = "automatic"
				f.rng.values = []int{0}
			}
			commit, err := r1Prepare(f, "alice", req, nil)
			if test == "empty" || test == "wrong" {
				if err == nil || f.rng.next != 0 || len(f.session.ActionHistory) != 0 {
					t.Fatal(test, "unexpected cost or roll")
				}
				continue
			}
			if err != nil {
				t.Fatal(test, err)
			}
			commit.apply(f.session)
			p := commit.progress
			if test == "foreign" {
				if p.Status != "interrupted" || f.session.CharacterInstances[c.target].ResourceCurrent["hp"].Type() != "" {
					t.Fatal("unauthorized write")
				}
				continue
			}
			in := checkReply(t, checkViewFor(f, p, "alice"), "", "")
			if _, err := r1Prepare(f, "bob", nil, in); err == nil {
				t.Fatal("non-owner continued")
			}
			switch test {
			case "cancel":
				in.Cancel = true
			case "unequip":
				actor := f.session.CharacterInstances[c.actor]
				for i, item := range actor.Inventory {
					if item.ID == req.SourceID {
						actor.Inventory[i].Equipped = false
					}
				}
				f.session.CharacterInstances[c.actor] = actor
			case "move":
				token := f.sceneA.Tokens["victim"]
				token.X += 100000
				f.sceneA.Tokens[token.ID] = token
				f.sceneA.rebuildRuntime()
			}
			commit, err = r1Prepare(f, "alice", nil, in)
			if err != nil {
				t.Fatal(test, err)
			}
			commit.apply(f.session)
			if len(f.session.PendingActions) != 0 || f.rng.next != 0 || f.session.CharacterInstances[c.actor].ResourceCurrent["ammo"].Integer() != 19 {
				t.Fatal(test, "expected one paid attempt without a roll", commit.progress.Status)
			}
		}
	}
}

func TestR1CombatRestartAndReplay(t *testing.T) {
	f := newDiceCommandFixture(t)
	s, ss, sc := f.server, f.session, f.sceneA
	s.mu.Lock()
	defer s.mu.Unlock()
	c := weaponCases[0]
	r1Install(t, f, r1Parse(t, dndWorking), c.actor, c.target)
	ss.CombatSettings.ActionRollMode = "automatic"
	sc.Initiative.Entries = []maptools.InitiativeEntry{{TokenID: "token-a", Score: 20}, {TokenID: "victim", Score: 10}}
	f.rng.values = c.dice
	gm := &peer{session: ss.ID, member: ss.Members["gm"], sceneID: sc.ID, out: make(chan any, 64)}
	s.dirty = true
	if err := s.saveLocked(); err != nil {
		t.Fatal(err)
	}
	s.command(ss, gm, Command{Type: "initiativeUpdate", SceneID: sc.ID, Client: "turn", Seq: 1, InitiativeCommand: &maptools.InitiativeCommand{Operation: "start"}})
	p := &peer{session: ss.ID, member: ss.Members["alice"], sceneID: sc.ID, out: make(chan any, 64)}
	cmd := Command{Type: "actionExecute", SceneID: sc.ID, Client: "attack", Seq: 1, ActionGeneration: ss.ActionGeneration, BattleContext: ss.combatContext(), Action: r1Request(c)}
	s.command(ss, p, cmd)
	if ss.battle == nil || ss.battle.Open == "" {
		t.Fatal(ss.Receipts)
	}
	root := ss.battle.Open
	pending := ss.PendingActions[root]
	if pending == nil || f.rng.next != 1 || activeActionProgress(pending).Params["eligible"].Text != "true" {
		t.Fatal("missing decision", ss.Receipts)
	}
	v := checkViewFor(f, pending, "alice")
	if v.StepKind != "choice" || checkViewFor(f, pending, "bob") != nil {
		t.Fatal("choice audience")
	}
	raw, _ := json.Marshal(v)
	if strings.Contains(string(raw), "eligible") || strings.Contains(string(raw), "params") {
		t.Fatal("private arguments in reply")
	}
	loaded := testServer(t, f.root)
	loaded.rollService = s.rollService
	live := loaded.sessions[ss.ID]
	if live == nil || live.PendingActions[root] == nil || !reflect.DeepEqual(activeActionProgress(live.PendingActions[root]).Params, activeActionProgress(pending).Params) {
		t.Fatal("lost saved parameters")
	}
	p.member = live.Members["alice"]
	loaded.command(live, p, cmd)
	cmd.Action = nil
	cmd.Seq++
	cmd.ActionStep = checkReply(t, v, "", "add")
	loaded.command(live, p, cmd)
	count := len(live.ActionHistory)
	loaded.command(live, p, cmd)
	hero := live.CharacterInstances["iska"].ResourceCurrent
	if f.rng.next != 5 || len(live.PendingActions) != 0 || len(live.ActionHistory) != count || hero["ammo"].Integer() != 19 || hero["act"].Integer() != 0 || live.CharacterInstances["skeleton"].ResourceCurrent["hp"].Integer() != 0 {
		t.Fatal("incorrect payment, hit or replay", f.rng.next, len(live.PendingActions), live.Receipts)
	}
}

func r1Import(t *testing.T, text string) RulesetSnapshot {
	t.Helper()
	rs, err := ParseRulesetTOML([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	return rs
}

func TestR1Extension(t *testing.T) {
	f := newDiceCommandFixture(t)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	body := r1Read(t, dndWorking)
	blade := body[strings.Index(body, "[object.shortsword]"):]
	blade = blade[:strings.Index(blade, "\n[")]
	blade = strings.NewReplacer("[object.shortsword]", "[object.rapier]", "Короткий меч", "Рапира", "1d6", "1d8", "1к6", "1к8").Replace(blade)
	extra := strings.Replace(body, `objects=["object.shortsword"]`, `objects=["object.shortsword","object.rapier"]`, 1) + "\n" + blade
	equipped := strings.Replace(extra, `object="object.shortsword"`, `object="object.rapier"`, 1)
	o := observeWeapon(t, f, r1Import(t, equipped), weaponCases[4], true)
	if !strings.Contains(strings.Join(o.Messages, " "), "Рапира") {
		t.Fatal(o.Messages)
	}
	// Change the shared accuracy term exactly once. Every public entry must
	// use it, including previously missing attacks and both dagger ranges.
	changed := r1Import(t, strings.Replace(body, "result.die + stat.pb + if(source.", "result.die + 100 + stat.pb + if(source.", 1))
	for _, c := range weaponCases[:13] {
		c.dice = []int{14, 14, 1, 1, 1, 1}
		if c.actor == "iska" && c.action != "bow_far" {
			c.choice = "skip"
		}
		o := observeWeapon(t, f, changed, c, false)
		if !strings.Contains(strings.Join(o.Messages, " "), "Атака 1") {
			t.Fatal(c.action, o.Messages)
		}
	}
	for _, rs := range []RulesetSnapshot{r1Import(t, body), changed} {
		r1Install(t, f, rs, "iska", "skeleton")
		for _, a := range []string{"skills.athletics", "saves.save_dex"} {
			req := ActionExecutionRequest{ActionID: a, CharacterID: "iska", ActorTokenID: "token-a"}
			total := func() int64 {
				f.rng.values = []int{9}
				f.rng.next = 0
				out, err := ExecuteRulesetAction(f.session, f.sceneA.ID, f.session.Members["alice"], req, f.rng)
				if err != nil || out.progress != nil || f.rng.next != 1 {
					t.Fatal(a, err)
				}
				return out.Roll.Total
			}
			if n := total(); a == "skills.athletics" && n != 9 || a == "saves.save_dex" && n != 15 {
				t.Fatal(a, n)
			}
			if a == "saves.save_dex" {
				f.session.CharacterInstances["iska"] = WithStatOverride(f.session.CharacterInstances["iska"], "dex", defs.IntegerStatValue(19))
				if n := total(); n != 16 {
					t.Fatal(n)
				}
			}
		}
	}
}

func TestR1Recovery(t *testing.T) {
	f := newDiceCommandFixture(t)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	for _, path := range []string{dndOriginal, dndWorking} {
		rs := r1Parse(t, path)
		r1Install(t, f, rs, "mira", "iska")
		f.rng.values = []int{19, 1, 2}
		f.session.CombatSettings.ActionRollMode = "automatic"
		r1Resource(f, "iska", "hp", 0)
		for _, id := range []string{"heroes.aid", "cure"} {
			req := r1Request(weaponCase{actor: "mira", target: "iska", action: id})
			req.SourceID = ""
			checkCommand(t, f, "alice", req, nil)
		}
		if f.rng.next != 3 || f.session.CharacterInstances["iska"].ResourceCurrent["hp"].Integer() <= 0 {
			t.Fatal("failed to restore HP")
		}
		r1Resource(f, "mira", "hp", 1)
		commit, err := r1Prepare(f, "alice", &ActionExecutionRequest{CharacterID: "mira", ActorTokenID: "token-a", ActionID: "heroes.long", ModeID: "use"}, nil)
		if err != nil {
			t.Fatal(err)
		}
		commit.apply(f.session)
		if f.session.CharacterInstances["mira"].ResourceCurrent["hp"].Integer() <= 1 {
			t.Fatal("long rest did not restore HP")
		}
	}
}

func TestR1InvalidCalls(t *testing.T) {
	src := r1Read(t, dndWorking)
	for _, test := range []struct{ from, to, want string }{
		{`params = {eligible="boolean"}`, `params = {eligible="boolean",a="text",b="text",c="text",d="text",e="text",f="text",g="text",h="text"}`, "must declare"},
		{`label="source.strike"`, `label="'` + strings.Repeat("x", 257) + `'"`, "too large"},
		{`{id="target", kind="target", next="offer"}`, `{id="target", kind="target", next="roll"}, {id="roll",kind="roll",name="A",formula="1d20",check={role="target", threshold="8", success="yes", reroll={role="target", when="loss", mode="replace",resource="heroic",amount=1}},next="offer"}`, "paid decisions"},
		{`{id="target", kind="target", next="offer"}`, `{id="target", kind="target", next="nested"}, {id="nested",kind="call",name="A",commit="each",source="same",target="same",candidates=[{id="run",action="action.bow"}],next="offer"}`, "forbids"},
		{`name="Недоступно", next="skip"}},`, `name="Недоступно", next="write"}}, {id="write",kind="apply",message="test",next="skip"},`, "forbids"},
		{`args={eligible="result.eligible"}`, `args={}`, "args.eligible"},
		{`args={eligible=`, `args={unused=true,eligible=`, "args.unused"},
		{`args={eligible=`, `args={eligible=true,eligible=`, "eligible"},
		{`eligible="result.eligible"`, `eligible=1`, "expected boolean"},
		{`eligible="result.eligible"`, `eligible="1d6 > 0"`, "random"},
		{`eligible="result.eligible"`, `eligible="source.sneak"`, "unavailable"},
		{`output={add=false}`, `output={add=1}`, "expected boolean"},
		{`output={add=false}`, `output={add="result.option == 'add'"}`, "every path"},
		{`output={add=false}`, `output={add="param.far"}`, "param.far"},
		{`, output={add=false}`, ``, "output.add"},
		{`result.extra.add`, `result.extra.private`, "extra.private"},
		{`result.extra.add`, `result.option`, "every path"},
		{`commit = "one"`, "commit = \"one\"\ncount = \"1\"", "single fixed"},
		{`commit = "one"`, "commit = \"one\"\noptional = true", "single fixed"},
		{`commit = "one"`, `commit = "each"`, "require commit one"},
		{`returns = {add="boolean"}`, "cost={ammo=1}\nreturns = {add=\"boolean\"}", "remove costs"},
		{`objects=["object.longsword"]`, `objects=["object.longsword","object.bow"]`, "source.strike"},
		{`objects=["object.longsword"]`, `objects=["object.longsword","object.bad"]`, "unknown object"},
		{`, objects=["object.longsword"]`, ``, "allowlist"},
		{`action="action.weapon"`, `action="action.longsword"`, "args"},
		{`commit="each", candidates=`, `count="8", commit="each", candidates=`, "results"},
		{`commit="each", candidates=`, `count="9", commit="each", candidates=`, "count"},
	} {
		start := 0
		if test.from == `{id="target", kind="target", next="offer"}` {
			start = strings.Index(src, "[action.sneak_decision]")
		}
		changed := src[:start] + strings.Replace(src[start:], test.from, test.to, 1)
		if changed == src {
			t.Fatal("test did not edit", test.from)
		}
		if _, err := ParseRulesetTOML([]byte(changed)); err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("edit %s expected %s, got %v", test.to, test.want, err)
		}
	}
}

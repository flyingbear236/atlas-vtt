package server

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pelletier/go-toml/v2"

	defs "planar/internal/definition"
	"planar/internal/dice"
	"planar/internal/maptools"
	"planar/internal/rulesource"
)

const dndBeforeR1 = "testdata/dnd2024/before-r1.toml"
const dndAfterR1 = "testdata/dnd2024/after-r1.toml"

func r1Read(t testing.TB, name string) string {
	t.Helper()
	data, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return strings.ReplaceAll(string(data), "\r\n", "\n")
}

func r1Install(t testing.TB, f diceCommandFixture, rs RulesetSnapshot, actor, target string) EffectiveRegistry {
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

func workingWeaponCase(c weaponCase) weaponCase {
	switch c.action {
	case "longsword", "shortsword", "mace", "scimitar", "dagger":
		c.action = "weapon_melee"
	case "bow", "crossbow":
		c.action = "weapon_shoot"
	case "bow_far", "crossbow_far":
		c.action = "weapon_shoot_far"
	}
	return c
}

func workingWeaponRequest(c weaponCase) *ActionExecutionRequest {
	return r1Request(workingWeaponCase(c))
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
	if c.actor == "iska" && c.choice != "" && strings.HasPrefix(c.action, "weapon_") {
		dndIskaAction(t, f, "common.sneak_choice")
	}
	f.session.CombatSettings.ActionRollMode = "automatic"
	if manual {
		f.session.CombatSettings.ActionRollMode = "manual"
	}
	if c.target == "zombie" {
		r1Resource(f, c.target, "hp", 2)
	}
	f.rng.values = c.dice
	return playWeapon(t, f, c)
}

func playWeapon(t testing.TB, f diceCommandFixture, c weaponCase) weaponObservation {
	t.Helper()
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
	before, after := r1Parse(t, dndBeforeR1), r1Parse(t, dndAfterR1)
	f := newDiceCommandFixture(t)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	for _, manual := range []bool{true, false} {
		for _, c := range weaponCases {
			o := observeWeapon(t, f, before, c, manual)
			got := observeWeapon(t, f, after, c, manual)
			if len(o.Groups) == 0 || len(o.Rolls) == 0 || o.Dice != len(c.dice) || !reflect.DeepEqual(o, got) {
				t.Fatalf("%s %s manual=%v before %+v\nafter %+v", c.actor, c.action, manual, o, got)
			}
		}
	}
}

func TestWorkingDNDWeapons(t *testing.T) {
	f := newDiceCommandFixture(t)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	frozen := r1Parse(t, dndAfterR1)
	rs := loadWorkingDND(t, f)
	for _, c := range weaponCases {
		automatic := observeWeapon(t, f, rs, workingWeaponCase(c), false)
		manual := observeWeapon(t, f, rs, workingWeaponCase(c), true)
		if manual.Dice != len(c.dice) || automatic.Dice != manual.Dice || len(manual.Groups) == 0 ||
			!reflect.DeepEqual(automatic.Actor, manual.Actor) || !reflect.DeepEqual(automatic.Target, manual.Target) ||
			!reflect.DeepEqual(automatic.Messages, manual.Messages) || !reflect.DeepEqual(automatic.Outcomes, manual.Outcomes) ||
			!reflect.DeepEqual(automatic.Changes, manual.Changes) || len(automatic.Rolls) != len(manual.Rolls) {
			t.Fatalf("%s %s automatic %+v\nmanual %+v", c.actor, c.action, automatic, manual)
		}
		for i, roll := range automatic.Rolls {
			if other := manual.Rolls[i]; roll.Name != other.Name || roll.Total != other.Total {
				t.Fatal(c.action, roll, other)
			}
		}
		if c.action == "longsword" && c.target == "skeleton" && (len(automatic.Pauses) != 0 || len(automatic.Events) != 1) {
			t.Fatal("ordinary strike must resolve in one command", automatic.Pauses, automatic.Events)
		}
		switch c.action {
		case "longsword", "mace", "scimitar", "dagger", "crossbow":
			original := observeWeapon(t, f, frozen, c, false)
			if original.Dice != automatic.Dice || original.Target["hp"] != automatic.Target["hp"] ||
				!reflect.DeepEqual(original.Groups, automatic.Groups) || original.Actor["ammo"] != automatic.Actor["ammo"] {
				t.Fatal(c.action, c.target, "changed outcome since R1", original, automatic)
			}
		}
		if c.action == "bow" {
			want := map[string]string{"add": "Атака 25, колющий урон 17.", "skip": "Атака 14, колющий урон 7.", "": "Промах, на кости 1"}[c.choice]
			if text := strings.Join(manual.Messages, " "); !strings.Contains(text, want) {
				t.Fatal(text)
			}
		}
	}
}

func TestWorkingDNDWeaponExtraCall(t *testing.T) {
	f := newDiceCommandFixture(t)
	base := loadWorkingDND(t, f)
	extra := loadWorkingDND(t, f, func(src string) string {
		return editDND(t, src, "action", "weapon", func(body map[string]any) {
			damage := dndStep(t, body, "damage")
			args := dndRun(t, body, "impact")["args"].(map[string]any)
			if damage["next"] != "impact" || args["amount"] != "result.damage" {
				t.Fatal("missing weapon damage input")
			}
			damage["next"] = "measured"
			args["amount"] = "result.measured.n"
			steps := body["steps"].([]any)
			at := slices.IndexFunc(steps, func(step any) bool { return step.(map[string]any)["id"] == "impact" })
			body["steps"] = slices.Insert(steps, at, any(map[string]any{
				"id": "measured", "kind": "call", "name": "Урон", "source": "none", "target": "none", "commit": "one", "next": "impact",
				"candidates": []any{map[string]any{"id": "run", "action": "action.measure", "args": map[string]any{"n": "result.damage"}}},
			}))
		}) + `
[action.measure]
call_only = true
params = {n="number"}
returns = {n="number"}
steps = [{id="done", kind="finish", output={n="param.n"}}]
`
	})
	c := workingWeaponCase(weaponCases[0])
	want := observeWeapon(t, f, base, c, true)
	if got := observeWeapon(t, f, extra, c, true); !reflect.DeepEqual(got, want) {
		t.Fatalf("identity call changed attack: %+v vs %+v", got, want)
	}
}

func TestCompoundResultBoundary(t *testing.T) {
	// Each of eight calls records 15 calculations and one manual roll.
	src := `
[character.hero]
name="Hero"
actions=["action.series"]
[character.other]
name="Other"
[action.series]
steps=[
  {id="repeat",kind="call",name="Series",count="8",commit="each",source="none",target="none",candidates=[{id="run",action="action.unit"}],next="end"},
  {id="end",kind="finish"}
]
[action.unit]
call_only=true
steps=[
`
	for i := range 15 {
		src += fmt.Sprintf(`{id="v%d",kind="calculate",type="number",formula="1",next="v%d"},`, i, i+1)
	}
	src += `{id="v15",kind="roll",name="Roll",formula="1d6",next="done"},{id="done",kind="finish"}]`
	f := newDiceCommandFixture(t)
	r1Install(t, f, r1Import(t, src), "hero", "other")
	f.session.CombatSettings.ActionRollMode = "manual"
	f.rng.values = make([]int, 8)
	p := checkCommand(t, f, "alice", &ActionExecutionRequest{ActionID: "series", CharacterID: "hero", ActorTokenID: "token-a"}, nil)
	for range 8 {
		if err := validatePendingActions(f.session); err != nil {
			t.Fatal(err)
		}
		p = checkCommand(t, f, "alice", nil, checkReply(t, checkViewFor(f, p, "alice"), "", ""))
	}
	if p.Status != "completed" || p.Compound.Results != 128 || f.rng.next != 8 {
		t.Fatal(p.Status, p.Compound, f.rng.next)
	}
	over := strings.Replace(src, `id="end",kind="finish"`, `id="end",kind="finish",locals={extra={type="number",formula="1"}}`, 1)
	if _, err := ParseRulesetTOML([]byte(over)); err == nil || !strings.Contains(err.Error(), "results 129/128") {
		t.Fatal("expected result budget error", err)
	}
}

func TestWorkingDNDSkipsLocalDamageBranch(t *testing.T) {
	f := newDiceCommandFixture(t)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	rs := loadWorkingDND(t, f, func(source string) string {
		return editDND(t, source, "action", "weapon", func(body map[string]any) {
			damage := dndStep(t, body, "damage")
			damage["locals"].(map[string]any)["ambush"].(map[string]any)["formula"] = "1 / stat.edge > 0"
		})
	})
	miss := observeWeapon(t, f, rs, workingWeaponCase(weaponCases[2]), false)
	if miss.Dice != 1 || len(miss.Pauses) != 0 || !strings.Contains(strings.Join(miss.Messages, " "), "Промах, на кости 1") {
		t.Fatal("a miss entered the damage branch", miss)
	}
}

func r1Sheets(t *testing.T, f diceCommandFixture, rs RulesetSnapshot) map[string]characterSnapshot {
	t.Helper()
	reg := r1Install(t, f, rs, "iska", "skeleton")
	out := map[string]characterSnapshot{}
	for _, id := range []string{"radan", "iska", "mira", "linn", "goblin", "minion", "wolf", "bandit", "skeleton", "zombie", "harpy"} {
		sheet, err := buildCharacterSheet(f.session, f.session.Members["alice"], f.session.CharacterInstances[id], reg, 1, false, nil, false)
		if err != nil || len(sheet.ActionPreviews) == 0 {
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

func TestWorkingDNDSheets(t *testing.T) {
	f := newDiceCommandFixture(t)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	sheets := r1Sheets(t, f, loadWorkingDND(t, f))
	if findActionPreview(t, sheets["mira"].ActionPreviews, "bolt").TargetAdmission {
		t.Fatal("a spell allowed on visible characters should not query the target list")
	}
	for _, c := range weaponCases {
		found := false
		for _, p := range sheets[c.actor].ActionPreviews {
			if p.ActionID == workingWeaponCase(c).action && p.SourceID == c.item+"_one" {
				if p.TargetAdmission {
					t.Fatal("an unrestricted weapon should not query the target list", p.ActionID)
				}
				found = true
				break
			}
		}
		if !found {
			t.Fatal(c.actor, "missing weapon preview for", c.action, c.item)
		}
	}
}

func TestR1Sheets(t *testing.T) {
	f := newDiceCommandFixture(t)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	before, after := r1Parse(t, dndBeforeR1), r1Parse(t, dndAfterR1)
	for _, rs := range []RulesetSnapshot{before, after} {
		for id, plan := range rs.actionPlans {
			if plan.callOnly {
				continue
			}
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
	}
	old, now := r1Sheets(t, f, before), r1Sheets(t, f, after)
	for id, b := range old {
		a := now[id]
		if !reflect.DeepEqual(a.Effective.ActionSources, b.Effective.ActionSources) || !reflect.DeepEqual(a.SheetEntries, b.SheetEntries) || !reflect.DeepEqual(a.ActionSelectors, b.ActionSelectors) || !reflect.DeepEqual(a.InactiveActionSources, b.InactiveActionSources) || !reflect.DeepEqual(a.ActionGroups, b.ActionGroups) {
			t.Fatalf("%s sheet changed", id)
		}
		for _, p := range b.ActionPreviews {
			found := false
			for _, preview := range a.ActionPreviews {
				if reflect.DeepEqual(p, preview) {
					found = true
					break
				}
			}
			if !found {
				t.Fatalf("%s %s: missing equivalent preview %+v", id, p.ActionID, p)
			}
		}
	}
}

func r1Prepare(f diceCommandFixture, who string, req *ActionExecutionRequest, reply *actionStepRequest) (*actionCommit, error) {
	p := &peer{sceneID: f.sceneA.ID, member: f.session.Members[who]}
	return f.server.prepareAction(f.session, p, Command{Type: "actionExecute", SceneID: p.sceneID, Action: req, ActionStep: reply, Seq: 1, at: time.Now()}, who+":test", strings.Repeat("a", 64))
}

func TestCrossbowFiresOnceOnResolution(t *testing.T) {
	f := newDiceCommandFixture(t)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	weapon := weaponCase{actor: "bandit", action: "crossbow", item: "crossbow", target: "skeleton"}
	rs := loadWorkingDND(t, f)
	file := workingDNDPath
	for _, tc := range []struct {
		mode, result string
		dice         []int
	}{
		{"manual", "cancel", nil},
		{"manual", "miss", []int{0}},
		{"manual", "hit", []int{15, 3}},
		{"automatic", "miss", []int{0}},
		{"automatic", "hit", []int{15, 3}},
	} {
		r1Install(t, f, rs, weapon.actor, weapon.target)
		f.session.CombatSettings.ActionRollMode = tc.mode
		f.rng.values = tc.dice
		req := workingWeaponRequest(weapon)
		var reply *actionStepRequest
		for step := 0; ; step++ {
			m, err := r1Prepare(f, "gm", req, reply)
			if err != nil {
				t.Fatal(file, tc, err)
			}
			m.apply(f.session)
			if f.session.CharacterInstances[weapon.actor].ResourceCurrent["ammo"].Integer() != 19 {
				t.Fatal(file, tc, "expected one bolt spent on the initial command")
			}
			shots := 0
			for _, event := range compoundPublication(m) {
				if event.attack == nil {
					continue
				}
				shots++
				path := event.attack.projectile
				if path == nil || path.Miss != (tc.result == "miss") || event.entry.Roll == nil || event.entry.ChildID == "" {
					t.Fatal(file, tc, "shot must follow the resolving weapon roll", path)
				}
			}
			if m.progress.Status != "waiting" {
				status, want := "completed", 1
				if tc.result == "cancel" {
					status, want = "cancelled", 0
				}
				if m.progress.Status != status || shots != want || f.rng.next != len(tc.dice) {
					t.Fatal(file, tc, m.progress.Status, shots, f.rng.next)
				}
				break
			}
			if tc.mode != "manual" || shots != 0 || step >= 2 {
				t.Fatal(file, tc, "unexpected pause or early shot", step, shots)
			}
			req, reply = nil, checkReply(t, checkViewFor(f, m.progress, "gm"), "", "")
			reply.Cancel = tc.result == "cancel"
		}
	}
}

func TestWorkingDNDWeaponNPCStates(t *testing.T) {
	f := newDiceCommandFixture(t)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	rs := loadWorkingDND(t, f)
	restricted := loadWorkingDND(t, f, npcOnlyWeapon(t))
	attack := weaponCases[5]
	for _, tc := range []struct {
		target  string
		owned   bool
		npcOnly bool
		hp      int64
	}{
		{"skeleton", false, false, 4},
		{"skeleton", true, false, 4},
		{"mira", true, false, 3},
		{"skeleton", true, true, 13},
	} {
		rules := rs
		if tc.npcOnly {
			rules = restricted
		}
		attack.target = tc.target
		reg := r1Install(t, f, rules, attack.actor, attack.target)
		target := f.sceneA.Tokens["victim"]
		target.OwnerIDs = nil
		if tc.owned {
			target.OwnerIDs = []string{"bob"}
		}
		f.sceneA.Tokens[target.ID] = target
		f.sceneA.rebuildRuntime()
		f.session.CombatSettings.ActionRollMode = "automatic"
		f.rng.values = attack.dice
		req := workingWeaponRequest(attack)
		query := *req
		query.Target, query.TargetTokenID = nil, ""
		viewer := dndPeer(f.session, f.sceneA, "alice", "token-a")
		f.server.sendActionTargets(f.session, viewer, Command{SceneID: f.sceneA.ID, Action: &query})
		reply := (<-viewer.out).(map[string]any)
		options, ok := reply["targets"].([]actionTargetOption)
		offered := false
		for _, option := range options {
			offered = offered || option.TokenID == target.ID
		}
		if !ok || offered == (tc.npcOnly && tc.owned) {
			t.Fatal("target preview disagrees with weapon access", tc, reply)
		}
		commit, err := r1Prepare(f, "alice", req, nil)
		if !offered {
			if err != errActionTargetRejected || commit != nil || f.rng.next != 0 ||
				f.session.CharacterInstances[attack.target].ResourceCurrent["hp"].Type() != "" {
				t.Fatal("the NPC rule wrote to another player's character", err)
			}
			continue
		}
		if err != nil {
			t.Fatal("weapon attack failed", tc, err)
		}
		commit.apply(f.session)
		foe := f.session.CharacterInstances[attack.target]
		state, err := characterStatsForRegistry(foe, reg)
		if err != nil {
			t.Fatal(err)
		}
		hindered, _ := state.StatValues["stat.hindered"].(bool)
		if commit.progress.Status != "completed" || !hindered || foe.ResourceCurrent["hp"].Integer() != tc.hp {
			t.Fatal("target did not receive damage and mastery", tc, commit.progress.Status, hindered, foe.ResourceCurrent)
		}
	}
}

// Keep exercising the opt-in NPC restriction independently of D&D's weapon policy.
func npcOnlyWeapon(t testing.TB) func(string) string {
	return func(src string) string {
		return editDND(t, src, "action", "weapon", func(body map[string]any) {
			if body["target_stats"] == nil || body["npc_target_stats"] != nil {
				t.Fatal("unexpected weapon write policy")
			}
			body["npc_target_stats"] = body["target_stats"]
			delete(body, "target_stats")
		})
	}
}

func TestWorkingDNDPauseGuards(t *testing.T) {
	f := newDiceCommandFixture(t)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	rs := loadWorkingDND(t, f)
	restricted := loadWorkingDND(t, f, npcOnlyWeapon(t))
	for _, test := range []string{"empty", "wrong", "cancel", "unequip", "replace", "move", "foreign", "gone", "owner"} {
		c := weaponCases[0]
		rules := rs
		if test == "foreign" || test == "owner" {
			rules = restricted
		}
		r1Install(t, f, rules, c.actor, c.target)
		f.session.CombatSettings.ActionRollMode = "manual"
		f.rng.values = c.dice
		req := workingWeaponRequest(c)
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
		if test == "empty" || test == "wrong" || test == "foreign" {
			if err == nil || commit != nil || f.rng.next != 0 || len(f.session.ActionHistory) != 0 ||
				test == "foreign" && (err != errActionTargetRejected || f.session.CharacterInstances[c.actor].ResourceCurrent["ammo"].Type() != "") {
				t.Fatal(test, "unexpected cost or roll")
			}
			continue
		}
		if err != nil {
			t.Fatal(test, err)
		}
		commit.apply(f.session)
		p := commit.progress
		if p.PaymentCommit == "" || p.PaymentCommit != f.session.ActionHistory[0].ExecutionID || f.rng.next != 0 {
			t.Fatal("manual attack did not record the payment before the roll")
		}
		in := checkReply(t, checkViewFor(f, p, "alice"), "", "")
		if _, err := r1Prepare(f, "bob", nil, in); err == nil {
			t.Fatal("non-owner continued")
		}
		switch test {
		case "cancel":
			in.Cancel = true
		case "unequip", "replace":
			actor := f.session.CharacterInstances[c.actor]
			for i, item := range actor.Inventory {
				if item.ID == req.SourceID {
					if test == "unequip" {
						actor.Inventory[i].Equipped = false
					} else {
						actor.Inventory[i].ObjectID = "crossbow"
					}
				}
			}
			f.session.CharacterInstances[c.actor] = actor
		case "move":
			token := f.sceneA.Tokens["victim"]
			token.X += 100000
			f.sceneA.Tokens[token.ID] = token
			f.sceneA.rebuildRuntime()
		case "gone":
			delete(f.sceneA.Tokens, "victim")
			f.sceneA.rebuildRuntime()
			rebuildCharacterReferences(f.session)
		case "owner":
			token := f.sceneA.Tokens["victim"]
			token.OwnerIDs = []string{"bob"}
			f.sceneA.Tokens[token.ID] = token
			f.sceneA.rebuildRuntime()
		}
		commit, err = r1Prepare(f, "alice", nil, in)
		if err != nil {
			t.Fatal(test, err)
		}
		commit.apply(f.session)
		if (test == "gone" || test == "owner") && (commit.progress.Status != "interrupted" ||
			commit.entry.WorkflowNote != errActionTargetRejected.Error() || f.session.CharacterInstances[c.target].ResourceCurrent["hp"].Type() != "") {
			t.Fatal(test, "unsafe interruption", commit.entry.WorkflowNote)
		}
		if len(f.session.PendingActions) != 0 || f.rng.next != 0 || f.session.CharacterInstances[c.actor].ResourceCurrent["ammo"].Integer() != 19 {
			t.Fatal(test, "expected one paid attempt without a roll", commit.progress.Status)
		}
	}
}

func TestWorkingDNDPauseOwnershipChange(t *testing.T) {
	t.Run("visible target", func(t *testing.T) { testWeaponOwnershipChange(t, false) })
	t.Run("NPC only", func(t *testing.T) { testWeaponOwnershipChange(t, true) })
}

func testWeaponOwnershipChange(t *testing.T, restricted bool) {
	f := newDiceCommandFixture(t)
	s, ss, sc := f.server, f.session, f.sceneA
	s.mu.Lock()
	defer s.mu.Unlock()
	attack := weaponCases[1]
	var edits []func(string) string
	if restricted {
		edits = append(edits, npcOnlyWeapon(t))
	}
	r1Install(t, f, loadWorkingDND(t, f, edits...), attack.actor, attack.target)
	foe := sc.Tokens["victim"]
	foe.OwnerIDs = nil
	sc.Tokens[foe.ID] = foe
	sc.rebuildRuntime()
	ss.CombatSettings.ActionRollMode = "manual"
	f.rng.values = attack.dice
	s.command(ss, dndPeer(ss, sc, "alice", "token-a"), dndActionCommand(ss, sc, "bow", 1, workingWeaponRequest(attack)))
	if len(ss.PendingActions) != 1 || f.rng.next != 0 {
		t.Fatal("expected a paid pause", ss.Receipts)
	}
	pending := ss.PendingActions[ss.ActionHistory[len(ss.ActionHistory)-1].WorkflowID]
	pending = checkCommand(t, f, "alice", nil, checkReply(t, checkViewFor(f, pending, "alice"), "", ""))
	damage := checkReply(t, checkViewFor(f, pending, "alice"), "", "")
	owners := []string{"bob"}
	s.command(ss, dndPeer(ss, sc, "gm", "token-a"), Command{Type: "properties", Client: "transfer", Seq: 1, SceneID: sc.ID, Token: Token{ID: foe.ID}, Properties: Properties{OwnerIDs: &owners}})
	if restricted {
		last := ss.ActionHistory[len(ss.ActionHistory)-1]
		if len(ss.PendingActions) != 0 || last.WorkflowState != "interrupted" || last.WorkflowNote != errActionTargetRejected.Error() ||
			f.rng.next != 1 || ss.CharacterInstances[attack.actor].ResourceCurrent["ammo"].Integer() != 19 {
			t.Fatal("lost access left a hidden prompt or repeated the payment", last.WorkflowState, last.WorkflowNote, ss.Receipts)
		}
		return
	}
	if !reflect.DeepEqual(sc.Tokens[foe.ID].OwnerIDs, owners) || len(ss.PendingActions) != 1 || f.rng.next != 1 {
		t.Fatal("changing the target's owner should preserve the damage roll", ss.Receipts)
	}
	if _, err := r1Prepare(f, "bob", nil, damage); err == nil {
		t.Fatal("target owner took over the attack")
	}
	done := checkCommand(t, f, "alice", nil, damage)
	if done.Status != "completed" || len(ss.PendingActions) != 0 || f.rng.next != 2 ||
		ss.CharacterInstances[attack.actor].ResourceCurrent["ammo"].Integer() != 19 ||
		ss.CharacterInstances[attack.target].ResourceCurrent["hp"].Integer() != 6 {
		t.Fatal("expected one arrow and damage to the original target")
	}
}

func TestWorkingDNDCombatRestartAndReplay(t *testing.T) {
	f := newDiceCommandFixture(t)
	s, ss, sc := f.server, f.session, f.sceneA
	s.mu.Lock()
	defer s.mu.Unlock()
	c := weaponCases[0]
	r1Install(t, f, loadWorkingDND(t, f), c.actor, c.target)
	dndIskaAction(t, f, "common.sneak_choice")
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
	cmd := Command{Type: "actionExecute", SceneID: sc.ID, Client: "attack", Seq: 1, ActionGeneration: ss.ActionGeneration, BattleContext: ss.combatContext(), Action: workingWeaponRequest(c)}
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
	if strings.Contains(string(raw), "eligible") || strings.Contains(string(raw), "params") || strings.Contains(string(raw), "locals") {
		t.Fatal("private arguments in reply")
	}
	itemBefore := workingWeaponRequest(c).SourceID
	if pending.Request.SourceID != itemBefore || ss.CharacterInstances["iska"].ResourceCurrent["ammo"].Integer() != 19 {
		t.Fatal("missing paid weapon instance")
	}
	loaded := testServer(t, f.root)
	loaded.rollService = s.rollService
	live := loaded.sessions[ss.ID]
	if live == nil || live.PendingActions[root] == nil || !reflect.DeepEqual(activeActionProgress(live.PendingActions[root]).Params, activeActionProgress(pending).Params) {
		t.Fatal("lost saved parameters")
	}
	weapon := live.PendingActions[root].Call.Child
	if live.PendingActions[root].Request.SourceID != itemBefore || weapon.Locals["ability"].Text != "3" {
		t.Fatal("reloaded action lost its weapon or snapshot", weapon)
	}
	// A later change to the live actor does not change the paid attack's modifier.
	live.CharacterInstances["iska"] = WithStatOverride(live.CharacterInstances["iska"], "dex", defs.IntegerStatValue(10))
	host := httptest.NewServer(loaded.routes())
	defer host.Close()
	alice := dialRaw(t, host.URL, f.alice)
	defer alice.Close()
	bob := dialRaw(t, host.URL, f.bob)
	defer bob.Close()
	aliceHistory := subscribeDiceScene(t, alice, sc.ID)
	bobHistory := subscribeDiceScene(t, bob, sc.ID)
	var pendingViews []actionProgressView
	if err := json.Unmarshal(aliceHistory["pendingActions"], &pendingViews); err != nil ||
		len(pendingViews) != 1 || pendingViews[0].ID != root || !pendingViews[0].CanContinue ||
		strings.Contains(string(bobHistory["pendingActions"]), root) {
		t.Fatal("wrong scene-level decision after reload", aliceHistory["pendingActions"], bobHistory["pendingActions"], err)
	}
	wire := actionCommandWire{Type: cmd.Type, SceneID: cmd.SceneID, Client: cmd.Client, Seq: cmd.Seq,
		ActionGeneration: cmd.ActionGeneration, BattleContext: cmd.BattleContext, Action: cmd.Action}
	sendCommand(t, alice, wire)
	actionACK(t, alice, true)
	wire.Action = nil
	wire.Seq++
	wire.ActionStep = checkReply(t, &pendingViews[0], "", "add")
	sendCommand(t, alice, wire)
	actionACK(t, alice, false)
	loaded.mu.Lock()
	count := len(live.ActionHistory)
	loaded.mu.Unlock()
	sendCommand(t, alice, wire)
	actionACK(t, alice, true)
	loaded.mu.Lock()
	defer loaded.mu.Unlock()
	hero := live.CharacterInstances["iska"].ResourceCurrent
	if count < 2 {
		t.Fatal("missing weapon history")
	}
	entry := live.ActionHistory[count-2]
	if entry.ActionName != "Короткий лук" || entry.SourceID != itemBefore ||
		!strings.Contains(strings.Join(entry.Messages, " "), "колющий урон 17") {
		t.Fatal("the weapon or its frozen damage modifier was lost", entry.ActionName, entry.SourceID, entry.Messages)
	}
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

// Decode a private copy. The working ruleset may use dotted keys, inline
// arrays or array tables. Keep unrelated fields and grants intact.
func editDND(t testing.TB, src, kind, id string, change func(map[string]any)) string {
	t.Helper()
	doc, _, err := rulesource.V04Source([]byte(src))
	if err != nil || doc[kind][id] == nil {
		t.Fatalf("missing %s.%s: %v", kind, id, err)
	}
	var body map[string]any
	if err := toml.Unmarshal([]byte(doc[kind][id].TOML()), &body); err != nil {
		t.Fatal(err)
	}
	change(body)
	fields, err := defs.NewRulesetFields(body)
	if err != nil {
		t.Fatal(err)
	}
	changed, err := rewriteMechanicSource(workingDNDPath, src, kind, id, fields)
	if err != nil || changed == src {
		t.Fatalf("failed to edit %s.%s: %v", kind, id, err)
	}
	return changed
}

func grantDND(t testing.TB, src, kind, id string, actions ...string) string {
	t.Helper()
	return editDND(t, src, kind, id, func(body map[string]any) {
		list, _ := body["actions"].([]any)
		for _, action := range actions {
			if slices.Contains(list, any("action."+action)) {
				t.Fatalf("%s.%s already has action.%s", kind, id, action)
			}
			list = append(list, "action."+action)
		}
		body["actions"] = list
	})
}

func r1FixtureRow(t *testing.T, fields *defs.RulesetFields, list, id string) (map[string]any, map[string]any) {
	t.Helper()
	if fields == nil {
		t.Fatalf("missing definition for %s entry %q", list, id)
	}
	var body map[string]any
	if err := toml.Unmarshal([]byte(fields.TOML()), &body); err != nil {
		t.Fatal(err)
	}
	return body, dndRow(t, body, list, id)
}

func dndRow(t testing.TB, body map[string]any, list, id string) map[string]any {
	t.Helper()
	rows, _ := body[list].([]any)
	var found map[string]any
	for _, raw := range rows {
		row, _ := raw.(map[string]any)
		if row["id"] == id {
			if found != nil {
				t.Fatalf("duplicate %s entry %q", list, id)
			}
			found = row
		}
	}
	if found == nil {
		t.Fatalf("missing %s entry %q", list, id)
	}
	return found
}

func dndStep(t testing.TB, body map[string]any, id string) map[string]any {
	t.Helper()
	return dndRow(t, body, "steps", id)
}

func dndRun(t testing.TB, body map[string]any, id string) map[string]any {
	t.Helper()
	return dndRow(t, dndStep(t, body, id), "candidates", "run")
}

func TestWorkingDNDExtension(t *testing.T) {
	f := newDiceCommandFixture(t)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	originalSet := loadWorkingDND(t, f)
	body := r1Read(t, workingDNDPath)
	iska, sword := r1FixtureRow(t, originalSet.Characters["iska"], "inventory", "shortsword_one")
	if sword["object"] != "object.shortsword" || sword["equipped"] != true {
		t.Fatal("expected Iska's equipped shortsword", sword)
	}
	sword["object"] = "object.rapier"
	iska["inventory"] = append(iska["inventory"].([]any),
		map[string]any{"id": "rapier_spare", "object": "object.rapier", "equipped": false},
		map[string]any{"id": "longsword_test", "object": "object.longsword", "equipped": true},
		map[string]any{"id": "outsider", "object": "object.lookalike", "equipped": true})
	equipped, err := rewriteMechanicSource(workingDNDPath, body, "character", "iska", sheetFields(t, iska))
	if err != nil {
		t.Fatal(err)
	}

	// Extend the current set with three compatible definitions and a rapier.
	// The common action and its candidate stay the same.
	blade := originalSet.Registry.Objects["shortsword"]
	asRapier := strings.NewReplacer("Короткий меч", "Рапира", "1d6", "1d8", "1к6", "1к8")
	rapierTOML := asRapier.Replace(blade.TOML())
	for _, id := range []string{"test_blade_a", "test_blade_b", "test_blade_c", "rapier"} {
		equipped += "\n[object." + id + "]\n" + rapierTOML
	}
	lookalike := maps.Clone(blade.Values())
	delete(lookalike, "actions")
	delete(lookalike, "action_ui")
	equipped += "\n[object.lookalike]\n" + asRapier.Replace(sheetFields(t, lookalike).TOML())
	rs := loadWorkingDND(t, f, func(string) string { return equipped })
	meleeRun := func(set RulesetSnapshot) actionCallCandidate {
		t.Helper()
		for _, step := range set.actionPlans["weapon_melee"].steps {
			if step.id == "attack" && step.call != nil {
				for _, c := range step.call.candidates {
					if c.id == "run" && c.actionID == "weapon" {
						return c
					}
				}
			}
		}
		t.Fatal("missing weapon_melee attack")
		return actionCallCandidate{}
	}
	inherited := meleeRun(rs).inheritedObjects
	if inherited["lookalike"] || !inherited["rapier"] {
		t.Fatal("incorrect melee sources", inherited)
	}
	wantInherited := len(meleeRun(originalSet).inheritedObjects) + 4
	if got := len(inherited); got != wantInherited {
		t.Fatalf("inherited types = %d, want %d", got, wantInherited)
	}
	o := observeWeapon(t, f, rs, workingWeaponCase(weaponCases[4]), true)
	if !strings.Contains(strings.Join(o.Messages, " "), "Рапира") || o.Views[0].Name != "Рапира" {
		t.Fatal(o.Messages, o.Views)
	}
	reg := r1Install(t, f, rs, "iska", "skeleton")
	sheet, err := buildCharacterSheet(f.session, f.session.Members["alice"], f.session.CharacterInstances["iska"], reg, 1, false, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	key := "weapon_melee"
	rapier := sheet.ItemDetails["shortsword_one"].ActionUI[key]
	if rapier.Name != "Рапира" || !strings.Contains(rapier.Description, "1к8") ||
		sheet.ItemDetails["rapier_spare"].ActionUI[key] != rapier || len(sheet.ItemDetails["outsider"].ActionUI) != 0 ||
		sheet.ItemDetails["longsword_test"].ActionUI[key].Name != "Длинный меч" {
		t.Fatal("incorrect source presentation", sheet.ItemDetails)
	}
	for _, source := range []string{"rapier_spare", "outsider", "forged"} {
		req := workingWeaponRequest(weaponCases[4])
		req.SourceID = source
		if _, err := r1Prepare(f, "alice", req, nil); err == nil || f.rng.next != 0 {
			t.Fatal("unavailable source executed", source, err)
		}
	}
	narrow := loadWorkingDND(t, f, func(string) string {
		return editDND(t, equipped, "action", "weapon_melee", func(body map[string]any) {
			c := dndRun(t, body, "attack")
			delete(c, "inherit_source")
			c["objects"] = []any{"object.longsword"}
		})
	})
	if objects := meleeRun(narrow).objects; len(objects) != 1 || objects[0] != "longsword" {
		t.Fatal("expected a longsword-only weapon_melee allowlist", objects)
	}
	r1Install(t, f, narrow, "iska", "skeleton")
	if _, err := r1Prepare(f, "alice", workingWeaponRequest(weaponCases[4]), nil); err == nil || f.rng.next != 0 {
		t.Fatal("explicit allowlist admitted rapier", err)
	}
	// Change the shared accuracy term exactly once. Every public entry must
	// use it, including previously missing attacks and both dagger ranges.
	changed := loadWorkingDND(t, f, func(source string) string {
		return editDND(t, source, "action", "weapon", func(body map[string]any) {
			die := dndStep(t, body, "die")
			die["formula"] = die["formula"].(string) + " + 100"
		})
	})
	for _, c := range weaponCases[:13] {
		c.dice = []int{14, 14, 1, 1, 1, 1}
		if c.actor == "iska" && c.action != "bow_far" {
			c.choice = "skip"
		}
		o := observeWeapon(t, f, changed, workingWeaponCase(c), false)
		if !strings.Contains(strings.Join(o.Messages, " "), "Атака 1") {
			t.Fatal(c.action, o.Messages)
		}
	}
	unrelated := loadWorkingDND(t, f, func(source string) string {
		return source + "\n[stat.unrelated_stat]\ndefault = 23\n"
	})
	baseline := loadWorkingDND(t, f)
	if a, b := observeWeapon(t, f, baseline, workingWeaponCase(weaponCases[5]), false), observeWeapon(t, f, unrelated, workingWeaponCase(weaponCases[5]), false); !reflect.DeepEqual(a, b) {
		t.Fatal("an unrelated stat changed the weapon outcome")
	}
	for _, rs := range []RulesetSnapshot{baseline, unrelated, changed} {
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

func TestWorkingDNDRecovery(t *testing.T) {
	f := newDiceCommandFixture(t)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	rs := loadWorkingDND(t, f)
	r1Install(t, f, rs, "mira", "iska")
	f.rng.values = []int{19, 1, 2}
	f.session.CombatSettings.ActionRollMode = "automatic"
	r1Resource(f, "iska", "hp", 0)
	for _, id := range []string{"heroes.aid", "cure"} {
		req := workingWeaponRequest(weaponCase{actor: "mira", target: "iska", action: id})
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

func TestWorkingDNDInvalidCalls(t *testing.T) {
	f := newDiceCommandFixture(t)
	rs := loadWorkingDND(t, f)
	name := filepath.Base(workingDNDPath)
	src := r1Read(t, workingDNDPath)

	// Redeclare position's distance alongside ambush, keeping the damage formula intact.
	weapon, damage := r1FixtureRow(t, rs.Registry.Actions["weapon"].V04, "steps", "damage")
	locals, _ := damage["locals"].(map[string]any)
	if locals["ambush"] == nil || locals["distance"] != nil {
		t.Fatal("unexpected action.weapon damage locals", locals)
	}
	locals["distance"] = map[string]any{"type": "number", "formula": "0"}
	duplicate, err := rewriteMechanicSource(name, src, "action", "weapon", sheetFields(t, weapon))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rs.compileFiles(map[string]string{name: duplicate}, true); err == nil || !strings.Contains(err.Error(), `step "damage" locals.distance: duplicate local name`) {
		t.Errorf("expected a duplicate distance local in damage, got %v", err)
	}

	// Compile each invalid edit against the real v3 definitions. The only raw
	// syntax mutation below deliberately creates a duplicate TOML key.
	check := func(changed, want string) {
		t.Helper()
		if _, err := rs.compileFiles(map[string]string{name: changed}, true); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("expected %s, got %v", want, err)
		}
	}
	invalid := func(id, want string, edit func(map[string]any)) {
		t.Helper()
		check(editDND(t, src, "action", id, edit), want)
	}
	check(editDND(t, src, "object", "longsword", func(body map[string]any) {
		body["wrong_ability"] = body["ability"]
		delete(body, "ability")
	}), "source.ability")
	for _, tc := range []struct{ local, formula, want string }{
		{"ability", "local.ability", "cyclic dependency"},
		{"distance", "if(param.far, ' · далеко', 4)", "locals.distance"},
		{"distance", "if(param.far, ' · далеко', dice('1d6'))", "locals.distance"},
		{"distance", "result.die", "not defined on every path"},
		{"distance", "local.note", "not defined on every path"},
		{"distance", "value", "unknown or unavailable"},
	} {
		invalid("weapon", tc.want, func(body map[string]any) {
			dndStep(t, body, "position")["locals"].(map[string]any)[tc.local].(map[string]any)["formula"] = tc.formula
		})
	}
	invalid("weapon", "unavailable target", func(body map[string]any) {
		dndStep(t, body, "target")["locals"] = map[string]any{"exposed": map[string]any{"type": "number", "formula": "target.stat.ac"}}
	})
	invalid("weapon", "not defined on every path", func(body map[string]any) {
		dndStep(t, body, "done")["locals"] = map[string]any{"missed": map[string]any{"type": "boolean", "formula": "local.sneak"}}
	})
	invalid("sneak_decision", "must declare", func(body map[string]any) {
		params := body["params"].(map[string]any)
		for _, key := range []string{"a", "b", "c", "d", "e", "f", "g"} {
			params[key] = "text"
		}
	})
	invalid("weapon_melee", "too large", func(body map[string]any) {
		dndRun(t, body, "attack")["args"].(map[string]any)["label"] = "'" + strings.Repeat("x", 257) + "'"
	})
	for _, tc := range []struct{ after, step, want string }{
		{"target", `id="roll",kind="roll",name="A",formula="1d20",check={role="target",threshold="8",success="yes",reroll={role="target",when="loss",mode="replace",resource="heroic",amount=1}}`, "paid decisions"},
		{"target", `id="nested",kind="call",name="A",commit="each",source="same",target="same",candidates=[{id="run",action="action.weapon_shoot"}]`, "forbids"},
		{"offer", `id="write",kind="apply",message="test"`, "forbids"},
	} {
		invalid("sneak_decision", tc.want, func(body map[string]any) {
			var edit map[string]any
			if err := toml.Unmarshal([]byte("step={"+tc.step+"}"), &edit); err != nil {
				t.Fatal(err)
			}
			step := edit["step"].(map[string]any)
			prev := dndStep(t, body, tc.after)
			if tc.after == "offer" {
				prev = prev["otherwise"].(map[string]any)
			}
			step["next"], prev["next"] = prev["next"], step["id"]
			steps := body["steps"].([]any)
			i := slices.IndexFunc(steps, func(s any) bool { return s.(map[string]any)["id"] == tc.after })
			body["steps"] = slices.Insert(steps, i+1, any(step))
		})
	}
	for _, tc := range []struct {
		key   string
		value any
		want  string
	}{
		{"eligible", nil, "args.eligible"}, {"unused", true, "args.unused"}, {"eligible", 1, "expected boolean"},
		{"eligible", "1d6 > 0", "random"}, {"eligible", "source.sneak", "unavailable"},
	} {
		invalid("weapon", tc.want, func(body map[string]any) {
			args := dndRun(t, body, "extra")["args"].(map[string]any)
			if tc.value == nil {
				delete(args, tc.key)
			} else {
				args[tc.key] = tc.value
			}
		})
	}
	const marker = "duplicate_eligible_key"
	keys := editDND(t, src, "action", "weapon", func(body map[string]any) {
		args := dndRun(t, body, "extra")["args"].(map[string]any)
		if args["eligible"] == nil {
			t.Fatal("missing eligible")
		}
		args[marker] = true
	})
	if strings.Count(keys, marker) != 1 {
		t.Fatal("ambiguous duplicate argument")
	}
	check(strings.Replace(keys, marker, "eligible", 1), "eligible")
	for _, tc := range []struct {
		value any
		want  string
	}{{1, "expected boolean"}, {"result.option == 'add'", "every path"}, {"param.far", "param.far"}, {nil, "output.add"}} {
		invalid("sneak_decision", tc.want, func(body map[string]any) {
			skip := dndStep(t, body, "skip")
			if tc.value == nil {
				delete(skip, "output")
			} else {
				skip["output"] = map[string]any{"add": tc.value}
			}
		})
	}
	for _, tc := range []struct{ formula, want string }{{"result.extra.private", "extra.private"}, {"result.option", "every path"}} {
		invalid("weapon", tc.want, func(body map[string]any) {
			note := dndStep(t, body, "damage")["locals"].(map[string]any)["note"].(map[string]any)
			note["formula"] = "if(" + tc.formula + ", 'a', '')"
		})
	}
	for _, tc := range []struct {
		key   string
		value any
		want  string
	}{{"count", "1", "single fixed"}, {"optional", true, "single fixed"}, {"commit", "each", "require commit one"}} {
		invalid("weapon", tc.want, func(body map[string]any) { dndStep(t, body, "extra")[tc.key] = tc.value })
	}
	invalid("sneak_decision", "remove costs", func(body map[string]any) { body["cost"] = map[string]any{"ammo": 1} })
	for _, tc := range []struct {
		objects []any
		want    string
	}{{[]any{"object.longsword", "object.bow"}, "source.strike"}, {[]any{"object.longsword", "object.bad"}, "unknown object"}, {nil, "allowlist"}} {
		invalid("weapon_melee", tc.want, func(body map[string]any) {
			candidate := dndRun(t, body, "attack")
			delete(candidate, "inherit_source")
			if tc.objects != nil {
				candidate["objects"] = tc.objects
			}
		})
	}
	invalid("weapon_melee", "args", func(body map[string]any) { dndRun(t, body, "attack")["action"] = "action.weapon_melee" })
	for _, tc := range []struct{ count, want string }{{"8", "results"}, {"9", "count"}} {
		invalid("bite", tc.want, func(body map[string]any) { dndStep(t, body, "attack")["count"] = tc.count })
	}
}

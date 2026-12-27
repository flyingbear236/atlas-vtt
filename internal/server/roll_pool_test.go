package server

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestPoolScalarBaseline(t *testing.T) {
	const src = `
[action.sum]
name = "Сумма"
roll = "5d10"

[character.hero]
name = "Инициатор"
actions = ["action.sum"]

[character.goblin]
name = "Собеседник"
`
	for _, values := range [][]int{{9, 9, 6, 2, 0}, {9, 2, 6, 9, 0}} {
		f := checkFixture(t, src, false, values...)
		result, err := ExecuteRulesetAction(f.session, f.sceneA.ID, f.session.Members["alice"], ActionExecutionRequest{CharacterID: "hero", ActorTokenID: "token-a", ActionID: "sum"}, f.rng)
		if err != nil || result.Roll == nil || result.Roll.Total != 31 || result.Roll.Info != nil || result.progress != nil || f.rng.next != 5 {
			t.Fatal(err, result.Roll, f.rng.next)
		}
	}
}

const poolExample = "testdata/v5/social.toml"

func poolRequest(action string) *ActionExecutionRequest {
	return &ActionExecutionRequest{CharacterID: "hero", ActorTokenID: "token-a", ActionID: action}
}

func TestPoolSkills(t *testing.T) {
	src := r1Example(t, "Два навыка с общим пулом")
	if strings.TrimSpace(strings.ReplaceAll(r1Read(t, poolExample), "\r\n", "\n")) != strings.TrimSpace(src) {
		t.Fatal("social example and handbook diverged")
	}
	for _, tc := range []struct {
		action string
		values []int
		total  int64
		flag   string
	}{
		{"persuade", []int{9, 9, 6, 2, 0}, 5, "Обычный критический успех"},
		{"persuade", []int{9, 2, 6, 9, 0}, 5, "Критический успех с проявлением Зверя"},
		{"persuade", []int{4, 2, 1, 3, 0}, 0, "Провал с проявлением Зверя"},
		{"deceive", []int{9, 9, 9, 9}, 8, "Критический успех с проявлением Зверя"},
	} {
		f := checkFixture(t, src, true, tc.values...)
		p := checkCommand(t, f, "alice", poolRequest(tc.action), nil)
		if f.rng.next != 0 {
			t.Fatal("preview drew dice")
		}
		v := checkViewFor(f, p, "alice")
		p = checkCommand(t, f, "alice", nil, checkReply(t, v, "actor", ""))
		v = checkViewFor(f, p, "alice")
		side := v.Check.Sides[0]
		d := side.Result
		if d.Total != tc.total || len(d.Info.Faces) != len(tc.values) || !slices.Equal(d.Info.Pool.Flags, []string{tc.flag}) || side.Limit != len(tc.values)-2 || side.Cost.Amount != "1" {
			t.Fatal(side, d, d.Info.Pool)
		}
		if checkViewFor(f, p, "gm").CanContinue {
			t.Fatal("GM may not spend player's resource")
		}
		p = checkCommand(t, f, "alice", nil, checkReply(t, v, "actor", "keep"))
		if p.Status != "completed" || f.rng.next != len(tc.values) || f.session.CharacterInstances["hero"].ResourceCurrent["will"].Type() != "" {
			t.Fatal("skip charged", p)
		}
	}
}

func TestPoolSocialAttributePairs(t *testing.T) {
	source := r1Read(t, poolExample)
	source = strings.NewReplacer(
		"\"stat.persuasion\"", "\"stat.charisma + stat.persuasion\"",
		"actions = [\"action.persuade\", \"action.deceive\"]", "actions = [\"action.persuade\", \"action.deceive\", \"action.intimidate\"]",
		"[stat.persuasion]\nname = \"Убеждение\"\ndefault = 5", "[stat.persuasion]\nname = \"Убеждение\"\ndefault = 2",
	).Replace(source)
	source += `
[stat.charisma]
default = 3
[stat.resolve]
default = 3
[stat.intimidation]
default = 1
[action.intimidate]
name = "Запугивание"
steps = [
  {id="skill", kind="call", name="Запугивание", source="none", target="none", commit="each", candidates=[{id="try", action="action.social", args={size="stat.resolve + stat.intimidation"}}], next="done"},
  {id="done", kind="finish"}
]
`
	for _, tc := range []struct {
		id          string
		pool, total int
		faces       []int
	}{
		{"persuade", 5, 5, []int{9, 6, 9, 2, 0}},
		{"intimidate", 4, 3, []int{9, 6, 5, 2}},
	} {
		t.Run(tc.id, func(t *testing.T) {
			f := checkFixture(t, source, true, tc.faces...)
			p := checkCommand(t, f, "alice", poolRequest(tc.id), nil)
			p = checkCommand(t, f, "alice", nil, checkReply(t, checkViewFor(f, p, "alice"), "actor", ""))
			view := checkViewFor(f, p, "alice")
			if view == nil || view.Check == nil || len(view.Check.Sides) != 1 {
				t.Fatal("expected a pool reroll decision", view, p.Status)
			}
			side := view.Check.Sides[0]
			if side.Result.Total != int64(tc.total) || len(side.Result.Info.Faces) != tc.pool || side.Limit != tc.pool-2 {
				t.Fatal(side, side.Result)
			}
			p = checkCommand(t, f, "alice", nil, checkReply(t, view, "actor", "keep"))
			if p.Status != "completed" || f.rng.next != tc.pool || f.session.CharacterInstances["hero"].ResourceCurrent["will"].Type() != "" {
				t.Fatal("declining a reroll must not consume willpower", p)
			}
		})
	}
}

func TestPoolAtomic(t *testing.T) {
	src := `
[action.small]
name="Короткая проверка"
pool={zero="empty",sides=8,groups=[{id="basic",name="Простые",size="3"}],counts={hits={min=4}}}
roll="count.hits"
message="Успехи {roll}"
[character.hero]
name="А"
actions=["action.small"]
[character.goblin]
name="Б"
`
	for _, size := range []string{"3", "0"} {
		f := checkFixture(t, strings.Replace(src, `size="3"`, `size="`+size+`"`, 1), true, 1, 3, 6)
		res, err := ExecuteRulesetAction(f.session, f.sceneA.ID, f.session.Members["alice"], *poolRequest("small"), f.rng)
		if err != nil || res.Roll == nil || res.progress != nil || len(res.Messages) != 1 || size == "3" && (res.Roll.Total != 2 || f.rng.next != 3 || res.Messages[0] != "Успехи 2") || size == "0" && (res.Roll.Total != 0 || f.rng.next != 0) {
			t.Fatal(err, res.Roll, res.Messages, f.rng.next)
		}
	}
}

func TestPoolSocialAtomic(t *testing.T) {
	// Reuse the sample's groups, counters and formula without a decision.
	src := poolCheckExample(t, false)
	pool := src[strings.Index(src, "pool={"):strings.Index(src, ",\n     reroll=")]
	pool = strings.ReplaceAll(pool, "won", "(total >= 3)")
	total := src[strings.Index(src, "formula=")+len("formula=") : strings.Index(src, ",\n   check=")]
	src = src[:strings.Index(src, "steps = [")] + pool + "}\nroll=" + total + "\n" + src[strings.Index(src, "[character.hero]"):]
	f := checkFixture(t, src, true, 9, 2, 6, 9, 0)
	m, err := r1Prepare(f, "alice", poolRequest("social"), nil)
	if err != nil {
		t.Fatal(err)
	}
	m.apply(f.session)
	roll := m.entry.Roll
	if m.progress != nil || f.rng.next != 5 || roll == nil || roll.Total != 5 || !slices.Equal(roll.Info.Pool.Flags, []string{"Критический успех с проявлением Зверя"}) {
		t.Fatal(roll, f.rng.next)
	}
}

// The same rule without the skill wrappers lets the tests observe the
// individual check result and use the exact same counters on either side.
func poolCheckExample(t *testing.T, versus bool) string {
	src := r1Read(t, poolExample)
	src = src[:strings.Index(src, "[action.persuade]")] + strings.ReplaceAll(src[strings.Index(src, "[character.hero]"):], `"action.persuade", "action.deceive"`, `"action.social"`)
	src = strings.ReplaceAll(src, "action.persuade", "action.social")
	src = strings.Replace(src, "call_only = true\nparams = {size=\"number\"}", "", 1)
	src = strings.Replace(src, "param.size", "stat.persuasion", 1)
	if versus {
		pool := src[strings.Index(src, "pool={")+5 : strings.Index(src, ",\n   formula=")]
		target := strings.ReplaceAll(pool, `size="stat.`, `size="target.stat.`)
		src = strings.Replace(src, `threshold="3"`, `versus="count.hits + 2 * floor(count.tens / 2)", opponent="Ответ", tie="target", reveal="together", opponent_result="other", opponent_pool=`+target, 1)
		src = strings.Replace(src, "steps = [", `target="select(character)"
spatial=false
steps = [
  {id="target", kind="target", next="test"},`, 1)
	}
	return src
}

func poolReply(t *testing.T, v *actionProgressView, role string, indexes ...int) *actionStepRequest {
	in := checkReply(t, v, role, "reroll")
	for _, side := range v.Check.Sides {
		if side.Role == role {
			for _, i := range indexes {
				in.DiceIDs = append(in.DiceIDs, fmt.Sprintf("%s.%d", side.Result.Info.Pool.ID, i))
			}
		}
	}
	return in
}

func TestPoolRetryAdmission(t *testing.T) {
	f := checkFixture(t, poolCheckExample(t, false), false, 4, 4, 1, 3, 0, 8)
	p := checkCommand(t, f, "alice", poolRequest("social"), nil)
	v := checkViewFor(f, p, "alice")
	good := poolReply(t, v, "actor", 2)
	reject := func(who string, in *actionStepRequest) {
		t.Helper()
		if m, err := r1Prepare(f, who, nil, in); m != nil || err == nil || f.rng.next != 5 || f.session.PendingActions[p.ID] != p {
			t.Fatal("illegal selection changed state", in, m, err)
		}
	}
	for _, ids := range [][]int{nil, {2, 2}, {4}, {1, 2, 3, 4}, {0}, {100}} {
		reject("alice", poolReply(t, v, "actor", ids...))
	}
	wrong := *good
	wrong.Version++
	reject("alice", &wrong)
	reject("bob", good)
	reject("gm", good)
	token := f.sceneA.Tokens["token-a"]
	token.OwnerIDs = []string{"bob"}
	f.sceneA.Tokens[token.ID] = token
	reject("alice", good)
	token.OwnerIDs = []string{"alice"}
	f.sceneA.Tokens[token.ID] = token
	r1Resource(f, "hero", "will", 0)
	reject("alice", good)
	r1Resource(f, "hero", "will", 1)
	final := checkCommand(t, f, "alice", nil, good)
	info := final.Rolls[0].Check.Sides[0].Info
	if !slices.Equal(info.Faces, []int{5, 9, 2, 4, 1}) || info.Pool.Before[2] != 5 || f.rng.next != 6 || p.Check.Sides[0].Die.Info.Faces[1] != 5 || f.session.CharacterInstances["hero"].ResourceCurrent["will"].Integer() != 0 {
		t.Fatal(info)
	}
	if m, err := r1Prepare(f, "alice", nil, good); err == nil || m != nil || f.rng.next != 6 {
		t.Fatal("closed request accepted")
	}
	f.rng.values = append(f.rng.values, 0, 1, 2, 3, 4)
	again := checkCommand(t, f, "alice", poolRequest("social"), nil)
	if again.Status != "completed" || again.Rolls[0].Check.Sides[0].Reason != "unavailable" {
		t.Fatal("exhausted resource offered")
	}
}

func TestPoolOwnerAfterGMRoll(t *testing.T) {
	f := checkFixture(t, r1Read(t, poolExample), true, 4, 2, 1, 3, 0, 7)
	p := checkCommand(t, f, "gm", poolRequest("persuade"), nil)
	p = checkCommand(t, f, "gm", nil, checkReply(t, checkViewFor(f, p, "gm"), "actor", ""))
	if checkViewFor(f, p, "gm").CanContinue || checkViewFor(f, p, "bob").CanContinue {
		t.Fatal("only the owner can pay")
	}
	reply := poolReply(t, checkViewFor(f, p, "alice"), "actor", 1)
	p = checkCommand(t, f, "alice", nil, reply)
	if p.Status != "completed" || f.rng.next != 6 || f.session.CharacterInstances["hero"].ResourceCurrent["will"].Integer() != 0 {
		t.Fatal(p.Status, f.rng.next)
	}
}

func TestPoolVersus(t *testing.T) {
	src := poolCheckExample(t, true)
	f := checkFixture(t, src, true, 9, 9, 6, 2, 0, 5, 6, 7, 3, 0, 1, 9, 9)
	unplaceOpponents(f)
	req := checkRequest("social")
	req.ActorTokenID, req.TargetTokenID = "", ""
	p := checkCommand(t, f, "alice", req, nil)
	a, b := checkViewFor(f, p, "alice"), checkViewFor(f, p, "bob")
	if len(a.Check.Sides[1].Parts) > 0 || len(b.Check.Sides[0].Parts) > 0 {
		t.Fatal("opponent size leaked")
	}
	p = checkCommand(t, f, "alice", nil, checkReply(t, a, "actor", ""))
	if checkViewFor(f, p, "bob").Check.Sides[0].Result != nil || f.rng.next != 5 {
		t.Fatal("premature reveal")
	}
	p = checkCommand(t, f, "bob", nil, checkReply(t, b, "target", ""))
	a, b = checkViewFor(f, p, "alice"), checkViewFor(f, p, "bob")
	if a.Check.Sides[0].Result.Total != 5 || b.Check.Sides[1].Result.Total != 3 || a.Check.Sides[1].Limit != 0 || b.Check.Sides[0].Cost != nil || checkViewFor(f, p, "gm").CanContinue {
		t.Fatal("wrong costs or comparison", a.Check, b.Check)
	}
	first, second := poolReply(t, a, "actor", 1), poolReply(t, b, "target", 1, 2)
	wrong := *first
	wrong.DiceIDs = second.DiceIDs
	if m, err := r1Prepare(f, "alice", nil, &wrong); m != nil || err == nil || f.rng.next != 10 {
		t.Fatal("foreign dice accepted")
	}
	p = checkCommand(t, f, "alice", nil, first)
	if p.Status != "waiting" || checkViewFor(f, p, "bob").Check.Sides[0].Result != nil || checkViewFor(f, p, "bob").Check.Winner != "" || f.rng.next != 11 {
		t.Fatal("first choice invalidated sibling or exposed replacement")
	}
	raw, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	var restored actionProgress
	if err := json.Unmarshal(raw, &restored); err != nil {
		t.Fatal(err)
	}
	p = &restored
	f.session.PendingActions[p.ID] = p
	if err := validatePendingActions(f.session); err != nil {
		t.Fatal(err)
	}
	p = checkCommand(t, f, "bob", nil, second)
	if p.Status != "completed" || p.Results["test"].Text != "2" || p.Results["other"].Text != "5" || p.Results["passed"].Text != "false" || p.Results[returnKey("other", "crit")].Text != "true" || p.Results[returnKey("test", "failure")].Text != "true" || f.rng.next != 13 {
		t.Fatal(p.Results)
	}
	for _, id := range []string{"hero", "goblin"} {
		if v := f.session.CharacterInstances[id].ResourceCurrent["will"]; v.Type() == "" || v.Integer() != 0 {
			t.Fatal(id, v)
		}
	}
	f.session.Members["watch"] = &Member{ID: "watch", Role: "player"}
	for _, who := range []string{"watch", "alice", "bob", "gm"} {
		viewer := &peer{sceneID: f.sceneA.ID, member: f.session.Members[who]}
		events, _ := actionHistoryPageForPeer(f.session, viewer, 0)
		raw, _ := json.Marshal(events)
		if strings.Contains(string(raw), "Голод") != (who != "watch") {
			t.Fatal(who, string(raw))
		}
	}
}

func TestPoolSocketReplayAndRestart(t *testing.T) {
	f := checkFixture(t, strings.Replace(poolCheckExample(t, false), `threshold="3"`, `threshold="2"`, 1), false, 4, 2, 1, 3, 0)
	a := actionConnection(t, f, f.alice)
	sendCommand(t, a, actionCommandWire{Type: "actionExecute", SceneID: f.sceneA.ID, Client: "alpha", Seq: 1, Action: poolRequest("social")})
	event := actionACK(t, a, false)
	view := func() *actionProgressView {
		f.server.mu.Lock()
		defer f.server.mu.Unlock()
		return checkViewFor(f, f.session.PendingActions[event.WorkflowID], "alice")
	}
	retry := actionCommandWire{Type: "actionExecute", SceneID: f.sceneA.ID, Client: "alpha", Seq: 2, ActionStep: poolReply(t, view(), "actor", 1, 2)}
	restart := func(values ...int) {
		a.Close()
		f.host.Close()
		f.server = testServer(t, f.root)
		f.session = f.server.sessions[f.session.ID]
		f.sceneA = f.session.Scenes["scene-a"]
		f.rng = &deterministicDiceRNG{values: values, failAt: -1}
		f.server.rollService = NewRollService(f.rng)
		f.host = httptest.NewServer(f.server.routes())
		t.Cleanup(f.host.Close)
		a = actionConnection(t, f, f.alice)
	}
	deadline := view().Check.Deadline
	restart(7, 8)
	restored := view()
	if restored.Check.Deadline != deadline || !slices.Equal(retry.ActionStep.DiceIDs, poolReply(t, restored, "actor", 1, 2).DiceIDs) {
		t.Fatal("new dice or deadline after restart")
	}
	sendCommand(t, a, retry)
	accepted := actionACK(t, a, false)
	result := accepted.NamedRolls[0].Check
	d := result.Sides[0]
	if result.Winner != "actor" || d.Total != 2 || len(d.Info.Pool.Flags) != 0 || !slices.Equal(d.Info.Faces, []int{8, 9, 2, 4, 1}) || f.rng.next != 2 || d.Paid == nil {
		t.Fatal(d, result)
	}
	sendCommand(t, a, retry)
	if actionACK(t, a, true).ExecutionID != accepted.ExecutionID || f.rng.next != 2 {
		t.Fatal("double spend")
	}
	restart()
	defer a.Close()
	sendCommand(t, a, retry)
	replay := actionACK(t, a, true)
	if replay.ExecutionID != accepted.ExecutionID || f.rng.next != 0 || len(f.session.PendingActions) > 0 || !slices.Equal(replay.NamedRolls[0].Check.Sides[0].Info.Faces, d.Info.Faces) || f.session.CharacterInstances["hero"].ResourceCurrent["will"].Integer() != 0 {
		t.Fatal("replayed after load", replay)
	}
}

func TestPoolLimitsAndTimeout(t *testing.T) {
	src := poolCheckExample(t, false)
	for _, tc := range [][3]string{
		{"size=\"stat.persuasion\"", "size=\"-1\"", "size"},
		{"size=\"stat.persuasion\"", "size=\"1.5\"", "size"},
		{"size=\"stat.persuasion\"", "size=\"101\"", "size"},
		{"size=\"stat.persuasion\"", "size=\"1d10\"", "size"},
		{"zero=\"empty\"", "zero=\"random\"", "zero"},
		{"group=\"normal\"", "group=\"missing\"", "reroll.group"},
		{"red={group=\"hunger\"", "red={group=\"other\"", "counts.red.group"},
		{"count.tens / 2", "count.missing / 2", "formula"},
		{"count.tens / 2", "1d10 / 2", "formula"},
		{"resource=\"will\"", "resource=\"unknown\"", "resource"},
	} {
		if _, err := ParseRulesetTOML([]byte(strings.Replace(src, tc[0], tc[1], 1))); err == nil || !strings.Contains(err.Error(), tc[2]) {
			t.Fatal(tc, err)
		}
	}
	zero := strings.Replace(src, "default = 5", "default = 0", 1)
	f := checkFixture(t, zero, true)
	empty := checkCommand(t, f, "alice", poolRequest("social"), nil)
	if empty.Status != "completed" || empty.Results["test"].Text != "0" || f.rng.next != 0 {
		t.Fatal("empty pool prompted for a roll", empty.Status, empty.Results, f.rng.next)
	}
	f = checkFixture(t, strings.Replace(zero, "zero=\"empty\"", "zero=\"reject\"", 1), true)
	if m, err := r1Prepare(f, "alice", poolRequest("social"), nil); m != nil || err == nil || f.rng.next != 0 {
		t.Fatal("forbidden empty pool", err)
	}
	f = checkFixture(t, strings.Replace(src, "default = 2", "default = 9", 1), false, 1, 2, 3, 4, 5)
	p := checkCommand(t, f, "alice", poolRequest("social"), nil)
	d := p.Rolls[0].Check.Sides[0]
	if p.Status != "completed" || d.Reason != "protected" || d.Info.Pool.Groups[1].Count != 5 || f.rng.next != 5 {
		t.Fatal(d)
	}
	f = checkFixture(t, strings.Replace(poolCheckExample(t, true), "default = 5", "default = 48", 1), false)
	if m, err := r1Prepare(f, "alice", checkRequest("social"), nil); m != nil || err == nil || f.rng.next != 0 {
		t.Fatal("over budget", err)
	}
	f = checkFixture(t, src, false, 4, 2, 1, 3, 0)
	p = checkCommand(t, f, "alice", poolRequest("social"), nil)
	f.server.expireCheck(f.session, p, p.Check.Deadline.Add(time.Second))
	if len(f.session.PendingActions) != 0 || f.rng.next != 5 || f.session.CharacterInstances["hero"].ResourceCurrent["will"].Type() != "" {
		t.Fatal("timeout spent a resource")
	}
}

func TestPoolMixedAndPrivate(t *testing.T) {
	base := poolCheckExample(t, true)
	start := strings.Index(base, "opponent_pool=")
	end := strings.Index(base[start:], ", success=") + start
	src := strings.Replace(base[:start-2]+base[end:], `versus="count.hits + 2 * floor(count.tens / 2)"`, `versus="1d20"`, 1)
	for _, tc := range []struct {
		values       []int
		winner       string
		actor, other string
	}{
		{[]int{9, 9, 6, 2, 0, 2}, "actor", "5", "3"},
		{[]int{5, 6, 7, 3, 0, 4}, "target", "3", "5"},
		{[]int{5, 6, 7, 3, 0, 2}, "target", "3", "3"},
	} {
		f := checkFixture(t, src, false, tc.values...)
		p := checkCommand(t, f, "alice", checkRequest("social"), nil)
		v := checkViewFor(f, p, "alice")
		p = checkCommand(t, f, "alice", nil, checkReply(t, v, "actor", "keep"))
		if p.Results["test"].Text != tc.actor || p.Results["other"].Text != tc.other || p.Rolls[0].Check.Winner != tc.winner || f.rng.next != 6 {
			t.Fatal(p.Results)
		}
		guard := f.sceneA.Tokens["guard"]
		visible := guard
		visible.ID = "duplicate"
		f.sceneA.Tokens[visible.ID] = visible
		guard.Hidden = true
		f.sceneA.Tokens[guard.ID] = guard
		f.sceneA.rebuildRuntime()
		rebuildCharacterReferences(f.session)
		for _, who := range []string{"alice", "gm"} {
			viewer := &peer{sceneID: f.sceneA.ID, member: f.session.Members[who]}
			events, _ := actionHistoryPageForPeer(f.session, viewer, 0)
			raw, _ := json.Marshal(events)
			if strings.Contains(string(raw), "Голод") != (who == "gm") {
				t.Fatal(who, string(raw))
			}
		}
	}
}

func TestPoolWorkingDNDRegression(t *testing.T) {
	f := newDiceCommandFixture(t)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	rs := loadWorkingDND(t, f)
	shot := observeWeapon(t, f, rs, workingWeaponCase(weaponCase{actor: "iska", target: "skeleton", action: "bow", item: "bow", dice: []int{14, 3}}), true)
	if len(shot.Pauses) != 2 || len(shot.Rolls) != 2 || shot.Rolls[0].Name != "Попадание" || shot.Rolls[1].Name != "Урон" || shot.Dice != 2 {
		t.Fatal(shot.Pauses, shot.Rolls)
	}
	r1Install(t, f, rs, "mira", "iska")
	f.session.CombatSettings.ActionRollMode = "automatic"
	f.rng.values = []int{1, 2, 0, 19}
	r1Resource(f, "iska", "hp", 1)
	req := workingWeaponRequest(weaponCase{actor: "mira", target: "iska", action: "cure"})
	req.SourceID = ""
	heal := checkCommand(t, f, "alice", req, nil)
	if heal.Status != "completed" || f.rng.next != 2 || f.session.CharacterInstances["mira"].ResourceCurrent["slots"].Integer() != 1 || f.session.CharacterInstances["iska"].ResourceCurrent["hp"].Integer() <= 1 {
		t.Fatal(heal.Results, f.session.CharacterInstances["mira"].ResourceCurrent)
	}
	req.ActionID = "flame"
	p := checkCommand(t, f, "alice", req, nil)
	v := checkViewFor(f, p, "bob")
	if v.StepKind != "reroll" || v.Check.Sides[0].Limit != 0 || v.Check.Cost.Amount != "1" {
		t.Fatal(v.Check)
	}
	p = checkCommand(t, f, "bob", nil, checkReply(t, v, "target", "reroll"))
	if p.Results["saved"].Text != "true" || f.rng.next != 4 || f.session.CharacterInstances["iska"].ResourceCurrent["heroic"].Integer() != 0 || f.session.CharacterInstances["mira"].ResourceCurrent["slots"].Integer() != 1 {
		t.Fatal(p.Results)
	}
	f.rng.values = append(f.rng.values, 9)
	skill, err := r1Prepare(f, "alice", &ActionExecutionRequest{CharacterID: "mira", ActorTokenID: "token-a", ActionID: "skills.medicine"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	skill.apply(f.session)
	if roll := skill.entry.Roll; skill.progress != nil || roll == nil || roll.Info == nil || roll.Info.Pool != nil || !slices.Equal(roll.Info.Faces, []int{10}) || f.rng.next != 5 {
		t.Fatal("ordinary d20", roll, f.rng.next)
	}
}

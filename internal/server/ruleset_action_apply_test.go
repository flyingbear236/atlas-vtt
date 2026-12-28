package server

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	defs "planar/internal/definition"
)

const compoundRules = `
[stat.beats]
name = "Время"
default = 1
resource = true
[stat.loads]
name = "Заряды"
default = 3
resource = true
[stat.repetitions]
default = 2

[action.loose]
name = "Выстрел"
call_only = true
target = "select(character)"
cost = {loads = 1}
roll = "1d8"
var.damage = "roll"

outcomes = [
  { id = "success", name = "Успех", when = "roll >= 3", apply = {path = "target.stat.hp.current", formula = "value - var.damage"} },
  { id = "fail", name = "Неудача", message = "Промах {var.damage}" },
]

[action.salvo]
name = "Серия"
target = "select(character)"
cost = {beats = 1}
steps = [
  {id = "target", kind = "target", next = "shots"},
  {id = "shots", kind = "call", name = "Выстрелы", count = "stat.repetitions", commit = "each", source = "none", target = "same", candidates = [{id = "shot", action = "action.loose"}], next = "done"},
  {id = "done", kind = "finish"},
]

[action.route]
name = "Выстрелы по целям"
cost = {beats = 1}
steps = [
  {id = "shots", kind = "call", name = "Выберите цель и источник", count = "3", optional = true, commit = "each", source = "choose", target = "choose", candidates = [{id = "shot", action = "action.loose", objects = ["object.sword"]}], next = "done"},
  {id = "done", kind = "finish"},
]

[action.raw_impact]
name = "Сырой урон"
call_only = true
target = "select(character)"
steps = [
  {id = "target", kind = "target", next = "raw"},
  {id = "raw", kind = "roll", name = "Урон", formula = "1d8", next = "impact"},
  {id = "impact", kind = "branch", cases = [{id = "strong", when = "result.raw >= 8", name = "Сильный", color = "#AA66CC", message = "Получено {result.raw}", next = "done"}], otherwise = {id = "light", name = "Лёгкий", color = "#AABB66", next = "done"}},
  {id = "done", kind = "finish", output = "result.raw"},
]

[action.combined_body]
name = "Суммарное воздействие"
call_only = true
target = "select(character)"
steps = [
  {id = "target", kind = "target", next = "raw"},
  {id = "raw", kind = "call", name = "Вклады", count = "2", commit = "sum", source = "none", target = "same", candidates = [{id = "impact", action = "action.raw_impact"}], next = "apply"},
  {id = "apply", kind = "apply", apply = {path = "target.stat.hp.current", formula = "value - max(0, result.raw - 5)"}, next = "done"},
  {id = "done", kind = "finish"},
]

[action.combined]
name = "Составное воздействие"
target = "select(character)"
cost = {beats = 1}
steps = [
  {id = "target", kind = "target", next = "combine"},
  {id = "combine", kind = "call", name = "Общий эффект", commit = "each", source = "none", target = "same", candidates = [{id = "body", action = "action.combined_body"}], next = "done"},
  {id = "done", kind = "finish"},
]
`

func installCompoundRules(t *testing.T, ss *Session) {
	t.Helper()
	rs, err := ParseRulesetTOML([]byte(executorRules + compoundRules))
	if err != nil {
		t.Fatal(err)
	}
	ss.Ruleset = rs
	hero := ss.CharacterInstances["hero"]
	for _, action := range []string{"salvo", "route", "combined", "loose"} {
		hero = WithActionAdded(hero, action)
	}
	ss.CharacterInstances["hero"] = hero
}

func TestAtlasPreparationReuse(t *testing.T) {
	f := newActionFixture(t)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	installCompoundRules(t, f.session)
	var shared actionPreparation
	req := ActionExecutionRequest{CharacterID: "hero", ActorTokenID: "token-a", ActionID: "combined", TargetTokenID: "token-goblin", Target: &ActionInstanceRef{CharacterID: "goblin"}}
	prepare := func() *actionExecution {
		t.Helper()
		run := &actionExecution{callContext: &actionCallContext{preparation: &shared}}
		if err := run.prepare(f.session, f.sceneA.ID, f.session.Members["alice"], req, f.rng); err != nil {
			t.Fatal(err)
		}
		return run
	}
	first := prepare()
	first.frame.Bindings["local.marker"] = true
	second := prepare()
	same := func(a, b map[string]*statCalculationTrace) bool {
		return a != nil && reflect.ValueOf(a).Pointer() == reflect.ValueOf(b).Pointer()
	}
	if !same(first.statTraces, second.statTraces) || !same(first.targetStatTraces, second.targetStatTraces) || second.frame.Bindings["local.marker"] != nil {
		t.Fatal("unchanged projections should be reused with fresh bindings")
	}
	req.Target, req.TargetTokenID = &ActionInstanceRef{CharacterID: "bob-hero"}, "token-bob-hero"
	other := prepare()
	if !same(first.statTraces, other.statTraces) || same(first.targetStatTraces, other.targetStatTraces) || other.refs["target"].CharacterID != "bob-hero" {
		t.Fatal("changed target must have its own projection and address")
	}
	actor := f.sceneA.Tokens[req.ActorTokenID]
	actor.OwnerIDs = []string{"bob"}
	f.sceneA.Tokens[actor.ID] = actor
	run := &actionExecution{callContext: &actionCallContext{preparation: &shared}}
	if err := run.prepare(f.session, f.sceneA.ID, f.session.Members["alice"], req, f.rng); err == nil || f.rng.next != 0 {
		t.Fatalf("cached projection bypassed ownership or rolled dice: %v", err)
	}
}

func TestCompoundBudgetKeepsCompletedChild(t *testing.T) {
	f := newActionFixture(t)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	installCompoundRules(t, f.session)
	f.session.CharacterInstances["hero"] = WithResourceCurrent(f.session.CharacterInstances["hero"], "loads", defs.IntegerStatValue(1))
	before := f.session.CharacterInstances["hero"].ResourceCurrent
	f.rng.values = []int{4}
	p := &peer{sceneID: f.sceneA.ID, member: f.session.Members["alice"]}
	req := ActionExecutionRequest{CharacterID: "hero", ActorTokenID: "token-a", TargetTokenID: "token-goblin", ActionID: "salvo", Target: &ActionInstanceRef{CharacterID: "goblin"}}
	cmd := Command{SceneID: p.sceneID, Action: &req, Seq: 1}
	commit, err := f.server.prepareAction(f.session, p, cmd, "alice:burst", strings.Repeat("a", 64))
	if err != nil || len(commit.earlier) != 2 || commit.entry.WorkflowState != "interrupted" || commit.entry.WorkflowNote != errBudgetInsufficient.Error() {
		t.Fatalf("expected one successful hit and a budget stop: %+v %v", commit, err)
	}
	commit.apply(f.session)
	hero := f.session.CharacterInstances["hero"]
	if hero.ResourceCurrent["beats"].Integer() != 0 || hero.ResourceCurrent["loads"].Integer() != 0 ||
		f.session.CharacterInstances["goblin"].ResourceCurrent["hp"].Integer() != 22 || f.rng.next != 1 {
		t.Fatal("wrong root and child payments or the completed hit was discarded")
	}
	journal := f.session.ActionHistory
	if len(journal) != 3 || journal[1].ChildID == "" || journal[1].CallStep != "shots" ||
		journal[0].WorkflowID != journal[1].WorkflowID || journal[1].WorkflowID != journal[2].WorkflowID {
		t.Fatalf("incorrect grouping: %+v", journal)
	}
	// A failed durable save reverts every provisional checkpoint of this command.
	commit.rollback(f.session)
	if len(f.session.ActionHistory) != 0 || !reflect.DeepEqual(f.session.CharacterInstances["hero"].ResourceCurrent, before) ||
		f.session.CharacterInstances["goblin"].ResourceCurrent["hp"].Integer() != 27 {
		t.Fatal("partial rollback of the command")
	}
}

func TestCompoundRollbackOnlyUnfinishedChild(t *testing.T) {
	f := newActionFixture(t)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	ss := f.session
	installCompoundRules(t, ss)
	// Each shot needs a charge to aim and another to fire. With three
	// charges only the first shot can finish. The second aim is provisional.
	src := strings.Replace(compoundRules, `action = "action.loose"`, `action = "action.aim"`, 1)
	ss.Ruleset = r1Import(t, executorRules+src+`
[action.aim]
target="select(character)"
call_only=true
cost={loads=1}
steps=[
  {id="target",kind="target",next="aim"},
  {id="aim",kind="roll",name="Прицеливание",formula="1d8",next="fire"},
  {id="fire",kind="call",name="Выстрел",commit="each",source="none",target="same",candidates=[{id="shot",action="action.loose"}],next="done"},
  {id="done",kind="finish"}
]
`)
	f.rng.values = []int{3, 4, 5}
	req := &ActionExecutionRequest{CharacterID: "hero", ActorTokenID: "token-a", TargetTokenID: "token-goblin", ActionID: "salvo", Target: &ActionInstanceRef{CharacterID: "goblin"}}
	rolls, actions := ss.RollRevision, ss.ActionRevision
	m, err := r1Prepare(f, "alice", req, nil)
	if err != nil || m == nil || m.entry.WorkflowState != "interrupted" || m.entry.WorkflowNote != errBudgetInsufficient.Error() {
		t.Fatal("expected second shot to run out of charges", err)
	}
	m.apply(ss)
	h := ss.ActionHistory
	if f.rng.next != 3 || ss.RollRevision != rolls+2 || ss.ActionRevision != actions+5 || len(h) != 5 ||
		h[1].Roll == nil || h[2].Roll == nil || h[3].Roll != nil || h[4].Roll != nil ||
		ss.CharacterInstances["hero"].ResourceCurrent["loads"].Integer() != 1 || ss.CharacterInstances["goblin"].ResourceCurrent["hp"].Integer() != 22 {
		t.Fatal("rolled back a completed hit or kept a provisional payment or roll")
	}
}

func TestCompoundManualNestedOutputSurvivesBetweenRequests(t *testing.T) {
	f := newActionFixture(t)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	installCompoundRules(t, f.session)
	f.session.CombatSettings.ActionRollMode = "manual"
	f.rng.values = []int{7, 6}
	p := &peer{sceneID: f.sceneA.ID, member: f.session.Members["alice"]}
	req := ActionExecutionRequest{CharacterID: "hero", ActorTokenID: "token-a", TargetTokenID: "token-goblin", ActionID: "combined", Target: &ActionInstanceRef{CharacterID: "goblin"}}
	cmd := Command{SceneID: p.sceneID, Action: &req, Seq: 1}
	commit, err := f.server.prepareAction(f.session, p, cmd, "alice:manual", strings.Repeat("a", 64))
	if err != nil {
		t.Fatal(err)
	}
	commit.apply(f.session)
	id := commit.entry.WorkflowID
	for i := 0; i < 2; i++ {
		progress := f.session.PendingActions[id]
		if progress == nil || activeActionProgress(progress).StepID != "raw" ||
			f.session.CharacterInstances["goblin"].ResourceCurrent["hp"].Integer() != 27 {
			t.Fatalf("premature changes or missing nested input on roll %d", i+1)
		}
		data, err := json.Marshal(progress)
		if err != nil {
			t.Fatal(err)
		}
		var restored actionProgress
		if err := json.Unmarshal(data, &restored); err != nil {
			t.Fatal(err)
		}
		f.session.PendingActions[id] = &restored
		if err := validatePendingActions(f.session); err != nil {
			t.Fatal(err)
		}
		cmd.Action, cmd.Seq = nil, cmd.Seq+1
		cmd.ActionStep = &actionStepRequest{ExecutionID: id, Version: progress.Version, StepID: "raw"}
		commit, err = f.server.prepareAction(f.session, p, cmd, "alice:manual", strings.Repeat("b", 64))
		if err != nil {
			t.Fatal(err)
		}
		commit.apply(f.session)
	}
	if commit.entry.WorkflowState != "completed" || f.rng.next != 2 || f.session.PendingActions[id] != nil ||
		f.session.CharacterInstances["goblin"].ResourceCurrent["hp"].Integer() != 17 {
		t.Fatal("manual rolls failed to accumulate on the same target")
	}
	for _, event := range compoundPublication(commit) {
		if _, carriesDamage := event.changed["goblin"]; carriesDamage {
			if event.entry.Roll == nil || event.progress != commit.progress {
				t.Fatal("damage and completion must be presented with the child roll")
			}
			return
		}
	}
	t.Fatal("compound result did not publish damage")
}

func TestCompoundTargetWriteBeforePayment(t *testing.T) {
	for _, tc := range []struct {
		name, field, formula string
		draws                int
	}{
		{"unlisted", "strength.base", "1", 0},
		{"resource base", "hp.base", "1", 0},
		{"second write fails", "hp.current", "value / (result.raw - 15)", 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newActionFixture(t)
			f.server.mu.Lock()
			defer f.server.mu.Unlock()
			ss := f.session
			installCompoundRules(t, ss)
			// A parent's permission must never authorize the inner writer.
			src := strings.Replace(compoundRules, "[action.combined]", "[action.combined]\ntarget_stats=[\"stat.strength\"]", 1)
			const first = `{path = "target.stat.hp.current", formula = "value - max(0, result.raw - 5)"}`
			src = strings.Replace(src, first, "["+first+`,{path="target.stat.`+tc.field+`",formula="`+tc.formula+`"}]`, 1)
			var err error
			ss.Ruleset, err = ParseRulesetTOML([]byte(executorRules + src))
			if err != nil {
				t.Fatal(err)
			}
			f.rng.values = []int{7, 6}
			req := &ActionExecutionRequest{CharacterID: "hero", ActorTokenID: "token-a", ActionID: "combined", TargetTokenID: "token-goblin", Target: &ActionInstanceRef{CharacterID: "goblin"}}
			before := currentChangeRevisions(ss, f.sceneA.ID)
			m, err := r1Prepare(f, "alice", req, nil)
			if err == nil || m != nil || tc.draws == 0 && !errors.Is(err, errActionTargetRejected) || f.rng.next != tc.draws ||
				len(ss.ActionHistory) != 0 || len(ss.PendingActions) != 0 || ss.CharacterInstances["hero"].ResourceCurrent["beats"].Type() != "" ||
				ss.CharacterInstances["goblin"].ResourceCurrent["hp"].Integer() != 27 || !reflect.DeepEqual(before, currentChangeRevisions(ss, f.sceneA.ID)) {
				t.Fatal("partial payment, roll or write", err, f.rng.next, ss.ActionHistory)
			}
		})
	}
}

func TestCompoundMandatoryWriteBeforeManualRoll(t *testing.T) {
	for _, tc := range []struct {
		name, operation string
	}{
		{"periodic", `grant={effect="effect.stain", duration=6}`},
		{"actor resource base", `apply={path="actor.stat.hp.base", formula="value + 1"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newActionFixture(t)
			f.server.mu.Lock()
			defer f.server.mu.Unlock()
			ss := f.session
			installCompoundRules(t, ss)
			const original = `apply = {path = "target.stat.hp.current", formula = "value - max(0, result.raw - 5)"}`
			src := strings.Replace(compoundRules, original, tc.operation, 1)
			src = strings.Replace(src, "[action.combined_body]", "[action.combined_body]\ntarget_stats=[\"stat.strength\"]", 1)
			ss.Ruleset = r1Import(t, executorRules+src+`
[effect.stain]
application = ["action"]
kind = "periodic"
apply = {path="target.stat.strength.base", formula="value - 1"}
`)
			req := &ActionExecutionRequest{CharacterID: "hero", ActorTokenID: "token-a", ActionID: "combined", TargetTokenID: "token-goblin", Target: &ActionInstanceRef{CharacterID: "goblin"}}
			ss.CombatSettings.ActionRollMode = "manual"
			f.rng.values = []int{7, 6}
			m, err := r1Prepare(f, "alice", req, nil)
			if m != nil || !errors.Is(err, errActionTargetRejected) || len(ss.ActionHistory) != 0 || len(ss.PendingActions) != 0 ||
				f.rng.next != 0 || ss.CharacterInstances["hero"].ResourceCurrent["beats"].Type() != "" {
				t.Fatal("forbidden consequence reached the paid pause", err)
			}
			ss.CombatSettings.ActionRollMode = "automatic"
			done := checkCommand(t, f, "gm", req, nil)
			if done.Status != "completed" || f.rng.next != 2 || ss.CharacterInstances["hero"].ResourceCurrent["beats"].Integer() != 0 ||
				(tc.name == "periodic") != (len(ss.CharacterInstances["goblin"].TimedEffects) == 1) {
				t.Fatal("GM could not complete the same action")
			}
		})
	}
}

func TestCompoundSelfResourceBeforeManualRoll(t *testing.T) {
	f := newActionFixture(t)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	ss := f.session
	ss.CharacterInstances["hero"] = WithActionAdded(ss.CharacterInstances["hero"], "combined")
	const self = `
[stat.beats]
default = 1
resource = true
[action.combined]
target = "self"
cost = {beats = 1}
steps = [
  {id = "die", kind = "roll", name = "Проверка", formula = "1d8", next = "write"},
  {id = "write", kind = "apply", apply = {path = "actor.stat.hp.base", formula = "value - 1"}, next = "end"},
  {id = "end", kind = "finish"},
]
`
	ss.Ruleset = r1Import(t, executorRules+self)
	req := &ActionExecutionRequest{CharacterID: "hero", ActorTokenID: "token-a", ActionID: "combined"}
	ss.CombatSettings.ActionRollMode = "manual"
	m, err := r1Prepare(f, "alice", req, nil)
	if m != nil || !errors.Is(err, errActionGMOnly) || f.rng.next != 0 || ss.CharacterInstances["hero"].ResourceCurrent["beats"].Type() != "" {
		t.Fatal("an actor's initial resource requires GM rights before payment", err)
	}
	ss.Ruleset = r1Import(t, executorRules+strings.Replace(self, "hp.base", "hp.current", 1))
	if m, err = r1Prepare(f, "alice", req, nil); err != nil || m == nil || m.progress == nil || f.rng.next != 0 {
		t.Fatal("an actor's current resource must still allow the manual roll", err)
	}
}

func TestOptionalTargetResourceBaseBeforeRoll(t *testing.T) {
	f := newActionFixture(t)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	ss, scene := f.session, f.sceneA
	scene.ObstacleSettings.SpatialActions, scene.ObstacleSettings.FieldOfView = false, false
	ss.CharacterInstances["hero"] = WithActionAdded(ss.CharacterInstances["hero"], "optional")
	req := &ActionExecutionRequest{ActionID: "optional", CharacterID: "hero", ActorTokenID: "token-a"}
	viewer := dndPeer(ss, scene, "alice", "token-a")
	for _, tc := range []struct {
		path, formula, when string
		denied              bool
	}{
		{"actor.stat.hp.base", "value - 1", "", true},
		{"target.stat.hp.base", "value - 1", "", false},
		{"actor.stat.hp.base", "target.stat.hp.current", "", false},
		{"actor.stat.hp.base", "value - 1", `,when="target.stat.hp.current > 0"`, false},
	} {
		ss.Ruleset = r1Import(t, executorRules+`
[action.optional]
target="select(character)"
roll="1d8"
apply={path="`+tc.path+`",formula="`+tc.formula+`"`+tc.when+`}
`)
		f.rng.next, f.rng.values = 0, []int{3}
		f.server.sendActionTargets(ss, viewer, Command{SceneID: scene.ID, Action: req})
		msg := (<-viewer.out).(map[string]any)
		m, err := r1Prepare(f, "alice", req, nil)
		if tc.denied {
			if msg["error"] != errActionGMOnly.Error() || !errors.Is(err, errActionGMOnly) || m != nil || f.rng.next != 0 {
				t.Fatal("mandatory actor write reached a roll", msg, err)
			}
		} else if msg["error"] != nil || err != nil || m == nil || m.plan != nil || f.rng.next != 1 {
			t.Fatal("optional write was not skipped", tc, msg, err)
		}
	}
}

func TestCompoundCanSumBeforeOneWrite(t *testing.T) {
	f := newActionFixture(t)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	installCompoundRules(t, f.session)
	f.rng.values = []int{7, 6}
	p := &peer{sceneID: f.sceneA.ID, member: f.session.Members["alice"]}
	req := ActionExecutionRequest{CharacterID: "hero", ActorTokenID: "token-a", TargetTokenID: "token-goblin", ActionID: "combined", Target: &ActionInstanceRef{CharacterID: "goblin"}}
	commit, err := f.server.prepareAction(f.session, p, Command{SceneID: p.sceneID, Action: &req, Seq: 1}, "alice:sum", strings.Repeat("a", 64))
	if err != nil || commit.entry.WorkflowState != "completed" {
		t.Fatalf("combined damage: %+v %v", commit, err)
	}
	commit.apply(f.session)
	if got := f.session.CharacterInstances["goblin"].ResourceCurrent["hp"].Integer(); got != 17 || f.rng.next != 2 {
		t.Fatalf("expected 8 + 7 - 5 before one HP update, got HP %d", got)
	}
	writes := 0
	for _, previous := range commit.earlier {
		if previous.previous["goblin"].ID != "" {
			writes++
		}
	}
	if writes != 1 {
		t.Fatalf("expected one damage commit, got %d", writes)
	}
	var outcomes []ActionOutcome
	for _, e := range f.session.ActionHistory {
		outcomes = append(outcomes, e.Outcomes...)
	}
	if len(outcomes) != 2 || outcomes[0].ID != "strong" || outcomes[0].Color != "#AA66CC" || outcomes[0].Message != "Получено 8" || outcomes[1].ID != "light" {
		t.Fatalf("child outcomes were lost or repeated: %+v", outcomes)
	}
}

func TestCompoundSelectTargetsRejectForgedSourceAndReplay(t *testing.T) {
	f := newActionFixture(t)
	f.server.mu.Lock()
	installCompoundRules(t, f.session)
	f.session.CharacterInstances["hero"] = WithResourceCurrent(f.session.CharacterInstances["hero"], "loads", defs.IntegerStatValue(3))
	f.rng.values = []int{0, 4}
	f.server.mu.Unlock()
	owner := actionConnection(t, f, f.alice)
	defer owner.Close()
	start := actionCommandWire{Type: "actionExecute", Client: "route", Seq: 1, SceneID: f.sceneA.ID,
		Action: &ActionExecutionRequest{CharacterID: "hero", ActionID: "route"}}
	sendCommand(t, owner, start)
	event := actionACK(t, owner, false)
	if event.WorkflowState != "waiting" {
		t.Fatalf("expected a choice: %+v", event)
	}
	step := actionCommandWire{Type: "actionExecute", Client: "route", Seq: 2, SceneID: f.sceneA.ID,
		ActionStep: &actionStepRequest{ExecutionID: event.WorkflowID, StepID: "shots", Version: 1, ChoiceID: "loose",
			ActorTokenID: "token-a", TargetTokenID: "token-goblin", SourceID: "blade", Target: &ActionInstanceRef{CharacterID: "goblin"}}}
	sendCommand(t, owner, step)
	if ack := read(t, owner, "ack"); string(ack["error"]) == "\"\"" {
		t.Fatal("accepted an unlisted candidate")
	}
	step.Seq++
	step.ActionStep.ChoiceID = "shot"
	step.ActionStep.SourceID = "spare"
	sendCommand(t, owner, step)
	if ack := read(t, owner, "ack"); string(ack["error"]) == "\"\"" {
		t.Fatal("accepted an unequipped item")
	}
	step.Seq++
	step.ActionStep.SourceID = "blade"
	sendCommand(t, owner, step)
	first := actionACK(t, owner, false)
	sendCommand(t, owner, step)
	if replay := actionACK(t, owner, true); replay.ExecutionID != first.ExecutionID {
		t.Fatal("first child request was executed again")
	}
	f.server.mu.Lock()
	current := f.session.PendingActions[event.WorkflowID]
	f.server.mu.Unlock()
	if current.Call.Done != 1 || current.Version <= 1 {
		t.Fatalf("first miss did not advance: %+v", current)
	}
	step.Seq++
	step.ActionStep.Version = current.Version
	step.ActionStep.Target = &ActionInstanceRef{CharacterID: "hero"}
	step.ActionStep.TargetTokenID = "token-a"
	sendCommand(t, owner, step)
	actionACK(t, owner, false)
	f.server.mu.Lock()
	current = f.session.PendingActions[event.WorkflowID]
	f.server.mu.Unlock()
	step.Seq++
	step.ActionStep = &actionStepRequest{ExecutionID: current.ID, StepID: "shots", Version: current.Version, Stop: true}
	sendCommand(t, owner, step)
	if out := actionACK(t, owner, false); out.WorkflowState != "completed" {
		t.Fatalf("optional repeats did not stop: %+v", out)
	}
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	hero := f.session.CharacterInstances["hero"]
	if hero.ResourceCurrent["beats"].Integer() != 0 || hero.ResourceCurrent["loads"].Integer() != 1 ||
		hero.ResourceCurrent["hp"].Integer() != 15 || f.session.CharacterInstances["goblin"].ResourceCurrent["hp"].Integer() != 27 || f.rng.next != 2 {
		t.Fatalf("different targets or retry applied incorrectly")
	}
}

func TestCompoundValidationAndRepeatLimit(t *testing.T) {
	for _, edit := range []struct{ old, bad string }{
		{`action = "action.loose"}], next = "done"`, `action = "action.salvo"}], next = "done"`},
		{`action = "action.loose"}], next = "done"`, `action = "action.absent"}], next = "done"`},
		{`count = "stat.repetitions"`, `count = "1d8"`},
		{`output = "result.raw"`, `output = "result.future"`},
		{`commit = "sum", source = "none", target = "same"`, `commit = "sum", source = "none", target = "choose"`},
		{`objects = ["object.sword"]`, `objects = ["object.unknown"]`},
	} {
		edited := strings.Replace(compoundRules, edit.old, edit.bad, 1)
		if _, err := ParseRulesetTOML([]byte(executorRules + edited)); err == nil {
			t.Errorf("accepted %s", edit.bad)
		}
	}
	f := newActionFixture(t)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	installCompoundRules(t, f.session)
	f.session.CharacterInstances["hero"] = WithStatOverride(f.session.CharacterInstances["hero"], "repetitions", defs.IntegerStatValue(9))
	p := &peer{sceneID: f.sceneA.ID, member: f.session.Members["alice"]}
	req := ActionExecutionRequest{CharacterID: "hero", ActorTokenID: "token-a", TargetTokenID: "token-goblin", ActionID: "salvo", Target: &ActionInstanceRef{CharacterID: "goblin"}}
	if _, err := f.server.prepareAction(f.session, p, Command{SceneID: p.sceneID, Action: &req}, "alice:limit", strings.Repeat("a", 64)); err == nil || !strings.Contains(err.Error(), "call count") {
		t.Fatal("expected repeat limit before payment", err)
	}
	if len(f.session.ActionHistory) != 0 || f.rng.next != 0 || f.session.CharacterInstances["hero"].ResourceCurrent["beats"].Type() != "" {
		t.Fatal("an invalid count charged or rolled")
	}
	req.ActionID = "loose"
	if _, err := ExecuteRulesetAction(f.session, p.sceneID, p.member, req, f.rng); err == nil || errors.Is(err, errBudgetInsufficient) {
		t.Fatalf("internal action is independently executable: %v", err)
	}
}

// Two bounded groups use the same child. A miss still consumes one charge.
func TestCompoundNineOutcomes(t *testing.T) {
	f := newActionFixture(t)
	ss := f.session
	installCompoundRules(t, ss)
	src := strings.Replace(compoundRules, "default = 3", "default = 9", 1)
	src = strings.Replace(src, `count = "stat.repetitions"`, `count = "8"`, 1)
	src = strings.Replace(src, `action = "action.loose"}], next = "done"}`, `action = "action.loose"}], next = "last"},
 {id="last", kind="call", name="Last", count="1", commit="each", source="none", target="same", candidates=[{id="shot", action="action.loose"}], next="done"}`, 1)
	rs, err := ParseRulesetTOML([]byte(executorRules + src))
	if err != nil {
		t.Fatal(err)
	}
	ss.Ruleset = rs
	f.rng.values = []int{2, 0, 2, 0, 2, 0, 2, 0, 2}
	req := ActionExecutionRequest{CharacterID: "hero", ActorTokenID: "token-a", TargetTokenID: "token-goblin", ActionID: "salvo", Target: &ActionInstanceRef{CharacterID: "goblin"}}
	done := checkCommand(t, f, "alice", &req, nil)
	hero := ss.CharacterInstances["hero"]
	if done.Status != "completed" || done.Compound == nil || done.Compound.Calls != 9 || len(done.Compound.History) != 9 ||
		f.rng.next != 9 || hero.ResourceCurrent["loads"].Integer() != 0 || hero.ResourceCurrent["beats"].Integer() != 0 || ss.CharacterInstances["goblin"].ResourceCurrent["hp"].Integer() != 12 {
		t.Fatal("incorrect 8+1 shots", done.Status, done.Compound, f.rng.next, hero.ResourceCurrent, ss.CharacterInstances["goblin"].ResourceCurrent)
	}
	for i, child := range done.Compound.History {
		if child.Outcome == nil || child.Outcome.ID != []string{"success", "fail"}[i%2] {
			t.Fatalf("shot %d: %+v", i+1, child.Outcome)
		}
	}
}

package server

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	defs "planar/internal/definition"
	"planar/internal/maptools"
)

func combatTestRequest(t *testing.T, ss *Session, redo bool, client string, seq uint64) Command {
	t.Helper()
	h := ss.battle
	if h == nil || h.top(redo) == nil {
		t.Fatalf("missing combat head, redo %v", redo)
	}
	kind := "combatUndo"
	if redo {
		kind = "combatRedo"
	}
	return Command{Type: kind, Client: client, Seq: seq, SceneID: h.Scene, Combat: &combatRequest{Epoch: h.Epoch, Version: h.Version, ID: h.top(redo).RootActionID}}
}

func TestCombatSharedHistoryAtomicAndDurable(t *testing.T) {
	f := newActionFixture(t)
	s, ss, sc := f.server, f.session, f.sceneA
	s.mu.Lock()
	defer s.mu.Unlock()
	store := &recordingCampaignStore{campaignStore: s.campaignStore()}
	s.store = store
	actor := func(id string) *peer {
		return &peer{session: ss.ID, sceneID: sc.ID, member: ss.Members[id], out: make(chan any, 256)}
	}
	gm, second, player := actor("gm"), actor("alice"), actor("bob")
	second.member.GM = true
	hp := func() int64 { return ss.CharacterInstances["goblin"].ResourceCurrent["hp"].Integer() }
	set := func(seq uint64, value int64) {
		v := defs.IntegerStatValue(value)
		s.command(ss, gm, Command{Type: "characterResourceCurrentSet", Client: "hp", Seq: seq, SceneID: sc.ID, CharacterID: "goblin", StatID: "hp", StatValue: &v})
		if hp() != value {
			t.Fatalf("hp %d: %+v", hp(), ss.Receipts["gm:hp"])
		}
	}
	set(1, 100)
	if ss.battle != nil {
		t.Fatal("realtime action created combat history")
	}
	sc.Initiative.Entries = []maptools.InitiativeEntry{{TokenID: "token-a", Score: 20}, {TokenID: "token-goblin", Score: 10}}
	turn := func(seq uint64, op string) {
		s.command(ss, gm, Command{Type: "initiativeUpdate", SceneID: sc.ID, Client: "turn", Seq: seq, InitiativeCommand: &maptools.InitiativeCommand{Operation: op}})
		if r := ss.Receipts["gm:turn"]; r.Seq != seq || r.Error != "" {
			t.Fatal(r)
		}
	}
	turn(1, "start")
	if ss.battle == nil || len(ss.battle.Order) != 0 {
		t.Fatal("combat must start empty")
	}
	set(2, 90)
	set(3, 105)
	undo := combatTestRequest(t, ss, false, "history", 1)
	s.command(ss, player, undo)
	if hp() != 105 || ss.Receipts["bob:history"].Error == "" {
		t.Fatal("player changed combat history")
	}
	store.fail = true
	s.command(ss, gm, undo)
	if hp() != 105 || ss.battle.Cursor != 2 || ss.Receipts["gm:history"].Seq != 0 {
		t.Fatal("failed commit leaked state")
	}
	store.fail = false
	s.command(ss, gm, undo)
	s.command(ss, gm, undo)
	s.command(ss, second, undo)
	if hp() != 90 || ss.battle.Cursor != 1 || ss.Receipts["alice:history"].Error == "" {
		t.Fatal("duplicate or competing Undo touched the next action")
	}
	file, err := s.database.Load()
	if err != nil {
		t.Fatal(err)
	}
	loaded := file.Sessions[ss.ID]
	if loaded.battle.Cursor != 1 || loaded.battle.top(true).RootActionID != undo.Combat.ID || loaded.CharacterInstances["goblin"].ResourceCurrent["hp"].Integer() != 90 {
		t.Fatal("disk and memory diverged")
	}
	for i, want := range []int64{100, 90, 105} {
		s.command(ss, second, combatTestRequest(t, ss, i != 0, "other", uint64(i+1)))
		if hp() != want {
			t.Fatalf("step %d got %d want %d", i, hp(), want)
		}
	}
	undo.Client = "stale"
	s.command(ss, gm, undo)
	if hp() != 105 || ss.Receipts["gm:stale"].Error == "" {
		t.Fatal("stale Undo survived a round trip")
	}
	s.command(ss, gm, combatTestRequest(t, ss, false, "history", 2))
	set(4, 98)
	if ss.battle.top(true) != nil {
		t.Fatal("new action retained Redo")
	}
	for seq := 2; seq <= 11; seq++ {
		turn(uint64(seq), "next")
	}
	if sc.Initiative.ElapsedMS != 30000 || sc.Initiative.Round != 6 || ss.battle.Cursor != 12 {
		t.Fatal("ten turns must advance five rounds")
	}
	entries := ss.combatView(sc.ID).(map[string]any)["entries"].([]combatEntryView)
	if !entries[ss.battle.Cursor-1].TurnAdvance || entries[1].TurnAdvance {
		t.Fatal("only a turn handoff should enable the previous turn shortcut")
	}
	stale := combatTestRequest(t, ss, false, "late", 1)
	s.command(ss, gm, combatTestRequest(t, ss, false, "history", 3))
	if sc.Initiative.ElapsedMS != 24000 || sc.Initiative.Round != 5 {
		t.Fatal("Undo did not restore the round clock")
	}
	turn(12, "end")
	if ss.CombatSceneID != "" || len(ss.battle.Order) > 0 {
		t.Fatal("end left live history")
	}
	turn(13, "start")
	s.command(ss, gm, stale)
	if ss.battle.Epoch == stale.Combat.Epoch || ss.Receipts["gm:late"].Error == "" {
		t.Fatal("previous combat remained accessible")
	}
}

// Exercise the same detached restoration as traversal, without needing a
// second client or replaying the action executor to build a synthetic result.
func applyCombatTestStep(t *testing.T, ss *Session, sc *Scene, step *combatStep, redo bool) {
	t.Helper()
	b := newChangeBuilder(ss, sc.ID, "gm", Command{}, "", "", currentChangeRevisions(ss, sc.ID))
	b.set.Changes = slices.Clone(step.Changes)
	if !redo {
		slices.Reverse(b.set.Changes)
		for i := range b.set.Changes {
			x := &b.set.Changes[i]
			x.Before, x.After = x.After, x.Before
		}
	}
	if _, err := ss.applyCombat(sc, b, time.Now()); err != nil {
		t.Fatal(err)
	}
}

func TestCombatWormRoundTrip(t *testing.T) {
	ss, m, sc := spatialFixture(t)
	ss.CombatSceneID = sc.ID
	sc.Initiative.Entries = []maptools.InitiativeEntry{{TokenID: "a", Score: 10}}
	b := newChangeBuilder(ss, sc.ID, m.ID, Command{Type: "actionExecute"}, "", "", currentChangeRevisions(ss, sc.ID))
	b.game = true
	field := func(n int64) *defs.RulesetFields {
		v, err := defs.NewRulesetFields(map[string]any{"store": map[string]any{"charges": n}})
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	old := cloneCharacterInstance(ss.CharacterInstances["hero"])
	old.Inventory[0].Fields = field(8)
	old.Inventory[1].Fields = field(3)
	ch := cloneCharacterInstance(old)
	ch.Inventory = slices.Clone(ch.Inventory[1:])
	ch.Inventory[0].Fields = field(2)
	ch = WithResourceCurrent(ch, "hp", defs.IntegerStatValue(17))
	ch.TimedEffects = []TimedEffect{{ID: "paralysis", EffectID: "blind", Source: ActionInstanceRef{CharacterID: "other"}, Recipient: ch.ID, RemainingMS: 30000}}
	b.character(old, ch)
	ss.CharacterInstances[ch.ID] = ch
	before := sc.Tokens["a"]
	moved := before
	moved.X += 12
	sc.Tokens[moved.ID] = moved
	b.record(changeKey{SceneID: sc.ID, Entity: "token", ID: moved.ID, Component: "pose"}, poseOf(before), true, poseOf(moved), true)
	sc.rebuildRuntime()
	clock := &effectClockBatch{ss: ss, clockTime: time.Now()}
	testAura(t, clock, sc, "t", 1, auraRule{Trigger: "enter"})
	sc.Areas[0].Aura.Contacts = map[string]auraContact{"hero": {Inside: true}}
	b.record(changeKey{SceneID: sc.ID, Entity: "scene", ID: sc.ID, Component: "areas"}, nil, false, sc.Areas, true)
	b.set.After = currentChangeRevisions(ss, sc.ID)
	b.set.JournalIDs = []string{"attack", "counter"}
	if err := ss.stageCombat(b); err != nil {
		t.Fatal(err)
	}
	step := ss.battle.top(false)
	raw := func(v any) string {
		data, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	after := raw(ss.CharacterInstances[ch.ID])
	// A later tick belongs to the turn that caused it, not to the attack.
	tick := newChangeBuilder(ss, sc.ID, m.ID, Command{Type: "initiativeUpdate"}, "", "", currentChangeRevisions(ss, sc.ID))
	tick.game, tick.operation = true, "next"
	then := cloneCharacterInstance(ss.CharacterInstances[ch.ID])
	then.TimedEffects[0].RemainingMS -= 6000
	then = WithResourceCurrent(then, "hp", defs.IntegerStatValue(12))
	tick.character(ss.CharacterInstances[ch.ID], then)
	ss.CharacterInstances[ch.ID] = then
	tick.set.After = tick.set.Before
	if err := ss.stageCombat(tick); err != nil {
		t.Fatal(err)
	}
	if ss.battle.Cursor != 2 {
		t.Fatal("later damage was folded into the attack")
	}
	applyCombatTestStep(t, ss, sc, ss.battle.top(false), false)
	if raw(ss.CharacterInstances[ch.ID]) != after || len(sc.Areas) != 1 {
		t.Fatal("turn Undo also removed the earlier attack")
	}
	applyCombatTestStep(t, ss, sc, step, false)
	if raw(ss.CharacterInstances[ch.ID]) != raw(old) || sc.Tokens["a"].X != before.X || len(sc.Areas) != 0 {
		t.Fatal("lost inventory position, charge, pose or area")
	}
	applyCombatTestStep(t, ss, sc, step, true)
	if raw(ss.CharacterInstances[ch.ID]) != after || sc.Tokens["a"].X != moved.X || !sc.Areas[0].Aura.Contacts["hero"].Inside || len(step.JournalIDs) != 2 {
		t.Fatal("redo changed the saved outcome")
	}
}

func TestCombatResumeManualRollAndReplayOutcome(t *testing.T) {
	f := newActionFixture(t)
	s, ss, sc := f.server, f.session, f.sceneA
	s.mu.Lock()
	defer s.mu.Unlock()
	installCompoundRules(t, ss)
	ss.CombatSettings.ActionRollMode = "manual"
	sc.Initiative.Entries = []maptools.InitiativeEntry{{TokenID: "token-a", Score: 20}, {TokenID: "token-goblin", Score: 10}}
	f.rng.values = []int{7, 6}
	gm := &peer{session: ss.ID, member: ss.Members["gm"], sceneID: sc.ID, out: make(chan any, 64)}
	s.command(ss, gm, Command{Type: "initiativeUpdate", SceneID: sc.ID, Client: "turn", Seq: 1, InitiativeCommand: &maptools.InitiativeCommand{Operation: "start"}})
	p := &peer{session: ss.ID, member: ss.Members["alice"], sceneID: sc.ID, out: make(chan any, 64)}
	cmd := Command{Type: "actionExecute", SceneID: sc.ID, Client: "manual", Seq: 1, ActionGeneration: ss.ActionGeneration, BattleContext: ss.combatContext(), Action: &ActionExecutionRequest{CharacterID: "hero", ActorTokenID: "token-a", TargetTokenID: "token-goblin", ActionID: "combined", Target: &ActionInstanceRef{CharacterID: "goblin"}}}
	s.command(ss, p, cmd)
	if ss.battle == nil || ss.battle.Open == "" {
		t.Fatal(ss.Receipts["alice:manual"])
	}
	root := ss.battle.Open
	s.command(ss, gm, combatTestRequest(t, ss, false, "blocked", 1))
	if ss.Receipts["gm:blocked"].Error == "" {
		t.Fatal("partially executed action was rewindable")
	}
	loaded := testServer(t, f.root)
	loaded.rollService = s.rollService
	live := loaded.sessions[ss.ID]
	if live.battle == nil || live.battle.Open != root || live.PendingActions[root] == nil {
		t.Fatal("pending root missing after restart")
	}
	p.member, gm.member = live.Members["alice"], live.Members["gm"]
	loaded.command(live, p, cmd)
	for i := 0; i < 2; i++ {
		pending := live.PendingActions[root]
		if pending == nil {
			t.Fatal("lost waiting step")
		}
		cmd.Seq++
		cmd.Action = nil
		cmd.ActionStep = &actionStepRequest{ExecutionID: root, Version: pending.Version, StepID: activeActionProgress(pending).StepID}
		loaded.command(live, p, cmd)
	}
	if f.rng.next != 2 || live.battle.Cursor != 1 || live.battle.Open != "" {
		t.Fatal("manual rolls split or repeated")
	}
	rev := live.ActionRevision
	saved := live.CharacterInstances["goblin"].ResourceCurrent["hp"]
	loaded.command(live, gm, combatTestRequest(t, live, false, "traverse", 1))
	if live.CharacterInstances["goblin"].ResourceCurrent["hp"].Integer() != 27 {
		t.Fatal("Undo lost the original value")
	}
	loaded.command(live, gm, combatTestRequest(t, live, true, "traverse", 2))
	if live.ActionRevision != rev || live.CharacterInstances["goblin"].ResourceCurrent["hp"] != saved || f.rng.next != 2 || live.battle.Cursor != 1 {
		t.Fatal("Redo reran action or lost the outcome")
	}
}

func TestCombatManeuverTimeoutKeepsPaidPart(t *testing.T) {
	f := newActionFixture(t)
	s, ss, sc := f.server, f.session, f.sceneA
	s.mu.Lock()
	defer s.mu.Unlock()
	sc.Initiative.Entries = []maptools.InitiativeEntry{{TokenID: "token-a", Score: 10}}
	gm := &peer{session: ss.ID, member: ss.Members["gm"], sceneID: sc.ID, out: make(chan any, 64)}
	s.command(ss, gm, Command{Type: "initiativeUpdate", SceneID: sc.ID, Client: "turn", Seq: 1, InitiativeCommand: &maptools.InitiativeCommand{Operation: "start"}})
	old := ss.CharacterInstances["hero"]
	ch := WithResourceCurrent(old, "hp", defs.IntegerStatValue(12))
	b := newChangeBuilder(ss, sc.ID, "gm", Command{Type: "combatMove"}, "", "", currentChangeRevisions(ss, sc.ID))
	b.game = true
	t0 := sc.Tokens["token-a"]
	sc.Maneuver = &combatManeuver{ID: "checkpoint", Version: 1, Choice: true, Author: "gm", RegistryRevision: ss.RegistryRevision, Turn: sc.Initiative.TurnID, RawCost: "0", Path: auraPath{t0, t0}}
	b.record(changeKey{SceneID: sc.ID, ID: sc.ID, Entity: "scene", Component: "maneuver"}, nil, false, sc.Maneuver, true)
	b.character(old, ch)
	ss.CharacterInstances[ch.ID] = ch
	ss.CharacterRevision++
	sc.Revision++
	if err := b.save(s, ss); err != nil {
		t.Fatal(err)
	}
	s.expireCombatManeuver(ss, ss.battle.Deadline.Add(time.Second))
	if sc.Maneuver != nil || ss.battle.Open != "" || ss.battle.Cursor != 1 || ss.CharacterInstances[ch.ID].ResourceCurrent["hp"].Integer() != 12 {
		t.Fatal("expiry repeated, lost or left open a payment")
	}
	s.command(ss, gm, combatTestRequest(t, ss, false, "history", 1))
	if ss.CharacterInstances[ch.ID].ResourceCurrent["hp"] != old.ResourceCurrent["hp"] || sc.Maneuver != nil {
		t.Fatal("Undo reopened a prompt or retained the payment")
	}
}

func TestCombatResourceWithNoPreviousOverride(t *testing.T) {
	resources := map[string]defs.StatValue{}
	value := defs.IntegerStatValue(0)
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	x := stateChange{Key: changeKey{ID: "hp"}, After: raw}
	if err = editApply(resources, x); err != nil || resources["hp"] != value {
		t.Fatal("unable to restore explicit zero", err)
	}
	x.Before, x.After = x.After, nil
	if err = editApply(resources, x); err != nil || len(resources) != 0 {
		t.Fatal("missing override restored as a zero", err)
	}
}

func TestCombatOpenGroupAndBoundary(t *testing.T) {
	ss, _, sc := spatialFixture(t)
	ss.CombatSceneID = sc.ID
	for i := 0; i < 2; i++ {
		b := newChangeBuilder(ss, sc.ID, "gm", Command{Type: "actionExecute"}, "", "", currentChangeRevisions(ss, sc.ID))
		b.game = true
		b.set.RootActionID = "root"
		b.set.After = b.set.Before
		b.record(changeKey{Entity: "character", ID: "hero", Component: "resourceCurrent", Subkey: "hp"}, 30-2*i, true, 28-2*i, true)
		if i == 0 {
			b.set.Progress = "waiting"
		} else {
			b.set.Progress = "completed"
		}
		if err := ss.stageCombat(b); err != nil {
			t.Fatal(err)
		}
		if i == 0 && (ss.combatIssue(Command{Type: "initiativeUpdate"}) == "" || ss.combatReason(ss.battle.top(false)) == "") {
			t.Fatal("open root was not protected")
		}
	}
	h := ss.battle
	if h.Cursor != 1 || h.Open != "" {
		t.Fatal("incorrect grouping")
	}
	x := h.top(false).Changes[0]
	if string(x.Before) != "30" || string(x.After) != "26" {
		t.Fatal("intermediate value replaced group boundary")
	}
	edit := []stateChange{{Key: changeKey{Entity: "editorCharacter", ID: "hero"}}}
	if ss.stageCombatBoundary(Command{}, sc.ID, edit, false) == nil || ss.battle != h {
		t.Fatal("unconfirmed boundary changed history")
	}
	if err := ss.stageCombatBoundary(Command{CombatBoundary: &combatRequest{Epoch: h.Epoch, Version: h.Version}}, sc.ID, edit, false); err != nil || ss.battle.Cursor != 0 {
		t.Fatal("confirmed boundary not applied")
	}
	ss.finishBattle(false)
	if ss.battle != h {
		t.Fatal("failed editor transaction lost the combat stack")
	}
}

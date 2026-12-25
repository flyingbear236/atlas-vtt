package server

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	defs "planar/internal/definition"
	"planar/internal/maptools"
)

func installTimeExample(t *testing.T, ss *Session) {
	t.Helper()
	data, err := os.ReadFile("examples/definitions/ruleset-v05-effects.toml")
	if err != nil {
		t.Fatal(err)
	}
	rules, err := ParseRulesetTOML(data)
	if err != nil {
		t.Fatal(err)
	}
	ss.Ruleset = rules
	reg, err := rollRegistry(ss)
	if err != nil {
		t.Fatal(err)
	}
	ss.CharacterInstances, err = seedRulesetCharacters(nil, nil, rules, reg)
	if err != nil {
		t.Fatal(err)
	}
}

func stageTimeAction(t *testing.T, ss *Session, member *Member, name, source string, target *ActionInstanceRef, anchor time.Time) {
	t.Helper()
	res, err := ExecuteRulesetAction(ss, "arena", member, ActionExecutionRequest{CharacterID: "hero", ActionID: name, SourceID: source, Target: target}, nil)
	if err != nil || res.Plan == nil {
		t.Fatalf("action %s: %v", name, err)
	}
	for id, c := range res.Plan.replacements {
		ss.CharacterInstances[id] = c
		ss.trackTimedCharacter(id, anchor)
	}
}

func TestTimedEffectsConserveTicksAndSource(t *testing.T) {
	for _, seconds := range []int64{2, 6} {
		ss, m := executorSession(t)
		installTimeExample(t, ss)
		ss.RealIntervalMS = seconds * 1000
		start := time.Now()
		stageTimeAction(t, ss, m, "drink", "flask-1", nil, start)
		c := ss.CharacterInstances["hero"]
		if len(c.Inventory) != 1 || c.Inventory[0].ID != "flask-2" || len(c.TimedEffects) != 1 || c.TimedEffects[0].Source.ItemID != "flask-1" {
			t.Fatal("wrong source or recipient")
		}
		for i := int64(0); i <= 19; i++ {
			b := effectClockBatch{ss: ss}
			if err := b.advanceReal(start.Add(time.Duration(i)*time.Second), false, false); err != nil {
				t.Fatal(err)
			}
			c = ss.CharacterInstances["hero"]
			if got, want := c.ResourceCurrent["hp"].Integer(), 10+3*(min(i, int64(18))/seconds); got != want {
				t.Fatalf("interval %d, second %d: got %d, want %d", seconds, i, got, want)
			}
		}
		if len(c.TimedEffects) != 0 {
			t.Fatal("final boundary did not expire the effect")
		}
	}
}

func TestTimedEffectModesAndDuplicateTokens(t *testing.T) {
	ss, m := executorSession(t)
	installTimeExample(t, ss)
	scene := ss.Scenes["arena"]
	tok := scene.Tokens["a"]
	tok.ID = "copy"
	scene.Tokens[tok.ID] = tok
	scene.Initiative.Entries = []maptools.InitiativeEntry{{TokenID: "a", Score: 10}, {TokenID: "copy", Score: 5}, {TokenID: "t", Score: 0}}
	now := time.Now()
	stageTimeAction(t, ss, m, "drink", "flask-1", nil, now)
	// A placed off-roster character has a finite effect during this fight.
	scene.Tokens["bystander"] = Token{ID: "bystander", CharacterInstanceID: "other"}
	rebuildCharacterReferences(ss)
	other := ss.CharacterInstances["other"]
	other.TimedEffects = []TimedEffect{{ID: "blind", EffectID: "blind", Source: ActionInstanceRef{CharacterID: "hero"}, Recipient: "other", RemainingMS: 12000}}
	ss.CharacterInstances["other"] = other
	ss.trackTimedCharacter("other", now)
	turn := func(op string, at time.Time) {
		t.Helper()
		b := effectClockBatch{ss: ss}
		v, err := b.initiative(scene, &maptools.InitiativeCommand{Operation: op}, at)
		if err != nil {
			t.Fatal(err)
		}
		scene.Initiative = v
	}
	at := now.Add(3 * time.Second)
	turn("start", at)
	e := ss.CharacterInstances["hero"].TimedEffects[0]
	if e.RemainingMS != 15000 || e.ProgressMS != 0 {
		t.Fatalf("partial interval: %+v", e)
	}
	turn("next", at)
	if _, err := (&effectClockBatch{ss: ss}).initiative(scene, &maptools.InitiativeCommand{Operation: "previous"}, at); err == nil {
		t.Fatal("rewind accepted")
	}
	turn("next", at)
	if ss.CharacterInstances["hero"].ResourceCurrent["hp"].Integer() != 13 || scene.Initiative.ElapsedMS != 0 {
		t.Fatal("duplicate token or premature round time")
	}
	turn("next", at)
	if scene.Initiative.ElapsedMS != 6000 || ss.CharacterInstances["other"].TimedEffects[0].RemainingMS != 9000 {
		t.Fatal("round or off-roster clock advanced incorrectly")
	}
	end := at.Add(time.Hour)
	turn("end", end)
	b := effectClockBatch{ss: ss}
	if err := b.advanceReal(end.Add(6*time.Second), false, false); err != nil {
		t.Fatal(err)
	}
	c := ss.CharacterInstances["hero"]
	if c.ResourceCurrent["hp"].Integer() != 16 || c.TimedEffects[0].RemainingMS != 3000 {
		t.Fatal("mode change double ticked or charged wall time during combat")
	}
}

func TestTimedModifiersExpireIndependently(t *testing.T) {
	ss, m := executorSession(t)
	installTimeExample(t, ss)
	start := time.Now()
	stageTimeAction(t, ss, m, "guard", "", nil, start)
	stageTimeAction(t, ss, m, "shield", "", nil, start)
	r, err := rollRegistry(ss)
	if err != nil {
		t.Fatal(err)
	}
	for _, step := range []struct {
		sec     int
		defense int64
	}{{0, 17}, {6, 15}, {12, 10}} {
		b := effectClockBatch{ss: ss}
		if err := b.advanceReal(start.Add(time.Duration(step.sec)*time.Second), false, false); err != nil {
			t.Fatal(err)
		}
		state, err := characterStatsForRegistry(ss.CharacterInstances["hero"], r)
		if err != nil || state.StatValues["stat.defense"] != step.defense {
			t.Fatalf("at %ds: %v %v", step.sec, state.StatValues, err)
		}
	}
}

func TestTimedActionDiskFailureReplayAndRestart(t *testing.T) {
	f := newDiceCommandFixture(t)
	f.server.mu.Lock()
	installTimeExample(t, f.session)
	f.server.mu.Unlock()
	client := actionConnection(t, f, f.alice)
	defer client.Close()
	cmd := actionCommandWire{Type: "actionExecute", Client: "clock", Seq: 1, SceneID: f.sceneA.ID, Action: &ActionExecutionRequest{CharacterID: "hero", ActionID: "drink", SourceID: "flask-1"}}
	if err := setWriteFailure(f.root, true); err != nil {
		t.Fatal(err)
	}
	sendCommand(t, client, cmd)
	read(t, client, "saveError")
	f.server.mu.Lock()
	c := f.session.CharacterInstances["hero"]
	if len(c.Inventory) != 2 || len(c.TimedEffects) != 0 || f.session.ActionRevision != 0 || len(f.session.timedRecipients) != 0 {
		t.Error("failed transaction left a partial write")
	}
	f.server.mu.Unlock()
	if err := setWriteFailure(f.root, false); err != nil {
		t.Fatal(err)
	}
	sendCommand(t, client, cmd)
	first := actionACK(t, client, false)
	sendCommand(t, client, cmd)
	if actionACK(t, client, true).ExecutionID != first.ExecutionID {
		t.Fatal("duplicate execution")
	}
	f.server.mu.Lock()
	c = f.session.CharacterInstances["hero"]
	b := effectClockBatch{ss: f.session}
	err := b.advanceReal(c.TimedEffects[0].anchor.Add(5*time.Second), false, true)
	f.server.dirty = true
	if err == nil {
		err = f.server.saveLocked()
	}
	f.server.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	restarted := testServer(t, f.root)
	ss := restarted.sessions[f.session.ID]
	c = ss.CharacterInstances["hero"]
	if len(c.Inventory) != 1 || len(c.TimedEffects) != 1 || len(ss.ActionHistory) != 1 || c.TimedEffects[0].RemainingMS != 13000 || c.TimedEffects[0].ProgressMS != 5000 {
		t.Fatal("checkpoint did not restore duration, phase and inventory")
	}
	var details actionDetails
	if err := json.Unmarshal(ss.ActionHistory[0].Details, &details); err != nil || len(details.Operations) != 2 {
		t.Fatal("missing journal operations", err)
	}
	b = effectClockBatch{ss: ss}
	if err := b.advanceReal(c.TimedEffects[0].anchor.Add(time.Second), false, false); err != nil {
		t.Fatal(err)
	}
	if ss.CharacterInstances["hero"].ResourceCurrent["hp"].Integer() != 13 {
		t.Fatal("restarted clock lost its partial interval or source")
	}
}

func TestTimedEffectInvalidGrantKeepsInventory(t *testing.T) {
	ss, member := executorSession(t)
	installTimeExample(t, ss)
	c := ss.CharacterInstances["hero"]
	var err error
	c.Inventory[0].Fields, err = defs.NewRulesetFields(map[string]any{"seconds": int64(-2)})
	if err != nil {
		t.Fatal(err)
	}
	ss.CharacterInstances[c.ID] = c
	result, err := ExecuteRulesetAction(ss, "arena", member, ActionExecutionRequest{CharacterID: c.ID, ActionID: "drink", SourceID: c.Inventory[0].ID}, nil)
	after := ss.CharacterInstances[c.ID]
	if err == nil || result.Plan != nil || len(after.Inventory) != 2 || len(after.TimedEffects) != 0 || after.ResourceCurrent["hp"].Integer() != 10 {
		t.Fatal("invalid duration committed part of the action")
	}
}

func TestTimedEffectUnlimitedAndGMRemoval(t *testing.T) {
	ss, member := executorSession(t)
	installTimeExample(t, ss)
	c := ss.CharacterInstances["hero"]
	var err error
	c.Inventory[0].Fields, err = defs.NewRulesetFields(map[string]any{"seconds": int64(-1)})
	if err != nil {
		t.Fatal(err)
	}
	ss.CharacterInstances[c.ID] = c
	start := time.Now()
	stageTimeAction(t, ss, member, "drink", "flask-1", nil, start)
	b := effectClockBatch{ss: ss}
	if err := b.advanceReal(start.Add(24*time.Second), false, false); err != nil {
		t.Fatal(err)
	}
	c = ss.CharacterInstances["hero"]
	if c.TimedEffects[0].RemainingMS != -1 || c.ResourceCurrent["hp"].Integer() != 22 {
		t.Fatal("unlimited effect stopped or lost a tick")
	}
	cmd := Command{Type: "characterTimedEffectRemove", CharacterID: c.ID, TimedEffectID: c.TimedEffects[0].ID}
	if err := applyCharacterCommand(ss, member, "arena", cmd, newCharacterMutation(ss)); err == nil {
		t.Fatal("player removed effect")
	}
	// The base fixture's old goblin token now represents the example's sentry.
	scene := ss.Scenes["arena"]
	token := scene.Tokens["t"]
	token.CharacterInstanceID = "other"
	scene.Tokens["t"] = token
	rebuildCharacterReferences(ss)
	gm := &Member{ID: "gm", Role: "gm", GM: true}
	ss.Members[gm.ID] = gm
	initializeSessionCharacterCollections(ss)
	if err := applyCharacterCommand(ss, gm, "arena", cmd, newCharacterMutation(ss)); err != nil {
		t.Fatal(err)
	}
	c = ss.CharacterInstances["hero"]
	if len(c.TimedEffects) != 0 || c.ResourceCurrent["hp"].Integer() != 22 {
		t.Fatal("removal reversed a saved tick")
	}
}

// A specific interval is independent of the legacy campaign fallback and of
// the length of one combat turn. A finite duration clips the final turn.
func TestExplicitTickIntervalAndFinalPartialTurn(t *testing.T) {
	ss, m := executorSession(t)
	installTimeExample(t, ss)
	data, err := os.ReadFile("examples/definitions/ruleset-v05-effects.toml")
	if err != nil {
		t.Fatal(err)
	}
	source := strings.Replace(string(data), "kind = \"periodic\"", "kind = \"periodic\"\ntick_at = \"turn_start\"\ntick_interval = 5", 1)
	source = strings.Replace(source, "seconds = 18", "seconds = 90", 1)
	rules, err := ParseRulesetTOML([]byte(source))
	if err != nil {
		t.Fatal(err)
	}
	ss.Ruleset = rules
	def := ss.Ruleset.Registry.mechanics.effects["regeneration"]
	if def.tickIntervalMS != 5000 || !def.tickAtStart {
		t.Fatal("interval or phase was not compiled")
	}
	now := time.Now()
	stageTimeAction(t, ss, m, "drink", "flask-1", nil, now)
	for i, want := range []int64{46, 64} {
		b := effectClockBatch{ss: ss}
		if err := b.advancePhase("hero", now, 60000, true, false, false, true); err != nil {
			t.Fatal(err)
		}
		c := ss.CharacterInstances["hero"]
		if c.ResourceCurrent["hp"].Integer() != want {
			t.Fatalf("turn %d: hp=%d want %d", i, c.ResourceCurrent["hp"].Integer(), want)
		}
		if i == 0 && (len(c.TimedEffects) != 1 || c.TimedEffects[0].RemainingMS != 30000) {
			t.Fatal("wrong remaining duration")
		}
		if i == 1 && len(c.TimedEffects) != 0 {
			t.Fatal("expired effect survived")
		}
		if err := b.advancePhase("hero", now, 60000, true, false, false, false); err != nil {
			t.Fatal(err)
		}
		if ss.CharacterInstances["hero"].ResourceCurrent["hp"].Integer() != want {
			t.Fatal("wrong phase ticked")
		}
	}
}

func TestExplicitTickIntervalCarriesRemainder(t *testing.T) {
	ss, m := executorSession(t)
	installTimeExample(t, ss)
	ss.Ruleset.Registry.mechanics.effects["regeneration"].tickIntervalMS = 5000
	now := time.Now()
	stageTimeAction(t, ss, m, "drink", "flask-1", nil, now)
	for i, want := range []int64{13, 16, 19} {
		b := effectClockBatch{ss: ss}
		if err := b.advance("hero", now, 7000, true, false, false); err != nil {
			t.Fatal(err)
		}
		c := ss.CharacterInstances["hero"]
		if c.ResourceCurrent["hp"].Integer() != want {
			t.Fatalf("turn %d: wrong hp", i)
		}
		if i < 2 && c.TimedEffects[0].ProgressMS != int64((i+1)*2000) {
			t.Fatal("fractional interval was lost")
		}
		if i == 2 && len(c.TimedEffects) != 0 {
			t.Fatal("expiry did not clip third turn")
		}
	}
}

func TestDisabledEffectTimeOneShotAndPermanentModifier(t *testing.T) {
	ss, m := executorSession(t)
	installTimeExample(t, ss)
	ss.EffectTimeDisabled = true
	now := time.Now()
	res, err := ExecuteRulesetAction(ss, "arena", m, ActionExecutionRequest{CharacterID: "hero", ActionID: "drink", SourceID: "flask-1"}, nil)
	if err != nil || res.Plan == nil {
		t.Fatalf("disabled grant: %v", err)
	}
	c := res.Plan.replacements["hero"]
	if c.ResourceCurrent["hp"].Integer() != 13 || len(c.TimedEffects) != 0 || len(c.Inventory) != 1 || len(res.Plan.Changes) != 1 {
		t.Fatal("one-shot grant was not an atomic journaled write")
	}
	ss.CharacterInstances["hero"] = c
	ss.trackTimedCharacter("hero", now)
	stageTimeAction(t, ss, m, "guard", "", nil, now)
	c = ss.CharacterInstances["hero"]
	if len(c.TimedEffects) != 1 || !c.TimedEffects[0].Permanent || c.TimedEffects[0].RemainingMS != 0 {
		t.Fatal("permanent modifier has a timer")
	}
	reg, err := rollRegistry(ss)
	if err != nil {
		t.Fatal(err)
	}
	ss.EffectTimeDisabled = false
	b := effectClockBatch{ss: ss}
	if err := b.advanceReal(now.Add(time.Hour), false, false); err != nil {
		t.Fatal(err)
	}
	state, err := characterStatsForRegistry(ss.CharacterInstances["hero"], reg)
	if err != nil || state.StatValues["stat.defense"] != int64(12) {
		t.Fatalf("permanent modifier expired: %v %v", state.StatValues, err)
	}
}

func TestEffectTimeToggleFreezesExistingEffects(t *testing.T) {
	ss, m := executorSession(t)
	installTimeExample(t, ss)
	now := time.Now()
	stageTimeAction(t, ss, m, "drink", "flask-1", nil, now)
	scene := ss.Scenes["arena"]
	disabled := true
	b := effectClockBatch{ss: ss}
	if _, err := b.initiative(scene, &maptools.InitiativeCommand{Operation: "effectTime", EffectTimeDisabled: &disabled}, now.Add(6*time.Second)); err != nil {
		t.Fatal(err)
	}
	c := ss.CharacterInstances["hero"]
	if !ss.EffectTimeDisabled || c.ResourceCurrent["hp"].Integer() != 13 || c.TimedEffects[0].RemainingMS != 12000 {
		t.Fatal("disable did not flush due ticks")
	}
	b = effectClockBatch{ss: ss}
	if err := b.advanceReal(now.Add(time.Hour), false, false); err != nil {
		t.Fatal(err)
	}
	if ss.CharacterInstances["hero"].ResourceCurrent["hp"].Integer() != 13 {
		t.Fatal("disabled clock advanced")
	}
	disabled = false
	b = effectClockBatch{ss: ss}
	if _, err := b.initiative(scene, &maptools.InitiativeCommand{Operation: "effectTime", EffectTimeDisabled: &disabled}, now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	b = effectClockBatch{ss: ss}
	if err := b.advanceReal(now.Add(time.Hour+6*time.Second), false, false); err != nil {
		t.Fatal(err)
	}
	if ss.CharacterInstances["hero"].ResourceCurrent["hp"].Integer() != 16 {
		t.Fatal("resume charged disabled time or failed to tick")
	}
}

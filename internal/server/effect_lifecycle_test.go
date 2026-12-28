package server

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLinkedDNDWardLifecycle(t *testing.T) {
	f := newDiceCommandFixture(t)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	ss := f.session
	reg := r1Install(t, f, loadWorkingDND(t, f), "ward_mage", "radan")
	placeConditionToken(f, "token-a", "ward_mage", "alice", 50, 60)
	placeConditionToken(f, "victim", "radan", "bob", 52, 60)
	placeConditionToken(f, "second", "iska", "alice", 54, 60)
	setupConditionMap(f)
	ss.CombatSettings.ActionRollMode = "automatic"
	run := func(action, target, token, who string) {
		t.Helper()
		req := ActionExecutionRequest{CharacterID: "ward_mage", ActorTokenID: "token-a", ActionID: action}
		if target != "" {
			req.Target, req.TargetTokenID, req.ModeID = &ActionInstanceRef{CharacterID: target}, token, "use"
		}
		part, err := r1Prepare(f, who, &req, nil)
		if err != nil {
			t.Fatal(action, err)
		}
		part.apply(f.session)
	}
	start := func() { run("ward_weave.start", "", "", "alice") }
	ward := func() {
		run("ward_weave.guard", "radan", "victim", "alice")
		run("ward_weave.guard", "iska", "second", "alice")
	}
	start()
	ward()
	root := ss.CharacterInstances["ward_mage"].TimedEffects[0]
	leaf := ss.CharacterInstances["radan"].TimedEffects[0]
	if root.ID == "" || leaf.ParentID != root.ID ||
		ss.CharacterInstances["iska"].TimedEffects[0].ParentID != root.ID {
		t.Fatal("recipients did not resolve to the same parent")
	}
	sheet := timedEffectsForSheet(ss, ss.Members["bob"], ss.CharacterInstances["radan"], reg, true, nil)
	raw, err := json.Marshal(sheet)
	if err != nil || len(sheet) != 1 || strings.Contains(string(raw), root.ID) || strings.Contains(string(raw), "parentId") {
		t.Fatal("linked grant exposed the parent identity", err, string(raw))
	}

	f.server.dirty = true
	if err := f.server.saveLocked(); err != nil {
		t.Fatal(err)
	}
	reopened := testServer(t, f.root)
	reopened.mu.Lock()
	defer reopened.mu.Unlock()
	ss = reopened.sessions[ss.ID]
	f.server, f.session, f.sceneA = reopened, ss, ss.Scenes[f.sceneA.ID]
	if !ss.effectLinks["ward_mage"]["radan"] || !ss.effectLinks["ward_mage"]["iska"] || ss.CharacterInstances["ward_mage"].TimedEffects[0].ID != root.ID {
		t.Fatal("linked state failed to reload")
	}
	remove := Command{Type: "characterTimedEffectRemove", CharacterID: "radan", TimedEffectID: leaf.ID}
	if err := applyCharacterCommand(ss, ss.Members["bob"], f.sceneA.ID, remove, newCharacterMutation(ss)); err == nil {
		t.Fatal("a player removed a leaf via the GM command")
	}
	if err := applyCharacterCommand(ss, ss.Members["gm"], f.sceneA.ID, remove, newCharacterMutation(ss)); err != nil {
		t.Fatal(err)
	}
	ss.trackTimedCharacter("radan", time.Now())
	if len(ss.CharacterInstances["radan"].TimedEffects) != 0 || len(ss.CharacterInstances["iska"].TimedEffects) != 1 {
		t.Fatal("removing a leaf changed the rest of the group")
	}
	stop := &ActionExecutionRequest{CharacterID: "ward_mage", ActorTokenID: "token-a", ActionID: "ward_weave.stop"}
	if _, err := r1Prepare(f, "bob", stop, nil); err == nil {
		t.Fatal("a player ended another character's effect")
	}
	run("ward_weave.stop", "", "", "alice")
	if len(ss.CharacterInstances["iska"].TimedEffects) != 0 || len(ss.CharacterInstances["ward_mage"].TimedEffects) != 0 {
		t.Fatal("owners cannot end all leaves together")
	}
	start()
	ward()
	batch := effectClockBatch{ss: ss}
	root = ss.CharacterInstances["ward_mage"].TimedEffects[0]
	if err := batch.advance("ward_mage", root.anchor.Add(601*time.Second), ss.realInterval(), false, false, false); err != nil {
		t.Fatal(err)
	}
	if len(ss.CharacterInstances["iska"].TimedEffects) != 0 || len(ss.CharacterInstances["radan"].TimedEffects) != 0 {
		t.Fatal("parent expiry left a leaf behind")
	}
	batch.rollback()
	if !ss.effectLinks["ward_mage"]["iska"] || len(ss.CharacterInstances["radan"].TimedEffects) != 1 {
		t.Fatal("clock rollback did not restore the links")
	}

	// A second token refers to the same character. Deleting its first token
	// preserves the spell. Removing the last transient token ends the spell.
	gm := dndPeer(ss, f.sceneA, "gm", "token-a")
	for i, token := range []struct {
		scene *Scene
		id    string
	}{{f.sceneA, "token-a"}, {ss.Scenes[f.sceneB.ID], "token-b"}} {
		gm.sceneID = token.scene.ID
		cmd := Command{Type: "delete", SceneID: token.scene.ID, Client: "ward-delete", Seq: uint64(i + 1), Token: Token{ID: token.id}}
		f.server.command(ss, gm, cmd)
		if _, exists := token.scene.Tokens[token.id]; exists {
			t.Fatal("token was not removed", i, ss.Receipts)
		}
		if got := len(ss.CharacterInstances["iska"].TimedEffects); got != 1-i {
			t.Fatal("token deletion used the wrong lifecycle", i, got)
		}
	}
}

func TestLinkedEffectControlVariants(t *testing.T) {
	for _, tc := range []struct {
		name, slot, kind      string
		childSeconds, success int
	}{
		{"CS2 objective", "work", "interruption", 5, 6},
		{"V5 transferable effect", "favor", "discipline", 30, 8},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ss, p := executorSession(t)
			rules, err := ParseRulesetTOML([]byte(fmt.Sprintf(`
[stat.rating]
default = 0
[effect.hold]
application = ["action"]
target = "stat.rating"
formula = "target"
[effect.link]
application = ["action"]
target = "stat.rating"
formula = "target + 1"
[effect.free]
application = ["action"]
target = "stat.rating"
formula = "target + 1"
[effect.boost]
application = ["action"]
target = "stat.rating"
formula = "target + 1"
spend_on = {roll="%[3]s", recipient="roller", outcome="success"}
[action.hold]
grant = {effect="effect.hold", duration=12, group="%[1]s", while_equipped=true}
[action.link]
target = "select(character)"
grant = {effect="effect.link", duration=%[2]d, parent="effect.hold"}
[action.transfer]
target = "select(character)"
roll = "1d10"
roll_info = {kind="%[3]s"}
outcomes = [{id="success", name="Success", when="roll >= %[4]d", grant={effect="effect.free", duration=20, group="transfer"}}]
[action.interrupt]
roll = "1d10"
roll_info = {kind="%[3]s"}
outcomes = [{id="success", name="Success", when="roll >= %[4]d", remove_effect="effect.hold"}]
[action.independent]
target = "select(character)"
grant = {effect="effect.free", duration=60}
[action.boost]
grant = {effect="effect.boost", duration=30}
[action.verify]
steps = [
  {id="check", name="Confirm", kind="roll", formula="1d10", roll_info={kind="%[3]s", face=true}, check={role="actor", owner_roll=true, threshold="%[4]d", success="passed"}, next="done"},
  {id="done", kind="finish"}
]
[object.focus]
actions = ["action.hold", "action.link", "action.transfer", "action.interrupt"]
[character.hero]
actions = ["action.independent", "action.boost", "action.verify"]
inventory = [{id="first", object="object.focus", equipped=true}, {id="second", object="object.focus", equipped=true}]
[character.goblin]
name = "Recipient A"
[character.other]
name = "Recipient B"
`, tc.slot, tc.childSeconds, tc.kind, tc.success)))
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
			scene := ss.Scenes["arena"]
			scene.Tokens["b"] = Token{ID: "b", CharacterInstanceID: "other"}
			rebuildCharacterReferences(ss)
			ss.Members["gm"] = &Member{ID: "gm", Role: "gm", GM: true}
			now := time.Now()
			run := func(action, item, cid string, die int) {
				t.Helper()
				req := ActionExecutionRequest{CharacterID: "hero", ActionID: action, SourceID: item}
				if cid != "" {
					req.Target = &ActionInstanceRef{CharacterID: cid}
				}
				out, err := ExecuteRulesetAction(ss, scene.ID, p, req, &deterministicDiceRNG{values: []int{die}, failAt: -1})
				if err != nil {
					t.Fatal(action, err)
				}
				if out.Plan != nil {
					for cid, c := range out.Plan.replacements {
						ss.CharacterInstances[cid] = c
						ss.trackTimedCharacter(cid, now)
					}
				}
			}
			run("independent", "", "goblin", 0)
			for _, item := range []string{"first", "second"} {
				run("hold", item, "", 0)
				run("link", item, "goblin", 0)
			}
			run("transfer", "second", "goblin", 9)
			run("transfer", "second", "other", 0)
			if len(ss.CharacterInstances["goblin"].TimedEffects) != 4 || len(ss.CharacterInstances["other"].TimedEffects) != 0 {
				t.Fatal("failed transfer replaced the previous effect")
			}
			run("transfer", "second", "other", 9)
			if len(ss.CharacterInstances["goblin"].TimedEffects) != 3 || len(ss.CharacterInstances["other"].TimedEffects) != 1 {
				t.Fatal("successful transfer did not replace the exact group")
			}
			run("interrupt", "first", "", 0)
			if len(ss.CharacterInstances["goblin"].TimedEffects) != 3 {
				t.Fatal("failed interruption ended the work")
			}
			run("interrupt", "first", "", 9)
			if len(ss.CharacterInstances["goblin"].TimedEffects) != 2 {
				t.Fatal("accepted interruption did not end exactly one source")
			}
			run("hold", "first", "", 0)
			run("link", "first", "goblin", 0)
			equipped := false
			unequip := Command{Type: "characterItemEquip", CharacterID: "hero", ItemID: "first", Equipped: &equipped}
			if err := applyCharacterCommand(ss, p, scene.ID, unequip, newCharacterMutation(ss)); err != nil {
				t.Fatal(err)
			}
			first := ActionInstanceRef{CharacterID: "hero", ItemID: "first"}
			second := ActionInstanceRef{CharacterID: "hero", ItemID: "second"}
			c := ss.CharacterInstances["goblin"]
			if c.hasAddressedEffect("link", first) || !c.hasAddressedEffect("link", second) || len(c.TimedEffects) != 2 {
				t.Fatal("unequipping the first identical item changed the other source or the independent effect")
			}
			batch := effectClockBatch{ss: ss}
			if err := batch.advanceReal(now.Add(13*time.Second), false, false); err != nil {
				t.Fatal(err)
			}
			if len(ss.CharacterInstances["goblin"].TimedEffects) != 1 || len(ss.CharacterInstances["other"].TimedEffects) != 1 {
				t.Fatal("expiry left a link or removed independent effects")
			}
			run("boost", "", "", 0)
			run("verify", "", "", 0)
			if len(ss.CharacterInstances["hero"].TimedEffects) != 1 {
				t.Fatal("a failed check spent the success-only effect")
			}
			run("verify", "", "", 9)
			if len(ss.CharacterInstances["hero"].TimedEffects) != 0 {
				t.Fatal("the successful check left the effect available")
			}
			run("hold", "second", "", 0)
			run("link", "second", "other", 0)
			ss.CharacterSources = map[string]CharacterTOMLSource{"hero": {FileName: "holder.toml"}}
			delete(scene.Tokens, "a")
			rebuildCharacterReferences(ss)
			candidate := cloneLibrarySession(ss)
			if err := deleteLibraryFile(candidate, "holder.toml"); err != nil {
				t.Fatal(err)
			}
			if len(candidate.CharacterInstances["other"].TimedEffects) != 1 || len(ss.CharacterInstances["other"].TimedEffects) != 2 {
				t.Fatal("deleting an unplaced holder did not stage only the dependent removal")
			}
		})
	}
}

func TestLinkedSpendWithinAction(t *testing.T) {
	ss, member := executorSession(t)
	rules, err := ParseRulesetTOML([]byte(`
[stat.rating]
default = 0
[stat.energy]
resource = true
default = 5
[effect.boost]
application = ["action"]
target = "stat.rating"
formula = "target + 1"
spend_on = {roll="strike", recipient="target"}
[action.mark]
target = "select(character)"
grant = {effect="effect.boost", duration=30}
apply = {path="target.stat.energy.current", formula="value - 1"}
[action.pair]
target = "select(character)"
steps = [
  {id="target", kind="target", next="first"},
  {id="first", name="First", kind="roll", roll_info={kind="strike"}, formula="1d6 + target.stat.rating", next="second"},
  {id="second", name="Second", kind="roll", roll_info={kind="strike"}, formula="1d6 + target.stat.rating + if(target.effect.boost.any, 1, 0)", next="debit"},
  {id="debit", kind="apply", apply={path="target.stat.energy.current", formula="value - 1"}, next="done"},
  {id="done", kind="finish"}
]
[character.hero]
actions = ["action.mark", "action.pair"]
[character.goblin]
name = "Recipient"
`))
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
	req := ActionExecutionRequest{ActionID: "mark", CharacterID: "hero", Target: &ActionInstanceRef{CharacterID: "goblin"}}
	mark, err := ExecuteRulesetAction(ss, "arena", member, req, nil)
	if err != nil {
		t.Fatal(err)
	}
	ss.CharacterInstances["goblin"] = mark.Plan.replacements["goblin"]
	ss.trackTimedCharacter("goblin", time.Now())
	req.ActionID = "pair"
	pair, err := ExecuteRulesetAction(ss, "arena", member, req, &deterministicDiceRNG{values: []int{0, 0}, failAt: -1})
	if err != nil {
		t.Fatal(err)
	}
	if before := ss.CharacterInstances["goblin"]; before.ResourceCurrent["energy"].Integer() != 4 || len(before.TimedEffects) != 1 {
		t.Error("uncommitted action changed the live recipient", before.ResourceCurrent)
	}
	if after := pair.Plan.replacements["goblin"]; after.ResourceCurrent["energy"].Integer() != 3 || len(after.TimedEffects) != 0 {
		t.Error("incorrect staged payment or spend", after)
	}
	if rolls := pair.progress.Rolls; len(rolls) != 2 || rolls[0].Total != "2" || rolls[1].Total != "1" {
		t.Error("one-use effect contributed to a later roll", rolls)
	}
}

func TestLinkedDNDSongAndAttackRoll(t *testing.T) {
	f := newDiceCommandFixture(t)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	ss := f.session
	reg := r1Install(t, f, loadWorkingDND(t, f), "harpy", "iska")
	preset := reg.Presets["harpy"]
	second, err := reg.newCharacterInstance("second_harpy", &preset)
	if err != nil {
		t.Fatal(err)
	}
	ss.CharacterInstances[second.ID] = second
	placeConditionToken(f, "token-a", "harpy", "gm", 50, 60)
	placeConditionToken(f, "victim", "iska", "alice", 52, 60)
	placeConditionToken(f, "second", second.ID, "gm", 54, 60)
	placeConditionToken(f, "bard", "linn", "bob", 56, 60)
	placeConditionToken(f, "priest", "mira", "bob", 58, 60)
	setupConditionMap(f)
	ss.CombatSettings.ActionRollMode = "automatic"
	r1Resource(f, "iska", "heroic", 0)
	execute := func(who, action, actor, token, target, targetToken string) *actionCommit {
		t.Helper()
		req := ActionExecutionRequest{ActionID: action, CharacterID: actor, ActorTokenID: token}
		if target != "" {
			req.Target, req.TargetTokenID = &ActionInstanceRef{CharacterID: target}, targetToken
		}
		if action != "siren.end_song" {
			req.ModeID = "use"
		}
		part, err := r1Prepare(f, who, &req, nil)
		if err != nil {
			t.Fatal(action, err)
		}
		part.apply(ss)
		return part
	}
	f.rng.values = []int{0, 0, 19, 0, 1, 13, 0, 0, 0, 0}
	for _, singer := range []struct{ cid, token string }{{"harpy", "token-a"}, {second.ID, "second"}} {
		execute("gm", "siren.sing", singer.cid, singer.token, "", "")
		execute("gm", "siren.listener", singer.cid, singer.token, "iska", "victim")
	}
	execute("gm", "siren.listener", "harpy", "token-a", "iska", "victim")
	execute("gm", "siren.end_song", "harpy", "token-a", "", "")
	if c := ss.CharacterInstances["iska"]; !c.hasAddressedEffect("source_immunity", ActionInstanceRef{CharacterID: "harpy"}) ||
		!c.hasAddressedEffect("song_listener", ActionInstanceRef{CharacterID: second.ID}) || len(c.TimedEffects) != 2 {
		t.Fatal("ending the first song removed the other singer or the immunity")
	}
	execute("gm", "siren.end_song", second.ID, "second", "", "")
	execute("bob", "mock", "linn", "bard", "iska", "victim")
	execute("bob", "bolt", "mira", "priest", "harpy", "token-a")
	if !ss.CharacterInstances["iska"].hasAddressedEffect("mock_penalty", ActionInstanceRef{CharacterID: "linn"}) ||
		!ss.CharacterInstances["harpy"].hasAddressedEffect("bolt_mark", ActionInstanceRef{CharacterID: "mira"}) {
		t.Fatal("the spells did not apply their single-use effects")
	}

	ss.CombatSettings.ActionRollMode = "manual"
	req := &ActionExecutionRequest{ActionID: "weapon_shoot", CharacterID: "iska", ActorTokenID: "victim", SourceID: "bow_one",
		Target: &ActionInstanceRef{CharacterID: "harpy"}, TargetTokenID: "token-a", ModeID: "use"}
	begin, err := r1Prepare(f, "alice", req, nil)
	if err != nil {
		t.Fatal(err)
	}
	begin.apply(ss)
	roll := checkReply(t, checkViewFor(f, begin.progress, "alice"), "", "")
	f.rng.values = append(f.rng.values[:f.rng.next], 14, 2)
	used := f.rng.next
	next := checkCommand(t, f, "alice", nil, roll)
	if f.rng.next != used+1 || len(ss.CharacterInstances["iska"].TimedEffects) != 1 || len(ss.CharacterInstances["harpy"].TimedEffects) != 0 {
		t.Fatal("opposing modifiers did not cancel and spend once at the attack roll")
	}
	if _, err := r1Prepare(f, "alice", nil, roll); err == nil || f.rng.next != used+1 {
		t.Fatal("a replay accepted a second roll")
	}
	checkCommand(t, f, "alice", nil, checkReply(t, checkViewFor(f, next, "alice"), "", ""))
	source := ActionInstanceRef{CharacterID: "iska"}
	if !ss.CharacterInstances["harpy"].hasAddressedEffect("vex_mark", source) {
		t.Fatal("successful weapon damage did not mark the exact target")
	}
	ss.CombatSettings.ActionRollMode = "automatic"
	f.rng.values = append(f.rng.values[:f.rng.next], 0, 0, 0, 0, 0)
	used = f.rng.next
	execute("bob", "bolt", "mira", "priest", "harpy", "token-a")
	req.Target, req.TargetTokenID = &ActionInstanceRef{CharacterID: second.ID}, "second"
	checkCommand(t, f, "alice", req, nil)
	if f.rng.next != used+2 || !ss.CharacterInstances["harpy"].hasAddressedEffect("vex_mark", source) ||
		ss.CharacterInstances[second.ID].hasAddressedEffect("vex_mark", source) {
		t.Fatal("a foreign attack or a missed attack on another target spent or moved the mark")
	}
	req.Target, req.TargetTokenID = &ActionInstanceRef{CharacterID: "harpy"}, "token-a"
	checkCommand(t, f, "alice", req, nil)
	if f.rng.next != used+4 || ss.CharacterInstances["harpy"].hasAddressedEffect("vex_mark", source) {
		t.Fatal("the matching attack did not spend the mark even on a miss")
	}
	checkCommand(t, f, "alice", req, nil)
	if f.rng.next != used+5 {
		t.Fatal("the ordinary attack rolled with a spent effect")
	}
}

func TestLinkedDNDPendingListenerKeepsParent(t *testing.T) {
	f := newDiceCommandFixture(t)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	ss := f.session
	r1Install(t, f, loadWorkingDND(t, f), "harpy", "iska")
	placeConditionToken(f, "token-a", "harpy", "gm", 50, 60)
	placeConditionToken(f, "victim", "iska", "alice", 52, 60)
	setupConditionMap(f)
	r1Resource(f, "iska", "heroic", 0)
	sing := ActionExecutionRequest{CharacterID: "harpy", ActorTokenID: "token-a", ActionID: "siren.sing", ModeID: "use"}
	begin, err := r1Prepare(f, "gm", &sing, nil)
	if err != nil {
		t.Fatal(err)
	}
	begin.apply(ss)
	ss.CombatSettings.ActionRollMode = "manual"
	listen := &ActionExecutionRequest{CharacterID: "harpy", ActorTokenID: "token-a", ActionID: "siren.listener", ModeID: "use",
		Target: &ActionInstanceRef{CharacterID: "iska"}, TargetTokenID: "victim"}
	pending := checkCommand(t, f, "gm", listen, nil)
	answer := checkReply(t, checkViewFor(f, pending, "alice"), "target", "")
	root := ss.CharacterInstances["harpy"].TimedEffects[0].ID
	if pending.EffectParents["song_active"] != root {
		t.Fatal("the pending check did not retain the exact instance")
	}
	replacement, err := ExecuteRulesetAction(ss, f.sceneA.ID, ss.Members["gm"], sing, nil)
	if err != nil {
		t.Fatal(err)
	}
	for cid, c := range replacement.Plan.replacements {
		ss.CharacterInstances[cid] = c
		ss.trackTimedCharacter(cid, time.Now())
	}
	f.server.dirty = true
	if err := f.server.saveLocked(); err != nil {
		t.Fatal(err)
	}
	reopened := testServer(t, f.root)
	reopened.mu.Lock()
	defer reopened.mu.Unlock()
	reopened.rollService = f.server.rollService
	ss = reopened.sessions[ss.ID]
	f.server, f.session, f.sceneA = reopened, ss, ss.Scenes[f.sceneA.ID]
	pending = ss.PendingActions[pending.ID]
	if pending == nil || pending.EffectParents["song_active"] != root || ss.CharacterInstances["harpy"].TimedEffects[0].ID == root {
		t.Fatal("the checkpoint did not preserve the old and new identities independently")
	}
	f.rng.values = []int{0}
	if checkViewFor(f, pending, "alice") != nil || checkViewFor(f, pending, "gm") != nil {
		t.Fatal("a replaced song still invites the listener to roll")
	}
	if response, err := r1Prepare(f, "alice", nil, answer); err == nil {
		response.apply(ss)
	}
	reopened.expireSessionActions(ss, time.Now())
	if len(ss.PendingActions) != 0 || len(ss.CharacterInstances["iska"].TimedEffects) != 0 || f.rng.next != 0 {
		t.Fatal("answering a stale check attached the listener to a later song")
	}
}

func TestBrowserLinkedDND(t *testing.T) {
	chrome := os.Getenv("ATLAS_CHROME")
	if chrome == "" {
		t.Skip("set ATLAS_CHROME for real browser checks")
	}
	f := newDiceCommandFixture(t)
	f.server.mu.Lock()
	r1Install(t, f, loadWorkingDND(t, f), "ward_mage", "iska")
	for _, token := range []Token{
		placeConditionToken(f, "token-a", "ward_mage", "gm", 350, 200),
		placeConditionToken(f, "victim", "iska", "alice", 420, 200),
		placeConditionToken(f, "second", "radan", "bob", 490, 200),
		placeConditionToken(f, "harpy", "harpy", "gm", 400, 250),
	} {
		token.Size = 30
		f.sceneA.Tokens[token.ID] = token
	}
	setupConditionMap(f)
	f.sceneA.MapTools.Calibration.MetersPerUnit = .03
	f.session.CombatSettings.ActionRollMode = "manual"
	r1Resource(f, "iska", "heroic", 0)
	f.rng.values = []int{0}
	f.server.mu.Unlock()

	open := func(credentials map[string]string) *profileCDP {
		t.Helper()
		page, _, closeBrowser := openRulesetBrowser(t, chrome, f.host.URL, credentials)
		t.Cleanup(closeBrowser)
		page.call("Emulation.setDeviceMetricsOverride", map[string]any{"width": 900, "height": 700, "deviceScaleFactor": 1, "mobile": false})
		return page
	}
	run := func(page *profileCDP, script string) {
		t.Helper()
		if got := page.eval("(async()=>{" + script + ";return true})()"); string(got) != "true" || len(page.Errors) > 0 {
			t.Fatalf("linked effects in browser: %s, %v", got, page.Errors)
		}
	}
	capture := func(page *profileCDP, name string) {
		t.Helper()
		if dir := os.Getenv("ATLAS_62_SCREENSHOTS"); dir != "" {
			var shot struct{ Data string }
			if err := json.Unmarshal(page.call("Page.captureScreenshot", map[string]any{"format": "png"}), &shot); err != nil {
				t.Fatal(err)
			}
			if err := writeScreenshot(filepath.Join(dir, name+".png"), shot.Data); err != nil {
				t.Fatal(err)
			}
		}
	}
	gm := open(f.gm)
	run(gm, conditionBrowserSetup+`
  await select('Маг рубежа');
  const wardCard=async id=>await wait(()=>{
   const card=q('#characterLayoutContent [data-action-id="ward_weave.'+id+'"] .character-source-roll-content');
   if(card?.offsetWidth)return card;
   const tab=[...document.querySelectorAll('.character-action-section-tabs [role="tab"]')].find(t=>t.textContent.includes('Обереги рубежа'));
   if(tab?.getAttribute('aria-selected')==='false')tab.click();
  },id);
  const start=await wardCard('start');
  start.scrollIntoView({block:'nearest'});
  start.click();
  await wardCard('stop');
  for(const x of [420,490]){
   await action('ward_weave.guard','Обереги рубежа');
   await pick(x,200);
   await wait(()=>q('.character-action-target-prompt').hidden,'target confirmed');
  }
  (await wardCard('stop')).scrollIntoView({block:'nearest'});
  window.wardUI={wardCard,wait,q,click,select,action,pick};
 `)
	capture(gm, "gm-ward-active")

	player := open(f.alice)
	run(player, conditionBrowserSetup+`
  await select('Иска');
  await click('#characterLayoutTabs [data-tab-id="effects"]');
  const leaf=await wait(()=>[...document.querySelectorAll('.character-effect-row')].find(row=>row.textContent.includes('Оберег рубежа')),'active ward');
  if(leaf.parentElement.querySelector('.character-effect-remove'))throw Error('player can remove effects');
  if(!leaf.textContent.includes('КД +1'))throw Error(leaf.textContent);
  window.wardUI={wait,q,click,select};
 `)
	capture(player, "player-ward-active")
	run(gm, `
  const {wardCard}=window.wardUI;
  (await wardCard('stop')).click();
  await wardCard('start');
 `)
	run(player, `
  const {wait}=window.wardUI;
  await wait(()=>![...document.querySelectorAll('.character-effect-row')].some(row=>row.textContent.includes('Оберег рубежа')),'ward removed without reopening the sheet');
 `)
	capture(player, "player-ward-ended")
	run(gm, `
  const {q,wait,select,action,pick}=window.wardUI;
  await select('Гарпия');
  const card=id=>q('#characterLayoutContent [data-action-id="siren.'+id+'"] .character-source-roll-content');
  const sing=await wait(()=>card('sing'),'start song');
  sing.scrollIntoView({block:'nearest'});
  sing.click();
  await action('siren.listener','Песня гарпии');
  window.wardUI.songCard=card;
 `)
	capture(gm, "gm-song-target")
	// With the view centered on the singer at 75%, the listener is 15px
	// right and 37.5px up from the center of the 900 × 700 game viewport.
	for _, event := range []string{"mousePressed", "mouseReleased"} {
		gm.call("Input.dispatchMouseEvent", map[string]any{"type": event, "x": 465, "y": 354, "button": "left", "clickCount": 1})
	}
	run(gm, "await window.wardUI.wait(()=>window.wardUI.q('.character-action-target-prompt').hidden,'listener selected');")
	run(player, `
  const {q,click,wait}=window.wardUI;
  await click('#characterClose');
  await wait(()=>q('.rollbox .choices .primary:not(:disabled)')&&q('.rollbox').innerText.includes('Мудрость'),'listener check in HUD');
  if(q('#characterClose')?.offsetWidth)throw Error('character sheet opened for listener');
 `)
	capture(player, "player-song-save")
	run(player, `
  const {q,click,wait,select}=window.wardUI;
  q('.rollbox .choices .primary:not(:disabled)').click();
  await wait(()=>!q('.rollbox .choices .primary:not(:disabled)'),'save answered');
  await select('Иска');
  await click('#characterLayoutTabs [data-tab-id="effects"]');
  await wait(()=>[...document.querySelectorAll('.character-effect-row')].some(row=>row.textContent.includes('Под манящей песней')),'song effect');
 `)
	run(gm, `
  const {wait,songCard}=window.wardUI;
  const stop=await wait(()=>songCard('end_song'),'end song');
  stop.scrollIntoView({block:'nearest'});
  stop.click();
  await wait(()=>songCard('sing'),'song ended');
 `)
	run(player, `
  await window.wardUI.wait(()=>![...document.querySelectorAll('.character-effect-row')].some(row=>row.textContent.includes('Под манящей песней')),'song ended on the recipient');
 `)
}

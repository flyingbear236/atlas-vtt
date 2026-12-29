package server

import (
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"

	"planar/internal/maptools"
)

func itemCommand(t *testing.T, f diceCommandFixture, who string, cmd Command, allowed bool) {
	t.Helper()
	ss, sc := f.session, f.sceneA
	if cmd.Type == "" {
		cmd.Type = "characterItemMove"
	}
	cmd.SceneID, cmd.BattleContext = sc.ID, ss.combatContext()
	if cmd.Client == "" {
		cmd.Client = id()
	}
	if cmd.Seq == 0 {
		cmd.Seq = 1
	}
	f.server.command(ss, dndPeer(ss, sc, who, cmd.TokenID), cmd)
	if rec := ss.Receipts[who+":"+cmd.Client]; rec.Seq != cmd.Seq || (rec.Error == "") != allowed {
		t.Fatalf("%s %s %s %s allowed=%t: %+v", who, cmd.Type, cmd.ItemMove, cmd.ItemID, allowed, rec)
	}
}

func TestItemMoveMagazine(t *testing.T) {
	f := newDiceCommandFixture(t)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	reg := r1Install(t, f, r1Import(t, sharedFireRules(t)), "target", "shooter")
	ss, sc := f.session, f.sceneA
	placeConditionToken(f, "token-a", "target", "bob", 50, 60)
	placeConditionToken(f, "victim", "shooter", "alice", 51, 60)
	setupConditionMap(f)
	ss.CombatSettings.ActionRollMode = "automatic"
	f.rng.values = []int{54, 54, 64, 94}
	shot := &ActionExecutionRequest{ActionID: "shot", ModeID: "use", CharacterID: "shooter", ActorTokenID: "victim", SourceID: "famas", Target: &ActionInstanceRef{CharacterID: "target"}, TargetTokenID: "token-a"}
	first, err := r1Prepare(f, "alice", shot, nil)
	if err != nil {
		t.Fatal(err)
	}
	first.apply(ss)
	if err := f.server.saveLocked(); err != nil {
		t.Fatal(err)
	}
	give := Command{Client: "transfer", TokenID: "victim", CharacterID: "shooter", ItemID: "famas", ItemMove: "give", TargetTokenID: "token-a"}
	itemCommand(t, f, "bob", give, false)
	itemCommand(t, f, "alice", give, false)
	itemCommand(t, f, "gm", give, true)
	itemCommand(t, f, "gm", give, true)
	if _, ok := findInventoryItem(ss.CharacterInstances["shooter"], "famas"); ok {
		t.Fatal("old owner kept the weapon")
	}
	if _, err := r1Prepare(f, "alice", shot, nil); err == nil {
		t.Fatal("former owner could fire")
	}
	checkStock := func(want int64, equipped bool) {
		t.Helper()
		c := ss.CharacterInstances["target"]
		item, ok := findInventoryItem(c, "famas")
		if !ok || item.Equipped != equipped || len(c.Inventory) != 2 {
			t.Fatal(c.Inventory)
		}
		fields := reg.itemBindings(item)
		loaded, _ := numericItemField(fields, []string{"stock", "loaded"})
		reserve, _ := numericItemField(fields, []string{"stock", "reserve"})
		if loaded.Integer() != want || reserve.Integer() != 4 {
			t.Fatal(loaded, reserve)
		}
	}
	checkStock(24, false)
	dndStartCombat(t, f)
	req := r1Request(weaponCase{actor: "target", action: "gun.fire", target: "shooter"})
	req.SourceID = "famas"
	if _, err := r1Prepare(f, "bob", req, nil); err == nil {
		t.Fatal("fired while unequipped")
	}
	itemCommand(t, f, "bob", Command{Type: "characterItemEquip", CharacterID: "target", TokenID: "token-a", ItemID: "famas", Equipped: boolPointer(true)}, true)
	if _, err := r1Prepare(f, "alice", req, nil); err == nil || f.rng.next != 1 || ss.CharacterInstances["target"].ResourceCurrent["seconds"].Number() != 6 {
		t.Fatal("unauthorized debit")
	}
	fire := dndActionCommand(ss, sc, "burst", 1, req)
	itemCommand(t, f, "bob", fire, true)
	itemCommand(t, f, "bob", fire, true)
	checkStock(21, true)
	next := ss.CharacterInstances["target"].ResourceCurrent
	victim := ss.CharacterInstances["shooter"].ResourceCurrent
	if f.rng.next != 4 || next["seconds"].Number() != 3.25 || next["movement"].Integer() != 12000 || victim["hp"].Integer() != 58 || victim["armor"].Integer() != 91 || len(ss.PendingActions) != 0 {
		t.Fatal(f.rng.next, next, victim)
	}
}

func TestItemMoveWorkingCS2(t *testing.T) {
	f := newDiceCommandFixture(t)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	const path = "ATLAS-CS2-v15-bestiary-folders.toml"
	files := map[string][]byte{path: []byte(r1Read(t, path))}
	for _, name := range []string{"atlas-appearance-modern-bandit-core-v3.json", "atlas-appearance-modern-soldier-core-v3.json"} {
		files["appearance/"+name] = []byte(r1Read(t, "appearance dlc/"+name))
	}
	rs, err := importWorkingDND(t, f, files)
	if err != nil {
		t.Fatal(err)
	}
	reg := r1Install(t, f, rs, "ct_support", "t_pistol")
	ss, sc := f.session, f.sceneA
	placeConditionToken(f, "token-a", "ct_support", "alice", 50, 60)
	placeConditionToken(f, "victim", "t_pistol", "bob", 51, 60)
	setupConditionMap(f)
	dndStartCombat(t, f)
	f.rng.values = []int{0, 0, 0, 0, 0, 0, 0}
	fire := func(who, actor, target, item string, want int64) {
		t.Helper()
		cid := sc.Tokens[actor].CharacterInstanceID
		req := &ActionExecutionRequest{ActorTokenID: actor, CharacterID: cid, SourceID: item, ActionID: "gun.fire", ModeID: "standard", TargetTokenID: target, Target: &ActionInstanceRef{CharacterID: sc.Tokens[target].CharacterInstanceID}}
		itemCommand(t, f, who, dndActionCommand(ss, sc, id(), 1, req), true)
		gun, ok := findInventoryItem(ss.CharacterInstances[cid], item)
		stock, _ := numericItemField(reg.itemBindings(gun), []string{"stock", "loaded"})
		if !ok || stock.Integer() != want {
			t.Fatal(gun, stock)
		}
	}
	fire("alice", "token-a", "victim", "famas_1", 22)
	prep := &preparationCommand{Request: ActionExecutionRequest{ActionID: "gun.camp_40", ModeID: "standard", CharacterID: "ct_support", SourceID: "famas_1", ActorTokenID: "token-a"}, Radius: 10, TurnID: sc.Initiative.TurnID}
	b := &effectClockBatch{ss: ss}
	if err := b.prepareReaction(sc, dndPeer(ss, sc, "alice", "token-a"), Command{Seq: 1, Preparation: prep}); err != nil {
		t.Fatal(err)
	}
	give := Command{TokenID: "token-a", CharacterID: "ct_support", ItemID: "famas_1", ItemMove: "give", TargetTokenID: "victim"}
	if len(sc.Preparations) != 1 {
		t.Fatal("missing weapon preparation")
	}
	sc.Preparations[0].Reserved = map[string]int64{"time": 1}
	itemCommand(t, f, "gm", give, false)
	sc.Preparations[0].Reserved = nil
	itemCommand(t, f, "gm", give, true)
	if len(sc.Preparations) != 0 || characterCanBindAction(rs, reg, ss.CharacterInstances["ct_support"], &hotkeyBinding{ActionSource: ActionSource{ActionID: "gun.fire", SourceID: "famas_1"}}) {
		t.Fatal("former owner retained source")
	}
	itemCommand(t, f, "gm", Command{Type: "initiativeUpdate", InitiativeCommand: &maptools.InitiativeCommand{Operation: "next"}}, true)
	itemCommand(t, f, "bob", Command{Type: "characterItemEquip", CharacterID: "t_pistol", ItemID: "famas_1", Equipped: boolPointer(true)}, true)
	fire("bob", "victim", "token-a", "famas_1", 19)
	if ss.CharacterInstances["t_pistol"].ResourceCurrent["time"].Number() != 3.25 {
		t.Fatal("wrong owner cost")
	}
	fire("bob", "victim", "token-a", "glock_1", 19)
}

func TestItemMoveCount(t *testing.T) {
	f := newDiceCommandFixture(t)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	rs := r1Import(t, r1Read(t, "testdata/cs2/single-shot.toml")+`
[object.berry]
name="Ягода"
actions=["action.eat", "action.snack"]
[action.snack]
name="Перекусить"
steps=[
  {id="bite",kind="call",name="Ягода",source="same",target="none",commit="each",candidates=[{id="one",action="action.eat"}],next="done"},
  {id="done",kind="finish"}
]
[action.eat]
name="Съесть ягоду"
consume="source"
message="Съедена одна ягода"
[[character.shooter.inventory]]
id="berry"
object="object.berry"
equipped=true
[[character.shooter.inventory]]
id="second"
object="object.berry"
equipped=true
[[character.target.inventory]]
id="berry"
object="object.berry"
equipped=true
`)
	reg := r1Install(t, f, rs, "shooter", "target")
	ss, sc := f.session, f.sceneA
	placeConditionToken(f, "token-a", "shooter", "alice", 50, 60)
	placeConditionToken(f, "victim", "target", "bob", 51, 60)
	setupConditionMap(f)
	itemCommand(t, f, "gm", Command{TokenID: "token-a", CharacterID: "shooter", ItemID: "berry", ItemMove: "give", TargetTokenID: "victim"}, true)
	items := ss.CharacterInstances["target"].Inventory
	if !reg.mechanics.objects["berry"].stackable || len(items) != 2 || items[0].ID != "berry" || !items[0].Equipped || items[1].ID == "berry" || items[1].Equipped {
		t.Fatal(items)
	}
	req := &ActionExecutionRequest{ActorTokenID: "victim", CharacterID: "target", SourceID: "berry", ActionID: "eat"}
	eat := dndActionCommand(ss, sc, "eat", 1, req)
	itemCommand(t, f, "bob", eat, true)
	itemCommand(t, f, "bob", eat, true)
	if len(ss.CharacterInstances["shooter"].Inventory) != 2 || len(ss.CharacterInstances["target"].Inventory) != 1 || len(sc.Elements) != 0 {
		t.Fatal("count mismatch")
	}
	dndStartCombat(t, f)
	snack := &ActionExecutionRequest{ActorTokenID: "token-a", CharacterID: "shooter", SourceID: "second", ActionID: "snack"}
	sc.Preparations = []preparedAction{{Request: *snack, Reserved: map[string]int64{"seconds": 1}}}
	if _, err := r1Prepare(f, "alice", snack, nil); !errors.Is(err, errItemBusy) {
		t.Fatal("nested consumption ignored the reservation")
	}
	sc.Preparations = nil
	if p := checkCommand(t, f, "alice", snack, nil); p.Status != "completed" {
		t.Fatal("unreserved item unavailable")
	}
	if _, ok := findInventoryItem(ss.CharacterInstances["shooter"], "second"); ok {
		t.Fatal("nested consumption kept the berry")
	}
}

func TestItemMoveGround(t *testing.T) {
	f := newDiceCommandFixture(t)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	rs := r1Import(t, sharedFireRules(t))
	reg := r1Install(t, f, rs, "shooter", "target")
	ss, sc := f.session, f.sceneA
	placeConditionToken(f, "token-a", "shooter", "alice", 50, 60)
	placeConditionToken(f, "victim", "target", "bob", 51, 60)
	setupConditionMap(f)
	ss.CombatSettings.ActionRollMode = "automatic"
	req := r1Request(weaponCase{actor: "shooter", action: "shot", target: "target"})
	req.SourceID = "famas"
	c, err := r1Prepare(f, "alice", req, nil)
	if err != nil {
		t.Fatal(err)
	}
	c.apply(ss)
	f.server.dirty = true
	if err = f.server.saveLocked(); err != nil {
		t.Fatal(err)
	}
	drop := Command{Client: "put", TokenID: "token-a", CharacterID: "shooter", ItemID: "famas", ItemMove: "drop"}
	if err := setWriteFailure(f.root, true); err != nil {
		t.Fatal(err)
	}
	f.server.command(ss, dndPeer(ss, sc, "alice", "token-a"), Command{Type: "characterItemMove", SceneID: sc.ID, Client: "put", Seq: 1, TokenID: "token-a", CharacterID: "shooter", ItemID: "famas", ItemMove: "drop"})
	if err := setWriteFailure(f.root, false); err != nil {
		t.Fatal(err)
	}
	if _, ok := findInventoryItem(ss.CharacterInstances["shooter"], "famas"); !ok || len(sc.Elements) != 0 || ss.Receipts["alice:put"].Seq != 0 {
		t.Fatal("failed save changed the item or receipt")
	}
	itemCommand(t, f, "alice", drop, true)
	itemCommand(t, f, "alice", drop, true)
	if len(sc.Elements) != 1 {
		t.Fatal(sc.Elements)
	}
	var e SceneElement
	for _, e = range sc.Elements {
	}
	raw, _ := json.Marshal(projectObjectElement(e))
	if !strings.Contains(string(raw), `"pickup":true`) || strings.Contains(string(raw), "loaded") || strings.Contains(string(raw), "objectId") || validateObjectInteraction(ss, e.Interaction) == nil {
		t.Fatal(string(raw))
	}
	reopened := testServer(t, f.root)
	reopened.mu.Lock()
	defer reopened.mu.Unlock()
	ss = reopened.sessions[ss.ID]
	sc = ss.Scenes[sc.ID]
	f.server, f.session, f.sceneA = reopened, ss, sc
	if groundItem(sc.Elements[e.ID]) == nil {
		t.Fatal("ground item missing after reopen")
	}
	if ss.sceneRemovalIssue(sc.ID) == "" {
		t.Error("scene removal would discard the dropped weapon")
	}
	withoutGun := r1Import(t, "[stat.hp]\ndefault=10\n")
	if _, _, err := prepareRulesetInstall(ss, withoutGun); err == nil || !strings.Contains(err.Error(), e.Name) {
		t.Errorf("replacement would orphan the dropped weapon: %v", err)
	}
	itemCommand(t, f, "alice", drop, true)
	take := Command{TokenID: "victim", CharacterID: "target", ItemMove: "take", Element: SceneElement{ID: e.ID}}
	itemCommand(t, f, "alice", take, false)
	other := sc.Tokens["victim"]
	other.X += 100
	sc.Tokens[other.ID] = other
	itemCommand(t, f, "bob", take, false)
	other.X -= 100
	sc.Tokens[other.ID] = other
	layer := sc.Layers[e.LayerID]
	layer.Visible = false
	sc.Layers[layer.ID] = layer
	itemCommand(t, f, "bob", take, false)
	layer.Visible = true
	sc.Layers[layer.ID] = layer
	take.Client = "first"
	itemCommand(t, f, "bob", take, true)
	itemCommand(t, f, "bob", take, true)
	take.Client, take.TokenID, take.CharacterID = "second", "token-a", "shooter"
	itemCommand(t, f, "alice", take, false)
	item, ok := findInventoryItem(ss.CharacterInstances["target"], "famas")
	if !ok || item.Equipped || len(sc.Elements) != 0 {
		t.Fatal(item, sc.Elements)
	}
	n, _ := numericItemField(reg.itemBindings(item), []string{"stock", "loaded"})
	if n.Integer() != 24 {
		t.Fatal("reload reset magazine", n)
	}
	if why := ss.sceneRemovalIssue(sc.ID); why != "" {
		t.Fatal("pickup left a scene lock", why)
	}
}

func TestWorkingDNDItemLinks(t *testing.T) {
	f := newDiceCommandFixture(t)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	ss := f.session
	reg := r1Install(t, f, loadWorkingDND(t, f), "iska", "radan")
	preset := reg.Presets["shield_guardian"]
	second, err := reg.newCharacterInstance("guard_two", &preset)
	if err != nil {
		t.Fatal(err)
	}
	ss.CharacterInstances[second.ID] = second
	placeConditionToken(f, "other_guard", second.ID, "gm", 56, 60)
	placeConditionToken(f, "token-a", "iska", "alice", 50, 60)
	placeConditionToken(f, "victim", "radan", "bob", 54, 60)
	placeConditionToken(f, "guard", "shield_guardian", "gm", 55, 60)
	placeConditionToken(f, "fish", "kuo_toa", "gm", 53, 60)
	setupConditionMap(f)
	ss.CombatSettings.ActionRollMode = "automatic"
	if err := f.server.saveLocked(); err != nil {
		t.Fatal(err)
	}
	run := func(who, token, action, item, target string) {
		t.Helper()
		req := &ActionExecutionRequest{ActorTokenID: token, CharacterID: f.sceneA.Tokens[token].CharacterInstanceID, ActionID: action, SourceID: item}
		if target != "" {
			req.ModeID = "use"
			req.TargetTokenID = target
			req.Target = &ActionInstanceRef{CharacterID: f.sceneA.Tokens[target].CharacterInstanceID}
		}
		m, err := r1Prepare(f, who, req, nil)
		if err != nil {
			t.Fatal(action, err)
		}
		m.apply(ss)
	}
	equip := func(who, cid, item string, on bool) {
		t.Helper()
		itemCommand(t, f, who, Command{Type: "characterItemEquip", CharacterID: cid, ItemID: item, Equipped: boolPointer(on)}, true)
	}
	give := func(from, to, item string) {
		t.Helper()
		itemCommand(t, f, "gm", Command{TokenID: from, CharacterID: f.sceneA.Tokens[from].CharacterInstanceID, ItemID: item, ItemMove: "give", TargetTokenID: to}, true)
	}
	state := func(cid string) EffectiveCharacter {
		t.Helper()
		c := ss.CharacterInstances[cid]
		p := reg.Presets[c.PresetID]
		s, err := projectCharacterStats(c, &p, reg, nil, nil, false)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	give("guard", "victim", "amulet")
	equip("bob", "radan", "amulet", true)
	run("bob", "victim", "amulet_bond", "amulet", "guard")
	if len(ss.CharacterInstances["shield_guardian"].TimedEffects) != 1 {
		t.Fatal("no bond")
	}
	f.rng.values = []int{17, 5}
	hp := state("radan").Resources["hp"].Current.Integer()
	run("alice", "token-a", "weapon_shoot", "bow_one", "victim")
	if state("radan").Resources["hp"].Current.Integer() != hp-5 || state("shield_guardian").Resources["hp"].Current.Integer() != 138 || ss.CharacterInstances["iska"].ResourceCurrent["ammo"].Integer() != 19 {
		t.Fatal("share", state("shield_guardian").Resources["hp"], ss.ActionHistory[len(ss.ActionHistory)-1].Messages)
	}
	other := effectiveCharacterConfig(ss.CharacterInstances[second.ID], reg)
	if _, ok := findInventoryItem(other, "amulet"); !ok || len(other.TimedEffects) != 0 || state(second.ID).Resources["hp"].Current.Integer() != 142 {
		t.Fatal("second guardian changed with the first")
	}
	give("victim", "fish", "amulet")
	if len(ss.CharacterInstances["shield_guardian"].TimedEffects) != 0 || slices.Contains(state("radan").ActionSources, ActionSource{"amulet_bond", "amulet"}) {
		t.Fatal("lost item retained its link")
	}
	equip("gm", "kuo_toa", "amulet", true)
	run("gm", "fish", "amulet_bond", "amulet", "guard")
	equip("gm", "kuo_toa", "amulet", false)
	if len(ss.CharacterInstances["shield_guardian"].TimedEffects) != 0 {
		t.Fatal("unequip left a bond")
	}
	ac := state("radan").Stats["ac"].Integer()
	give("victim", "guard", "shield_one")
	if state("radan").Stats["ac"].Integer() != ac-2 {
		t.Fatal("old AC", ac, state("radan").Stats["ac"])
	}
	equip("gm", "shield_guardian", "shield_one", true)
	if state("shield_guardian").Stats["ac"].Integer() != 19 {
		t.Fatal("new AC")
	}
	run("gm", "fish", "stick_weapon", "sticky", "victim")
	stuck := func() bool {
		return slices.ContainsFunc(ss.CharacterInstances["radan"].TimedEffects, func(e TimedEffect) bool { return e.EffectID == "sticky_shield" && e.Source.ItemID == "sticky" })
	}
	if !stuck() {
		t.Fatal("shield did not bind")
	}
	run("bob", "victim", "common.unstick", "", "")
	if stuck() {
		t.Fatal("weapon release", ss.CharacterInstances["radan"].TimedEffects)
	}
	run("gm", "fish", "stick_weapon", "sticky", "victim")
	if !stuck() {
		t.Fatal("shield did not rebind")
	}
	itemCommand(t, f, "gm", Command{Type: "characterItemRemove", CharacterID: "kuo_toa", ItemID: "sticky"}, true)
	if stuck() {
		t.Fatal("destroyed shield kept weapon")
	}
	placeConditionToken(f, "token-a", "iska", "alice", 51.5, 60)
	f.sceneA.rebuildRuntime()
	give("token-a", "fish", "bow_one")
	equip("gm", "kuo_toa", "bow_one", true)
	req := &ActionExecutionRequest{ActorTokenID: "fish", CharacterID: "kuo_toa", ActionID: "weapon_shoot", ModeID: "use", SourceID: "bow_one", TargetTokenID: "guard", Target: &ActionInstanceRef{CharacterID: "shield_guardian"}}
	if _, err := r1Prepare(f, "gm", req, nil); err == nil || f.rng.next != 2 || state("iska").Resources["ammo"].Current.Integer() != 19 || state("kuo_toa").Resources["ammo"].Current.Integer() != 0 {
		t.Fatal("transferred personal ammunition")
	}
	f.rng.values = append(f.rng.values, 0, 0)
	run("gm", "fish", "weapon_melee", "spear", "victim")
	run("gm", "guard", "guardian_fist", "", "victim")
	if f.rng.next != 4 {
		t.Fatal("weapon and natural attack")
	}
}

func TestWorkingDNDItemThrow(t *testing.T) {
	f := newDiceCommandFixture(t)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	ss, sc := f.session, f.sceneA
	reg := r1Install(t, f, loadWorkingDND(t, f), "linn", "skeleton")
	placeConditionToken(f, "token-a", "linn", "alice", 50, 60)
	placeConditionToken(f, "victim", "skeleton", "bob", 51, 60)
	setupConditionMap(f)
	f.server.dirty = true
	if err := f.server.saveLocked(); err != nil {
		t.Fatal(err)
	}
	req := r1Request(weaponCase{actor: "linn", action: "throw", item: "dagger", target: "skeleton"})
	ss.CombatSettings.ActionRollMode = "manual"
	floor := sc.Floors[sc.Tokens["victim"].FloorID]
	hidden := floor
	hidden.Opacity = 0
	sc.Floors[floor.ID] = hidden
	if _, err := r1Prepare(f, "alice", req, nil); err == nil || f.rng.next != 0 {
		t.Fatal("bad landing admitted")
	}
	sc.Floors[floor.ID] = floor
	p := checkCommand(t, f, "alice", req, nil)
	if p.Status != "waiting" {
		t.Fatal("manual roll")
	}
	itemCommand(t, f, "alice", Command{CharacterID: "linn", ItemID: "dagger_one", TokenID: "token-a", ItemMove: "drop"}, false)
	cancel := checkReply(t, checkViewFor(f, p, "alice"), "", "")
	cancel.Cancel = true
	if checkCommand(t, f, "alice", nil, cancel).Status != "cancelled" || len(sc.Elements) != 0 {
		t.Fatal("cancelled throw")
	}
	// A paused child must not finish the attack if the parent can no
	// longer place the item or reach the chosen token.
	for _, invalid := range []string{"layer", "range"} {
		f.rng.next, f.rng.values = 0, []int{17, 1}
		r1Resource(f, "skeleton", "hp", 13)
		p = checkCommand(t, f, "alice", req, nil)
		p = checkCommand(t, f, "alice", nil, checkReply(t, checkViewFor(f, p, "alice"), "", ""))
		if p.Status != "waiting" || f.rng.next != 1 {
			t.Fatal("missing damage roll")
		}
		reply := checkReply(t, checkViewFor(f, p, "alice"), "", "")
		victim := sc.Tokens["victim"]
		layers := maps.Clone(sc.Layers)
		if invalid == "layer" {
			for key, layer := range sc.Layers {
				if layer.Kind == layerKindVisual {
					layer.Visible = false
					sc.Layers[key] = layer
				}
			}
		} else {
			next := victim
			next.X += 100
			sc.Tokens[next.ID] = next
		}
		sc.rebuildRuntime()
		m, err := r1Prepare(f, "alice", nil, reply)
		if err != nil {
			t.Fatal(err)
		}
		m.apply(ss)
		_, kept := findInventoryItem(ss.CharacterInstances["linn"], "dagger_one")
		hp := ss.CharacterInstances["skeleton"].ResourceCurrent["hp"].Integer()
		if invalid == "layer" && m.progress.Reason != errItemLanding.Error() {
			t.Error("missing landing explanation", m.progress.Reason)
		}
		if m.progress.Status != "interrupted" || !kept || len(sc.Elements) != 0 || f.rng.next != 1 || hp != 13 {
			t.Errorf("%s: %s, kept=%v, rolls=%d hp=%d", invalid, m.progress.Status, kept, f.rng.next, hp)
		}
		sc.Tokens[victim.ID], sc.Layers = victim, layers
		sc.rebuildRuntime()
	}
	f.rng.next = 0
	dndStartCombat(t, f)
	f.rng.values = []int{0}
	cmd := dndActionCommand(ss, sc, "throw", 1, req)
	itemCommand(t, f, "alice", cmd, true)
	itemCommand(t, f, "alice", cmd, true)
	check := func(landed bool) {
		t.Helper()
		c := ss.CharacterInstances["linn"]
		_, first := findInventoryItem(c, "dagger_one")
		_, second := findInventoryItem(c, "dagger_two")
		if !second || first == landed || (len(sc.Elements) == 1) != landed || (c.ResourceCurrent["act"].Integer() == 0) != landed || f.rng.next != 1 {
			t.Fatal("throw", landed, c.Inventory, c.ResourceCurrent["act"], sc.Elements)
		}
	}
	check(true)
	gm := dndPeer(ss, sc, "gm", "token-a")
	f.server.command(ss, gm, combatTestRequest(t, ss, false, "fix", 1))
	check(false)
	f.server.command(ss, gm, combatTestRequest(t, ss, true, "fix", 2))
	check(true)
	for id, e := range sc.Elements {
		if groundItem(e).ID != "dagger_one" || e.Transform.X+e.Transform.Width/2 != 51 {
			t.Fatal(e)
		}
		itemCommand(t, f, "gm", Command{TokenID: "victim", CharacterID: "skeleton", ItemMove: "take", Element: SceneElement{ID: id}}, true)
	}
	if _, ok := findInventoryItem(effectiveCharacterConfig(ss.CharacterInstances["skeleton"], reg), "dagger_one"); !ok {
		t.Fatal("missing picked up dagger")
	}
	f.server.command(ss, gm, combatTestRequest(t, ss, false, "fix", 3))
	check(true)
	if _, ok := findInventoryItem(effectiveCharacterConfig(ss.CharacterInstances["skeleton"], reg), "dagger_one"); ok {
		t.Fatal("undo duplicated dagger")
	}
}

func TestWorkingDNDItemThrowFocus(t *testing.T) {
	f := newDiceCommandFixture(t)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	ss := f.session
	r1Install(t, f, loadWorkingDND(t, f), "linn", "mira")
	placeConditionToken(f, "token-a", "linn", "alice", 50, 60)
	placeConditionToken(f, "victim", "mira", "bob", 51, 60)
	setupConditionMap(f)
	m, err := r1Prepare(f, "gm", &ActionExecutionRequest{ActionID: "focus.start", CharacterID: "mira", ActorTokenID: "victim"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	m.apply(ss)
	dndStartCombat(t, f)
	ss.CombatSettings.ActionRollMode = "manual"
	f.rng.values = []int{17, 1, 16}
	req := r1Request(weaponCase{actor: "linn", action: "throw", item: "dagger", target: "mira"})
	p := checkCommand(t, f, "alice", req, nil)
	for range 2 {
		p = checkCommand(t, f, "alice", nil, checkReply(t, checkViewFor(f, p, "alice"), "", ""))
	}
	check := func() {
		t.Helper()
		if _, kept := findInventoryItem(ss.CharacterInstances["linn"], "dagger_one"); kept ||
			len(f.sceneA.Elements) != 1 || ss.CharacterInstances["linn"].ResourceCurrent["act"].Integer() != 0 ||
			ss.CharacterInstances["mira"].ResourceCurrent["hp"].Integer() != 8 {
			t.Fatal("damage and throw must commit together")
		}
	}
	check()
	if p.Status != "waiting" || activeActionProgress(p).Request.ActionID != "hold_focus" || f.rng.next != 2 {
		t.Fatal("missing concentration check")
	}
	f.server.dirty = true
	if err := f.server.saveLocked(); err != nil {
		t.Fatal(err)
	}
	live := testServer(t, f.root)
	live.mu.Lock()
	defer live.mu.Unlock()
	live.rollService = f.server.rollService
	ss = live.sessions[ss.ID]
	f.server, f.session, f.sceneA = live, ss, ss.Scenes[f.sceneA.ID]
	p = ss.PendingActions[p.ID]
	if p == nil {
		t.Fatal("missing saved check")
	}
	for id, layer := range f.sceneA.Layers {
		if layer.Kind == layerKindVisual {
			layer.Visible = false
			f.sceneA.Layers[id] = layer
		}
	}
	f.sceneA.rebuildRuntime()
	reply := checkReply(t, checkViewFor(f, p, "bob"), "target", "")
	if _, err := r1Prepare(f, "alice", nil, reply); err == nil {
		t.Fatal("attacker could answer for Mira")
	}
	if p = checkCommand(t, f, "bob", nil, reply); p.Status != "completed" || f.rng.next != 3 {
		t.Fatal("unresolved concentration", p.Status, p.Reason)
	}
	if _, err := r1Prepare(f, "bob", nil, reply); err == nil {
		t.Fatal("replayed concentration")
	}
	check()
}

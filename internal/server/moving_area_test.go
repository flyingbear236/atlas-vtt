package server

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	geom "planar/internal/geometry"
	"planar/internal/maptools"
)

func TestMovingAreaCarrier(t *testing.T) {
	f := newDiceCommandFixture(t)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	s, ss, sc := f.server, f.session, f.sceneA
	reg := r1Install(t, f, loadWorkingDND(t, f), "flumph", "radan")
	actor := placeConditionToken(f, "token-a", "flumph", "alice", 50, 50)
	carrier := placeConditionToken(f, "victim", "radan", "bob", 56, 50)
	witness := placeConditionToken(f, "iska", "iska", "alice", 70, 50)
	setupConditionMap(f)
	dndStartCombat(t, f)
	r1Resource(f, "flumph", "act", 1)
	req := &ActionExecutionRequest{ActionID: "flumph_scent", CharacterID: "flumph", ActorTokenID: actor.ID,
		ModeID: "use", Target: &ActionInstanceRef{CharacterID: "radan"}, TargetTokenID: carrier.ID}
	cmd := dndActionCommand(ss, sc, "carry", 1, req)
	alice, bob := dndPeer(ss, sc, "alice", actor.ID), dndPeer(ss, sc, "bob", carrier.ID)
	s.command(ss, bob, cmd)
	if len(sc.Areas) != 0 || ss.CharacterInstances["flumph"].ResourceCurrent["act"].Integer() != 1 {
		t.Fatal("carrier's owner could use the author's ability")
	}
	req.TargetTokenID = witness.ID
	s.command(ss, alice, cmd)
	if len(sc.Areas) != 0 || ss.CharacterInstances["flumph"].ResourceCurrent["act"].Integer() != 1 {
		t.Fatal("did not reject a mismatched token before payment")
	}
	cmd.Seq++
	req.TargetTokenID = carrier.ID
	s.command(ss, alice, cmd)
	s.command(ss, alice, cmd)
	if len(sc.Areas) != 1 || sc.Areas[0].Source.CharacterID != "flumph" || sc.Areas[0].Aura.TokenID != carrier.ID ||
		sc.Areas[0].RemainingMS != 60000 || ss.CharacterInstances["flumph"].ResourceCurrent["act"].Integer() != 0 {
		t.Fatal("carrier, author, duration or payment", ss.Receipts)
	}

	move := carrier
	move.X = 69
	events := ss.auraEvents(sc, &auraPath{carrier, move}, "move")
	if len(events) != 1 || !events[0].Enter || events[0].Target.ID != witness.ID {
		t.Fatal("carrier did not sweep the witness exactly once", events)
	}
	now := time.Now()
	batch := effectClockBatch{ss: ss, clockTime: now}
	if err := batch.reconcileTokenPose(sc, move, true); err != nil {
		t.Fatal(err)
	}
	sc.Tokens[carrier.ID] = move
	sc.applyTokenRuntimeChange(carrier, true, move, true)
	for cid := range batch.changed {
		ss.trackTimedCharacter(cid, now)
	}
	if got := ss.CharacterInstances[witness.CharacterInstanceID]; !slices.ContainsFunc(got.TimedEffects, func(e TimedEffect) bool {
		return e.AreaID == sc.Areas[0].ID && e.Source.CharacterID == actor.CharacterInstanceID
	}) {
		t.Fatal("missing area effect from original actor", got.TimedEffects)
	}
	if err := ValidateCharacterInstance(ss.CharacterInstances[witness.CharacterInstanceID], reg); err != nil {
		t.Fatal(err)
	}

	// Reconcile against a saved binding after its author then its carrier disappear.
	data, err := json.Marshal(sc.Areas)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &sc.Areas); err != nil {
		t.Fatal(err)
	}
	batch = effectClockBatch{ss: ss, clockTime: now}
	if err := batch.reconcileTokenPose(sc, actor, false); err != nil || len(sc.Areas) != 1 || !sc.Areas[0].Aura.Contacts["iska"].Inside {
		t.Fatal("author's removal changed live contacts", err)
	}
	batch = effectClockBatch{ss: ss, clockTime: now}
	if err := batch.reconcileTokenPose(sc, move, false); err != nil || len(sc.Areas) != 0 {
		t.Fatal("missing carrier did not remove the aura", err)
	}
	if slices.ContainsFunc(ss.CharacterInstances["iska"].TimedEffects, func(e TimedEffect) bool { return e.EffectID == "flumph_scent" }) {
		t.Fatal("leaked the modifier after carrier removal")
	}
}

func TestMovingAreaPoint(t *testing.T) {
	f := newDiceCommandFixture(t)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	s, ss, sc := f.server, f.session, f.sceneA
	// Independent diagnostic circle. Every real entry remains eligible.
	r1Install(t, f, loadWorkingDND(t, f, func(src string) string {
		return src + `
[preset.probe]
name="Проверка"
kind="monster"
actions=["action.probe"]
[action.probe]
target="select(point)"
modes.use={name="Установить", cost={act=1}}
area={shape="circle",radius={formula="5",unit="ft"},duration=60,aura={trigger="enter",targets="opposite",combat="manual",outside="off",continuation="choice",action="action.area_contact_dodge"}}
`
	}), "probe", "radan")
	actor := placeConditionToken(f, "token-a", "probe", "gm", 50, 50)
	target := placeConditionToken(f, "victim", "radan", "alice", 80, 50)
	setupConditionMap(f)
	dndStartCombat(t, f)
	r1Resource(f, "probe", "act", 1)
	gm, alice := dndPeer(ss, sc, "gm", actor.ID), dndPeer(ss, sc, "alice", target.ID)
	req := &ActionExecutionRequest{ActionID: "probe", CharacterID: "probe", ActorTokenID: actor.ID,
		ModeID: "use", Point: &ActionMapPoint{FloorID: actor.FloorID, ScenePoint: geom.ScenePoint{X: 70, Y: 50}}}
	s.command(ss, gm, dndActionCommand(ss, sc, "whirlwind", 1, req))
	if len(sc.Areas) != 1 || sc.Areas[0].Aura.TokenID != "" || sc.Areas[0].Center.X != 70 || sc.Areas[0].Source.CharacterID != "probe" {
		t.Fatal("point aura was not created", ss.Receipts)
	}
	a := sc.Areas[0]
	patch := &areaGeometryPatch{Center: geom.ScenePoint{X: 90, Y: 50}, RadiusMeters: a.RadiusMeters, AreaSpatial: a.AreaSpatial}
	moveCenter := Command{Type: "areaGeometrySet", SceneID: sc.ID, Client: "geometry", Seq: 1, AreaID: a.ID, AreaGeometry: patch}
	s.command(ss, alice, moveCenter)
	if sc.Areas[0].Center.X != 70 {
		t.Fatal("player moved a GM area")
	}
	s.command(ss, gm, moveCenter)
	s.command(ss, gm, moveCenter)
	if got := sc.Areas[0]; got.Center.X != 90 || got.GeometryRevision != 1 || got.Aura.Contacts["radan"].Inside ||
		got.RemainingMS != a.RemainingMS || sc.Maneuver != nil {
		t.Fatal("moving the center swept the path, repeated, or restarted the area", got, ss.Receipts)
	}
	// End the creator's turn. The victim crosses the edge at x=85.
	s.command(ss, gm, Command{Type: "initiativeUpdate", SceneID: sc.ID, Client: "initiative", Seq: 2, BattleContext: ss.combatContext(),
		InitiativeCommand: &maptools.InitiativeCommand{Operation: "next", TokenID: actor.ID, TurnID: sc.Initiative.TurnID, Round: sc.Initiative.Round}})
	if sc.Initiative.Active != target.ID {
		t.Fatal("expected victim's turn", ss.Receipts)
	}
	walk := movementCommand(sc, target, 1, 96, 50)
	walk.CombatMove.Turn, walk.BattleContext = combatMovementTurn(sc), ss.combatContext()
	s.command(ss, alice, walk)
	m := sc.Maneuver
	if m == nil || m.Wait == nil || m.Wait.Responder != "alice" || m.Wait.Event.Source.ID != "" ||
		sc.Tokens[target.ID].X != 85 || m.Paid != 1525 {
		t.Fatal("wrong contact, responder or prefix price", m, sc.Tokens[target.ID].X, ss.Receipts)
	}
	state, err := s.campaignStore().Load()
	if err != nil {
		t.Fatal(err)
	}
	saved := state.Sessions[ss.ID]
	rebuildCharacterReferences(saved)
	scene := saved.Scenes[sc.ID]
	if _, valid := scene.Maneuver.actionStillValid(saved, scene); !valid {
		t.Fatal("the manual check did not survive reload")
	}
	answer := func(seq uint64, choice string) Command {
		return Command{Type: "maneuverAnswer", SceneID: sc.ID, Client: "answer", Seq: seq, BattleContext: saved.combatContext(),
			ManeuverAnswer: &maneuverAnswer{ID: scene.Maneuver.ID, Version: scene.Maneuver.Version, Step: scene.Maneuver.step(), Choice: choice}}
	}
	bob := dndPeer(saved, scene, "bob", target.ID)
	if view := projectManeuver(saved, scene, bob, nil); view != nil {
		t.Fatal("unrelated player saw the contact", view)
	}
	s.command(saved, bob, answer(1, ""))
	if scene.Maneuver == nil || scene.Maneuver.Wait == nil {
		t.Fatal("unrelated player answered the check")
	}
	alice = dndPeer(saved, scene, "alice", target.ID)
	f.rng.values = []int{19}
	roll := answer(1, "")
	s.command(saved, alice, roll)
	s.command(saved, alice, roll)
	if scene.Maneuver == nil || !scene.Maneuver.Choice || f.rng.next != 1 {
		t.Fatal("check was not resolved once", saved.Receipts)
	}
	if view := projectManeuver(saved, scene, bob, nil); view != nil {
		t.Fatal("unrelated player saw the remainder choice", view)
	}
	s.command(saved, alice, answer(2, "continue"))
	if scene.Maneuver != nil || scene.Tokens[target.ID].X != 96 || scene.Areas[0].Aura.Contacts["radan"].Inside ||
		saved.CharacterInstances["radan"].ResourceCurrent["movement"].Integer() != 4267 {
		t.Fatal("remaining path or price changed", scene.Tokens[target.ID], saved.Receipts)
	}
	walk = movementCommand(scene, scene.Tokens[target.ID], 2, 94, 50)
	walk.CombatMove.Turn, walk.BattleContext = combatMovementTurn(scene), saved.combatContext()
	s.command(saved, alice, walk)
	if scene.Maneuver == nil || scene.Maneuver.Wait == nil || scene.Tokens[target.ID].X != 95 || f.rng.next != 1 {
		t.Fatal("a real re-entry must offer one new check", saved.Receipts)
	}
	batch := effectClockBatch{ss: saved, clockTime: time.Now()}
	if err := batch.reconcileTokenPose(scene, actor, false); err != nil || len(scene.Areas) != 1 || scene.Areas[0].Center.X != 90 {
		t.Fatal("the point aura depends on the author", err)
	}
	if _, valid := scene.Maneuver.actionStillValid(saved, scene); !valid {
		t.Fatal("author's removal invalidated a point contact")
	}
}

func TestMovingAreaCube(t *testing.T) {
	f := exitScene(t, "gelatinous_cube", "radan")
	s, ss, sc := f.server, f.session, f.sceneA
	cube := sc.Tokens["token-a"]
	cube.OwnerIDs = nil
	sc.Tokens[cube.ID] = cube
	target := placeConditionToken(f, "victim", "radan", "bob", 58, cube.Y)
	setupConditionMap(f)
	r1Resource(f, cube.CharacterInstanceID, "act", 1)
	r1Resource(f, target.CharacterInstanceID, "hp", 20)
	owner, player := dndPeer(ss, sc, "gm", cube.ID), dndPeer(ss, sc, "bob", target.ID)
	activate := &ActionExecutionRequest{ActionID: "cube_contact", CharacterID: cube.CharacterInstanceID, ActorTokenID: cube.ID, ModeID: "use"}
	s.command(ss, owner, dndActionCommand(ss, sc, "cube", 1, activate))
	s.command(ss, owner, exitMove(ss, sc, 1, 55))
	m := sc.Maneuver
	if m == nil || m.Wait == nil || m.Wait.Event.Target.ID != target.ID || sc.Tokens[cube.ID].X != 53 {
		t.Fatal("cube did not stop at the contact", ss.Receipts)
	}
	f.rng.values = []int{0}
	answer := func(peer *peer, seq uint64, choice string) {
		m := sc.Maneuver
		s.command(ss, peer, Command{Type: "maneuverAnswer", SceneID: sc.ID, Client: "cube-check", Seq: seq, BattleContext: ss.combatContext(),
			ManeuverAnswer: &maneuverAnswer{ID: m.ID, Version: m.Version, Step: m.step(), Choice: choice}})
	}
	answer(player, 1, "")
	if sc.Maneuver == nil || !sc.Maneuver.Choice || f.rng.next != 1 {
		t.Fatal("missing manual decision after the check", ss.Receipts)
	}
	answer(owner, 1, "stop")
	engulf := &ActionExecutionRequest{ActionID: "cube_engulf", CharacterID: cube.CharacterInstanceID, ActorTokenID: cube.ID, ModeID: "use",
		Target: &ActionInstanceRef{CharacterID: target.CharacterInstanceID}, TargetTokenID: target.ID}
	s.command(ss, owner, dndActionCommand(ss, sc, "cube", 2, engulf))
	if err := ss.Receipts["gm:cube"].Error; err != "" {
		t.Fatal(err)
	}
	s.command(ss, owner, exitMove(ss, sc, 2, 55))
	if movement := ss.CharacterInstances[cube.CharacterInstanceID].ResourceCurrent["movement"].Integer(); sc.Maneuver != nil || sc.Tokens[target.ID].X != 60 || movement != 3047 {
		t.Fatal("passenger did not follow the remaining segment or got a second check", movement, sc.Tokens, ss.Receipts)
	}
	gm := dndPeer(ss, sc, "gm", cube.ID)
	for i, token := range []Token{cube, target} {
		s.command(ss, gm, Command{Type: "initiativeUpdate", SceneID: sc.ID, Client: "initiative", Seq: uint64(i + 2), BattleContext: ss.combatContext(),
			InitiativeCommand: &maptools.InitiativeCommand{Operation: "next", TokenID: token.ID, TurnID: sc.Initiative.TurnID, Round: sc.Initiative.Round}})
	}
	if hp := ss.CharacterInstances[target.CharacterInstanceID].ResourceCurrent["hp"].Integer(); hp != 14 {
		t.Fatal("expected one tick of carried acid damage", hp, ss.Receipts)
	}
}

func TestMovingAreaIndependentSmoke(t *testing.T) {
	f := checkFixture(t, r1Read(t, "testdata/cs2/time.toml")+`
[character.thrower]
name = "Боец с дымовой"
actions = ["action.throw_smoke"]

[action.throw_smoke]
target = "select(point)"
area = {shape="circle", radius={formula="5", unit="m"}, duration=18, effect="effect.smoke"}
`, false)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	s, ss, sc := f.server, f.session, f.sceneA
	thrower := placeConditionToken(f, "token-a", "thrower", "alice", 20, 50)
	target := placeConditionToken(f, "victim", "goblin", "bob", 30, 50)
	setupConditionMap(f)
	sc.MapTools.Calibration.MetersPerUnit = 1
	req := &ActionExecutionRequest{ActionID: "throw_smoke", CharacterID: "thrower", ActorTokenID: thrower.ID,
		Point: &ActionMapPoint{FloorID: target.FloorID, ScenePoint: auraPoint(target)}}
	s.command(ss, dndPeer(ss, sc, "alice", thrower.ID), dndActionCommand(ss, sc, "smoke", 1, req))
	if len(sc.Areas) != 1 {
		t.Fatal(ss.Receipts)
	}
	a := sc.Areas[0]
	gm := dndPeer(ss, sc, "gm", thrower.ID)
	s.command(ss, gm, Command{Type: "delete", SceneID: sc.ID, Client: "smoke", Seq: 1, Token: Token{ID: thrower.ID}})
	if sc.Tokens[thrower.ID].ID != "" || len(sc.Areas) != 1 || sc.Areas[0].Center != a.Center || sc.Areas[0].Aura != nil {
		t.Fatal("smoke lost its position when the thrower disappeared", ss.Receipts)
	}
	reg, err := rollRegistry(ss)
	if err != nil {
		t.Fatal(err)
	}
	state, err := characterStatsForRegistry(ss.CharacterInstances[target.CharacterInstanceID], reg)
	if err != nil || state.StatValues["stat.aim"] != int64(-25) {
		t.Fatal("expected smoke penalty to survive removal", state.StatValues["stat.aim"], err)
	}
}

func TestMovingAreaThreeContacts(t *testing.T) {
	f := exitScene(t, "radan", "goblin", func(src string) string { return src + movementHazardRule })
	s, ss, sc := f.server, f.session, f.sceneA
	actor := sc.Tokens["token-a"]
	r1Resource(f, "radan", "hp", 20)
	contacts := []struct {
		id       string
		npc      string
		x        float64
		priority int64
	}{
		{"near", "goblin", 54, 0},
		{"low", "bandit", 56, 1},
		{"high", "skeleton", 56, 2},
	}
	for _, c := range contacts {
		placeConditionToken(f, c.id, c.npc, "gm", c.x, 51)
	}
	setupConditionMap(f)
	b := effectClockBatch{ss: ss, clockTime: time.Now()}
	for _, c := range contacts {
		if err := b.createManualArea(sc, &manualAreaRequest{EffectID: "control_hazard", FloorID: actor.FloorID,
			AnchorTokenID: c.id, RadiusMeters: .6096, DurationMS: -1, Color: "#e2a36e", Visible: true,
			Aura: &auraRule{Trigger: "enter", Targets: "players", Combat: "auto", Priority: c.priority}}, actor.FloorID, b.clockTime); err != nil {
			t.Fatal(err)
		}
	}
	next := actor
	next.X = 60
	var order []string
	for _, event := range ss.auraEvents(sc, &auraPath{actor, next}, "move") {
		if event.Enter {
			order = append(order, event.Source.ID)
		}
	}
	if !slices.Equal(order, []string{"near", "high", "low"}) {
		t.Fatal("contacts must be ordered by distance then priority", order)
	}
	p := dndPeer(ss, sc, "alice", actor.ID)
	command := exitMove(ss, sc, 1, next.X)
	s.command(ss, p, command)
	s.command(ss, p, command)
	if sc.Maneuver == nil || sc.Maneuver.Wait == nil || sc.Maneuver.Wait.Reaction == nil || sc.Tokens[actor.ID].X != 51 {
		t.Fatal("the reaction before exit must precede the contacts", ss.Receipts)
	}
	gm := dndPeer(ss, sc, "gm", "victim")
	decline := exitAnswer(ss, sc, 1, "decline")
	s.command(ss, gm, decline)
	s.command(ss, gm, decline)
	if hp := ss.CharacterInstances["radan"].ResourceCurrent["hp"].Integer(); hp != 17 || sc.Tokens[actor.ID].X != next.X || sc.Maneuver != nil {
		t.Fatal("the three contacts did not resolve exactly once", hp, sc.Tokens[actor.ID].X, sc.Maneuver, ss.Receipts)
	}
}

func TestBrowserMovingArea(t *testing.T) {
	chrome := os.Getenv("ATLAS_CHROME")
	if chrome == "" {
		t.Skip("set ATLAS_CHROME for real browser checks")
	}
	f := newDiceCommandFixture(t)
	f.server.mu.Lock()
	s, ss, sc := f.server, f.session, f.sceneA
	r1Install(t, f, loadWorkingDND(t, f), "djinni", "radan")
	gmToken := placeConditionToken(f, "token-a", "djinni", "gm", 350, 200)
	target := placeConditionToken(f, "victim", "radan", "alice", 530, 200)
	setupConditionMap(f)
	dndStartCombat(t, f)
	sc.MapTools.Calibration.MetersPerUnit = .08
	ss.CombatSettings.ActionRollMode = "manual"
	r1Resource(f, "djinni", "act", 1)
	f.rng.values = []int{19}
	f.server.mu.Unlock()
	gm, _, closeGM := openRulesetBrowser(t, chrome, f.host.URL, f.gm)
	defer closeGM()
	player, _, closePlayer := openRulesetBrowser(t, chrome, f.host.URL, f.alice)
	defer closePlayer()
	player.call("Emulation.setDeviceMetricsOverride", map[string]any{"width": 425, "height": 780, "deviceScaleFactor": 1, "mobile": false})
	run, capture := impactBrowserTools(t)
	run(gm, impactBrowserSetup+`
 await select('Джинн');
 await action('djinni_whirlwind','Тактика');
 await wait(()=>q('.character-action-target-prompt')?.innerText.includes('Вихрь джинна'),'pick center');
 await pick(430,200);
 await click('#characterClose');
 const buttonWithText=text=>[...document.querySelectorAll('button')].find(btn=>btn.textContent.trim()===text);
 await click('.overlay-select summary');
 await click('button[aria-label="Области"]');
 (await wait(()=>buttonWithText('Геометрия'),'aura geometry')).click();
 const move=await wait(()=>buttonWithText('Переставить без пути')?.checkVisibility()&&buttonWithText('Переставить без пути'),'center action');
 if(move.getBoundingClientRect().bottom>innerHeight)throw Error('active area is below the creation form');
 `)
	capture(gm, "moving-area-geometry")
	run(gm, `
 [...document.querySelectorAll('button')].find(btn=>btn.textContent.trim()==='Переставить без пути').click();
 await window.impactUI.pick(450,200);
 await window.impactUI.wait(()=>!document.body.innerText.includes('Укажите центр области на карте'),'geometry submitted');
 `)
	run(player, impactBrowserSetup+`
 if(q('#characterPanel').checkVisibility())await click('#characterClose');
 `)
	f.server.mu.Lock()
	if len(sc.Areas) != 1 || sc.Areas[0].Center.X != 450 {
		f.server.mu.Unlock()
		t.Fatal("point did not move through the map panel")
	}
	leader := dndPeer(ss, sc, "gm", gmToken.ID)
	s.command(ss, leader, Command{Type: "initiativeUpdate", SceneID: sc.ID, Client: "initiative", Seq: 2, BattleContext: ss.combatContext(),
		InitiativeCommand: &maptools.InitiativeCommand{Operation: "next", TokenID: gmToken.ID, TurnID: sc.Initiative.TurnID, Round: sc.Initiative.Round}})
	walk := movementCommand(sc, target, 1, 495, 200)
	walk.CombatMove.Turn, walk.BattleContext = combatMovementTurn(sc), ss.combatContext()
	s.command(ss, dndPeer(ss, sc, "alice", target.ID), walk)
	f.server.mu.Unlock()
	run(player, `
 const {q,wait,primary}=impactUI;
 await wait(primary,'manual contact roll');
 const box=q('.rollbox');
 if(q('#characterPanel').checkVisibility()||!box.innerText.includes('Сила СЛ 17')||!box.innerText.includes('Обязательная проверка'))throw Error(box.innerText);
 for(const label of ['без затрат','При провале','При успехе','Без ответа'])if(!box.innerText.includes(label))throw Error(box.innerText);
 if(box.getBoundingClientRect().right>innerWidth||box.getBoundingClientRect().bottom>innerHeight||box.scrollWidth>box.clientWidth)throw Error('roll clips');
 q('.rollbox header button').click();
 if(primary())throw Error('fold left roll visible');
 q('.rollbox header button').click();
 await wait(primary,'reopen roll');
 `)
	capture(player, "moving-area-contact")
	run(player, `
 const {q,wait,primary}=impactUI;
 primary().click();
 await wait(()=>q('.rollbox')?.innerText.includes('Пройденный участок сохранён'),'remainder');
 if(!q('.rollbox').innerText.includes('Без ответа'))throw Error(q('.rollbox').innerText);
 `)
	capture(player, "moving-area-remainder")
	run(player, `
 const {q,wait}=impactUI;
 const button=[...q('.rollbox').querySelectorAll('button')].find(btn=>btn.textContent.includes('Продолжить'));
 button.click();
 await wait(()=>!q('.rollbox')?.innerText.includes('Пройденный участок сохранён'),'complete');
 `)
	f.server.mu.Lock()
	ok := sc.Maneuver == nil && sc.Tokens[target.ID].X == 495 && f.rng.next == 1
	receipt := ss.Receipts["alice:movement"].Error
	message, _ := json.Marshal(projectAreas(ss, sc, true, target.FloorID, nil))
	f.server.mu.Unlock()
	if !ok {
		t.Fatal("movement did not finish through the existing HUD", receipt)
	}
	if strings.Contains(string(message), "djinni") || strings.Contains(string(message), "anchorTokenId") {
		t.Fatal("point preview exposes the author", string(message))
	}
	s.mu.Lock()
	back := movementCommand(sc, sc.Tokens[target.ID], 2, 530, 200)
	back.CombatMove.Turn, back.BattleContext = combatMovementTurn(sc), ss.combatContext()
	s.command(ss, dndPeer(ss, sc, "alice", target.ID), back)
	s.command(ss, leader, Command{Type: "initiativeUpdate", SceneID: sc.ID, Client: "initiative", Seq: 3, BattleContext: ss.combatContext(), InitiativeCommand: &maptools.InitiativeCommand{Operation: "next", TokenID: target.ID, TurnID: sc.Initiative.TurnID, Round: sc.Initiative.Round}})
	f.rng.values = []int{0}
	s.mu.Unlock()
	run(gm, `
 const {q,wait,pick}=impactUI;
 if(q('#characterPanel').checkVisibility())throw Error('sheet open');
 (await wait(()=>q('.combat-hud-options [data-action="whirlwind_move"]'),'turn option')).click();
 await wait(()=>q('.character-action-target-prompt').innerText.includes('Перемещение области'),'move center');
 await pick(500,200);
 `)
	run(player, `
 const {q,wait,primary}=impactUI;
 await wait(()=>primary()&&q('.rollbox').innerText.includes('Сила СЛ 17'),'stationary check');
 primary().click();
 `)
	run(gm, `
 const {q,wait}=impactUI;
 const resume=await wait(()=>[...document.querySelectorAll('.rollbox button')].find(b=>!b.disabled&&b.innerText.includes('Продолжить')),'resume area');
 if(!q('.rollbox').innerText.includes('С областью переместится Радан'))throw Error(q('.rollbox').innerText);
 resume.click();
 await wait(()=>!q('.rollbox')?.innerText.includes('Пройденный участок сохранён'),'complete area');
 `)
	s.mu.Lock()
	ok = sc.Maneuver == nil && sc.Areas[0].Center.X == 500 && sc.Tokens[target.ID].X == 576.2 && f.rng.next == 2
	s.mu.Unlock()
	if !ok {
		t.Fatal("center and passenger did not finish through the HUD")
	}
	if mock := os.Getenv("ATLAS_AREA_MOCK"); mock != "" {
		player.call("Page.navigate", map[string]any{"url": mock})
		run(player, `
 const until=async fn=>{for(let i=0;i<100;i++){const value=fn();if(value)return value;await new Promise(r=>setTimeout(r,50));}throw Error('reference charm scene');};
 const choose=(node,value)=>{node.value=value;node.dispatchEvent(new Event('change'));};
 choose(await until(()=>document.querySelector('#example option[value=charm]')?.parentElement),'charm');
 const button=text=>[...document.querySelectorAll('button')].find(btn=>btn.textContent.includes(text));
 (await until(()=>button('Применить голос'))).click();
 choose(document.querySelector('#role'),'1');
 await until(()=>button('Сопротивляться'));
 `)
		capture(player, "moving-area-reference")
	}
}

package server

import (
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	geom "planar/internal/geometry"
	"planar/internal/maptools"
)

func TestMovementLinkSegments(t *testing.T) {
	tests := []struct {
		rule     movementLinkRule
		from, to geom.ScenePoint
		want     error
	}{
		{movementLinkRule{direction: "away"}, geom.ScenePoint{X: 8}, geom.ScenePoint{X: 7}, errLinkAway},
		{movementLinkRule{direction: "away"}, geom.ScenePoint{X: 6}, geom.ScenePoint{X: 8}, nil},
		{movementLinkRule{direction: "away"}, geom.ScenePoint{X: -6, Y: 2}, geom.ScenePoint{X: 8, Y: 2}, errLinkAway},
		{movementLinkRule{direction: "toward"}, geom.ScenePoint{X: 8}, geom.ScenePoint{X: -1}, errLinkToward},
		{movementLinkRule{direction: "toward"}, geom.ScenePoint{X: 8}, geom.ScenePoint{X: 0}, nil},
		{movementLinkRule{maxMeters: 4}, geom.ScenePoint{X: 2}, geom.ScenePoint{X: 4}, nil},
		{movementLinkRule{maxMeters: 4}, geom.ScenePoint{X: 2}, geom.ScenePoint{X: 4.01}, errLinkRange},
		{movementLinkRule{maxMeters: 4}, geom.ScenePoint{X: 8}, geom.ScenePoint{X: 7}, nil},
	}
	for _, tc := range tests {
		if got := tc.rule.check(tc.from, tc.to, geom.ScenePoint{}, 1, false); !errors.Is(got, tc.want) {
			t.Errorf("%+v %v → %v: got %v, want %v", tc.rule, tc.from, tc.to, got, tc.want)
		}
	}
}

func movementLinkAction(t *testing.T, f diceCommandFixture, who, action, actor, actorToken string, target Token) *actionCommit {
	t.Helper()
	req := &ActionExecutionRequest{ActionID: action, CharacterID: actor, ActorTokenID: actorToken, ModeID: "use"}
	if action == "siren.end_song" {
		req.ModeID = ""
	}
	if target.ID != "" {
		req.Target, req.TargetTokenID = &ActionInstanceRef{CharacterID: target.CharacterInstanceID}, target.ID
	}
	change, err := r1Prepare(f, who, req, nil)
	if err != nil {
		t.Fatal(action, err)
	}
	change.apply(f.session)
	if err := change.reconcileAreas(f.session); err != nil {
		t.Fatal(action, err)
	}
	return change
}

func TestMovementLinkWorkingDND(t *testing.T) {
	f := newDiceCommandFixture(t)
	ss, scene := f.session, f.sceneA
	var reg EffectiveRegistry
	var mage, hero, singer Token
	func() {
		f.server.mu.Lock()
		defer f.server.mu.Unlock()
		reg = r1Install(t, f, loadWorkingDND(t, f), "ward_mage", "radan")
		mage = placeConditionToken(f, "token-a", "ward_mage", "gm", 16, 20)
		hero = placeConditionToken(f, "victim", "radan", "alice", 8, 20)
		singer = placeConditionToken(f, "singer", "harpy", "gm", 0, 20)
		setupConditionMap(f)
		scene.MapTools.Calibration = maptools.MapCalibration{MetersPerUnit: 1, CellSize: 1}
		ss.CombatSettings.ActionRollMode = "automatic"
		r1Resource(f, "radan", "heroic", 0)
		f.rng.values = []int{0, 0}
		movementLinkAction(t, f, "gm", "siren.sing", "harpy", singer.ID, Token{})
		movementLinkAction(t, f, "gm", "siren.listener", "harpy", singer.ID, hero)
		invalid := &ActionExecutionRequest{ActionID: "ward_dread", CharacterID: "ward_mage", ActorTokenID: mage.ID,
			ModeID: "use", Target: &ActionInstanceRef{CharacterID: "radan"}, TargetTokenID: singer.ID}
		if _, err := r1Prepare(f, "gm", invalid, nil); err == nil || f.rng.next != 1 || len(ss.CharacterInstances["radan"].TimedEffects) != 1 {
			t.Fatal("foreign target token reached the roll or the effect write", err)
		}
		movementLinkAction(t, f, "gm", "ward_dread", "ward_mage", mage.ID, hero)
		if f.rng.next != 2 || len(ss.CharacterInstances["radan"].TimedEffects) != 2 {
			t.Fatal("expected one roll and link per source")
		}
		f.server.dirty = true
		if err := f.server.saveLocked(); err != nil {
			t.Fatal(err)
		}
	}()

	reopened := testServer(t, f.root)
	reopened.mu.Lock()
	defer reopened.mu.Unlock()
	reopened.rollService = f.server.rollService
	ss = reopened.sessions[ss.ID]
	scene = ss.Scenes[scene.ID]
	f.server, f.session, f.sceneA = reopened, ss, scene
	hero = scene.Tokens[hero.ID]

	p := dndPeer(ss, scene, "alice", hero.ID)
	move := func(seq uint64, x float64) Command {
		t.Helper()
		cmd := Command{Type: "final", Client: "links", Seq: seq, SceneID: scene.ID, RealtimeMoveEpoch: scene.RealtimeMoveEpoch,
			Token: Token{ID: hero.ID, FloorID: hero.FloorID, X: x, Y: hero.Y}}
		reopened.command(ss, p, cmd)
		return cmd
	}
	if got := ss.checkMovementLinks(scene, hero, geom.ScenePoint{X: 9, Y: 20}, "", time.Now()); got != errLinkToward && got != errLinkAway {
		t.Fatal("links did not restore", got)
	}
	if err := ss.checkMovementLinks(scene, hero, geom.ScenePoint{X: 9, Y: 20}, "pull", time.Now()); err != nil {
		t.Fatal("forced movement should ignore the song and fear", err)
	}
	foreign := Command{Type: "final", Client: "links", Seq: 1, SceneID: scene.ID, RealtimeMoveEpoch: scene.RealtimeMoveEpoch,
		Token: Token{ID: hero.ID, FloorID: hero.FloorID, X: 7, Y: hero.Y}}
	reopened.command(ss, dndPeer(ss, scene, "bob", hero.ID), foreign)
	if ss.Receipts["bob:links"].Error != "Нет права перемещать этот токен" {
		t.Fatal("another player could move the recipient")
	}
	cmd := move(1, 7)
	if receipt := ss.Receipts["alice:links"]; receipt.Error != "" || scene.Tokens[hero.ID].X != 7 {
		t.Fatal("legal route", receipt, scene.Tokens[hero.ID])
	}
	reopened.command(ss, p, cmd)
	if len(ss.CharacterInstances["radan"].TimedEffects) != 2 {
		t.Fatal("replay changed links")
	}
	movementLinkAction(t, f, "gm", "siren.end_song", "harpy", singer.ID, Token{})
	move(2, 8)
	if receipt := ss.Receipts["alice:links"]; receipt.Error != errLinkAway.Error() || scene.Tokens[hero.ID].X != 7 {
		t.Fatal("the mage's independent rule did not block the route", receipt)
	}
	reopened.command(ss, dndPeer(ss, scene, "gm", mage.ID), Command{
		Type: "characterActionAdd", Client: "grant-retreat", Seq: 1, SceneID: scene.ID, CharacterID: "radan", ActionID: "whispers_retreat",
	})
	retreat := &ActionExecutionRequest{CharacterID: "radan", ActorTokenID: hero.ID, ActionID: "whispers_retreat", ModeID: "use",
		Point: &ActionMapPoint{FloorID: hero.FloorID, ScenePoint: geom.ScenePoint{X: 8, Y: 20}}}
	if _, err := r1Prepare(f, "alice", retreat, nil); !errors.Is(err, errLinkAway) {
		t.Fatal("an action walk should explain the same refusal as manual movement", err, ss.Receipts["gm:grant-retreat"])
	}
	hiddenMage := scene.Tokens[mage.ID]
	hiddenMage.X, hiddenMage.Hidden = 4, true
	scene.Tokens[mage.ID] = hiddenMage
	move(3, 8)
	if receipt := ss.Receipts["alice:links"]; receipt.Error != "" || scene.Tokens[hero.ID].X != 8 {
		t.Fatal("route did not use the current source pose", receipt)
	}
	move(4, 7)
	if receipt := ss.Receipts["alice:links"]; receipt.Error != errLinkAway.Error() {
		t.Fatal("hidden source must give the same rule explanation", receipt)
	}
	// No command or player projection may reveal the map address of the source.
	displays := characterDisplaysForViewer(ss, reg, map[string]Token{hero.ID: hero}, ss.Members["bob"], false)
	if displays["radan"].MovementLinked {
		t.Fatal("restricted state was sent to the other owner")
	}
	reopened.command(ss, dndPeer(ss, scene, "gm", mage.ID), Command{
		Type: "delete", Client: "delete-link-source", Seq: 1, SceneID: scene.ID, Token: Token{ID: mage.ID},
	})
	if receipt := ss.Receipts["gm:delete-link-source"]; receipt.Error != "" || ss.movementLinkActive("radan") {
		t.Fatal("deleting the source did not remove the remaining link", receipt)
	}
}

func TestMovementLinkDreadTurn(t *testing.T) {
	f := newDiceCommandFixture(t)
	ss, scene := f.session, f.sceneA
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	r1Install(t, f, loadWorkingDND(t, f), "ward_mage", "radan")
	mage := placeConditionToken(f, "token-a", "ward_mage", "gm", 16, 20)
	hero := placeConditionToken(f, "victim", "radan", "alice", 8, 20)
	setupConditionMap(f)
	scene.Initiative.Entries = []maptools.InitiativeEntry{{TokenID: mage.ID, Score: 20}, {TokenID: hero.ID, Score: 10}}
	ss.CombatSettings.ActionRollMode = "automatic"
	r1Resource(f, "radan", "heroic", 0)
	f.rng.values = []int{0, 19}
	now := time.Now()
	for i, operation := range []string{"start", "next", "next"} {
		if err := stage81Initiative(t, f, "gm", scene, "dread-turn", uint64(i+1), operation, "", now.Add(time.Duration(i)*time.Second)); err != "" {
			t.Fatal(err)
		}
		if ss.movementLinkActive("radan") != (i == 1) {
			t.Fatal("fear must last through the recipient's turn only", i)
		}
		if i != 1 {
			movementLinkAction(t, f, "gm", "ward_dread", "ward_mage", mage.ID, hero)
			if ss.movementLinkActive("radan") != (i == 0) || f.rng.next != i/2+1 {
				t.Fatal("failed save must apply one restriction, successful save none", i, f.rng.next)
			}
		}
	}
}

const movementLinkGuard = `
[effect.guard_link]
name = "Дистанция охраны"
application = ["action"]
target = "stat.song"
formula = "target"
movement_link = {max_distance_m=4, forced="break"}

[action.common.guard_link]
name = "Держаться рядом с объектом охраны"
target = "select(character)"
modes.use = {name="Связать", cost={}}
grant = {effect="effect.guard_link", duration=-1}
`

func TestMovementLinkGuardAndRemainder(t *testing.T) {
	f := newDiceCommandFixture(t)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	ss, scene := f.session, f.sceneA
	reg := r1Install(t, f, loadWorkingDND(t, f, func(source string) string { return source + movementLinkGuard }), "ward_mage", "radan")
	source := placeConditionToken(f, "token-a", "ward_mage", "gm", 0, 20)
	guard := placeConditionToken(f, "victim", "radan", "alice", 2, 20)
	preset := reg.Presets["ward_mage"]
	pusher, err := reg.newCharacterInstance("pusher", &preset)
	if err != nil {
		t.Fatal(err)
	}
	ss.CharacterInstances[pusher.ID] = pusher
	other := placeConditionToken(f, "other", pusher.ID, "gm", 5, 20)
	setupConditionMap(f)
	scene.MapTools.Calibration = maptools.MapCalibration{MetersPerUnit: 1, CellSize: 1}
	// Exercise the common grant engine with a second definition and no spell or save.
	movementLinkAction(t, f, "gm", "common.guard_link", "ward_mage", source.ID, guard)
	want := geom.ScenePoint{X: 4, Y: 20}
	if err := ss.checkMovementLinks(scene, guard, want, "", time.Now()); err != nil {
		t.Fatal("boundary", err)
	}
	want.X = 5
	if err := ss.checkMovementLinks(scene, guard, want, "", time.Now()); err != errLinkRange {
		t.Fatal("distance limit", err)
	}
	if err := ss.checkMovementLinks(scene, guard, want, "push", time.Now()); err != nil {
		t.Fatal("push should proceed", err)
	}
	toward := movementLinkAction(t, f, "gm", "ward_push", pusher.ID, other.ID, guard)
	if !ss.movementLinkActive(guard.CharacterInstanceID) || math.Abs(scene.Tokens[guard.ID].X) >= guard.X {
		t.Fatal("forced movement toward the source must preserve the distance link")
	}
	toward.rollback(ss)
	other.X = 10
	scene.Tokens[other.ID] = other
	scene.rebuildRuntime()
	move := movementLinkAction(t, f, "gm", "ward_push", "ward_mage", source.ID, guard)
	if ss.movementLinkActive(guard.CharacterInstanceID) || scene.Tokens[guard.ID].X <= 4 {
		t.Fatal("confirmed push did not break the distance link")
	}
	move.rollback(ss)
	if !ss.movementLinkActive(guard.CharacterInstanceID) {
		t.Fatal("rolling back the push did not restore its link")
	}
	// After a pause, the source can move and make the previously legal
	// remainder illegal. No additional fraction or cost may be confirmed.
	origin := guard
	origin.X = 1
	next := guard
	next.X = 4
	batch := effectClockBatch{ss: ss, clockTime: time.Now()}
	batch.maneuver = &combatManeuver{Path: auraPath{origin, next}, Fraction: 1.0 / 3, Paid: 1000, RawCost: "1000"}
	source.X = -1
	scene.Tokens[source.ID] = source
	ended, err := batch.advanceManeuver(scene, guard, []auraEvent{}, []preparedEvent{})
	if err != nil || math.Abs(ended.X-2) > 1e-9 || !batch.maneuver.Stopped || batch.maneuver.Paid != 1000 {
		t.Fatal("a stale remainder proceeded", ended, err, batch.maneuver)
	}
	otherFloor := source
	otherFloor.FloorID = "another_floor"
	if err := batch.reconcileMovementLinks(scene, source, otherFloor, ""); err != nil {
		t.Fatal(err)
	}
	if ss.movementLinkActive(guard.CharacterInstanceID) {
		t.Fatal("a floor change did not release the guard")
	}
}

func TestMovementLinkRemovalKeepsCurrent(t *testing.T) {
	f := newDiceCommandFixture(t)
	s, ss, scene := f.server, f.session, f.sceneA
	s.mu.Lock()
	defer s.mu.Unlock()
	rs, err := ParseRulesetTOML([]byte(r1Read(t, "testdata/diagnostics/movement.toml") + `
actions = ["action.guard"]
[preset.partner]
name = "Partner"
[effect.guard]
application = ["action"]
target = "stat.speed"
formula = "target - 10"
movement_link = {max_distance_m=4, forced="break"}
[action.guard]
target = "select(character)"
grant = {effect="effect.guard", duration=-1}
`))
	if err != nil {
		t.Fatal(err)
	}
	reg := r1Install(t, f, rs, "runner", "partner")
	source := placeConditionToken(f, "token-a", "runner", "alice", 10, 10)
	guard := placeConditionToken(f, "victim", "partner", "bob", 10, 13)
	setupConditionMap(f)
	if got := followAction(f, "alice", "guard", "guard", "", source, guard); got.Error != "" {
		t.Fatal(got.Error)
	}
	// A full resource may have no explicit current in a saved character.
	delete(ss.CharacterInstances["partner"].ResourceCurrent, "movement")
	before, _, err := movementBudget(ss.CharacterInstances["partner"], reg, "movement")
	if err != nil || before != 6096 {
		t.Fatal("initial allowance", before, err)
	}
	s.command(ss, dndPeer(ss, scene, "gm", source.ID), Command{
		Type: "delete", Client: "remove-guard", Seq: 1, SceneID: scene.ID, Token: Token{ID: source.ID},
	})
	left, maximum, err := movementBudget(ss.CharacterInstances["partner"], reg, "movement")
	if err != nil || maximum != 9144 || left != before || ss.movementLinkActive("partner") {
		t.Fatal("link removal changed unspent movement", before, left, maximum, err, ss.Receipts["gm:remove-guard"].Error)
	}
}

func TestBrowserMovementLinkSave(t *testing.T) {
	chrome := os.Getenv("ATLAS_CHROME")
	if chrome == "" {
		t.Skip("set ATLAS_CHROME for real browser checks")
	}
	f := newDiceCommandFixture(t)
	f.server.mu.Lock()
	r1Install(t, f, loadWorkingDND(t, f), "ward_mage", "radan")
	for _, token := range []Token{
		placeConditionToken(f, "token-a", "ward_mage", "gm", 350, 200),
		placeConditionToken(f, "victim", "radan", "alice", 420, 200),
	} {
		token.Size = 30
		f.sceneA.Tokens[token.ID] = token
	}
	setupConditionMap(f)
	f.sceneA.MapTools.Calibration.MetersPerUnit = .03
	f.session.CombatSettings.ActionRollMode = "manual"
	r1Resource(f, "radan", "heroic", 0)
	f.rng.values = []int{0}
	f.server.mu.Unlock()
	run, capture := impactBrowserTools(t)
	gm, _, closeGM := openRulesetBrowser(t, chrome, f.host.URL, f.gm)
	defer closeGM()
	player, _, closePlayer := openRulesetBrowser(t, chrome, f.host.URL, f.alice)
	defer closePlayer()
	player.call("Emulation.setDeviceMetricsOverride", map[string]any{"width": 900, "height": 700, "deviceScaleFactor": 1, "mobile": false})
	run(player, impactBrowserSetup)
	run(gm, impactBrowserSetup+`
  await select('Маг рубежа');
  await action('ward_dread','Тактика');
  window.dispatchEvent(new Event('pagehide'));
  await wait(()=>q('.character-action-target-prompt').innerText.includes('Выберите доступную цель'),'choose');
  await pick(420,200);
  await wait(()=>q('.character-action-target-prompt').hidden,'target confirmed');
  await click('#characterClose');
  await wait(()=>q('.rollbox')?.innerText.includes('Бросок цели'),'waiting for target');
 `)
	run(player, `
  const {q,wait,primary}=window.impactUI;
  await wait(primary,'target roll');
  const box=q('.rollbox');
  for(const label of ['Маг рубежа','Радан','Мудрость','12','без затрат','приближаться','Автоматический бросок']){
   if(!box.innerText.includes(label))throw Error(box.innerText);
  }
  if(q('#characterPanel').checkVisibility()||box.scrollWidth>box.clientWidth||box.getBoundingClientRect().bottom>innerHeight)throw Error('save overflow');
 `)
	capture(player, "player-dread-save")
	run(player, `
  const {q,click,wait,primary}=window.impactUI;
  primary().click();
  await wait(()=>!primary(),'save answered');
  await click('#diceJournalToggle');
  await wait(()=>q('#diceJournal')?.textContent.includes('под действием страха'),'failed save');
 `)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	if !f.session.movementLinkActive("radan") || f.rng.next != 1 {
		t.Fatal("target save did not create exactly one link")
	}
}

func TestBrowserMovementLink(t *testing.T) {
	chrome := os.Getenv("ATLAS_CHROME")
	if chrome == "" {
		t.Skip("set ATLAS_CHROME for real browser checks")
	}
	f := newDiceCommandFixture(t)
	ss, scene := f.session, f.sceneA
	var hero Token
	var reg EffectiveRegistry
	func() {
		f.server.mu.Lock()
		defer f.server.mu.Unlock()
		reg = r1Install(t, f, loadWorkingDND(t, f), "radan", "ward_mage")
		hero = placeConditionToken(f, "token-a", "radan", "alice", 300, 300)
		mage := placeConditionToken(f, "victim", "ward_mage", "gm", 400, 300)
		hero.Size, mage.Size = 40, 40
		scene.Tokens[hero.ID], scene.Tokens[mage.ID] = hero, mage
		setupConditionMap(f)
		scene.MapTools.Calibration = maptools.MapCalibration{MetersPerUnit: .05, CellSize: 20}
		ss.CombatSettings.ActionRollMode = "automatic"
		r1Resource(f, "radan", "heroic", 0)
		f.rng.values = []int{0}
		movementLinkAction(t, f, "gm", "ward_dread", "ward_mage", mage.ID, hero)
		mage.Hidden = true
		scene.Tokens[mage.ID] = mage
		scene.rebuildRuntime()
		dndStartCombat(t, f)
		scene.MapTools.Calibration = maptools.MapCalibration{MetersPerUnit: .05, CellSize: 20}
	}()

	player, _, closePlayer := openRulesetBrowser(t, chrome, f.host.URL, f.alice)
	defer closePlayer()
	leader, _, closeLeader := openRulesetBrowser(t, chrome, f.host.URL, f.gm)
	defer closeLeader()
	run := func(page *profileCDP, js string) {
		t.Helper()
		got := page.eval(`(async()=>{
 const q=s=>document.querySelector(s);
 const wait=async(fn,label)=>{
   for(let i=0;i<130;i++){const value=fn();if(value)return value;await new Promise(r=>setTimeout(r,40));}
   throw Error(label+' '+document.body.innerText.slice(0,320));
 };
 ` + js + `;return true})().catch(err=>err.message)`)
		if string(got) != "true" || len(page.Errors) > 0 {
			t.Fatalf("browser: %s %v", got, page.Errors)
		}
	}
	ready := `
 (await wait(()=>q('#resumeList button'),'account')).click();
 (await wait(()=>q('.scene-card .primary'),'scene')).click();
 await wait(()=>!q('#workspace').hidden&&q('.combat-hud-mode')?.textContent.includes('Бой'),'battle');
 (await wait(()=>q('.combat-hud-find'),'find token')).click();
 await new Promise(r=>setTimeout(r,400));
 if(q('#characterPanel').checkVisibility())q('#characterClose').click();
 await wait(()=>!q('#characterPanel').checkVisibility(),'close sheet');
 q('.admin-movement[aria-pressed=true]:not([hidden])')?.click();`
	run(player, ready)
	leader.call("Emulation.setDeviceMetricsOverride", map[string]any{"width": 500, "height": 780, "deviceScaleFactor": 1, "mobile": false})
	run(leader, ready)
	capture := func(page *profileCDP, file string) {
		t.Helper()
		dir := os.Getenv("ATLAS_LINK_SCREENSHOTS")
		if dir == "" {
			return
		}
		var shot struct{ Data string }
		if err := json.Unmarshal(page.call("Page.captureScreenshot", map[string]any{"format": "png"}), &shot); err != nil {
			t.Fatal(err)
		}
		if err := writeScreenshot(filepath.Join(dir, file+".png"), shot.Data); err != nil {
			t.Fatal(err)
		}
	}
	tryRoute := func(page *profileCDP, name string, confirm bool) {
		t.Helper()
		key := func(code, value string, duration time.Duration) {
			params := map[string]any{"type": "rawKeyDown", "code": code, "key": value}
			page.call("Input.dispatchKeyEvent", params)
			time.Sleep(duration)
			params["type"] = "keyUp"
			page.call("Input.dispatchKeyEvent", params)
		}
		page.eval(`document.querySelector('#board').focus()`)
		key("KeyD", "d", 300*time.Millisecond)
		time.Sleep(350 * time.Millisecond)
		capture(page, name+"-route")
		run(page, `
 const guide=await wait(()=>[...document.querySelectorAll('.combat-movement-guide:not([hidden])')].find(x=>x.textContent.includes('запрещает приближаться')),'link reason');
 if(q('#characterPanel').checkVisibility()||guide.textContent.includes('Маг рубежа')||q('.rollbox .choices button'))throw Error(guide.textContent);
 `)
		capture(page, name+"-blocked")
		f.server.mu.Lock()
		remaining, maximum, stateErr := movementBudget(ss.CharacterInstances["radan"], reg, "movement")
		position := scene.Tokens[hero.ID]
		f.server.mu.Unlock()
		if stateErr != nil || remaining != maximum || position.X != hero.X {
			t.Fatal("a rejected browser preview changed the token or its movement budget", position, remaining, maximum, stateErr)
		}
		if confirm {
			key("KeyA", "a", 750*time.Millisecond)
			time.Sleep(450 * time.Millisecond)
			run(page, `await wait(()=>{const guide=q('.combat-movement-guide:not([hidden])');return guide&&![...guide.querySelectorAll('.crossing-card:not([hidden])')].some(card=>card.textContent.includes('Перемещение'))},'allowed route');`)
			capture(page, name+"-allowed")
			key("Enter", "Enter", 0)
		} else {
			key("Escape", "Escape", 0)
		}
	}
	tryRoute(leader, "gm", false)
	tryRoute(player, "player", true)
	for range 50 {
		f.server.mu.Lock()
		position := scene.Tokens[hero.ID]
		remaining, maximum, err := movementBudget(ss.CharacterInstances["radan"], reg, "movement")
		f.server.mu.Unlock()
		if position.X < hero.X {
			cost, _ := movementCost(scene.MapTools.Calibration, auraPoint(hero), auraPoint(position))
			if err != nil || maximum-remaining != cost {
				t.Fatal("confirmed browser movement did not have its normal cost", remaining, maximum, cost, err)
			}
			return
		}
		time.Sleep(40 * time.Millisecond)
	}
	t.Fatal("allowed browser movement was not confirmed")
}

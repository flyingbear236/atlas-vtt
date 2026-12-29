package server

import (
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"planar/internal/board"
	geom "planar/internal/geometry"
	"planar/internal/maptools"
	"planar/internal/testutil"
)

func followAction(f diceCommandFixture, who, stream, action, mode string, actor, target Token) Receipt {
	req := &ActionExecutionRequest{ActorTokenID: actor.ID, CharacterID: actor.CharacterInstanceID, ActionID: action, ModeID: mode}
	if target.ID != "" {
		req.TargetTokenID = target.ID
		req.Target = &ActionInstanceRef{CharacterID: target.CharacterInstanceID}
	}
	f.server.command(f.session, dndPeer(f.session, f.sceneA, who, actor.ID), dndActionCommand(f.session, f.sceneA, stream, 1, req))
	return f.session.Receipts[who+":"+stream]
}

func followMove(scene *Scene, token Token, seq uint64, x, y float64) Command {
	return Command{Type: "final", Client: "follow", Seq: seq, SceneID: scene.ID, RealtimeMoveEpoch: scene.RealtimeMoveEpoch,
		Token: Token{ID: token.ID, FloorID: token.FloorID, X: x, Y: y}}
}

func TestFollowingLinkTableAndReload(t *testing.T) {
	f := newDiceCommandFixture(t)
	ss, scene := f.session, f.sceneA
	var holder, victim, rescuer, other, otherVictim Token
	func() {
		f.server.mu.Lock()
		defer f.server.mu.Unlock()
		reg := r1Install(t, f, loadWorkingDND(t, f), "tyrannosaurus", "radan")
		preset := reg.Presets["tyrannosaurus"]
		second, err := reg.newCharacterInstance("second_holder", &preset)
		if err != nil {
			t.Fatal(err)
		}
		ss.CharacterInstances[second.ID] = second
		holder = placeConditionToken(f, "token-a", "tyrannosaurus", "gm", 20, 20)
		victim = placeConditionToken(f, "victim", "radan", "alice", 23, 20)
		rescuer = placeConditionToken(f, "rescuer", "mira", "bob", 24, 22)
		other = placeConditionToken(f, "holder-two", second.ID, "gm", 29, 20)
		otherVictim = placeConditionToken(f, "victim-two", "iska", "bob", 33, 20)
		setupConditionMap(f)
		if got := followAction(f, "gm", "hold-one", "grasp_confirmed", "use", holder, victim); got.Error != "" {
			t.Fatal(got.Error)
		}
		if got := followAction(f, "gm", "hold-contested", "grasp_confirmed", "use", other, victim); !strings.Contains(got.Error, errLinkOccupied.Error()) {
			t.Fatal("a passenger with a confirmed holder cannot acquire a second positional parent", got.Error)
		}
		if got := followAction(f, "gm", "hold-two", "grasp_confirmed", "use", other, otherVictim); got.Error != "" {
			t.Fatal(got.Error)
		}
		if got := followAction(f, "gm", "hold-full", "grasp_confirmed", "use", holder, rescuer); !strings.Contains(got.Error, errLinkCapacity.Error()) {
			t.Fatal("capacity", got.Error)
		}
		f.server.dirty = true
		if err := f.server.saveLocked(); err != nil {
			t.Fatal(err)
		}
	}()
	s := testServer(t, f.root)
	s.mu.Lock()
	defer s.mu.Unlock()
	ss = s.sessions[ss.ID]
	scene = ss.Scenes[scene.ID]
	f.server, f.session, f.sceneA = s, ss, scene
	owner := dndPeer(ss, scene, "alice", victim.ID)
	leader := dndPeer(ss, scene, "gm", holder.ID)
	s.command(ss, owner, followMove(scene, victim, 1, 25, 20))
	if ss.Receipts["alice:follow"].Error != errLinkPassenger.Error() {
		t.Fatal("independent movement", ss.Receipts["alice:follow"].Error)
	}
	move := followMove(scene, holder, 1, 20, 24)
	s.command(ss, leader, move)
	s.command(ss, leader, move)
	if scene.Tokens[victim.ID].Y != 24 || scene.Tokens[otherVictim.ID].Y != 20 {
		t.Fatal("carrier or replay displaced the wrong passenger")
	}
	if got := followAction(f, "bob", "wrong-escape", "common.escape_hold", "", victim, Token{}); got.Error == "" {
		t.Fatal("foreign owner took the self-release")
	}
	if got := followAction(f, "bob", "help", "common.help_hold", "use", rescuer, victim); got.Error != "" {
		t.Fatal(got.Error)
	}
	if ss.movementLinkActive(victim.CharacterInstanceID) || !ss.movementLinkActive(otherVictim.CharacterInstanceID) {
		t.Fatal("rescue changed an independent link")
	}
	s.command(ss, owner, followMove(scene, victim, 2, 25, 24))
	if ss.Receipts["alice:follow"].Error != "" || scene.Tokens[victim.ID].X != 25 {
		t.Fatal("ordinary movement after release", ss.Receipts["alice:follow"].Error)
	}
	if got := followAction(f, "bob", "self-escape", "common.escape_hold", "", otherVictim, Token{}); got.Error != "" {
		t.Fatal(got.Error)
	}
	if got := followAction(f, "gm", "chain-one", "grasp_confirmed", "use", holder, other); got.Error != "" {
		t.Fatal(got.Error)
	}
	if got := followAction(f, "gm", "chain-cycle", "grasp_confirmed", "use", other, holder); !strings.Contains(got.Error, errLinkCycle.Error()) {
		t.Fatal("cycle", got.Error)
	}
}

func TestFollowingLinkWorm(t *testing.T) {
	f := newDiceCommandFixture(t)
	s, ss, scene := f.server, f.session, f.sceneA
	s.mu.Lock()
	defer s.mu.Unlock()
	reg := r1Install(t, f, loadWorkingDND(t, f), "purple_worm", "radan")
	worm := placeConditionToken(f, "token-a", "purple_worm", "gm", 50, 50)
	a := placeConditionToken(f, "victim", "radan", "alice", 53, 50)
	b := placeConditionToken(f, "other", "iska", "bob", 53, 53)
	outside := placeConditionToken(f, "outside", "mira", "gm", 49, 56)
	setupConditionMap(f)
	now := time.Now()
	scene.Initiative.Entries = []maptools.InitiativeEntry{{TokenID: worm.ID, Score: 30}, {TokenID: a.ID, Score: 20}, {TokenID: b.ID, Score: 10}, {TokenID: outside.ID, Score: 5}}
	if err := stage81Initiative(t, f, "gm", scene, "worm-initiative", 1, "start", "", now); err != "" {
		t.Fatal(err)
	}
	for _, victim := range []Token{a, b} {
		r1Resource(f, victim.CharacterInstanceID, "hp", 10)
		if got := followAction(f, "gm", "swallow-"+victim.ID, "swallow_confirmed", "use", worm, victim); got.Error != "" {
			t.Fatal(got.Error)
		}
	}
	alias := placeConditionToken(f, "radan-copy", "radan", "alice", 48, 48)
	scene.rebuildRuntime()
	rebuildCharacterReferences(ss)
	if got := followAction(f, "gm", "release-alias", "release_swallowed", "use", worm, alias); got.Error == "" || !ss.movementLinkActive(a.CharacterInstanceID) {
		t.Fatal("unlinked copy released a different token", got.Error)
	}
	// A third visible candidate is in range. The full carrier must refuse it.
	if got := followAction(f, "gm", "over-capacity", "swallow_confirmed", "use", worm, outside); !strings.Contains(got.Error, errLinkCapacity.Error()) {
		t.Fatal("capacity", got.Error)
	}
	gm := dndPeer(ss, scene, "gm", worm.ID)
	s.sendActionTargets(ss, gm, Command{SceneID: scene.ID, Action: &ActionExecutionRequest{
		CharacterID: worm.CharacterInstanceID, ActorTokenID: worm.ID, ActionID: "swallow_confirmed", ModeID: "use"}})
	if msg := (<-gm.out).(map[string]any); msg["error"] != errLinkCapacity.Error() {
		t.Fatal("picker did not explain full capacity", msg)
	}
	attack := ActionExecutionRequest{ActorTokenID: b.ID, CharacterID: b.CharacterInstanceID, ActionID: "weapon_shoot", ModeID: "use", SourceID: "bow_one",
		TargetTokenID: outside.ID, Target: &ActionInstanceRef{CharacterID: outside.CharacterInstanceID}}
	// Test the shared admission predicate through an unrelated equipped weapon.
	if _, err := r1Prepare(f, "bob", &attack, nil); err == nil || !strings.Contains(err.Error(), errActionTargetRejected.Error()) {
		t.Fatal("passenger can target outside", err)
	}
	if !ss.Ruleset.actionPlans["weapon_shoot"].needsAdmissionList(ss.CharacterInstances["iska"]) {
		t.Fatal("a passenger needs the restricted picker")
	}
	shot := attack
	shot.Target, shot.TargetTokenID = nil, ""
	player := dndPeer(ss, scene, "bob", b.ID)
	s.sendActionTargets(ss, player, Command{SceneID: scene.ID, Action: &shot})
	offer := (<-player.out).(map[string]any)
	blocked, _ := offer["effectBlocked"].([]string)
	allowed, _ := offer["targets"].([]actionTargetOption)
	if len(allowed) != 1 || allowed[0].TokenID != worm.ID || !slices.Contains(blocked, outside.ID) || !slices.Contains(blocked, a.ID) || slices.Contains(blocked, worm.ID) {
		t.Fatal("an own-effect refusal must not distinguish the other passenger", offer)
	}
	inward := ActionExecutionRequest{ActorTokenID: outside.ID, CharacterID: "mira", ActionID: "bolt", ModeID: "use",
		TargetTokenID: a.ID, Target: &ActionInstanceRef{CharacterID: a.CharacterInstanceID}}
	if _, err := r1Prepare(f, "gm", &inward, nil); err == nil || !strings.Contains(err.Error(), errActionTargetRejected.Error()) || f.rng.next != 0 {
		t.Fatal("ordinary picker bypassed inward restriction", err, f.rng.next)
	}
	move := exitMove(ss, scene, 1, 55)
	left, _, err := movementBudget(ss.CharacterInstances[worm.CharacterInstanceID], reg, "movement")
	if err != nil {
		t.Fatal(err)
	}
	s.command(ss, gm, move)
	s.command(ss, gm, move)
	after, _, err := movementBudget(ss.CharacterInstances[worm.CharacterInstanceID], reg, "movement")
	if err != nil || after >= left || scene.Tokens[a.ID].X != 58 || scene.Tokens[b.ID].X != 58 {
		t.Fatal("paid movement with two passengers", err, left, after, scene.Tokens[a.ID].X, scene.Tokens[b.ID].X)
	}
	hp := func(t Token) int64 {
		return ss.CharacterInstances[t.CharacterInstanceID].ResourceCurrent["hp"].Integer()
	}
	for i := uint64(2); i <= 5; i++ {
		if err := stage81Initiative(t, f, "gm", scene, "worm-initiative", i, "next", "", now.Add(time.Second)); err != "" {
			t.Fatal(err)
		}
	}
	if hp(a) != 4 || hp(b) != 4 {
		t.Fatal("acid must tick once per actual holder boundary", hp(a), hp(b))
	}
	if got := followAction(f, "gm", "release-a", "release_swallowed", "use", scene.Tokens[worm.ID], scene.Tokens[a.ID]); got.Error != "" {
		t.Fatal(got.Error)
	}
	for i := uint64(6); i <= 9; i++ {
		if err := stage81Initiative(t, f, "gm", scene, "worm-initiative", i, "next", "", now.Add(2*time.Second)); err != "" {
			t.Fatal(err)
		}
	}
	if hp(a) != 4 || hp(b) != 0 {
		t.Fatal("next tick reached the released passenger, or the remaining connection stopped", hp(a), hp(b))
	}
	batch := effectClockBatch{ss: ss, clockTime: now.Add(2 * time.Second)}
	if err := batch.reconcileMovementLinks(scene, scene.Tokens[worm.ID], Token{}, ""); err != nil {
		t.Fatal(err)
	}
	if ss.movementLinkActive(b.CharacterInstanceID) || len(ss.followersBySource) != 0 {
		t.Fatal("holder departure kept the periodic link")
	}
	batch.rollback()
	if !ss.hasFollowers(worm.CharacterInstanceID, scene.ID, worm.ID) || !ss.movementLinkActive(b.CharacterInstanceID) {
		t.Fatal("rollback lost the follower index")
	}
}

func TestFollowingLinkWithoutDND(t *testing.T) {
	const followRules = `
actions = ["action.attach"]

[stat.supplies]
resource = true
default = 3

[preset.partner]
name = "Partner"

[preset.bystander]
name = "Bystander"

[effect.following]
name = "Перенос раненого"
application = ["action"]
target = "stat.speed"
formula = "target"
movement_link = {follow=true, capacity=1}

[action.attach]
name = "Начать перенос"
target = "select(character)"
cost = {supplies=1}
grant = {effect="effect.following", duration=-1}
`
	for _, variant := range []struct {
		name string
		edit func(string) string
	}{
		{"patient", func(src string) string { return src }},
		{"parasite", func(src string) string {
			src = strings.Replace(src, "Перенос раненого", "Паразит на носителе", 1)
			src = strings.Replace(src, "Начать перенос", "Прикрепить паразита", 1)
			return strings.Replace(src, "capacity=1", "capacity=2", 1)
		}},
	} {
		t.Run(variant.name, func(t *testing.T) {
			f := newDiceCommandFixture(t)
			s, ss, scene := f.server, f.session, f.sceneA
			s.mu.Lock()
			defer s.mu.Unlock()
			rs, err := ParseRulesetTOML([]byte(r1Read(t, "testdata/diagnostics/movement.toml") + variant.edit(followRules)))
			if err != nil {
				t.Fatal(err)
			}
			r1Install(t, f, rs, "runner", "partner")
			holder := placeConditionToken(f, "token-a", "runner", "alice", 10, 10)
			passenger := placeConditionToken(f, "victim", "partner", "bob", 10, 13)
			other := placeConditionToken(f, "second", "bystander", "gm", 6, 6)
			setupConditionMap(f)
			scene.ObstacleSettings.SpatialActions = false
			sheet, err := characterSnapshotForMember(ss, ss.Members["alice"], "runner", 1)
			if err != nil || sheet.Actions["attach"].V04.Values()["spatial"] != true ||
				!findActionPreview(t, sheet.ActionPreviews, "attach").TargetAdmission {
				t.Fatal("link without range must still select an exact token", err)
			}
			owner := dndPeer(ss, scene, "alice", holder.ID)
			s.sendActionTargets(ss, owner, Command{SceneID: scene.ID, Action: &ActionExecutionRequest{
				ActorTokenID: holder.ID, CharacterID: holder.CharacterInstanceID, ActionID: "attach"}})
			msg := (<-owner.out).(map[string]any)
			options, _ := msg["targets"].([]actionTargetOption)
			if msg["spatial"] != true || len(options) != 2 || options[0].TokenID == "" || options[1].TokenID == "" {
				t.Fatal("missing map candidates or self included", msg)
			}
			if got := followAction(f, "alice", "attach", "attach", "", holder, passenger); got.Error != "" {
				t.Fatal(got.Error)
			}
			if variant.name == "patient" {
				if got := followAction(f, "alice", "full", "attach", "", holder, other); !strings.Contains(got.Error, errLinkCapacity.Error()) {
					t.Fatal(got.Error)
				}
			}
			if ss.CharacterInstances["runner"].ResourceCurrent["supplies"].Integer() != 2 || f.rng.next != 0 {
				t.Fatal("capacity refusal or plain following changed action cost")
			}
			// A walkway has room for the holder's centre but not for its offset passenger.
			narrow, mode := movementTestScene(t, board.WalkableModeRestricted,
				testutil.RectangleInput(0, 0, 12, 20), testutil.RectangleInput(12, 7, 40, 11))
			floor := scene.Floors[holder.FloorID]
			floor.WalkableMode = narrow.Floors[mode].WalkableMode
			floor.WalkableComponents = narrow.Floors[mode].WalkableComponents
			floor.GeometryRevision++
			scene.Floors[holder.FloorID] = floor
			player := dndPeer(ss, scene, "alice", holder.ID)
			s.command(ss, player, followMove(scene, holder, 1, 16, 10))
			if ss.Receipts["alice:follow"].Error != errLinkRoute.Error() || scene.Tokens[holder.ID].X != 10 || scene.Tokens[passenger.ID].X != 10 {
				t.Fatal("narrow passage changed poses", ss.Receipts["alice:follow"].Error)
			}
			s.command(ss, player, followMove(scene, holder, 2, 11, 10))
			if scene.Tokens[holder.ID].X != 11 || scene.Tokens[passenger.ID].X != 11 || len(ss.ActionHistory) != 1 {
				t.Fatal("normal move did not translate the passenger exactly once")
			}
			s.command(ss, dndPeer(ss, scene, "gm", holder.ID), Command{
				Type: "delete", Client: "remove-carrier", Seq: 1, SceneID: scene.ID, Token: Token{ID: holder.ID},
			})
			if ss.movementLinkActive(passenger.CharacterInstanceID) || scene.Tokens[passenger.ID].X != 11 {
				t.Fatal("removing holder failed to free the passenger at the last legal pose")
			}
		})
	}
}

func TestFollowingLinkSharedAreaEntry(t *testing.T) {
	f := newDiceCommandFixture(t)
	s, ss, scene := f.server, f.session, f.sceneA
	s.mu.Lock()
	defer s.mu.Unlock()
	r1Install(t, f, loadWorkingDND(t, f, func(src string) string { return src + movementHazardRule }), "purple_worm", "radan")
	holder := placeConditionToken(f, "token-a", "purple_worm", "gm", 50, 50)
	a := placeConditionToken(f, "victim", "radan", "alice", 50, 52)
	b := placeConditionToken(f, "passenger", "iska", "bob", 50, 48)
	setupConditionMap(f)
	for _, passenger := range []Token{a, b} {
		if got := followAction(f, "gm", "carry-"+passenger.ID, "swallow_confirmed", "use", holder, passenger); got.Error != "" {
			t.Fatal(got.Error)
		}
		r1Resource(f, passenger.CharacterInstanceID, "hp", 10)
	}
	batch := effectClockBatch{ss: ss, clockTime: time.Now()}
	if err := batch.createManualArea(scene, &manualAreaRequest{
		EffectID: "control_hazard", FloorID: holder.FloorID, Center: geom.ScenePoint{X: 56, Y: 50},
		RadiusMeters: 1, Color: "#e2a36e", Visible: true, DurationMS: -1, TickAt: "immediate",
	}, holder.FloorID, batch.clockTime); err != nil {
		t.Fatal(err)
	}
	gm := dndPeer(ss, scene, "gm", holder.ID)
	paths, err := ss.followerPaths(scene, holder, geom.ScenePoint{X: 56, Y: 50}, tokenMovementLimits{}, time.Now(), false)
	if err != nil {
		t.Fatal(err)
	}
	trial := effectClockBatch{ss: ss, clockTime: time.Now()}
	if err := trial.stageFollowers(scene, paths, false); err != nil {
		t.Fatal(err)
	}
	trial.rollback()
	for _, passenger := range []Token{a, b} {
		c := ss.CharacterInstances[passenger.CharacterInstanceID]
		if scene.Tokens[passenger.ID].X != passenger.X || c.ResourceCurrent["hp"].Integer() != 10 || len(c.TimedEffects) != 1 {
			t.Fatal("rollback left a partial group entry", passenger.ID)
		}
	}
	for i, x := range []float64{56, 57} {
		cmd := followMove(scene, holder, uint64(i+1), x, 50)
		s.command(ss, gm, cmd)
		s.command(ss, gm, cmd)
		for _, passenger := range []Token{a, b} {
			c := ss.CharacterInstances[passenger.CharacterInstanceID]
			if scene.Tokens[passenger.ID].X != x || len(c.TimedEffects) != 2 || c.ResourceCurrent["hp"].Integer() != 9 {
				t.Fatalf("shared entry at %g, %s: hp %d effects %d, %s", x, c.ID, c.ResourceCurrent["hp"].Integer(), len(c.TimedEffects), ss.Receipts["gm:follow"].Error)
			}
		}
	}
}

func TestFollowingLinkStoppedAtReaction(t *testing.T) {
	f := exitScene(t, "radan", "goblin", func(src string) string {
		return strings.Replace(src, `"action.heroes", "action.wind"]`, `"action.heroes", "action.wind", "action.grasp_confirmed"]`, 1)
	})
	s, ss, scene := f.server, f.session, f.sceneA
	holder := scene.Tokens["token-a"]
	passenger := placeConditionToken(f, "passenger", "iska", "bob", 50, 53)
	scene.rebuildRuntime()
	rebuildCharacterReferences(ss)
	if got := followAction(f, "alice", "hold", "grasp_confirmed", "use", holder, passenger); got.Error != "" {
		t.Fatal(got.Error)
	}
	player := dndPeer(ss, scene, "alice", holder.ID)
	gm := dndPeer(ss, scene, "gm", "victim")
	move := exitMove(ss, scene, 1, 55)
	s.command(ss, player, move)
	m := scene.Maneuver
	if m == nil || m.Wait == nil || m.Wait.Reaction == nil || scene.Tokens[holder.ID].X != 51 ||
		scene.Tokens[passenger.ID].X != 51 || m.Paid != 305 {
		t.Fatal("only confirmed prefix should move both participants", m, scene.Tokens[passenger.ID].X, ss.Receipts["alice:movement"].Error)
	}
	// A token now occupies the passenger landing point of the unpaid suffix.
	placeConditionToken(f, "blocker", "mira", "gm", 55, 53)
	scene.rebuildRuntime()
	cmd := exitAnswer(ss, scene, 1, "decline")
	s.command(ss, gm, cmd)
	s.command(ss, gm, cmd)
	reg, err := rollRegistry(ss)
	if err != nil {
		t.Fatal(err)
	}
	remaining, max, err := movementBudget(ss.CharacterInstances[holder.CharacterInstanceID], reg, "movement")
	if err != nil || max-remaining != m.Paid || scene.Maneuver != nil || scene.Tokens[holder.ID].X != 51 ||
		scene.Tokens[passenger.ID].X != 51 || f.rng.next != 0 {
		t.Fatal("stale suffix spent or moved again", err, max-remaining, m.Paid)
	}
}

func TestBrowserFollowingLink(t *testing.T) {
	chrome := os.Getenv("ATLAS_CHROME")
	if chrome == "" {
		t.Skip("set ATLAS_CHROME for real browser checks")
	}
	f := newDiceCommandFixture(t)
	f.server.mu.Lock()
	r1Install(t, f, loadWorkingDND(t, f), "tyrannosaurus", "radan")
	holder := placeConditionToken(f, "token-a", "tyrannosaurus", "gm", 350, 200)
	victim := placeConditionToken(f, "victim", "radan", "alice", 420, 200)
	worm := placeConditionToken(f, "worm", "purple_worm", "gm", 520, 300)
	inside := placeConditionToken(f, "inside", "mira", "bob", 585, 300)
	for _, token := range []Token{holder, victim, worm, inside} {
		token.Size = 30
		f.sceneA.Tokens[token.ID] = token
	}
	setupConditionMap(f)
	f.sceneA.MapTools.Calibration.MetersPerUnit = .03
	f.server.mu.Unlock()
	run, capture := impactBrowserTools(t)
	gm, _, closeGM := openRulesetBrowser(t, chrome, f.host.URL, f.gm)
	defer closeGM()
	run(gm, impactBrowserSetup+`
  await select('Тираннозавр');
  await action('grasp_confirmed','Тактика');
  window.dispatchEvent(new Event('pagehide'));
  await wait(()=>q('.character-action-target-prompt').innerText.includes('Выберите доступную цель'),'hold candidates');
  await pick(420,200);
  await wait(()=>q('.character-action-target-prompt').hidden,'target confirmed');
  await select('Пурпурный червь');
  await action('swallow_confirmed','Тактика');
  window.dispatchEvent(new Event('pagehide'));
  await wait(()=>q('.character-action-target-prompt').innerText.includes('Выберите доступную цель'),'worm candidates');
  await pick(585,300);
  await wait(()=>q('.character-action-target-prompt').hidden,'worm target confirmed');
  await select('Мира · жрица 1');
  await wait(()=>{
   const row=[...document.querySelectorAll('.character-effect-row')].find(row=>row.textContent.includes('Внутри держателя'));
   if(row?.offsetWidth)return row;
   const tab=q('#characterLayoutTabs [data-tab-id="effects"]');
   if(tab?.getAttribute('aria-selected')==='false')tab.click();
  },'periodic link');
  if(q('.rollbox .choices button'))throw Error('unexpected response window');
 `)
	capture(gm, "gm-worm-link")
	run(gm, `
  const {select,action,q,wait,pick}=window.impactUI;
  await select('Пурпурный червь');
  await action('release_swallowed','Тактика');
  window.dispatchEvent(new Event('pagehide'));
  await wait(()=>q('.character-action-target-prompt').innerText.includes('Выберите доступную цель'),'release candidates');
  await pick(585,300);
  await wait(()=>q('.character-action-target-prompt').hidden,'release confirmed');
  await select('Мира · жрица 1');
  await wait(()=>q('#characterLayoutTabs [data-tab-id="effects"]'),'effects');
  q('#characterLayoutTabs [data-tab-id="effects"]').click();
  await wait(()=>![...document.querySelectorAll('.character-effect-row')].some(row=>row.textContent.includes('Внутри держателя')),'released');
 `)
	f.server.mu.Lock()
	if f.session.movementLinkActive(inside.CharacterInstanceID) {
		f.server.mu.Unlock()
		t.Fatal("holder release did not commit")
	}
	holder.Hidden = true
	f.sceneA.Tokens[holder.ID] = holder
	f.sceneA.rebuildRuntime()
	f.server.mu.Unlock()
	player, _, closePlayer := openRulesetBrowser(t, chrome, f.host.URL, f.alice)
	defer closePlayer()
	run(player, impactBrowserSetup+`
  await select('Радан');
  await click('#characterLayoutTabs [data-tab-id="effects"]');
  const row=await wait(()=>[...document.querySelectorAll('.character-effect-row')].find(row=>row.textContent.includes('Удерживается')),'active link');
  if(row.parentElement.querySelector('.character-effect-remove')||row.textContent.includes('Тираннозавр'))throw Error(row.textContent);
  row.click();
  await wait(()=>q('.character-effect-inspector:not([hidden])')?.textContent.includes('следует за держателем'),'link description');
 `)
	capture(player, "player-held")
	run(player, `
  const {click,q,wait,select}=window.impactUI;
  await click('#characterLayoutTabs [data-tab-id="actions"]');
  const escape=await wait(()=>{
   const card=q('#characterLayoutContent [data-action-id="common.escape_hold"] .character-source-roll-content');
   if(card?.offsetWidth)return card;
   const tab=[...document.querySelectorAll('.character-action-section-tabs [role="tab"]')].find(t=>t.textContent.includes('Связи'));
   if(tab?.getAttribute('aria-selected')==='false')tab.click();
  },'self release');
  escape.click();
  await click('#characterClose');
  if(!q('.character-action-target-prompt').hidden||q('.rollbox .choices button'))throw Error('unexpected decision');
  await select('Радан');
  await click('#characterLayoutTabs [data-tab-id="effects"]');
  await wait(()=>![...document.querySelectorAll('.character-effect-row')].some(row=>row.textContent.includes('Удерживается')),'link removed');
 `)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	if f.session.movementLinkActive(victim.CharacterInstanceID) {
		t.Fatal("self release in browser did not commit")
	}
}

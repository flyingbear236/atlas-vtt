package server

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	defs "planar/internal/definition"
	geom "planar/internal/geometry"
	"planar/internal/maptools"
)

func stage81Initiative(t *testing.T, f diceCommandFixture, who string, scene *Scene, stream string, seq uint64, operation, event string, at time.Time) string {
	t.Helper()
	ss := f.session
	f.server.command(ss, dndPeer(ss, scene, who, "token-a"), Command{
		Type: "initiativeUpdate", SceneID: scene.ID, Client: stream, Seq: seq, at: at,
		BattleContext: ss.combatContext(), InitiativeCommand: &maptools.InitiativeCommand{Operation: operation, EventID: event},
	})
	receipt := ss.Receipts[who+":"+stream]
	if receipt.Seq != seq {
		t.Fatalf("%s: missing receipt %d: %+v", operation, seq, receipt)
	}
	return receipt.Error
}

func stage81Grant(t *testing.T, f diceCommandFixture, scene *Scene, token, action, stream string, seq uint64) {
	t.Helper()
	ss := f.session
	request := &ActionExecutionRequest{CharacterID: scene.Tokens[token].CharacterInstanceID, ActorTokenID: token, ActionID: action}
	if modes := ss.Ruleset.actionPlans[action].modes; len(modes) == 1 {
		request.ModeID = modes[0].id
	}
	f.server.command(ss, dndPeer(ss, scene, "gm", token), dndActionCommand(ss, scene, stream, seq, request))
	receipt := ss.Receipts["gm:"+stream]
	if receipt.Seq != seq || receipt.Error != "" {
		t.Fatalf("%s: %+v", action, receipt)
	}
}

func TestStage81NamedEvents(t *testing.T) {
	src := r1Read(t, "testdata/v5/time.toml")
	f := checkFixture(t, src, false, 5)
	s, ss, sc, other := f.server, f.session, f.sceneA, f.sceneB
	s.mu.Lock()
	now := time.Now()
	stage81Grant(t, f, sc, "token-a", "night_mark", "grants", 1)
	stage81Grant(t, f, sc, "token-a", "chapter_mark", "grants", 2)
	stage81Grant(t, f, sc, "guard", "chapter_mark", "grants", 3)
	if options := projectInitiative(ss, sc, false).Events; len(options) != 2 || len(projectInitiative(ss, sc, true).Events) != 0 {
		t.Fatal("event options must be visible only to the GM", options)
	}
	if err := stage81Initiative(t, f, "alice", sc, "chapter", 1, "announceEvent", "chapter", now); err == "" {
		t.Fatal("player announced a GM event")
	}
	if err := stage81Initiative(t, f, "gm", other, "chapter", 1, "announceEvent", "chapter", now); err != "" {
		t.Fatal(err)
	}
	if len(ss.CharacterInstances["hero"].TimedEffects) != 2 || len(ss.CharacterInstances["goblin"].TimedEffects) != 1 {
		t.Fatal("scene event crossed map scope")
	}
	if err := stage81Initiative(t, f, "gm", other, "night", 1, "announceEvent", "night", now); err != "" {
		t.Fatal(err)
	}
	if effects := ss.CharacterInstances["hero"].TimedEffects; len(effects) != 1 || effects[0].Deadline.Key.Event != "chapter" {
		t.Fatal("campaign event did not reach subscriptions on the other map", effects)
	}
	stage81Grant(t, f, sc, "token-a", "rouse", "grants", 4)
	s.mu.Unlock()

	restarted := testServer(t, f.root)
	restarted.mu.Lock()
	defer restarted.mu.Unlock()
	f.server, f.session = restarted, restarted.sessions[ss.ID]
	f.sceneA, f.sceneB = f.session.Scenes[sc.ID], f.session.Scenes[other.ID]
	if got := len(f.session.CharacterInstances["hero"].TimedEffects); got != 2 {
		t.Fatalf("restore lost a deadline: %d", got)
	}
	if err := stage81Initiative(t, f, "gm", f.sceneB, "night", 1, "announceEvent", "night", now); err != "" {
		t.Fatal(err)
	}
	if got := len(f.session.CharacterInstances["hero"].TimedEffects); got != 2 {
		t.Fatal("replay consumed a newly granted effect")
	}
	if err := stage81Initiative(t, f, "gm", f.sceneB, "night", 2, "announceEvent", "night", now); err != "" {
		t.Fatal(err)
	}
	if err := stage81Initiative(t, f, "gm", f.sceneA, "chapter", 2, "announceEvent", "chapter", now); err != "" {
		t.Fatal(err)
	}
	for _, cid := range []string{"hero", "goblin"} {
		if got := len(f.session.CharacterInstances[cid].TimedEffects); got != 0 {
			t.Fatalf("new event did not expire subscriptions for %s: %d", cid, got)
		}
	}
	if len(f.session.effectBoundaries) != 0 || f.session.CombatSceneID != "" || f.sceneA.Initiative.TurnID != "" {
		t.Fatal("the announcements left subscriptions or opened combat")
	}
}

func TestStage81NightRoll(t *testing.T) {
	f := checkFixture(t, r1Read(t, "testdata/v5/time.toml"), false, 4, 9, 5, 0)
	s, ss, sc := f.server, f.session, f.sceneA
	s.mu.Lock()
	defer s.mu.Unlock()
	reg, err := rollRegistry(ss)
	if err != nil {
		t.Fatal(err)
	}
	stage81Grant(t, f, sc, "token-a", "night_mark", "grants", 1)
	stage81Grant(t, f, sc, "guard", "night_mark", "grants", 2)
	roll := func(who, token string, seq uint64, allowed bool) {
		t.Helper()
		req := &ActionExecutionRequest{ActorTokenID: token, CharacterID: sc.Tokens[token].CharacterInstanceID, ActionID: "rouse", ModeID: "use"}
		s.command(ss, dndPeer(ss, sc, who, token), dndActionCommand(ss, sc, "rouse", seq, req))
		if receipt := ss.Receipts[who+":rouse"]; receipt.Seq != seq || (receipt.Error == "") != allowed {
			t.Fatalf("%s night roll %d: %+v", who, seq, receipt)
		}
	}
	roll("alice", "token-a", 1, false)
	for night := uint64(1); night <= 2; night++ {
		announce := func() {
			t.Helper()
			if err := stage81Initiative(t, f, "gm", f.sceneB, "night", night, "announceEvent", "night", time.Now()); err != "" {
				t.Fatal(err)
			}
		}
		announce()
		roll("alice", "token-a", 2*night, true)
		roll("alice", "token-a", 2*night, true)
		announce()
		roll("alice", "token-a", 2*night+1, false)
		roll("bob", "guard", night, true)
		state := mustEffectiveCharacter(t, ss.CharacterInstances["hero"], nil, reg)
		other := mustEffectiveCharacter(t, ss.CharacterInstances["goblin"], nil, reg)
		if state.StatValues["stat.hunger"] != int64(3) || other.StatValues["stat.hunger"] != int64(1+night) || f.rng.next != 2*int(night) {
			t.Fatalf("night %d: hunger %v and %v, rolls %d", night, state.StatValues["stat.hunger"], other.StatValues["stat.hunger"], f.rng.next)
		}
	}
}

func TestStage81SmokeAndPurchase(t *testing.T) {
	f := checkFixture(t, r1Read(t, "testdata/cs2/time.toml"), false)
	s, ss, scene := f.server, f.session, f.sceneA
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	floor := firstFloorID(scene)
	scene.MapTools.Calibration = maptools.MapCalibration{MetersPerUnit: .1, CellSize: 10}
	scene.Initiative.Entries = []maptools.InitiativeEntry{{TokenID: "token-a"}, {TokenID: "guard"}}
	stage81Grant(t, f, scene, "token-a", "wait_for_shop", "wait", 1)
	hero := scene.Tokens["token-a"]
	gm := dndPeer(ss, scene, "gm", hero.ID)
	s.command(ss, gm, Command{Type: "areaCreate", Client: "smoke", Seq: 1, SceneID: scene.ID, at: now,
		ManualArea: &manualAreaRequest{EffectID: "smoke", FloorID: floor, Center: geom.ScenePoint{X: hero.X, Y: hero.Y}, RadiusMeters: 3, DurationMS: 18000, Color: "#e2a36e", Visible: true}})
	if receipt := ss.Receipts["gm:smoke"]; receipt.Error != "" || len(scene.Areas) != 1 {
		t.Fatal("create smoke", receipt)
	}
	for i, disabled := range []bool{true, false} {
		now = now.Add(time.Duration(i) * time.Hour)
		s.command(ss, gm, Command{Type: "initiativeUpdate", Client: "pause", Seq: uint64(i + 1), SceneID: scene.ID, at: now,
			InitiativeCommand: &maptools.InitiativeCommand{Operation: "effectTime", EffectTimeDisabled: &disabled}})
		if receipt := ss.Receipts["gm:pause"]; receipt.Error != "" || len(scene.Areas) != 1 || scene.Areas[0].RemainingMS != 18000 {
			t.Fatal("the paused hour must preserve all game seconds of the smoke", receipt, scene.Areas)
		}
	}
	for seq, op := range []string{"start", "next", "next", "announceEvent", "next", "next", "next", "next"} {
		event := ""
		if op == "announceEvent" {
			event = "shop"
		}
		if err := stage81Initiative(t, f, "gm", scene, "init", uint64(seq+1), op, event, now); err != "" {
			t.Fatal(op, err)
		}
		if seq == 3 && (len(scene.Areas) != 1 || scene.Areas[0].RemainingMS != 12000 || scene.Initiative.ElapsedMS != 6000 ||
			slices.ContainsFunc(ss.CharacterInstances["hero"].TimedEffects, func(e TimedEffect) bool { return e.EffectID == "waiting" })) {
			t.Fatal("one six-second round and independent purchase must leave twelve seconds of smoke")
		}
	}
	if len(scene.Areas) != 0 || scene.Initiative.ElapsedMS != 18000 {
		t.Fatal("smoke did not expire after three rounds")
	}
}

func TestStage81DeadlineAddresses(t *testing.T) {
	sourceGrant := `
[action.on_turn]
name = "Отметка по ходу"
target = "select(character)"
grant = {effect="effect.mark", expires={at="turn_end", of="source", skip_current=true}}
`
	recipientGrant := strings.Replace(strings.Replace(sourceGrant, "action.on_turn", "action.on_recipient_turn", 1), `of="source"`, `of="recipient"`, 1)
	src := strings.Replace(r1Read(t, "testdata/v5/time.toml"), `actions = [`, `actions = ["action.on_turn", "action.on_recipient_turn", `, 1)
	f := checkFixture(t, src+sourceGrant+recipientGrant, false)
	s, ss, scene := f.server, f.session, f.sceneA
	s.mu.Lock()
	defer s.mu.Unlock()
	scene.Initiative.Entries = []maptools.InitiativeEntry{{TokenID: "token-a"}, {TokenID: "guard"}}
	now := time.Now()
	if err := stage81Initiative(t, f, "gm", scene, "turn", 1, "start", "", now); err != "" {
		t.Fatal(err)
	}
	for i, action := range []string{"on_turn", "on_recipient_turn"} {
		s.command(ss, dndPeer(ss, scene, "alice", "token-a"), dndActionCommand(ss, scene, "marks", uint64(i+1), checkRequest(action)))
		if got := ss.Receipts["alice:marks"]; got.Error != "" {
			t.Fatal(got)
		}
	}
	for i, want := range []int{2, 1, 0} {
		if err := stage81Initiative(t, f, "gm", scene, "turn", uint64(i+2), "next", "", now); err != "" {
			t.Fatal(err)
		}
		effects := ss.CharacterInstances["goblin"].TimedEffects
		if len(effects) != want || (want == 1 && effects[0].Deadline.Of != "source") {
			t.Fatalf("boundary %d: wanted %d effects, got %+v", i+1, want, effects)
		}
	}
}

func TestStage81AddressedBurning(t *testing.T) {
	f := newDiceCommandFixture(t)
	rs := loadWorkingDND(t, f, func(src string) string {
		return strings.Replace(src, `[preset.shadow_dragon]`, `[effect.burning_test]
name="Горение"
kind="periodic"
application=["action"]
tick_interval=6
apply={path="target.stat.hp.current",formula="4"}
impact={action="action.impact",amount="amount",args={kind="огненный",critical=false}}

[action.burn_test]
name="Поджечь"
target="select(character)"
grant={effect="effect.burning_test",duration=15,clock={at="turn_end",of="source"}}

[preset.shadow_dragon]`, 1) + `
[character.pyre]
name="Источник огня"
actions=["action.burn_test"]
`
	})
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	reg := r1Install(t, f, rs, "pyre", "harpy")
	r1Resource(f, "harpy", "hp", 20)
	ss, scene := f.session, f.sceneA
	alias := scene.Tokens["token-a"]
	alias.ID = "copy"
	scene.Tokens[alias.ID] = alias
	scene.rebuildRuntime()
	rebuildCharacterReferences(ss)
	scene.Initiative.Entries = []maptools.InitiativeEntry{{TokenID: "token-a"}, {TokenID: alias.ID}, {TokenID: "victim"}}
	now := time.Now()
	if err := stage81Initiative(t, f, "gm", scene, "init", 1, "start", "", now); err != "" {
		t.Fatal(err)
	}
	req := &ActionExecutionRequest{CharacterID: "pyre", ActionID: "burn_test", ActorTokenID: "token-a",
		Target: &ActionInstanceRef{CharacterID: "harpy"}, TargetTokenID: "victim"}
	f.server.command(ss, dndPeer(ss, scene, "gm", "token-a"), dndActionCommand(ss, scene, "burn", 1, req))
	if receipt := ss.Receipts["gm:burn"]; receipt.Error != "" || len(ss.CharacterInstances["harpy"].TimedEffects) != 1 {
		t.Fatal("grant burning", receipt)
	}
	hp := func() int64 { return ss.CharacterInstances["harpy"].ResourceCurrent["hp"].Integer() }
	saved, err := json.Marshal(ss.CharacterInstances["harpy"])
	if err != nil {
		t.Fatal(err)
	}
	var restored CharacterInstance
	if err := json.Unmarshal(saved, &restored); err != nil || restored.TimedEffects[0].Clock.Key.Character != "pyre" {
		t.Fatal("addressed periodic clock did not survive serialization", err)
	}
	exported := ss.CharacterInstances["harpy"]
	exported.Persistent = true
	tomlBytes, err := EncodeCharacterTOML(exported, nil, reg)
	if err != nil {
		t.Fatal(err)
	}
	if imported, err := DecodeCharacterTOML(tomlBytes, nil, reg); err != nil || len(imported.TimedEffects) != 1 ||
		imported.TimedEffects[0].Clock == nil || imported.TimedEffects[0].Clock.Key.Character != "pyre" {
		t.Fatal("addressed periodic clock did not survive character TOML round trip", err)
	}
	for i, want := range []int64{16, 16, 16, 14, 14, 14, 14} {
		if err := stage81Initiative(t, f, "gm", scene, "init", uint64(i+2), "next", "", now.Add(time.Hour)); err != "" {
			t.Fatal(err)
		}
		if hp() != want {
			t.Fatalf("transition %d: HP = %d, want %d", i+1, hp(), want)
		}
		if i == 0 {
			c := ss.CharacterInstances["harpy"]
			preset := reg.Presets[c.PresetID]
			ss.CharacterInstances[c.ID] = WithStatOverride(MaterializeCharacter(c, &preset, reg), "damage_resistance", defs.StringStatValue("огненный"))
		}
	}
	if len(ss.CharacterInstances["harpy"].TimedEffects) != 0 {
		t.Fatal("burning survived its third boundary")
	}
}

func TestStage81NamedEventsBrowser(t *testing.T) {
	chrome := os.Getenv("ATLAS_CHROME")
	if chrome == "" {
		t.Skip("set ATLAS_CHROME for real browser checks")
	}
	f := checkFixture(t, r1Read(t, "testdata/v5/time.toml"), false, 4)
	f.server.mu.Lock()
	stage81Grant(t, f, f.sceneA, "token-a", "night_mark", "grants", 1)
	f.server.mu.Unlock()
	const setup = `async()=>{
 const q=s=>document.querySelector(s), wait=async fn=>{
   for(let i=0;i<150;i++){const value=fn();if(value)return value;await new Promise(r=>setTimeout(r,40));}
   throw Error(document.body.innerText.slice(-700));
 };
 (await wait(()=>q('#resumeList button'))).click();
 (await wait(()=>q('.scene-card .primary'))).click();
 (await wait(()=>{const button=q('[data-initiative-toggle]');return button?.getClientRects().length&&button;})).click();
 const select=await wait(()=>q('select[aria-label="Событие рулсета"]'));
 `
	runRulesetBrowser(t, chrome, f.host.URL, f.alice, setup+`
 if(select.getClientRects().length||select.options.length)throw Error('player sees GM events');
 return true;}`)
	gm, _, closeGM := openRulesetBrowser(t, chrome, f.host.URL, f.gm)
	defer closeGM()
	gm.call("Emulation.setDeviceMetricsOverride", map[string]any{"width": 900, "height": 700, "deviceScaleFactor": 1, "mobile": false})
	run, capture := impactBrowserTools(t)
	run(gm, "await ("+setup+`
 await wait(()=>q('#sceneDock').dataset.panel==='combat'&&select.getClientRects().length&&select.options.length===3);
 const button=select.nextElementSibling;
 if(!button.disabled||!select.innerText.includes('Начало ночи · кампания'))throw Error(select.parentElement.innerText);
 select.value='night';select.dispatchEvent(new Event('change'));
 const rect=select.getBoundingClientRect();
 if(button.disabled||!q('#characterPanel').hidden||rect.left<0||rect.right>innerWidth)throw Error('announcement controls must fit with a closed sheet');
 window.announceNight=async()=>{
 button.click();
 await wait(()=>document.body.innerText.includes('Объявлено: Начало ночи'));
 if(button.disabled)throw Error('announcement did not become available again');
 };
 })()`)
	capture(gm, "stage81-ruleset-event")
	run(gm, "await window.announceNight()")
	owner, _, closeOwner := openRulesetBrowser(t, chrome, f.host.URL, f.alice)
	defer closeOwner()
	run(owner, impactBrowserSetup+`
 await click('.token-row[data-token-id="token-a"] .token-row-main');
 await wait(()=>!q('#characterPanel').hidden,'лист Вампира');
 q('#characterLayoutTabs [data-tab-id="actions"]')?.click();
 await click('[data-action-id="rouse"] .character-source-roll-content');
 await wait(()=>q('[data-action-id="rouse"]')?.querySelector('[aria-disabled="true"][aria-description*="начало следующей ночи"]')||
   q('[data-action-id="rouse"][aria-disabled="true"][aria-description*="начало следующей ночи"]'),'причина недоступности повторного броска');
 await click('#characterClose');await click('#diceJournalToggle');
 await wait(()=>q('#diceJournal')?.textContent.includes('Голод вырос на один'),'Пробуждение крови');
 `)
	capture(owner, "stage81-rouse")
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	if got := len(f.session.CharacterInstances["hero"].TimedEffects); got != 1 || f.rng.next != 1 {
		t.Fatalf("expected one night roll and a new deadline: %d rolls, %d effects", f.rng.next, got)
	}
}

func TestStage81WeaponPenaltyExpires(t *testing.T) {
	f := newDiceCommandFixture(t)
	ss, scene := f.session, f.sceneA
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	reg := r1Install(t, f, loadWorkingDND(t, f), "radan", "skeleton")
	target := scene.Tokens["victim"]
	target.X, target.OwnerIDs = scene.Tokens["token-a"].X+4, []string{"bob"}
	scene.Tokens[target.ID] = target
	scene.rebuildRuntime()
	dndStartCombat(t, f)
	next := func(seq uint64) {
		t.Helper()
		if err := stage81Initiative(t, f, "gm", scene, "turn", seq, "next", "", time.Now()); err != "" {
			t.Fatal(err)
		}
	}
	check := func(want bool) {
		t.Helper()
		foe := ss.CharacterInstances["skeleton"]
		state, err := characterStatsForRegistry(foe, reg)
		if err != nil || state.StatValues["stat.hindered"] != want || foe.ResourceCurrent["hp"].Integer() != 4 {
			t.Fatalf("expected hindrance %t, got %v, HP %d, error %v", want, state.StatValues["stat.hindered"], foe.ResourceCurrent["hp"].Integer(), err)
		}
	}
	strike := workingWeaponRequest(weaponCases[5])
	f.rng.values = []int{16, 5, 16, 5, 0, 19}
	checkCommand(t, f, "alice", strike, nil)
	check(true)
	next(1)
	check(true)
	next(2)
	check(false)

	r1Resource(f, "skeleton", "hp", 13)
	checkCommand(t, f, "alice", strike, nil)
	next(3)
	check(true)
	checkCommand(t, f, "bob", &ActionExecutionRequest{
		CharacterID: "skeleton", ActorTokenID: "victim", ActionID: "weapon_melee", SourceID: "shortsword_one", ModeID: "use",
		Target: &ActionInstanceRef{CharacterID: "radan"}, TargetTokenID: "token-a",
	}, nil)
	check(false)
	if f.rng.next != 6 {
		t.Fatal("the missed counterattack must roll two dice and spend the effect")
	}
}

func TestStage81DragonRechargeBrowser(t *testing.T) {
	chrome := os.Getenv("ATLAS_CHROME")
	if chrome == "" {
		t.Skip("set ATLAS_CHROME for real browser checks")
	}
	f := newDiceCommandFixture(t)
	f.server.mu.Lock()
	r1Install(t, f, loadWorkingDND(t, f), "shadow_dragon", "empyrean")
	r1Resource(f, "shadow_dragon", "dragon_breath", 0)
	dndStartCombat(t, f)
	f.rng.values = []int{4}
	f.server.mu.Unlock()
	const setup = `async()=>{
 const q=s=>document.querySelector(s), wait=async fn=>{
   for(let i=0;i<150;i++){const value=fn();if(value)return value;await new Promise(r=>setTimeout(r,40));}
   throw Error(document.body.innerText.slice(-700));
 };
 (await wait(()=>q('#resumeList button'))).click();
 (await wait(()=>q('.scene-card .primary'))).click();
 await wait(()=>!q('#workspace').hidden&&q('.combat-hud-mode')?.textContent.includes('Бой'));
 `
	gm, _, closeGM := openRulesetBrowser(t, chrome, f.host.URL, f.gm)
	defer closeGM()
	run, capture := impactBrowserTools(t)
	run(gm, "await ("+setup+`
 q('[data-mode=game]').click();
 q('[data-initiative-toggle]').click();
 await wait(()=>q('#sceneDock').dataset.panel==='combat'&&q('.rollbox .primary'));
 window.nextTurnReady=()=>q('.map-initiative .map-initiative-controls .primary:enabled')&&!q('.rollbox .primary');
 const next=q('.map-initiative .map-initiative-controls .primary');
 if(!next?.disabled||!next.title.includes('проверк'))throw Error('Не объяснена блокировка перехода к следующему ходу');
 })()`)
	capture(gm, "stage81-required")
	owner, _, closeOwner := openRulesetBrowser(t, chrome, f.host.URL, f.alice)
	defer closeOwner()
	owner.call("Emulation.setDeviceMetricsOverride", map[string]any{"width": 425, "height": 780, "deviceScaleFactor": 1, "mobile": false})
	run(owner, "await ("+setup+`
 const roll=await wait(()=>q('.rollbox .primary')),card=roll.closest('.rollbox');
 const rect=card.getBoundingClientRect();
 if(!card.textContent.includes('Перезарядить дыхание')||!card.textContent.includes('5–6')||
    !q('#characterPanel').hidden||rect.left<0||rect.right>innerWidth)throw Error(card.textContent);
 q('.combat-hud-toggle').click();
 if(!roll.getClientRects().length)throw Error('collapsed combat HUD hid the manual roll');
 window.rechargeBreath=async()=>{
  roll.click();
  await wait(()=>!q('.rollbox .primary'));
 };
 })()`)
	capture(owner, "stage81-dragon-recharge")
	run(owner, "await window.rechargeBreath()")
	run(gm, `for(let i=0;i<100&&!window.nextTurnReady();i++)await new Promise(r=>setTimeout(r,40));
 if(!window.nextTurnReady())throw Error('После проверки ход остался заблокирован');`)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	if f.rng.next != 1 || f.session.CharacterInstances["shadow_dragon"].ResourceCurrent["dragon_breath"].Integer() != 1 {
		t.Fatal("HUD did not roll or recover the charge exactly once")
	}
}

func TestStage81ShockBrowser(t *testing.T) {
	chrome := os.Getenv("ATLAS_CHROME")
	if chrome == "" {
		t.Skip("set ATLAS_CHROME for real browser checks")
	}
	f := newDiceCommandFixture(t)
	ss, scene, s := f.session, f.sceneA, f.server
	s.mu.Lock()
	reg := r1Install(t, f, loadWorkingDND(t, f), "empyrean", "empyrean")
	preset := reg.Presets["empyrean"]
	defender, err := reg.newCharacterInstance("foe", &preset)
	if err != nil {
		s.mu.Unlock()
		t.Fatal(err)
	}
	defender.Name = "Второй Эмпиреец"
	ss.CharacterInstances[defender.ID] = defender
	placeConditionToken(f, "token-a", "empyrean", "alice", 50, 60)
	placeConditionToken(f, "victim", defender.ID, "bob", 52, 60)
	setupConditionMap(f)
	dndStartCombat(t, f)
	f.rng.values = []int{14, 4, 4, 4, 5}
	s.command(ss, dndPeer(ss, scene, "alice", "token-a"),
		dndActionCommand(ss, scene, "shock", 1, &ActionExecutionRequest{ActionID: "empyrean_strike",
			ModeID: "use", CharacterID: "empyrean", ActorTokenID: "token-a",
			Target: &ActionInstanceRef{CharacterID: defender.ID}, TargetTokenID: "victim"}))
	pending := len(ss.PendingActions)
	s.mu.Unlock()
	if pending != 1 {
		t.Fatal("addressed decision did not open")
	}
	player, _, closePlayer := openRulesetBrowser(t, chrome, f.host.URL, f.bob)
	defer closePlayer()
	run, capture := impactBrowserTools(t)
	run(player, conditionBrowserSetup+`
 const shock=await wait(()=>[...document.querySelectorAll('.rollbox button')].find(button=>button.textContent.includes('Принять Шок')),'addressed shock choice');
 if(!q('#characterPanel').hidden)throw Error('choice opened the sheet');
 shock.click();
 await select('Второй Эмпиреец');
 await click('#characterLayoutTabs [data-tab-id="effects"]');
 const row=await wait(()=>[...document.querySelectorAll('.character-effect-row')].find(row=>row.textContent.includes('Шок Эмпирейца')),'shock effect');
 row.click();
 await wait(()=>document.body.innerText.includes('В конце хода источника'),'expiry label');
 if(row.textContent.includes('Скорость'))throw Error('a mark must not advertise a speed change');
 `)
	capture(player, "stage81-shock-duration")
	s.mu.Lock()
	defer s.mu.Unlock()
	effects := ss.CharacterInstances[defender.ID].TimedEffects
	if len(effects) != 1 || effects[0].Deadline == nil || effects[0].Deadline.Key.Character != "empyrean" {
		t.Fatal("browser choice failed to bind the expiry to the source", effects)
	}
}

func TestStage81DragonRecharge(t *testing.T) {
	f := newDiceCommandFixture(t)
	ss, scene, server := f.session, f.sceneA, f.server
	server.mu.Lock()
	defer server.mu.Unlock()
	reg := r1Install(t, f, loadWorkingDND(t, f), "shadow_dragon", "empyrean")
	preset := reg.Presets["shadow_dragon"]
	another, err := reg.newCharacterInstance("another_dragon", &preset)
	if err != nil {
		t.Fatal(err)
	}
	ss.CharacterInstances[another.ID] = another
	victim := scene.Tokens["victim"]
	victim.OwnerIDs = []string{"bob"}
	actor := scene.Tokens["token-a"]
	victim.X, victim.Y = actor.X+10, actor.Y
	scene.Tokens[victim.ID] = victim
	scene.rebuildRuntime()
	dndStartCombat(t, f)
	owner := dndPeer(ss, scene, "alice", "token-a")
	other := dndPeer(ss, scene, "bob", "victim")
	if len(turnActionViews(ss, scene, owner)) != 0 {
		t.Fatal("a charged dragon opened a recharge check")
	}
	rng := f.rng
	rng.values = []int{0, 0, 0, 0, 0, 0, 0, 0, 14, 1, 3, 4}
	breath := &ActionExecutionRequest{ActionID: "shadow_breath", CharacterID: "shadow_dragon", ActorTokenID: "token-a",
		ModeID: "use", Point: &ActionMapPoint{FloorID: tokenFloorID(scene, actor), ScenePoint: auraPoint(victim)}}
	send := func(peer *peer, stream string, seq uint64, req *ActionExecutionRequest, reply *actionStepRequest) Receipt {
		cmd := dndActionCommand(ss, scene, stream, seq, req)
		cmd.ActionStep = reply
		server.command(ss, peer, cmd)
		return ss.Receipts[peer.member.ID+":"+stream]
	}
	invalid := *breath
	invalid.Point = &ActionMapPoint{FloorID: tokenFloorID(scene, actor), ScenePoint: auraPoint(actor)}
	if got := send(owner, "breath", 1, &invalid, nil); got.Error == "" || rng.next != 0 {
		t.Fatal("invalid target charged or rolled", got)
	}
	charge := func() int64 { return ss.CharacterInstances["shadow_dragon"].ResourceCurrent["dragon_breath"].Integer() }
	if got := ss.CharacterInstances["shadow_dragon"].ResourceCurrent["act"].Integer(); got != 1 {
		t.Fatal("invalid target spent the action")
	}
	if got := send(owner, "breath", 2, breath, nil); got.Error != "" {
		t.Fatal("legal breath", got)
	}
	for _, pending := range ss.PendingActions {
		view := checkViewFor(f, pending, "alice")
		if got := send(owner, "damage", 1, nil, checkReply(t, view, "", "")); got.Error != "" {
			t.Fatal("shared damage roll", got)
		}
	}
	for _, pending := range ss.PendingActions {
		view := checkViewFor(f, pending, "bob")
		if got := send(other, "save", 1, nil, checkReply(t, view, "target", "")); got.Error != "" {
			t.Fatal("addressed save", got)
		}
	}
	send(owner, "breath", 2, breath, nil)
	if charge() != 0 || ss.CharacterInstances["shadow_dragon"].ResourceCurrent["act"].Integer() != 0 || rng.next != 9 || len(ss.PendingActions) != 0 {
		t.Fatal("breath must spend one charge and roll damage and the recipient's save once", charge(), rng.next)
	}
	if hp := ss.CharacterInstances["empyrean"].ResourceCurrent["hp"].Integer(); hp != 309 {
		t.Fatalf("successful save against eight points should lose four HP, got %d", hp)
	}
	for i, die := range []int{2, 4, 5} {
		for j := 0; j < 2; j++ {
			if err := stage81Initiative(t, f, "gm", scene, "next", uint64(i*2+j+1), "next", "", time.Now()); err != "" {
				t.Fatal(err)
			}
		}
		offers := turnActionViews(ss, scene, owner)
		if len(offers) != 1 || len(turnActionViews(ss, scene, other)) != 0 || rng.next != 9+i {
			t.Fatal("recharge is not a single manual check addressed to the dragon's owner", offers, rng.next)
		}
		input := checkReply(t, offers[0], "", "")
		if got := send(other, "steal", uint64(i+1), nil, input); got.Error == "" {
			t.Fatal("non-owner resolved recharge")
		}
		for j := 0; j < 2; j++ {
			if got := send(owner, "recharge", uint64(i+1), nil, input); got.Error != "" {
				t.Fatal(got)
			}
		}
		want := int64(0)
		if die >= 5 {
			want = 1
		}
		if charge() != want || rng.next != 10+i || len(scene.Initiative.TurnActions) != 0 ||
			ss.CharacterInstances["shadow_dragon"].ResourceCurrent["act"].Integer() != 1 {
			t.Fatal("wrong recharge, duplicate roll or extra payment", die, charge(), rng.next)
		}
	}
	second := mustEffectiveCharacter(t, ss.CharacterInstances[another.ID], &preset, reg)
	if second.Resources["dragon_breath"].Current.Integer() != 1 {
		t.Fatal("recharge or breath crossed instance ownership")
	}
}

package server

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	geom "planar/internal/geometry"
	"planar/internal/maptools"
)

func placeConditionToken(f diceCommandFixture, id, character, owner string, x, y float64) Token {
	token := f.sceneA.Tokens["token-a"]
	token.ID, token.CharacterInstanceID, token.Name = id, character, f.session.CharacterInstances[character].Name
	token.X, token.Y, token.Size = x, y, 1
	token.OwnerIDs = []string{owner}
	f.sceneA.Tokens[id] = token
	return token
}

func setupConditionMap(f diceCommandFixture) {
	f.sceneA.MapTools.Calibration = maptools.MapCalibration{MetersPerUnit: .3048, CellSize: 5}
	f.sceneA.rebuildRuntime()
	rebuildCharacterReferences(f.session)
}

func TestTargetConditionValidation(t *testing.T) {
	one := func(formula string) string { return "[condition.a]\nformula = '" + formula + "'\n" }
	pair := func(a, b string) string { return one(a) + "[condition.b]\nformula = '" + b + "'\n" }
	for _, tc := range []struct{ src, want string }{
		{one("condition.absent"), "unknown condition"},
		{pair("condition.b", "condition.a"), "cyclic"},
		{one("1d6 > 1"), "random"},
		{one("1"), "expected boolean"},
		{one("source.unknown"), "expected boolean"},
		{one("result.foo"), "unavailable"},
		{one("true") + "[action.x]\nroll='if(condition.a, 1, 0)'", "unavailable"},
		{pair(strings.Repeat("NOT ", 25)+"true", strings.Repeat("NOT ", 25)+"condition.a"), "complexity"},
		{pair(strings.Repeat(" ", 2100)+"true", "condition.a OR condition.a"), "complexity"},
		{pair(strings.Repeat("true OR ", 34)+"true", "condition.a AND condition.a AND condition.a AND condition.a"), "complexity"},
	} {
		if _, err := ParseRulesetTOML([]byte(tc.src)); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%.100s: expected %q, got %v", tc.src, tc.want, err)
		}
	}
}

func TestAddressedDNDAdmissionAndPayment(t *testing.T) {
	f := newDiceCommandFixture(t)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	ss := f.session
	rs := loadWorkingDND(t, f)
	reg := r1Install(t, f, rs, "harpy", "iska")
	for _, spec := range []struct{ id, preset string }{{"harpy_two", "harpy"}, {"dragon_two", "dragon_demo"}} {
		preset := reg.Presets[spec.preset]
		created, err := reg.newCharacterInstance(spec.id, &preset)
		if err != nil {
			t.Fatal(err)
		}
		ss.CharacterInstances[spec.id] = created
	}
	placeConditionToken(f, "token-a", "harpy", "gm", 50, 60)
	placeConditionToken(f, "victim", "iska", "alice", 52, 60)
	placeConditionToken(f, "second", "harpy_two", "gm", 54, 60)
	hidden := placeConditionToken(f, "hidden-copy", "harpy_two", "gm", 54, 61)
	hidden.Hidden = true
	f.sceneA.Tokens[hidden.ID] = hidden
	placeConditionToken(f, "dragon-a", "dragon_demo", "gm", 52, 58)
	placeConditionToken(f, "dragon-b", "dragon_two", "gm", 52, 62)
	setupConditionMap(f)
	ss.CombatSettings.ActionRollMode = "automatic"
	r1Resource(f, "iska", "heroic", 0)
	f.rng.values = []int{19, 0, 0, 19, 0}
	for _, spec := range []struct{ cid, token string }{{"harpy", "token-a"}, {"harpy_two", "second"}} {
		sing := ActionExecutionRequest{CharacterID: spec.cid, ActorTokenID: spec.token, ActionID: "siren.sing", ModeID: "use"}
		commit, err := r1Prepare(f, "gm", &sing, nil)
		if err != nil {
			t.Fatal("start song", err)
		}
		commit.apply(ss)
	}
	request := ActionExecutionRequest{CharacterID: "harpy", ActorTokenID: "token-a", ActionID: "siren.listener",
		Target: &ActionInstanceRef{CharacterID: "iska"}, TargetTokenID: "victim", ModeID: "use"}
	checkCommand(t, f, "gm", &request, nil)
	harpy := ActionInstanceRef{CharacterID: "harpy"}
	other := ActionInstanceRef{CharacterID: "harpy_two"}
	if !ss.CharacterInstances["iska"].hasAddressedEffect("source_immunity", harpy) {
		t.Fatal("successful listener check did not grant addressed immunity")
	}
	if _, err := r1Prepare(f, "gm", &request, nil); !errors.Is(err, errActionTargetRejected) || f.rng.next != 1 {
		t.Fatal("the first singer can still roll", err, f.rng.next)
	}
	request.CharacterID, request.ActorTokenID = "harpy_two", "second"
	second := checkCommand(t, f, "gm", &request, nil)
	if !ss.CharacterInstances["iska"].hasAddressedEffect("song_listener", other) || f.rng.next != 2 {
		t.Fatal("the second singer should be able to affect the same listener", second.Status, f.rng.next, ss.CharacterInstances["iska"].TimedEffects)
	}

	f.server.dirty = true
	if err := f.server.saveLocked(); err != nil {
		t.Fatal(err)
	}
	reopened := testServer(t, f.root)
	reopened.mu.Lock()
	defer reopened.mu.Unlock()
	loaded := reopened.sessions[ss.ID]
	if loaded == nil {
		t.Fatal("addressed campaign did not load")
	}
	request.CharacterID, request.ActorTokenID = "harpy", "token-a"
	if _, err := ExecuteRulesetAction(loaded, f.sceneA.ID, loaded.Members["gm"], request, nil); !errors.Is(err, errActionTargetRejected) {
		t.Fatal("lost the original singer after restart", err)
	}
	reopened.rollService = f.server.rollService
	f.server, f.session, f.sceneA = reopened, loaded, loaded.Scenes[f.sceneA.ID]
	ss = loaded
	// Isolate the admission rule from the song's separate prohibition on
	// taking actions. Use the ordinary source-addressed charm.
	iska := cloneCharacterInstance(ss.CharacterInstances["iska"])
	for i := range iska.TimedEffects {
		if iska.TimedEffects[i].EffectID == "song_listener" {
			iska.TimedEffects[i].EffectID = "source_charm"
			iska.TimedEffects[i].ParentID = ""
		}
	}
	ss.CharacterInstances[iska.ID] = iska
	ss.trackTimedCharacter(iska.ID, time.Now())
	attack := ActionExecutionRequest{ActionID: "weapon_melee", CharacterID: "iska", ActorTokenID: "victim", SourceID: "shortsword_one", ModeID: "use"}
	player := dndPeer(ss, f.sceneA, "alice", "victim")
	f.server.sendActionTargets(ss, player, Command{SceneID: f.sceneA.ID, Action: &attack})
	response := (<-player.out).(map[string]any)
	options, _ := response["targets"].([]actionTargetOption)
	if blocked, _ := response["effectBlocked"].([]string); !slices.Equal(blocked, []string{"second"}) {
		t.Fatal("only the visible token may get an own-effect refusal", blocked)
	}
	if !slices.ContainsFunc(options, func(o actionTargetOption) bool { return o.CharacterID == harpy.CharacterID }) ||
		slices.ContainsFunc(options, func(o actionTargetOption) bool { return o.CharacterID == other.CharacterID }) {
		t.Fatalf("invalid picker candidates: %+v", options)
	}
	attack.Target, attack.TargetTokenID = &other, "second"
	if _, err := r1Prepare(f, "alice", &attack, nil); !errors.Is(err, errActionTargetRejected) || f.rng.next != 2 {
		t.Fatal("direct command bypassed target admission", err, f.rng.next)
	}
	shot := attack
	shot.ActionID, shot.SourceID = "weapon_shoot", "bow_one"
	r1Resource(f, "iska", "ammo", 1)
	if _, err := r1Prepare(f, "alice", &shot, nil); !errors.Is(err, errActionTargetRejected) || f.rng.next != 2 ||
		ss.CharacterInstances["iska"].ResourceCurrent["ammo"].Integer() != 1 {
		t.Fatal("rejected shot spent ammunition or rolled", err)
	}
	for _, id := range []string{"claw", "natural_strike", "riposte", "return_ray"} {
		plan := ss.Ruleset.actionPlans[id]
		for _, tc := range []struct {
			target ActionInstanceRef
			hp     int64
			allow  bool
		}{{other, 1, false}, {harpy, 1, true}, {harpy, 0, id == "claw" || id == "natural_strike"}} {
			run := actionExecution{session: ss, frame: &ExpressionFrame{Bindings: map[string]any{"target.stat.hp.current": tc.hp}}}
			run.result.Actor, run.result.Target, run.result.ActionID = ActionInstanceRef{CharacterID: "iska"}, &tc.target, id
			run.bindAddressedEffects(plan)
			if (run.checkTargetAdmission(plan) == nil) != tc.allow {
				t.Fatal(id, tc)
			}
		}
	}

	request.ActionID, request.CharacterID, request.ActorTokenID = "dragon_charm", "dragon_demo", "dragon-a"
	f.sceneA.Initiative.Entries = []maptools.InitiativeEntry{{TokenID: "dragon-a", Score: 20}, {TokenID: "dragon-b", Score: 10}, {TokenID: "victim", Score: 5}}
	f.server.command(ss, dndPeer(ss, f.sceneA, "gm", "dragon-a"), Command{Type: "initiativeUpdate", Client: "dragon-turn", Seq: 1,
		SceneID: f.sceneA.ID, InitiativeCommand: &maptools.InitiativeCommand{Operation: "start"}})
	r1Resource(f, "dragon_demo", "act", 1)
	if _, err := r1Prepare(f, "alice", &request, nil); err == nil || f.rng.next != 2 {
		t.Fatal("a player used a foreign dragon")
	}
	gm := dndPeer(ss, f.sceneA, "gm", "dragon-a")
	cmd := dndActionCommand(ss, f.sceneA, "dragon", 1, &request)
	f.server.command(ss, gm, cmd)
	dragon := ActionInstanceRef{CharacterID: "dragon_demo"}
	if ss.CharacterInstances["dragon_demo"].ResourceCurrent["act"].Integer() != 0 ||
		!ss.CharacterInstances["iska"].hasAddressedEffect("source_charm", dragon) || f.rng.next != 3 {
		t.Fatal("valid attempt did not roll and charge once", ss.Receipts, f.rng.next)
	}
	f.server.command(ss, gm, cmd)
	if f.rng.next != 3 || ss.CharacterInstances["dragon_demo"].ResourceCurrent["act"].Integer() != 0 {
		t.Fatal("replayed attempt rolled or charged again")
	}
	request.CharacterID, request.ActorTokenID = "dragon_two", "dragon-b"
	f.server.command(ss, gm, Command{Type: "initiativeUpdate", Client: "dragon-turn", Seq: 2,
		SceneID: f.sceneA.ID, InitiativeCommand: &maptools.InitiativeCommand{Operation: "next"}})
	r1Resource(f, "dragon_two", "act", 1)
	checkCommand(t, f, "gm", &request, nil)
	if !ss.CharacterInstances["iska"].hasAddressedEffect("source_immunity", ActionInstanceRef{CharacterID: "dragon_two"}) ||
		ss.CharacterInstances["iska"].hasAddressedEffect("source_immunity", dragon) || f.rng.next != 4 {
		t.Fatal("the two dragons share protection", f.rng.next)
	}
	r1Resource(f, "dragon_two", "act", 1)
	checkCommand(t, f, "gm", &request, nil)
	if f.rng.next != 5 || ss.CharacterInstances["dragon_two"].ResourceCurrent["act"].Integer() != 0 ||
		ss.CharacterInstances["iska"].hasAddressedEffect("source_charm", ActionInstanceRef{CharacterID: "dragon_two"}) {
		t.Fatal("immunity must block the effect, without refunding the attempt")
	}
	c := ss.CharacterInstances["iska"]
	c.TimedEffects = slices.DeleteFunc(slices.Clone(c.TimedEffects), func(e TimedEffect) bool {
		return e.EffectID == "source_charm" && e.Source == other
	})
	for i := range c.TimedEffects {
		if c.TimedEffects[i].EffectID == "source_charm" && c.TimedEffects[i].Source == dragon {
			c.TimedEffects[i].RemainingMS = 1
		}
	}
	ss.CharacterInstances[c.ID] = c
	ss.CombatSceneID = ""
	now := time.Now()
	ss.trackTimedCharacter(c.ID, now)
	batch := effectClockBatch{ss: ss}
	if err := batch.advanceReal(now.Add(2*time.Millisecond), false, false); err != nil ||
		ss.CharacterInstances[c.ID].hasAddressedEffect("source_charm", dragon) {
		t.Fatal("expired charm still restricts its source", err)
	}
	if _, err := r1Prepare(f, "alice", &attack, nil); err != nil {
		t.Fatal("removed charm still restricts its source", err)
	}
	request.CharacterID, request.ActorTokenID = "dragon_demo", "dragon-a"
	f.rng.next, f.rng.values = 0, []int{0, 0, 19}
	for _, want := range []int{1, 1, 0} {
		checkCommand(t, f, "gm", &request, nil)
		count := 0
		for _, effect := range ss.CharacterInstances["iska"].TimedEffects {
			if effect.Source == dragon && effect.EffectID == "source_charm" {
				count++
			}
		}
		if count != want {
			t.Fatal("a repeated gaze left a duplicate or obsolete restriction", count, want)
		}
	}
}

func TestAddressedDNDNeighborAtRoll(t *testing.T) {
	f := newDiceCommandFixture(t)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	rs := loadWorkingDND(t, f)
	for _, tc := range []struct {
		name       string
		manual     bool
		move, hide bool
		wantDice   int
	}{
		{name: "exactly five feet", wantDice: 2},
		{name: "hidden", hide: true, wantDice: 1},
		{name: "moved before confirmation", manual: true, move: true, wantDice: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r1Install(t, f, rs, "wolf", "iska")
			placeConditionToken(f, "token-a", "wolf", "alice", 50, 60)
			placeConditionToken(f, "victim", "iska", "bob", 52, 60)
			ally := placeConditionToken(f, "ally", "skeleton", "gm", 57, 60)
			ally.Hidden = tc.hide
			f.sceneA.Tokens[ally.ID] = ally
			setupConditionMap(f)
			f.session.CombatSettings.ActionRollMode = "automatic"
			if tc.manual {
				f.session.CombatSettings.ActionRollMode = "manual"
			}
			f.rng.values = []int{0, 1}
			req := ActionExecutionRequest{CharacterID: "wolf", ActorTokenID: "token-a", ActionID: "bite",
				Target: &ActionInstanceRef{CharacterID: "iska"}, TargetTokenID: "victim", ModeID: "use"}
			p := checkCommand(t, f, "alice", &req, nil)
			if tc.move {
				if p.Status != "waiting" || f.rng.next != 0 {
					t.Fatal("the manual roll started early", p.Status, f.rng.next)
				}
				ally.X += .01
				f.sceneA.Tokens[ally.ID] = ally
				setupConditionMap(f)
				p = checkCommand(t, f, "alice", nil, checkReply(t, checkViewFor(f, p, "alice"), "", ""))
			}
			if p.Status != "completed" || f.rng.next != tc.wantDice {
				t.Fatal("unexpected attack dice", p.Status, f.rng.next)
			}
		})
	}
}

func TestAddressedDNDSneakKeepsAcceptedNeighbor(t *testing.T) {
	f := newDiceCommandFixture(t)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	rs := loadWorkingDND(t, f)
	r1Install(t, f, rs, "iska", "skeleton")
	placeConditionToken(f, "token-a", "iska", "alice", 50, 60)
	placeConditionToken(f, "victim", "skeleton", "bob", 52, 60)
	ally := placeConditionToken(f, "ally", "mira", "gm", 57, 60)
	setupConditionMap(f)
	f.session.CombatSettings.ActionRollMode = "manual"
	f.rng.values = []int{16, 2, 4}
	p := checkCommand(t, f, "alice", workingWeaponRequest(weaponCases[0]), nil)
	attack := checkReply(t, checkViewFor(f, p, "alice"), "", "")
	p = checkCommand(t, f, "alice", nil, attack)
	if f.rng.next != 1 || activeActionProgress(p).StepID != "damage" {
		t.Fatal("expected a confirmed hit and just the ordinary damage roll", f.rng.next, activeActionProgress(p).StepID)
	}
	ally.X += 1
	f.sceneA.Tokens[ally.ID] = ally
	setupConditionMap(f)
	if _, err := r1Prepare(f, "alice", nil, attack); err == nil || f.rng.next != 1 {
		t.Fatal("old input replayed the attack")
	}
	p = checkCommand(t, f, "alice", nil, checkReply(t, checkViewFor(f, p, "alice"), "", ""))
	if p.Status != "completed" || f.rng.next != 3 {
		t.Fatal("the already accepted hit lost its extra d6", p.Status, f.rng.next)
	}
}

func TestAddressedDeviceArea(t *testing.T) {
	ss, member, scene := spatialFixture(t)
	source := r1Read(t, "testdata/diagnostics/spatial.toml")
	source = strings.Replace(source, "[effect.blind]", "[effect.blind]\nblocked_by = 'effect.protection'", 1)
	source = strings.Replace(source, `application = ["character", "area", "action"]`, `application = ["area", "action"]`, 1)
	source = strings.Replace(source, `actions = ["action.flashbang"]`, `actions = ["action.flashbang", "action.protect", "action.direct"]`, 1)
	const item = `{id="flash-1", object="object.flash", equipped=true},`
	source = strings.Replace(source, item, item+"\n "+strings.Replace(item, "flash-1", "flash-2", 1), 1)
	source += `

[effect.protection]
application = ["action"]
target = "stat.sight"
formula = "target"
priority = 2

[action.protect]
target = "select(character)"
grant = { effect = "effect.protection", duration = 30 }

[action.direct]
target = "select(character)"
target_when = "NOT target.effect.protection.from_source"
grant = { effect = "effect.blind", duration = 12 }
`
	rules, err := ParseRulesetTOML([]byte(source))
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
	direct := ActionExecutionRequest{CharacterID: "hero", ActorTokenID: "a", SourceID: "flash-1", ActionID: "protect",
		Target: &ActionInstanceRef{CharacterID: "other"}, TargetTokenID: "t"}
	result, err := ExecuteRulesetAction(ss, scene.ID, member, direct, nil)
	if err != nil {
		t.Fatal(err)
	}
	ss.CharacterInstances["other"] = result.Plan.replacements["other"]
	direct.ActionID = "direct"
	if _, err := ExecuteRulesetAction(ss, scene.ID, member, direct, nil); !errors.Is(err, errActionTargetRejected) {
		t.Fatal("addressed item protection did not reach target_when", err)
	}
	for _, id := range []string{"flash-1", "flash-2"} {
		area := ActionExecutionRequest{CharacterID: "hero", ActorTokenID: "a", SourceID: id, ActionID: "flashbang",
			Point: &ActionMapPoint{FloorID: firstFloorID(scene), ScenePoint: geom.ScenePoint{X: 50}}}
		result, err := ExecuteRulesetAction(ss, scene.ID, member, area, nil)
		if err != nil {
			t.Fatal(err)
		}
		recipient := result.Plan.replacements["other"]
		got := recipient.hasAddressedEffect("blind", ActionInstanceRef{CharacterID: "hero", ItemID: id})
		if got != (id == "flash-2") {
			t.Fatal("incorrect protection near the control point", id, got)
		}
		if c := result.Plan.replacements["hero"]; len(c.Inventory) != 3 {
			t.Fatal("a legal grenade throw must still consume exactly one item")
		}
	}
}

func TestAddressedV5Condition(t *testing.T) {
	ss, member := executorSession(t)
	other := ss.Scenes["arena"].Tokens["t"]
	other.ID, other.CharacterInstanceID = "victim", "victim"
	ss.Scenes["arena"].Tokens[other.ID] = other
	second := ss.Scenes["arena"].Tokens["a"]
	second.ID, second.CharacterInstanceID = "second", "goblin"
	ss.Scenes["arena"].Tokens[second.ID] = second
	rules, err := ParseRulesetTOML([]byte(`
[stat.willpower]
resource = true
default = 2

[stat.influence]
default = false

[effect.ward]
application = ["action"]
target = "stat.influence"
formula = "target"

[effect.commanded]
application = ["action"]
target = "stat.influence"
formula = "true"
priority = 1
blocked_by = "effect.ward"

[action.grant_ward]
target = "select(character)"
grant = { effect = "effect.ward", duration = 30 }

[action.discipline]
target = "select(character)"
cost = { willpower = 1 }
roll = "1d10"
outcomes = [{ id = "success", name = "Success", when = "roll >= 6", grant = { effect = "effect.commanded", duration = 60 } }]

[character.hero]
name = "Vampire"
actions = ["action.grant_ward", "action.discipline"]

[character.goblin]
name = "Vampire"
actions = ["action.grant_ward", "action.discipline"]

[character.victim]
name = "Mortal"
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
	rebuildCharacterReferences(ss)
	req := ActionExecutionRequest{CharacterID: "hero", ActionID: "grant_ward", Target: &ActionInstanceRef{CharacterID: "victim"}}
	out, err := ExecuteRulesetAction(ss, "arena", member, req, nil)
	if err != nil {
		t.Fatal(err)
	}
	ss.CharacterInstances["victim"] = out.Plan.replacements["victim"]
	req.ActionID = "discipline"
	for _, actor := range []string{"hero", "goblin"} {
		req.CharacterID = actor
		rng := &deterministicDiceRNG{values: []int{9}, failAt: -1}
		out, err := ExecuteRulesetAction(ss, "arena", member, req, rng)
		if err != nil {
			t.Fatal(err)
		}
		if len(out.Payment) != 1 || out.Payment[0].After.Integer() != 1 || rng.next != 1 {
			t.Fatal("resistance changed the cost of a legal attempt", actor)
		}
		recipient := out.Plan.replacements["victim"]
		if recipient.hasAddressedEffect("commanded", ActionInstanceRef{CharacterID: actor}) != (actor == "goblin") {
			t.Fatal("the ward must apply only to the original vampire", actor)
		}
	}
}

const conditionBrowserSetup = `
 const q=s=>document.querySelector(s);
 const wait=async(fn,label)=>{
  for(let i=0;i<200;i++){
   const found=fn();if(found)return found;
   await new Promise(resolve=>setTimeout(resolve,50));
  }
  throw Error(label+' '+[...document.querySelectorAll('.token-row')].map(r=>r.innerText).join('|')+' '+(q('.rollbox')?.innerText||q('.character-action-target-prompt:not([hidden])')?.innerText||document.body.innerText).slice(-600));
 };
 const click=async selector=>(await wait(()=>q(selector),selector)).click();
 await click('#resumeList button');
 const scene=await wait(()=>[...document.querySelectorAll('.scene-card')].find(card=>card.textContent.includes('Scene A'))?.querySelector('.primary'),'Scene A');
 scene.click();
 await wait(()=>!q('#workspace').hidden,'map');
 const select=async name=>{
  if(q('#bestiaryToggle')?.offsetWidth){
   await click('#bestiaryToggle');
   await click('button[data-tab="scene"]');
   const card=await wait(()=>[...document.querySelectorAll('[data-card]')].find(card=>card.getAttribute('aria-label')===name),name);
   card.dispatchEvent(new KeyboardEvent('keydown',{key:'Enter',bubbles:true}));
  }else{
   const row=await wait(()=>[...document.querySelectorAll('.token-row')].find(row=>row.textContent.includes(name)),name);
   row.querySelector('.token-row-main').click();
  }
  await click('#characterLayoutTabs [data-tab-id="actions"]');
 };
 const action=async (id,section)=>{
  const card=await wait(()=>{
   const card=q('#characterLayoutContent [data-action-id="'+id+'"] .character-source-roll-content');
   if(card)return card;
   const tab=[...document.querySelectorAll('.character-action-section-tabs [role="tab"]')].find(tab=>tab.textContent.includes(section));
   if(tab?.getAttribute('aria-selected')==='false')tab.click();
  },id);
  await click('#characterCenter');
  card.click();
  await wait(()=>q('.character-action-target-prompt:not([hidden])'),'target prompt');
 };
 let pointer=70;
 const pick=async (x,y)=>{
  const view=await wait(()=>JSON.parse(localStorage.getItem(Object.keys(localStorage).find(k=>k.startsWith('atlas-viewport-v1/')))||'null'),'viewport');
  const board=q('#board'),rect=board.getBoundingClientRect();
  const clientX=rect.left+q('#workspace').getBoundingClientRect().width/2+(x-view.cx)*view.scale;
  const clientY=rect.top+rect.height/2+(y-view.cy)*view.scale;
  board.dispatchEvent(new PointerEvent('pointerdown',{bubbles:true,cancelable:true,button:0,pointerId:++pointer,clientX,clientY}));
 };
 `

func TestBrowserAddressedDND(t *testing.T) {
	chrome := os.Getenv("ATLAS_CHROME")
	if chrome == "" {
		t.Skip("set ATLAS_CHROME for real browser checks")
	}
	f := newDiceCommandFixture(t)
	f.server.mu.Lock()
	rs := loadWorkingDND(t, f)
	reg := r1Install(t, f, rs, "dragon_demo", "iska")
	preset := reg.Presets["dragon_demo"]
	second, err := reg.newCharacterInstance("dragon_two", &preset)
	if err != nil {
		t.Fatal(err)
	}
	second.Name = "Второй дракон"
	f.session.CharacterInstances[second.ID] = second
	for _, token := range []Token{
		placeConditionToken(f, "token-a", "dragon_demo", "gm", 350, 200),
		placeConditionToken(f, "victim", "iska", "alice", 420, 200),
		placeConditionToken(f, "second", "dragon_two", "gm", 490, 200),
	} {
		token.Size = 30
		if token.ID == "victim" {
			token.Name = "Иска, разведчица пограничной заставы у Серебряного перевала"
		}
		f.sceneA.Tokens[token.ID] = token
	}
	setupConditionMap(f)
	f.sceneA.MapTools.Calibration.MetersPerUnit = .03
	f.sceneA.Initiative.Entries = []maptools.InitiativeEntry{{TokenID: "token-a", Score: 20}, {TokenID: "victim", Score: 15}, {TokenID: "second", Score: 10}}
	f.server.command(f.session, dndPeer(f.session, f.sceneA, "gm", "token-a"), Command{Type: "initiativeUpdate", Client: "initiative", Seq: 1,
		SceneID: f.sceneA.ID, InitiativeCommand: &maptools.InitiativeCommand{Operation: "start"}})
	f.session.CombatSettings.ActionRollMode = "manual"
	f.rng.values = []int{0, 0}
	f.server.mu.Unlock()

	gm, _, closeGM := openRulesetBrowser(t, chrome, f.host.URL, f.gm)
	defer closeGM()
	if got := gm.eval(`(async()=>{` + conditionBrowserSetup + `
  await select('Учебный дракон');
  await action('dragon_charm','Тактика');
  await pick(420,200);
  await wait(()=>q('.character-action-target-prompt').hidden,'target confirmed');
  await click('#characterClose');
  await wait(()=>q('.rollbox')?.innerText.includes('Взгляд · Мудрость'),'GM sees the listener check');
  for(const label of ['Бросок цели','Бросить за цель','Оплачено']){
   if(!q('.rollbox').innerText.includes(label))throw Error(q('.rollbox').innerText);
  }
  window.dragonWait=wait;
  return true;
 })()`); string(got) != "true" || len(gm.Errors) > 0 {
		t.Fatal("GM check", string(got), gm.Errors)
	}
	page, _, closeBrowser := openRulesetBrowser(t, chrome, f.host.URL, f.alice)
	defer closeBrowser()
	page.call("Emulation.setDeviceMetricsOverride", map[string]any{"width": 900, "height": 700, "deviceScaleFactor": 1, "mobile": false})
	run := func(script string) {
		t.Helper()
		if result := page.eval("(async()=>{" + script + ";return true})()"); string(result) != "true" || len(page.Errors) > 0 {
			t.Fatalf("addressed action in browser: %s, %v", result, page.Errors)
		}
	}
	capture := func(page *profileCDP, name string) {
		if dir := os.Getenv("ATLAS_61_SCREENSHOTS"); dir != "" {
			var shot struct{ Data string }
			if err := json.Unmarshal(page.call("Page.captureScreenshot", map[string]any{"format": "png"}), &shot); err != nil {
				t.Fatal(err)
			}
			if err := writeScreenshot(filepath.Join(dir, name+".png"), shot.Data); err != nil {
				t.Fatal(err)
			}
		}
	}
	capture(gm, "gm-dragon")
	run(conditionBrowserSetup + `
  await wait(()=>q('.rollbox .choices .primary:not(:disabled)'),'target save');
  if(q('#characterClose')?.offsetWidth)throw Error('character sheet opened for listener');
  for(const label of ['Мудрость','Учебный дракон','Иска','Обязательный спасбросок','без затрат','нельзя атаковать','Автоматический бросок']){
   if(!q('.rollbox').innerText.includes(label))throw Error(q('.rollbox').innerText);
  }
  const box=q('.rollbox');
  if(!box.innerText.includes('Серебряного перевала')||box.scrollWidth>box.clientWidth||box.getBoundingClientRect().bottom>innerHeight)throw Error('long check overflow '+box.innerText);
  await click('.combat-hud-toggle');
  await wait(()=>q('.combat-hud.collapsed .combat-hud-toggle'),'combat folded');
  const fold=q('.rollbox header button');
  fold.click();
  if(q('.rollbox .choices'))throw Error('folded check still has active controls');
  q('.rollbox header button').click();
  const answer=await wait(()=>q('.rollbox .choices .primary:not(:disabled)'),'reopen target save');
  window.addressScene={q,wait,click,select,action,pick,roll:answer};
 `)
	capture(page, "atlas-save")
	run(`
  const {q,wait,click,roll}=window.addressScene;
  roll.click();
  await wait(()=>!q('.rollbox .choices .primary:not(:disabled)'),'save answered');
  await click('#diceJournalToggle');
  await wait(()=>q('#diceJournal')?.textContent.includes('Нельзя атаковать этого дракона'),'failed save in the journal');
  await click('#diceJournalToggle');
 `)
	if got := gm.eval(`(async()=>{
  const end=await window.dragonWait(()=>document.querySelector('.combat-hud-end:not(:disabled)'),'end turn');
  end.click();
  await window.dragonWait(()=>document.querySelector('.combat-hud-turn').textContent.includes('Иска'),'Iska turn');
  return true;
 })()`); string(got) != "true" || len(gm.Errors) > 0 {
		t.Fatal("GM handoff", string(got), gm.Errors)
	}
	run(`
  const {q,wait,select,action,pick}=window.addressScene;
  await wait(()=>q('.combat-hud-turn').textContent.includes('Твой ход'),'player turn');
  await select('Иска');
  await action('weapon_shoot','Атаки');
  await wait(()=>q('.character-action-target-prompt').innerText.includes('Выберите доступную цель'),'server admission list');
  await pick(350,200);
  const prompt=await wait(()=>q('.character-action-target-prompt').innerText.includes('Цель недоступна из-за эффекта')&&q('.character-action-target-prompt'),'specific source refused');
  if(prompt.getBoundingClientRect().right>q('#sceneDock').getBoundingClientRect().left)throw Error('character sheet covers the refusal');
 `)
	capture(page, "atlas-refusal")
	run(`
  const {q,wait,click,pick}=window.addressScene;
  await pick(490,200);
  await wait(()=>q('.character-action-target-prompt').hidden,'other source accepted');
  await click('#characterClose');
  await click('#diceJournalToggle');
  await wait(()=>q('#diceJournal')?.textContent.includes('Второй дракон. Промах'),'ordinary attack against the second dragon');
 `)
	capture(page, "atlas-other")
	if mock := os.Getenv("ATLAS_61_MOCK"); mock != "" {
		page.call("Page.navigate", map[string]any{"url": mock})
		run(`
  const q=s=>document.querySelector(s);
  for(let i=0;i<120&&!q('#example option[value=charm]');i++)await new Promise(r=>setTimeout(r,50));
  const change=(selector,value)=>{const field=q(selector);field.value=value;field.dispatchEvent(new Event('change'));};
  change('#example','charm');
  change('#branch','1');
  const voice=[...document.querySelectorAll('button')].find(button=>button.textContent.includes('Применить голос')&&button.offsetWidth);
  if(!voice)throw Error('reference charm action unavailable');
  voice.click();
  change('#role','1');
  if(q('#characterClose')?.offsetWidth)q('#characterClose').click();
  q('#lab [data-ui=hide]').click();
  const box=q('.rollbox');
  if(!box?.innerText.includes('Сопротивление чарам'))throw Error(box?.innerText);
 `)
		capture(page, "reference-save")
		run(`
  const resist=[...document.querySelectorAll('.rollbox button')].find(button=>button.textContent.includes('Сопротивляться'));
  if(!resist)throw Error('reference save unavailable');
  resist.click();
  if(!document.querySelector('.restr button:disabled')?.innerText.includes('Сирен'))throw Error('reference refusal unavailable');
 `)
		capture(page, "reference-refusal")
	}
}

package server

import (
	"encoding/json"
	"maps"
	"math"
	"os"
	"slices"
	"testing"
	"time"

	"planar/internal/board"
	defs "planar/internal/definition"
	geom "planar/internal/geometry"
	"planar/internal/maptools"
	"planar/internal/rulesource"
)

const extraMovementRules = `
[action.control_push]
name = "Отбрасывание"
target = "select(character)"
range = {formula="8", unit="m"}
movement = {kind="push", distance_m=4, payer="actor"}
cost = {act=1}

[action.control_place]
name = "Перенести союзника"
target = "select(character)"
range = {formula="8", unit="m"}
movement = {kind="place", distance_m=6}
cost = {act=1}
`

const movementHazardRule = `
[effect.control_hazard]
name = "Опасная зона"
application = ["area"]
kind = "periodic"
apply = {path="target.stat.hp.current", formula="max(0, value - 1)"}

`

func addControlMovementRules(t *testing.T, source string) string {
	t.Helper()
	doc, _, err := rulesource.V04Source([]byte(source))
	if err != nil {
		t.Fatalf("parse movement test ruleset: %v", err)
	}
	mage := doc["preset"]["ward_mage"]
	if mage == nil {
		t.Fatal("movement test ruleset is missing preset.ward_mage")
	}
	fields := maps.Clone(mage.Values())
	actions, ok := fields["actions"].([]any)
	if !ok && fields["actions"] != nil {
		t.Fatal("preset.ward_mage.actions must be an array")
	}
	fields["actions"] = append(actions, "action.control_push", "action.control_place")
	preset, err := defs.NewRulesetFields(fields)
	if err != nil {
		t.Fatalf("prepare preset.ward_mage: %v", err)
	}
	updated, err := rewriteMechanicSource(workingDNDPath, source, "preset", "ward_mage", preset)
	if err != nil {
		t.Fatalf("update movement test ruleset: %v", err)
	}
	return updated + extraMovementRules + movementHazardRule
}

func TestActionMovementRules(t *testing.T) {
	for _, scenario := range []string{"ward_push", "control_push", "control_place", "control_arrival", "ward_step"} {
		t.Run(scenario, func(t *testing.T) {
			action := scenario
			if scenario == "control_arrival" {
				action = "control_place"
			}
			f := newDiceCommandFixture(t)
			f.server.mu.Lock()
			defer f.server.mu.Unlock()
			rs := loadWorkingDND(t, f, func(source string) string {
				return addControlMovementRules(t, source)
			})
			reg := r1Install(t, f, rs, "ward_mage", "skeleton")
			ss, scene := f.session, f.sceneA
			caster, target := scene.Tokens["token-a"], scene.Tokens["victim"]
			mage, err := characterStatsForRegistry(ss.CharacterInstances[caster.CharacterInstanceID], reg)
			if err != nil {
				t.Fatalf("prepare ward_mage actions: %v", err)
			}
			for _, id := range []string{"control_push", "control_place"} {
				if !slices.Contains(mage.ActionSources, ActionSource{ActionID: id}) {
					t.Fatalf("movement test setup: ward_mage did not receive %s", id)
				}
			}
			caster.X, caster.Y, caster.Size = 0, 0, 1
			target.X, target.Y, target.Size, target.OwnerIDs = 5, 0, 1, []string{"bob"}
			scene.Tokens[caster.ID], scene.Tokens[target.ID] = caster, target
			anchor := caster
			anchor.ID, anchor.CharacterInstanceID, anchor.X, anchor.Y, anchor.OwnerIDs = "area-source", "bandit", 7, 1.1, []string{"alice"}
			scene.Tokens[anchor.ID] = anchor
			scene.rebuildRuntime()
			rebuildCharacterReferences(ss)
			dndStartCombat(t, f)
			scene.MapTools.Calibration = maptools.MapCalibration{MetersPerUnit: .5, CellSize: 1}
			scene.ObstacleSettings.Collisions = true
			floor := scene.Floors[target.FloorID]
			block := true
			floor.Obstacles = &board.ObstacleGeometry{
				Nodes:    map[string]geom.ScenePoint{"n": {X: 9, Y: -5}, "s": {X: 9, Y: 5}},
				Segments: map[string]board.ObstacleSegment{"wall": {A: "n", B: "s", Kind: "wall", Overrides: board.ObstacleProperties{BlocksMovement: &block}}},
			}
			scene.Floors[floor.ID] = floor
			batch := effectClockBatch{ss: ss, clockTime: time.Now()}
			if err := batch.createManualArea(scene, &manualAreaRequest{
				EffectID: "control_hazard", FloorID: floor.ID, AnchorTokenID: anchor.ID, RadiusMeters: .6,
				Color: "#e2a36e", Visible: true, DurationMS: -1,
				Aura: &auraRule{Trigger: "enter", Combat: "auto", Targets: "all"},
			}, floor.ID, batch.clockTime); err != nil {
				t.Fatal(err)
			}
			req := ActionExecutionRequest{CharacterID: "ward_mage", ActorTokenID: caster.ID, ActionID: action}
			c := ss.CharacterInstances["ward_mage"]
			victimBefore := ss.CharacterInstances[target.CharacterInstanceID]
			victimPreset := reg.Presets[victimBefore.PresetID]
			beforeStats, err := resourceState(victimBefore, &victimPreset, reg)
			if err != nil {
				t.Fatal(err)
			}
			switch action {
			case "ward_step":
				req.ModeID = "use"
				req.Point = &ActionMapPoint{FloorID: floor.ID, ScenePoint: geom.ScenePoint{X: 5, Y: 3}}
			case "ward_push", "control_push", "control_place":
				req.Target = &ActionInstanceRef{CharacterID: target.CharacterInstanceID}
				req.TargetTokenID = target.ID
				if action == "ward_push" {
					req.ModeID = "use"
				}
				if action == "control_place" {
					req.Point = &ActionMapPoint{FloorID: floor.ID, ScenePoint: geom.ScenePoint{X: 12, Y: 0}}
					if scenario == "control_arrival" {
						req.Point.X = 7
					}
				}
			}
			p := dndPeer(ss, scene, "alice", caster.ID)
			cmd := dndActionCommand(ss, scene, "movement", 1, &req)
			remainingBefore, _, err := movementBudget(ss.CharacterInstances[c.ID], reg, "movement")
			if err != nil {
				t.Fatal(err)
			}
			f.server.command(ss, dndPeer(ss, scene, "bob", target.ID), cmd)
			if len(ss.ActionHistory) != 0 {
				t.Fatal("foreign actor executed an action")
			}
			if scenario == "control_place" {
				occupied := target
				occupied.ID, occupied.X, occupied.Hidden = "occupied", 12, true
				scene.Tokens[occupied.ID] = occupied
				scene.rebuildRuntime()
				f.server.command(ss, p, cmd)
				if len(ss.ActionHistory) != 0 || ss.Receipts["alice:movement"].Error != errRuleMovement.Error() {
					t.Fatal("occupied destination disclosed or action completed", ss.Receipts)
				}
				delete(scene.Tokens, occupied.ID)
				scene.rebuildRuntime()
				cmd.Seq++
			}
			if action == "control_push" {
				store := &recordingCampaignStore{campaignStore: f.server.campaignStore(), fail: true}
				f.server.store = store
				f.server.command(ss, p, cmd)
				if store.changes == nil || store.changes.RootActionID == "" {
					t.Fatal("rollback test did not reach action persistence")
				}
				left, _, err := movementBudget(ss.CharacterInstances[c.ID], reg, "movement")
				if err != nil || len(ss.ActionHistory) != 0 || left != remainingBefore || scene.Tokens[target.ID].X != target.X {
					t.Fatal("save failure did not roll back position and payment")
				}
				store.fail = false
			}
			f.server.command(ss, p, cmd)
			if receipt := ss.Receipts["alice:movement"]; receipt.Error != "" || len(ss.ActionHistory) != 1 {
				t.Fatalf("movement rejected: %+v", receipt)
			}
			f.server.command(ss, p, cmd)
			if len(ss.ActionHistory) != 1 {
				t.Fatal("replay committed twice")
			}
			entry := ss.ActionHistory[0]
			move := entry.Movement
			if move == nil || move.Cause.ActorToken != caster.ID {
				t.Fatal("missing confirmed movement")
			}
			if action == "control_place" && scene.Tokens[target.ID].X != req.Point.X {
				t.Fatal("direct placement traced the wall", scene.Tokens[target.ID])
			}
			if action == "ward_step" && scene.Tokens[caster.ID].Y != 3 {
				t.Fatal("self placement did not reach point", scene.Tokens[caster.ID])
			}
			if (action == "ward_push" || action == "control_push") && !(scene.Tokens[target.ID].X < 9 && math.Abs(scene.Tokens[target.ID].X-9) < 1e-5) {
				t.Fatal("forced movement did not stop at wall", scene.Tokens[target.ID])
			}
			left, _, err := movementBudget(ss.CharacterInstances[c.ID], reg, "movement")
			if err != nil {
				t.Fatal(err)
			}
			want := int64(0)
			if action == "control_push" {
				want = 2000
			}
			if got := remainingBefore - left; got != want || move.Paid != want {
				t.Fatalf("distance payment = %d, recorded %d, want %d", got, move.Paid, want)
			}
			victim := ss.CharacterInstances[target.CharacterInstanceID]
			hp := reg.Stats["hp"]
			state, err := resourceState(victim, &victimPreset, reg)
			if err != nil || !hp.IsResource() {
				t.Fatal(err)
			}
			current := state.Resources["hp"].Current.Integer()
			initial := beforeStats.Resources["hp"].Current.Integer()
			if action == "ward_push" || action == "control_push" || scenario == "control_arrival" {
				if current != initial-1 {
					t.Fatalf("crossing caused %d damage, want 1", initial-current)
				}
			} else if current != initial {
				t.Fatalf("direct placement triggered a transit area: %d → %d", initial, current)
			}
			savedFile, err := f.server.campaignStore().Load()
			if err != nil {
				t.Fatal(err)
			}
			saved := savedFile.Sessions[ss.ID]
			if saved == nil || len(saved.ActionHistory) != 1 || saved.ActionHistory[0].Movement == nil ||
				saved.Scenes[scene.ID].Tokens[move.Token].X != move.To.X {
				t.Fatal("confirmed pose or movement fact missing after reload")
			}
			f.server.command(saved, dndPeer(saved, saved.Scenes[scene.ID], "alice", caster.ID), cmd)
			if len(saved.ActionHistory) != 1 || saved.Scenes[scene.ID].Tokens[move.Token].X != move.To.X {
				t.Fatal("replay after reload altered the movement")
			}
		})
	}
}

func TestActionMovementWithoutDND(t *testing.T) {
	f := newDiceCommandFixture(t)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	source := r1Read(t, "testdata/diagnostics/movement.toml") + `
actions = ["action.control_push", "action.control_place"]

[stat.act]
type = "integer"
resource = true
default = 3

[preset.partner]
name = "Partner"
` + extraMovementRules
	rs, err := ParseRulesetTOML([]byte(source))
	if err != nil {
		t.Fatal(err)
	}
	reg := r1Install(t, f, rs, "runner", "partner")
	if reactionFrameSupported(rs.actionPlans["control_push"]) || reactionFrameSupported(rs.actionPlans["control_place"]) {
		t.Fatal("defend cannot resume map-writing actions in a reaction frame")
	}
	ss, scene := f.session, f.sceneA
	actor, partner := scene.Tokens["token-a"], scene.Tokens["victim"]
	actor.X, actor.Y, actor.Size = 0, 0, 1
	partner.X, partner.Y, partner.Size, partner.OwnerIDs = 3, 0, 1, []string{"bob"}
	scene.Tokens[actor.ID], scene.Tokens[partner.ID] = actor, partner
	scene.rebuildRuntime()
	scene.MapTools.Calibration = maptools.MapCalibration{MetersPerUnit: 1, CellSize: 1}
	before, _, err := movementBudget(ss.CharacterInstances["runner"], reg, "movement")
	if err != nil {
		t.Fatal(err)
	}
	req := ActionExecutionRequest{CharacterID: "runner", ActorTokenID: actor.ID, ActionID: "control_push",
		Target: &ActionInstanceRef{CharacterID: "partner"}, TargetTokenID: partner.ID}
	alice := dndPeer(ss, scene, "alice", actor.ID)
	f.server.command(ss, alice, dndActionCommand(ss, scene, "generic", 1, &req))
	req.ActionID = "control_place"
	req.Point = &ActionMapPoint{FloorID: partner.FloorID, ScenePoint: geom.ScenePoint{X: 12}}
	f.server.command(ss, alice, dndActionCommand(ss, scene, "generic", 2, &req))
	after, _, err := movementBudget(ss.CharacterInstances["runner"], reg, "movement")
	if err != nil || len(ss.ActionHistory) != 2 || scene.Tokens[partner.ID].X != 12 || before-after != 4000 ||
		ss.CharacterInstances["runner"].ResourceCurrent["act"].Integer() != 1 {
		t.Fatalf("generic movement: spent=%d, pose=%v, error=%v, receipts=%+v", before-after, scene.Tokens[partner.ID].X, err, ss.Receipts)
	}
}

func pushThroughArea(t *testing.T, combat bool) diceCommandFixture {
	t.Helper()
	f := newDiceCommandFixture(t)
	s, ss, sc := f.server, f.session, f.sceneA
	s.mu.Lock()
	defer s.mu.Unlock()
	rs := loadWorkingDND(t, f, func(src string) string {
		return src + movementHazardRule + `
area_defaults = { radius_meters=0.762, duration_ms=-1, visible=true, aura={trigger="enter", targets="all", combat="auto", outside="auto", continuation="choice"} }
`
	})
	r1Install(t, f, rs, "ward_mage", "skeleton")
	a, target := sc.Tokens["token-a"], sc.Tokens["victim"]
	a.X, a.Y, a.Size = 0, 0, 1
	target.X, target.Y, target.Size, target.OwnerIDs = 5, 0, 1, []string{"bob"}
	target.Name = "Скелет"
	anchor := a
	anchor.ID, anchor.CharacterInstanceID, anchor.X, anchor.Y = "anchor", "bandit", 10, 1.5
	sc.Tokens[a.ID], sc.Tokens[target.ID], sc.Tokens[anchor.ID] = a, target, anchor
	sc.rebuildRuntime()
	rebuildCharacterReferences(ss)
	sc.MapTools.Calibration = maptools.MapCalibration{MetersPerUnit: .3048, CellSize: 5}
	if combat {
		ss.MovementPolicy.SingleSegment = true
		dndStartCombat(t, f)
	}
	var area manualAreaDefaults
	for _, option := range manualAreaOptions(ss) {
		if option.ID == "control_hazard" {
			area = option.Defaults
		}
	}
	b := effectClockBatch{ss: ss, clockTime: time.Now()}
	if err := b.createManualArea(sc, &manualAreaRequest{
		EffectID: "control_hazard", FloorID: a.FloorID, AnchorTokenID: anchor.ID, RadiusMeters: area.RadiusMeters,
		Color: area.Color, Visible: area.Visible, DurationMS: area.DurationMS, Aura: area.Aura,
	}, a.FloorID, b.clockTime); err != nil {
		t.Fatal(err)
	}
	req := &ActionExecutionRequest{ActorTokenID: a.ID, CharacterID: a.CharacterInstanceID, ActionID: "ward_push", ModeID: "use",
		Target: &ActionInstanceRef{CharacterID: target.CharacterInstanceID}, TargetTokenID: target.ID}
	author := dndPeer(ss, sc, "alice", a.ID)
	s.command(ss, author, dndActionCommand(ss, sc, "push", 1, req))
	if err := ss.Receipts["alice:push"].Error; err != "" {
		t.Fatal(err)
	}
	if err := validateManeuvers(ss); err != nil {
		t.Fatal(err)
	}
	return f
}

func TestActionMovementChoice(t *testing.T) {
	for _, mode := range []string{"continue", "stop", "realtime"} {
		t.Run(mode, func(t *testing.T) {
			combat := mode != "realtime"
			f := pushThroughArea(t, combat)
			s, ss, sc := f.server, f.session, f.sceneA
			s.mu.Lock()
			defer s.mu.Unlock()
			target := sc.Tokens["victim"]
			author := dndPeer(ss, sc, "alice", "token-a")
			end := 15.
			if combat {
				m := sc.Maneuver
				if m == nil || !m.Choice || sc.Tokens[target.ID].X != 8 {
					t.Fatal("expected a choice at the first contact", sc.Tokens[target.ID].X)
				}
				s.expireCombatManeuver(ss, time.Now())
				if sc.Maneuver != m {
					t.Fatal("lost the author's choice for another owner's target")
				}
				view := projectManeuver(ss, sc, author, nil)
				if view == nil || !view.CanResume || view.CanCancel || view.Name != "Толчок рубежа" || view.TargetName != target.Name || view.Route == nil {
					t.Fatalf("ambiguous continuation for author: %+v", view)
				}
				if projectManeuver(ss, sc, dndPeer(ss, sc, "bob", target.ID), nil) != nil {
					t.Fatal("target owner received the author's decision")
				}
				answer := Command{Type: "maneuverAnswer", Client: "resume", Seq: 1, SceneID: sc.ID, BattleContext: ss.combatContext(),
					ManeuverAnswer: &maneuverAnswer{ID: m.ID, Version: m.Version, Step: m.step(), Choice: mode}}
				s.command(ss, dndPeer(ss, sc, "bob", target.ID), answer)
				if sc.Maneuver != m || ss.Receipts["bob:resume"].Error == "" {
					t.Fatal("target owner answered for the author")
				}
				revision := sc.Tokens[target.ID].TransitionRevision
				s.command(ss, author, answer)
				s.command(ss, author, answer)
				if mode == "stop" {
					end = 8
				}
				if err := ss.Receipts["alice:resume"].Error; err != "" {
					t.Fatal(err)
				}
				if paid, ok := ss.CharacterInstances["ward_mage"].ResourceCurrent["act"]; !ok || paid.Integer() != 0 {
					t.Fatal("expected the mage to spend its action exactly once")
				}
				if len(sc.Initiative.MovementUsed) != 0 || sc.Tokens[target.ID].TransitionRevision < revision {
					t.Fatal("push consumed ordinary movement or restored a stale pose revision", sc.Initiative.MovementUsed, revision, sc.Tokens[target.ID].TransitionRevision)
				}
			}
			if sc.Maneuver != nil || sc.Tokens[target.ID].X != end || ss.CharacterInstances["skeleton"].ResourceCurrent["hp"].Integer() != 12 {
				t.Fatal("unexpected end of push", sc.Tokens[target.ID].X, ss.CharacterInstances["skeleton"].ResourceCurrent, ss.Receipts["alice:resume"].Error)
			}
		})
	}
}

func TestWorkingDNDWhispersRetreat(t *testing.T) {
	f := newDiceCommandFixture(t)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	rs := loadWorkingDND(t, f)
	reg := r1Install(t, f, rs, "linn", "skeleton")
	ss, scene := f.session, f.sceneA
	actor, target := scene.Tokens["token-a"], scene.Tokens["victim"]
	actor.X, actor.Y, actor.Size = 0, 0, 1
	target.X, target.Y, target.Size, target.OwnerIDs = 10, 0, 1, []string{"bob"}
	scene.Tokens[actor.ID], scene.Tokens[target.ID] = actor, target
	scene.rebuildRuntime()
	dndStartCombat(t, f)
	f.rng.values = []int{0, 0, 1, 2}
	cast := &ActionExecutionRequest{CharacterID: "linn", ActorTokenID: actor.ID, ActionID: "whispers", ModeID: "use",
		Target: &ActionInstanceRef{CharacterID: "skeleton"}, TargetTokenID: target.ID}
	f.server.command(ss, dndPeer(ss, scene, "alice", actor.ID), dndActionCommand(ss, scene, "cast", 1, cast))
	if receipt := ss.Receipts["alice:cast"]; receipt.Error != "" || f.rng.next != 4 || scene.Tokens[target.ID].X != target.X {
		t.Fatalf("whispers failed or moved its target before the GM decision: %+v, rolls=%d", receipt, f.rng.next)
	}
	character := ss.CharacterInstances["skeleton"]
	preset := reg.Presets[character.PresetID]
	before, err := resourceState(character, &preset, reg)
	if err != nil {
		t.Fatal(err)
	}
	bob := dndPeer(ss, scene, "bob", target.ID)
	retreat := &ActionExecutionRequest{CharacterID: "skeleton", ActorTokenID: target.ID, ActionID: "whispers_retreat", ModeID: "use",
		Point: &ActionMapPoint{FloorID: target.FloorID, ScenePoint: geom.ScenePoint{X: 20}}}
	f.server.command(ss, bob, dndActionCommand(ss, scene, "retreat", 1, retreat))
	if ss.Receipts["bob:retreat"].Error == "" {
		t.Fatal("retreat was available before GM granted it")
	}
	grant := Command{
		Type: "characterActionAdd", Client: "grant-retreat", Seq: 1, SceneID: scene.ID, CharacterID: "skeleton", ActionID: "whispers_retreat",
	}
	gm := dndPeer(ss, scene, "gm", actor.ID)
	f.server.command(ss, gm, grant)
	if ss.Receipts["gm:grant-retreat"].Error == "" {
		t.Fatal("grant should require the existing history confirmation")
	}
	grant.Seq++
	grant.CombatBoundary = &combatRequest{Epoch: ss.battle.Epoch, Version: ss.battle.Version}
	f.server.command(ss, gm, grant)
	if receipt := ss.Receipts["gm:grant-retreat"]; receipt.Error != "" {
		t.Fatalf("GM could not grant retreat: %+v", receipt)
	}
	f.server.command(ss, bob, dndActionCommand(ss, scene, "retreat", 2, retreat))
	after, err := resourceState(ss.CharacterInstances["skeleton"], &preset, reg)
	if err != nil || ss.Receipts["bob:retreat"].Error != "" || scene.Tokens[target.ID].X != 20 ||
		before.Resources["reaction"].Current.Integer()-after.Resources["reaction"].Current.Integer() != 1 ||
		before.Resources["movement"].Current != after.Resources["movement"].Current {
		t.Fatalf("manual retreat did not spend one reaction: %v, receipts=%+v", err, ss.Receipts)
	}
}

func TestWorkingDNDAllosaurusRunUp(t *testing.T) {
	f := newDiceCommandFixture(t)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	reg := r1Install(t, f, loadWorkingDND(t, f), "allosaurus", "skeleton")
	ss, scene := f.session, f.sceneA
	actor, target := scene.Tokens["token-a"], scene.Tokens["victim"]
	actor.X, actor.Y, actor.OwnerIDs, target.X, target.Y = 5, 0, nil, 40, 0
	scene.Tokens[actor.ID], scene.Tokens[target.ID] = actor, target
	scene.rebuildRuntime()
	dndStartCombat(t, f)
	before, _, err := movementBudget(ss.CharacterInstances["allosaurus"], reg, "movement")
	if err != nil {
		t.Fatal(err)
	}
	cmd := movementCommand(scene, actor, 1, 35, 0)
	cmd.BattleContext = ss.combatContext()
	f.server.command(ss, dndPeer(ss, scene, "gm", actor.ID), cmd)
	after, _, err := movementBudget(ss.CharacterInstances["allosaurus"], reg, "movement")
	if err != nil || ss.Receipts["gm:movement"].Error != "" || scene.Tokens[actor.ID].X != 35 || before-after != 9144 || len(ss.ActionHistory) != 0 {
		t.Fatalf("ordinary 30-foot segment: spent=%d, pose=%v, error=%v, receipt=%+v", before-after, scene.Tokens[actor.ID].X, err, ss.Receipts["gm:movement"])
	}
}

func TestBrowserActionMovementChoice(t *testing.T) {
	chrome := os.Getenv("ATLAS_CHROME")
	if chrome == "" {
		t.Skip("set ATLAS_CHROME for real browser checks")
	}
	f := pushThroughArea(t, true)
	runRulesetBrowser(t, chrome, f.host.URL, f.alice, `async () => {
 const q=s=>document.querySelector(s);
 const wait=async fn=>{
  for(let i=0;i<130;i++){const value=fn();if(value)return value;await new Promise(r=>setTimeout(r,40));}
  throw Error(document.body.innerText.slice(0,500));
 };
 (await wait(()=>q('#resumeList button'))).click();
 (await wait(()=>q('.scene-card .primary'))).click();
 const box=await wait(()=>q('.rollbox .choices')?.closest('.rollbox'));
 const buttons=[...box.querySelectorAll('.choices button')];
 if(!q('#characterPanel').hidden||!box.innerText.includes('Толчок рубежа')||!box.innerText.includes('Скелет')||
    buttons.map(b=>b.innerText).join('|')!=='Продолжить путь|Остановиться'||q('.action-progress-card'))throw Error(box.innerText);
 buttons[0].click();
 await wait(()=>!q('.rollbox .choices'));
 return true;
}`)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	if f.sceneA.Maneuver != nil || f.sceneA.Tokens["victim"].X != 15 {
		t.Fatal("continuation from the HUD did not reach the endpoint")
	}
}

func TestBrowserActionMovement(t *testing.T) {
	chrome := os.Getenv("ATLAS_CHROME")
	if chrome == "" {
		t.Skip("set ATLAS_CHROME for real browser checks")
	}
	f := newDiceCommandFixture(t)
	gm := post(t, f.host.URL+"/api/sessions", map[string]string{"name": "Movement 4.1"})
	player := post(t, f.host.URL+"/api/join", map[string]string{"session": gm["session"], "invite": gm["invite"], "name": "Player"})
	other := post(t, f.host.URL+"/api/join", map[string]string{"session": gm["session"], "invite": gm["invite"], "name": "Target"})
	importSpecZIP(t, f.host.URL, gm, plainZIP(t, workingDNDEntries(t)))
	ws := dialRaw(t, f.host.URL, gm)
	defer ws.Close()
	var scenes []SceneSummary
	if err := json.Unmarshal(read(t, ws, "campaignSnapshot")["scenes"], &scenes); err != nil || len(scenes) != 1 {
		t.Fatalf("campaign scenes: %+v, %v", scenes, err)
	}
	scene := scenes[0].ID
	subscribeDiceScene(t, ws, scene)
	f.server.mu.Lock()
	ss := f.server.sessions[gm["session"]]
	ss.Scenes[scene].MapTools.Calibration = maptools.MapCalibration{MetersPerUnit: .0254, CellSize: 60}
	owner, targetOwner := ss.Keys[player["key"]], ss.Keys[other["key"]]
	f.server.mu.Unlock()
	for i, entry := range []struct {
		preset, owner string
		x             float64
	}{{"ward_mage", owner, 300}, {"skeleton", targetOwner, 400}, {"ward_mage", targetOwner, 700}} {
		sendCommand(t, ws, Command{Type: "create", Client: "movement", Seq: uint64(i + 1), SceneID: scene, PresetID: entry.preset,
			Token: Token{X: entry.x, Y: 200, Size: 45, Opacity: 1, Color: "#ffffff", OwnerIDs: []string{entry.owner}, Hidden: i == 2}})
		if msg := read(t, ws, "ack"); string(msg["error"]) != `""` {
			t.Fatalf("place %s: %s", entry.preset, msg)
		}
	}
	page, seed, closeBrowser := openRulesetBrowser(t, chrome, f.host.URL, player)
	defer closeBrowser()
	page.call("Emulation.setDeviceMetricsOverride", map[string]any{"width": 1000, "height": 800, "deviceScaleFactor": 1, "mobile": false})
	if result := page.eval("(" + browserActionMovement + ")(" + string(seed) + ")"); string(result) != "true" || len(page.Errors) > 0 {
		t.Fatalf("Movement in browser: %s; exceptions: %v", result, page.Errors)
	}
	// Read the projection as the GM after both player commands have committed.
	region := SceneRegion{Left: 0, Top: 0, Right: 800, Bottom: 500}
	if err := ws.WriteJSON(Command{Type: "view", SceneID: scene, Region: &region}); err != nil {
		t.Fatal(err)
	}
	var tokens map[string]Token
	if err := json.Unmarshal(read(t, ws, "snapshot")["tokens"], &tokens); err != nil || len(tokens) != 3 {
		t.Fatalf("GM projection: %+v, %v", tokens, err)
	}
	var acting, otherMage Token
	for _, token := range tokens {
		if token.Name == "Скелет" && token.X <= 400 {
			t.Fatalf("GM sees stale pose: %+v", token)
		}
		if token.Name == "Маг рубежа" {
			if token.Hidden {
				otherMage = token
			} else {
				acting = token
			}
		}
	}
	if acting.Y <= 200 || otherMage.X != 700 || otherMage.Y != 200 || acting.CharacterInstanceID == otherMage.CharacterInstanceID {
		t.Fatal("expected independent mage instances", acting, otherMage)
	}
	runRulesetBrowser(t, chrome, f.host.URL, gm, browserGMActionMovement)
}

const browserGMActionMovement = `async () => {
 const query=selector=>document.querySelector(selector);
 const wait=async (find,label)=>{
  for(let i=0;i<200;i++){
   const result=find();if(result)return result;
   await new Promise(resolve=>setTimeout(resolve,50));
  }
  throw Error(label);
 };
 (await wait(()=>query('#resumeList button'),'GM campaign')).click();
 (await wait(()=>query('.scene-card .primary'),'GM scene')).click();
 (await wait(()=>query('#bestiaryToggle:not([hidden])'),'GM bestiary')).click();
 const grouping=await wait(()=>query('#bestiaryMount select[data-ui="group"]'),'GM bestiary grouping');
 grouping.value='flat';
 grouping.dispatchEvent(new Event('change',{bubbles:true}));
 (await wait(()=>query('#bestiaryMount [data-card][aria-label="Маг рубежа"]'),'GM bestiary card')).click();
 (await wait(()=>query('#bestiaryMount [data-act="sheet"]'),'GM open sheet')).click();
 (await wait(()=>query('#characterLayoutTabs [data-tab-id="actions"]'),'GM actions')).click();
 const move=await wait(()=>{
  const found=query('#characterLayoutContent [data-action-id="ward_step"] button.character-source-roll-content');
  if(found)return found;
  const tab=[...document.querySelectorAll('.character-action-section-tabs [role="tab"]')].find(t=>t.textContent.includes('Тактика'));
  if(tab?.getAttribute('aria-selected')==='false')tab.click();
 },'GM placement card');
 move.click();
 const prompt=await wait(()=>query('.character-action-target-prompt:not([hidden])'),'GM placement prompt');
 if(!prompt.textContent.includes('Esc'))throw Error('missing cancel hint');
 document.dispatchEvent(new KeyboardEvent('keydown',{key:'Escape',code:'Escape',bubbles:true}));
 await wait(()=>prompt.hidden,'GM map selection cancelled');
 return true;
}`

const browserActionMovement = `async () => {
 const received=[],observed=new WeakSet(),send=WebSocket.prototype.send;
 WebSocket.prototype.send=function(data){
  if(!observed.has(this)){
   observed.add(this);this.addEventListener('message',e=>{try{received.push(JSON.parse(e.data));}catch{}});
  }
  return send.call(this,data);
 };
 const query=selector=>document.querySelector(selector);
 const wait=async (find,label)=>{
  for(let i=0;i<200;i++){
   const result=find();if(result)return result;
   await new Promise(resolve=>setTimeout(resolve,50));
  }
  throw Error(typeof label==='function'?label():label);
 };
 const click=async selector=>(await wait(()=>query(selector),selector)).click();
 await click('#resumeList button');
 await click('.scene-card .primary');
 const mage=await wait(()=>[...document.querySelectorAll('.token-row')].find(row=>row.textContent.includes('Маг рубежа')),'mage token');
 mage.querySelector('.token-row-main').click();
 await click('#characterLayoutTabs [data-tab-id="actions"]');
 const card=id=>query('#characterLayoutContent [data-action-id="'+id+'"]');
 await wait(()=>{
  const found=card('ward_step');if(found)return found;
  const tab=[...document.querySelectorAll('.character-action-section-tabs [role="tab"]')].find(tab=>tab.textContent.includes('Тактика'));
  if(tab?.getAttribute('aria-selected')==='false')tab.click();
 },'movement cards');
 await click('#characterCenter');
 const target=await wait(()=>received.flatMap(m=>Object.values(m.tokens||m.state?.tokens||{})).find(t=>t.name==='Скелет'),'visible target');
 const view=await wait(()=>JSON.parse(localStorage.getItem(Object.keys(localStorage).find(key=>key.startsWith('atlas-viewport-v1/')))||'null'),'saved map center');
 const board=query('#board'),rect=board.getBoundingClientRect();
 const map=(x,y)=>board.dispatchEvent(new PointerEvent('pointerdown',{bubbles:true,cancelable:true,button:0,pointerId:71,
  clientX:rect.left+query('#workspace').getBoundingClientRect().width/2+(x-view.cx)*view.scale,
  clientY:rect.top+rect.height/2+(y-view.cy)*view.scale}));
 const prompt=()=>query('.character-action-target-prompt:not([hidden])');
 const control=card('ward_step').querySelector('button.character-source-roll-content');
 if(!control||control.disabled)throw Error('placement unavailable');
 control.click();
 await wait(()=>prompt()?.textContent.includes('место назначения'),'placement prompt');
 map(target.x,target.y);
 await wait(()=>prompt(),'occupied point keeps selection');
 if(received.some(m=>m.type==='actionEvent'&&m.actionId==='ward_step'))throw Error('occupied point committed');
 map(350,245);
 await wait(()=>!prompt(),()=> 'destination submitted: '+JSON.stringify(received.slice(-4)));
 await wait(()=>received.some(m=>m.type==='ack'&&m.action?.actionId==='ward_step'&&!m.error),
  ()=> 'placement receipt: '+JSON.stringify(received.filter(m=>m.type==='ack').slice(-2)));
 await click('#characterLayoutContent [data-action-id="ward_push"] button.character-source-roll-content');
 await wait(()=>prompt()?.textContent.includes('цель'),'push prompt');
 map(target.x,target.y);
 await wait(()=>received.some(m=>m.type==='ack'&&m.action?.actionId==='ward_push'&&!m.error),
  ()=> 'push receipt: '+JSON.stringify(received.filter(m=>m.type==='ack').slice(-2)));
 await click('#characterClose');
 if(prompt())throw Error('unexpected request after movement');
 return true;
}`

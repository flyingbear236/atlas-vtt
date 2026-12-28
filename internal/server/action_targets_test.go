package server

import (
	"cmp"
	"slices"
	"testing"
	"time"

	"planar/internal/board"
	defs "planar/internal/definition"
	geom "planar/internal/geometry"
	"planar/internal/maptools"
)

// Use the authoritative preparation path per token, without the spatial
// index, cached actor, shared range or reduced bindings of the picker.
func checkPicker(t testing.TB, s *Server, ss *Session, p *peer, cmd Command) ([]string, float64) {
	t.Helper()
	a := audienceForActionAt(ss, p, cmd.at)
	cmd.at = a.at
	plan := ss.Ruleset.actionPlans[cmd.Action.ActionID]
	spatial := plan.spatialIn(a.scene)
	var want []actionTargetOption
	seen := map[string]bool{}
	for id := range a.scene.Tokens {
		if cmd.TokenID != "" && cmd.TokenID != id {
			continue
		}
		tok := a.scene.tokenAt(id, a.at)
		cid := tok.CharacterInstanceID
		ch, ok := ss.CharacterInstances[cid]
		if !ok || seen[cid] {
			continue
		}
		req := *cmd.Action
		req.at, req.Target = a.at, &ActionInstanceRef{CharacterID: cid}
		if spatial {
			if p.region != nil && !tokenIntersectsRegion(tok, *p.region) {
				continue
			}
			req.TargetTokenID = id
		} else {
			seen[cid] = true
		}
		if a.validateActionActorTarget(req) != nil || a.validateSpatialRequest(req) != nil {
			continue
		}
		if plan.targetWhen != nil || cmd.TokenID != "" {
			var full actionExecution
			if full.prepare(ss, a.scene.ID, p.member, req, nil) != nil || full.checkSpatial(plan, req) != nil || full.checkTargetAdmission(plan) != nil {
				continue
			}
		}
		want = append(want, actionTargetOption{ActionInstanceRef: *req.Target, Name: ch.Name, TokenID: req.TargetTokenID})
	}
	slices.SortFunc(want, func(x, y actionTargetOption) int {
		return cmp.Or(cmp.Compare(x.Name, y.Name), cmp.Compare(x.CharacterID, y.CharacterID), cmp.Compare(x.TokenID, y.TokenID))
	})
	s.sendActionTargets(ss, p, cmd)
	msg := (<-p.out).(map[string]any)
	got, ok := msg["targets"].([]actionTargetOption)
	if !ok || got == nil || msg["spatial"] != spatial || !slices.Equal(got, want) {
		t.Fatalf("at %v: picker %+v, exhaustive %+v", cmd.at, msg, want)
	}
	var ids []string
	for _, o := range got {
		ids = append(ids, o.TokenID)
	}
	meters, _ := msg["rangeMeters"].(float64)
	return ids, meters
}

const pickerRules = `
[stat.reach]
default = 3
[stat.hp]
default = 10
resource = true
[effect.extend]
kind = "modifier"
application = ["action","area","character"]
target = "stat.reach"
formula = "target + 3"
[condition.other]
formula = "target.id != actor.id"
[condition.living]
formula = "condition.other AND target.stat.hp.current > 0"
[condition.pick]
formula = "condition.living AND actor.stat.reach == stat.reach AND action.id == 'pick'"
[condition.in_reach]
formula = "condition.other AND source.distance > 0"
[action.pick]
target = "select(character)"
target_when = "condition.pick"
range = {formula="stat.reach", unit="m"}
roll = "1d20"
[action.shoot]
target = "select(character)"
target_when = "condition.in_reach"
range = {formula="source.distance", unit="cm"}
roll = "1d20"
[action.addressed]
target = "select(character)"
target_when = "target.id != actor.id"
range = {formula="if(actor.effect.extend.from_target, 6, 2)", unit="m"}
roll = "1d20"
[action.nearby]
target = "select(character)"
target_when = "target.id != actor.id AND action.target_has_neighbor"
target_neighbor = {meters=1, when="target.stat.hp.current > 0 AND stat.reach == 3"}
range = {formula="3", unit="m"}
roll = "1d20"
[object.short]
distance = 200
actions = ["action.shoot"]
[object.long]
distance = 500
actions = ["action.shoot"]
[character.hero]
name = "Hero"
actions = ["action.pick","action.addressed","action.nearby"]
inventory = [{id="short", object="object.short", equipped=true},{id="long",object="object.long",equipped=true}]
[character.other]
name = "Other"
`

func pickerFixture(t *testing.T) (diceCommandFixture, *peer, Command) {
	t.Helper()
	f := newDiceCommandFixture(t)
	r1Install(t, f, r1Import(t, pickerRules), "hero", "other")
	sc := f.sceneA
	sc.MapTools.Calibration = maptools.MapCalibration{MetersPerUnit: .1, CellSize: 17}
	sc.ObstacleSettings.SpatialActions = true
	sc.ObstacleSettings.FieldOfView = false
	placeConditionToken(f, "token-a", "hero", "alice", 0, 0)
	placeConditionToken(f, "victim", "other", "bob", 30, 0)
	sc.rebuildRuntime()
	rebuildCharacterReferences(f.session)
	p := dndPeer(f.session, sc, "alice", "token-a")
	p.region = &SceneRegion{Left: -100, Top: -100, Right: 100, Bottom: 100}
	cmd := Command{SceneID: sc.ID, at: time.Unix(1000, 0), Action: &ActionExecutionRequest{ActionID: "pick", CharacterID: "hero", ActorTokenID: "token-a"}}
	return f, p, cmd
}

func TestTargetPickerGeometry(t *testing.T) {
	f, p, cmd := pickerFixture(t)
	ss, sc := f.session, f.sceneA
	placeConditionToken(f, "inside", "other", "bob", 30-1e-6, 0)
	placeConditionToken(f, "tolerance", "other", "bob", 30+5e-9, 0)
	placeConditionToken(f, "outside", "other", "bob", 30+2e-8, 0)
	placeConditionToken(f, "corner", "other", "bob", 25, 25)
	tok := placeConditionToken(f, "hidden", "other", "bob", 5, 0)
	tok.Hidden = true
	sc.Tokens[tok.ID] = tok
	floor := sc.Floors[firstFloorID(sc)]
	floor.ID = "upper"
	sc.Floors[floor.ID] = floor
	tok = placeConditionToken(f, "above", "other", "bob", 1, 0)
	tok.FloorID = floor.ID
	sc.Tokens[tok.ID] = tok
	tok = placeConditionToken(f, "large", "other", "bob", -29, 0)
	tok.Size = 12
	sc.Tokens[tok.ID] = tok
	sc.rebuildRuntime()
	rebuildCharacterReferences(ss)
	assert := func(want ...string) {
		t.Helper()
		if got, _ := checkPicker(t, f.server, ss, p, cmd); !slices.Equal(got, want) {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
	assert("inside", "large", "tolerance", "victim")
	p.region = &SceneRegion{Left: -60, Top: -5, Right: -33, Bottom: 5}
	assert("large")
	p.region = nil
	traceBarrier(sc, board.ObstacleProperties{Actions: &map[string]bool{"default": true}}, "wall")
	assert("large")
	sc.ObstacleSettings.FieldOfView = true
	installVisionBarriers(sc, false)
	assert("large")
	installVisionBarriers(sc, true)
	assert("inside", "large", "tolerance", "victim")
	sc.ObstacleSettings.FieldOfView = false
	plan := ss.Ruleset.actionPlans["pick"]
	plan.rangeLimit = nil
	ss.Ruleset.actionPlans["pick"] = plan
	assert("corner", "inside", "large", "outside", "tolerance", "victim")
	plan.spatialPolicy.disabled = true
	ss.Ruleset.actionPlans["pick"] = plan
	assert("")
	if f.rng.next != 0 || len(ss.ActionHistory) != 0 {
		t.Fatal("picker executed an action")
	}
}

func TestTargetPickerSingleClick(t *testing.T) {
	f, p, cmd := pickerFixture(t)
	ss, sc := f.session, f.sceneA
	placeConditionToken(f, "copy", "other", "bob", 20, 0)
	hidden := placeConditionToken(f, "hidden", "other", "bob", 10, 0)
	hidden.Hidden = true
	sc.Tokens[hidden.ID] = hidden
	sc.rebuildRuntime()
	rebuildCharacterReferences(ss)
	assert := func(id string, allowed bool) {
		t.Helper()
		cmd.TokenID = id
		ids, _ := checkPicker(t, f.server, ss, p, cmd)
		if allowed && !slices.Equal(ids, []string{id}) || !allowed && len(ids) != 0 {
			t.Fatalf("single check of %q returned %v", id, ids)
		}
	}
	assert("victim", true)
	assert("copy", true)
	assert("hidden", false)
	assert("missing", false)
	assert("token-a", false)
	p.region.Right = 21
	assert("victim", false)
	assert("copy", true)
	p.region.Right = 100
	assert("victim", true)
	// Eligibility can change even after the focused response, before execute.
	r1Resource(f, "other", "hp", 0)
	click := *cmd.Action
	click.TargetTokenID, click.Target = "victim", &ActionInstanceRef{CharacterID: "other"}
	if commit, err := f.server.prepareAction(ss, p, Command{SceneID: sc.ID, at: cmd.at, Action: &click}, "picker", ""); err != errActionTargetRejected || commit != nil {
		t.Fatal("stale confirmation bypassed admission", err)
	}
	assert("victim", false)
	r1Resource(f, "other", "hp", 5)
	assert("victim", true)
	traceBarrier(sc, board.ObstacleProperties{Actions: &map[string]bool{"default": true}}, "wall")
	assert("victim", false)
	if f.rng.next != 0 || len(ss.ActionHistory) != 0 {
		t.Fatal("checking one token executed an action")
	}
}

func TestTargetPickerRangePreview(t *testing.T) {
	f, p, _ := pickerFixture(t)
	ss := f.session
	plan := ss.Ruleset.actionPlans["pick"]
	for _, checked := range []bool{true, false} {
		if !checked {
			plan.targetWhen, plan.targetAccess = nil, targetOwned
			ss.Ruleset.actionPlans["pick"] = plan
		}
		view, err := buildCharacterSnapshot(ss, p.member, "hero", 1, true, nil)
		if err != nil {
			t.Fatal(err)
		}
		preview := findActionPreview(t, view.ActionPreviews, "pick")
		if !preview.TargetAdmission || preview.ChecksRange != checked {
			t.Fatalf("admission should certify range=%v: %+v", checked, preview)
		}
	}
}

func TestTargetPickerRangeChanges(t *testing.T) {
	f, p, cmd := pickerFixture(t)
	sc, ss := f.sceneA, f.session
	placeConditionToken(f, "distant", "other", "bob", 50, 0)
	sc.rebuildRuntime()
	rebuildCharacterReferences(ss)
	assert := func(meters float64, want ...string) {
		t.Helper()
		got, limit := checkPicker(t, f.server, ss, p, cmd)
		if limit != meters || !slices.Equal(got, want) {
			t.Fatalf("got %v at %g, want %v at %g", got, limit, want, meters)
		}
	}
	assert(3, "victim")
	hero := ss.CharacterInstances["hero"]
	ss.CharacterInstances["hero"] = WithStatOverride(hero, "reach", defs.IntegerStatValue(5))
	assert(5, "distant", "victim")
	withEffect := hero
	withEffect.TimedEffects = []TimedEffect{{ID: "bonus", EffectID: "extend", RemainingMS: 5000}}
	ss.CharacterInstances["hero"] = withEffect
	assert(6, "distant", "victim")
	ss.CharacterInstances["hero"] = hero
	assert(3, "victim")
	// Only the distant copy crosses the modifier. The advertised baseline
	// must not discard it, including when a local crossing grant is used.
	bonus := []string{"extend"}
	area := AreaEffect{ID: "field", FloorID: p.floorID, Center: geom.ScenePoint{X: 40}, RadiusMeters: .4}
	area.ActorEffects = &bonus
	sc.Areas = []AreaEffect{area}
	assert(3, "distant", "victim")
	sc.Areas = nil
	traceBarrier(sc, board.ObstacleProperties{CrossingEffects: &[]board.CrossingEffect{{Event: "action", Effect: "extend"}}}, "window")
	assert(3, "distant", "victim")
	cmd.Action.ActionID, cmd.Action.SourceID = "shoot", "short"
	assert(2)
	cmd.Action.SourceID = "long"
	assert(5, "distant", "victim")
	plan := ss.Ruleset.actionPlans["shoot"]
	plan.targetWhen = nil
	ss.Ruleset.actionPlans["shoot"] = plan
	cmd.Action.SourceID = "short"
	assert(2, "token-a", "distant", "victim")
	// Access alone does not certify range. A focused check must still reject.
	cmd.TokenID = "distant"
	assert(2)
}

func TestTargetPickerIndividualContext(t *testing.T) {
	f, p, cmd := pickerFixture(t)
	ss, sc := f.session, f.sceneA
	third := NewCharacterInstance("third", nil)
	third.Name = "Other"
	ss.CharacterInstances[third.ID] = third
	placeConditionToken(f, "third", "third", "bob", 27, 0)
	sc.rebuildRuntime()
	rebuildCharacterReferences(ss)
	assert := func(want ...string) {
		t.Helper()
		if got, _ := checkPicker(t, f.server, ss, p, cmd); !slices.Equal(got, want) {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
	cmd.Action.ActionID = "nearby"
	assert("victim", "third")
	r1Resource(f, "third", "hp", 0)
	assert("third")
	cmd.Action.ActionID = "addressed"
	assert()
	actor := ss.CharacterInstances["hero"]
	actor.TimedEffects = []TimedEffect{{ID: "bonus", EffectID: "extend", Source: ActionInstanceRef{CharacterID: "other"}, RemainingMS: 5000}}
	ss.CharacterInstances[actor.ID] = actor
	assert("victim")
	actor.TimedEffects[0].Source.CharacterID = "third"
	ss.CharacterInstances[actor.ID] = actor
	assert("third")
}

func TestTargetPickerMoving(t *testing.T) {
	for _, moving := range []string{"target", "actor", "both"} {
		t.Run(moving, func(t *testing.T) {
			f, p, cmd := pickerFixture(t)
			sc, ss := f.sceneA, f.session
			sc.ObstacleSettings.FieldOfView = true
			opaque := true
			traceBarrier(sc, board.ObstacleProperties{BlocksVision: &opaque}, "window")
			// Start behind a sight barrier, outside both the subscribed region
			// and the index buckets that contain the current point of contact.
			actor, target := sc.Tokens["token-a"], sc.Tokens["victim"]
			if moving != "target" {
				actor.X, actor.OwnerIDs = -3000, nil
				p = dndPeer(ss, sc, "gm", actor.ID)
				p.region = &SceneRegion{Left: -80, Right: 80, Top: -80, Bottom: 80}
			}
			target.X, target.OwnerIDs = 0, nil
			if moving != "actor" {
				target.X = 3000
			}
			sc.Tokens[actor.ID], sc.Tokens[target.ID] = actor, target
			sc.rebuildRuntime()
			rebuildCharacterReferences(ss)
			start := cmd.at
			for _, tok := range []Token{actor, target} {
				if tok.X == 0 {
					continue
				}
				goal := npcDestination{Point: geom.ScenePoint{X: -tok.X}, Speed: 100}
				if err := f.server.assignNPC(ss, sc, tok.ID, goal, nil, start); err != nil {
					t.Fatal(err)
				}
			}
			for _, ms := range []int{0, 29500, 29900, 30000, 30500, 60000} {
				cmd.at = start.Add(time.Duration(ms) * time.Millisecond)
				if err := f.server.settleNPCEvents(cmd.at); err != nil {
					t.Fatal(err)
				}
				ids, _ := checkPicker(t, f.server, ss, p, cmd)
				inside := ms == 29900 || ms == 30000
				if inside && !slices.Equal(ids, []string{target.ID}) || !inside && len(ids) != 0 {
					t.Fatalf("%d ms: %v at x=%g -> %g", ms, ids, sc.tokenAt(actor.ID, cmd.at).X, sc.tokenAt(target.ID, cmd.at).X)
				}
				if ms == 29900 || ms == 30500 {
					single := cmd
					single.TokenID = target.ID
					if chosen, _ := checkPicker(t, f.server, ss, p, single); !slices.Equal(chosen, ids) {
						t.Fatalf("at %dms: single target %v, list %v", ms, chosen, ids)
					}
					click := *cmd.Action
					click.TargetTokenID, click.Target = target.ID, &ActionInstanceRef{CharacterID: target.CharacterInstanceID}
					commit, err := f.server.prepareAction(ss, p, Command{SceneID: sc.ID, Action: &click, at: cmd.at}, "picker", "")
					if (err == nil) != inside || (commit != nil) != inside || f.rng.next != 1 {
						t.Fatalf("%d ms: click %v, rolls %d", ms, err, f.rng.next)
					}
				}
			}
			if len(sc.npcRoutes) != 0 || len(ss.ActionHistory) != 0 {
				t.Fatal("unclosed route or unexpected action commit")
			}
		})
	}
}

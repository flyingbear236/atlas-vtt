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
	"planar/internal/raster"
)

const coverRules = `
[action.break_cover]
name = "Удар по укрытию"
target = "select(object)"
apply = {path="target.object.structure",formula="max(0, value - 3)"}

[scene_object.barrier]
name = "Баррикада"
attributes = {structure=3}
reactions.break_cover.any = {text="Удар по баррикаде"}
`

const reserveRules = `
[preset.drone]
name = "Дрон"
kind = "monster"
[action.reserve]
name = "Подкрепление"
target = "select(point)"
steps = [
 {id="aim",kind="target",next="ask"},
 {id="ask",kind="choice",name="Разместить подкрепление?",decision={role="gm",fallback="no"},options=[
  {id="yes",name="Разместить",place={preset="preset.drone",count=1,control="gm"},next="end"},
  {id="no",name="Отказаться",next="end"}]},
 {id="end",kind="finish"}
]
`

func TestObjectAndPlacementRules(t *testing.T) {
	f := newDiceCommandFixture(t)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	rs, err := ParseRulesetTOML([]byte(coverRules + reserveRules + `
[stat.mana]
resource = true
default = 2
[preset.dispatch]
name="Дозорный"
kind="monster"
actions=["action.break_cover","action.reserve"]
`))
	if err != nil {
		t.Fatal(err)
	}
	r1Install(t, f, rs, "dispatch", "drone")
	setupConditionMap(f)
	ss, sc := f.session, f.sceneA
	settings := maptools.CombatSettings{Costs: map[string]map[string]float64{"reserve": {"mana": 1}}}
	if err := validateCombatSettings(ss, settings); err != nil {
		t.Fatal(err)
	}
	ss.CombatSettings = settings
	placeObjectForAction(t, f, "barrier", "wall", 78, 60, 10)
	placeObjectForAction(t, f, "barrier", "intact", 90, 60, 10)
	req := &ActionExecutionRequest{ActionID: "break_cover", ActorTokenID: "token-a", CharacterID: "dispatch", Target: &ActionInstanceRef{ElementID: "wall"}}
	wall := sc.Elements["wall"]
	reactions := wall.Interaction.Reactions
	wall.Interaction.Reactions = nil
	if _, err := f.server.prepareAction(ss, placementPeer(f, "alice"), dndActionCommand(ss, sc, "unlisted", 1, req), "", ""); err == nil {
		t.Fatal("unlisted write")
	}
	wall.Interaction.Reactions = reactions
	wall.Interaction.Attributes["structure"] = true
	if _, err := f.server.prepareAction(ss, placementPeer(f, "alice"), dndActionCommand(ss, sc, "wrongtype", 1, req), "", ""); err == nil {
		t.Fatal("non-numeric write")
	}
	wall.Interaction.Attributes["structure"] = float64(3)
	placementCommand(t, f, "alice", "cover", req, nil)
	if sc.Elements["wall"].Interaction.Attributes["structure"] != float64(0) || !intactAnchor(sc.Elements["intact"], "structure") {
		t.Fatal("cover damage")
	}
	n := len(sc.Tokens)
	req = &ActionExecutionRequest{ActionID: "reserve", ActorTokenID: "token-a", CharacterID: "dispatch", Point: &ActionMapPoint{firstFloorID(sc), geom.ScenePoint{X: 160, Y: 100}}}
	mana := ss.CharacterInstances["dispatch"].ResourceCurrent["mana"]
	p := placementCommand(t, f, "alice", "reserve", req, nil)
	gm := checkViewFor(f, p, "gm")
	if len(p.Payment) != 0 || gm == nil || len(gm.Options) != 2 || len(gm.Options[0].Cost) != 1 || gm.Options[0].Cost[0].Amount != "1" {
		t.Fatal("expected a quote without a debit", p.Payment, gm)
	}
	ss.CombatSettings.Costs["reserve"]["mana"] = 2
	if commit, err := r1Prepare(f, "gm", nil, checkReply(t, gm, "", "yes")); err != nil || commit.entry.WorkflowState != "interrupted" || commit.plan != nil {
		t.Fatal("approved a different price from the offer", err)
	}
	ss.CombatSettings.Costs["reserve"]["mana"] = 1
	placementCommand(t, f, "gm", "decline", nil, checkReply(t, gm, "", "no"))
	if len(sc.Tokens) != n || ss.CharacterInstances["dispatch"].ResourceCurrent["mana"] != mana {
		t.Fatal("decline placed a drone or consumed mana")
	}
	p = placementCommand(t, f, "alice", "retry", req, nil)
	placementCommand(t, f, "gm", "send", nil, checkReply(t, checkViewFor(f, p, "gm"), "", "yes"))
	if len(sc.Tokens) != n+1 || ss.CharacterInstances["dispatch"].ResourceCurrent["mana"].Integer() != 1 {
		t.Fatal("reinforcement missing or override charged incorrectly")
	}
	// A second independent reinforcement needs no action or summoner.
	delete(sc.Tokens, "token-a")
	sc.rebuildRuntime()
	rebuildCharacterReferences(ss)
	cmd := Command{FloorID: firstFloorID(sc), NPCSpawn: &npcSpawnRequest{Count: 1, Center: geom.ScenePoint{X: 250, Y: 100}, Placements: []collectionPlacement{{Key: "p:drone", Count: 1, Copy: true}}}}
	if _, err := sc.spawnTokenBatch(ss, cmd, &effectClockBatch{ss: ss}, nil); err != nil {
		t.Fatal(err)
	}
	var drones int
	for _, tok := range sc.Tokens {
		if tok.ID == "victim" {
			continue
		}
		if ss.CharacterInstances[tok.CharacterInstanceID].PresetID == "drone" {
			drones++
			if len(tok.OwnerIDs) != 0 || peerCanControlToken(placementPeer(f, "alice"), tok) {
				t.Fatal("drone ownership")
			}
		}
	}
	if drones != 2 {
		t.Fatal("missing independent drones", drones)
	}
	for _, src := range []string{
		strings.Replace(reserveRules, `role="gm"`, `role="actor"`, 1),
		strings.Replace(reserveRules, `fallback="no"`, `fallback="yes"`, 1),
		strings.Replace(reserveRules, `count=1`, `count=0`, 1),
		strings.Replace(reserveRules, `preset="preset.drone"`, `preset="preset.unknown"`, 1),
		strings.Replace(coverRules, "target.object.structure", "target.name", 1),
	} {
		if _, err := ParseRulesetTOML([]byte(src)); err == nil {
			t.Fatal("invalid rule accepted", src)
		}
	}
}

func placementPeer(f diceCommandFixture, who string) *peer {
	p := dndPeer(f.session, f.sceneA, who, "token-a")
	p.region = &SceneRegion{Left: -1000, Top: -1000, Right: 1500, Bottom: 1500}
	return p
}

func placeObjectForAction(t *testing.T, f diceCommandFixture, preset, id string, x, y, size float64) {
	t.Helper()
	sc := f.sceneA
	addTestSceneObject(sc, id, id)
	e, err := f.session.Ruleset.instantiateSceneObjectPreset(preset, sc.Elements[id])
	if err != nil {
		t.Fatal(err)
	}
	e.Transform.X, e.Transform.Y, e.Transform.Width, e.Transform.Height = x-size/2, y-size/2, size, size
	sc.Elements[id] = e
	sc.rebuildRuntime()
}

func placementCommand(t *testing.T, f diceCommandFixture, who, stream string, req *ActionExecutionRequest, answer *actionStepRequest) *actionProgress {
	t.Helper()
	cmd := dndActionCommand(f.session, f.sceneA, stream, 1, req)
	cmd.ActionStep = answer
	p := placementPeer(f, who)
	f.server.command(f.session, p, cmd)
	rec := f.session.Receipts[who+":"+stream]
	if rec.Error != "" || rec.Action == nil || rec.Action.WorkflowState == "interrupted" {
		t.Fatalf("%s: %s, %+v", stream, rec.Error, rec.Action)
	}
	return f.session.PendingActions[rec.Action.WorkflowID]
}

func TestWorkingDNDObjectAnchors(t *testing.T) {
	f := newDiceCommandFixture(t)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	ss, sc := f.session, f.sceneA
	r1Install(t, f, loadWorkingDND(t, f), "roper", "radan")
	placeConditionToken(f, "token-a", "roper", "gm", 20, 20)
	placeConditionToken(f, "victim", "radan", "alice", 24, 20)
	placeConditionToken(f, "other", "mira", "bob", 25, 22)
	setupConditionMap(f)
	ss.CombatSettings.ActionRollMode = "automatic"
	for i, v := range []string{"victim", "other"} {
		obj := "anchor-" + v
		placeObjectForAction(t, f, "tendril", obj, 23+float64(i), 20, 1)
		req := &ActionExecutionRequest{ActionID: "tether", ModeID: "use", ActorTokenID: "token-a", CharacterID: "roper", Target: &ActionInstanceRef{ElementID: obj}}
		p := placementCommand(t, f, "gm", "bind-"+v, req, nil)
		if p == nil || p.Call == nil {
			t.Fatal("missing recipient selection")
		}
		answer := &actionStepRequest{ExecutionID: p.ID, Version: p.Version, StepID: p.StepID, ChoiceID: "hold", TargetTokenID: v, Target: &ActionInstanceRef{CharacterID: sc.Tokens[v].CharacterInstanceID}}
		if i == 0 {
			e := sc.Elements[obj]
			e.Interaction.Attributes["hp"] = float64(0)
			cmd := dndActionCommand(ss, sc, "changed", 1, nil)
			cmd.ActionStep = answer
			m, err := f.server.prepareAction(ss, placementPeer(f, "gm"), cmd, "", "")
			if err == nil && m.entry.WorkflowState != "interrupted" || ss.movementLinkActive("radan") {
				t.Fatal("linked to broken object during selection")
			}
			e.Interaction.Attributes["hp"] = float64(10)
		}
		if placementCommand(t, f, "gm", "hold-"+v, nil, answer) != nil || !ss.movementLinkActive(answer.Target.CharacterID) {
			t.Fatal("missing link", v)
		}
		if _, err := f.server.prepareAction(ss, placementPeer(f, "gm"), dndActionCommand(ss, sc, "occupied", 1, req), "", ""); err == nil {
			t.Fatal("already bound anchor")
		}
	}
	f.server.dirty = true
	if err := f.server.saveLocked(); err != nil {
		t.Fatal(err)
	}
	s := testServer(t, f.root)
	s.mu.Lock()
	defer s.mu.Unlock()
	ss = s.sessions[ss.ID]
	sc = ss.Scenes[sc.ID]
	f.server, f.session, f.sceneA = s, ss, sc
	s.rollService = NewRollService(f.rng)
	dndStartCombat(t, f)
	cycleCommand(t, f, "gm", maptools.InitiativeCommand{Operation: "next"}, false)
	req := &ActionExecutionRequest{CharacterID: "radan", ActorTokenID: "victim", ActionID: "common.break_object", ModeID: "use", Target: &ActionInstanceRef{ElementID: "anchor-other"}}
	// Radan spends his own action to free Mira, controlled by another player.
	other := sc.Elements["anchor-victim"]
	if ss.validAnchorEdit(sc, other.ID, SceneElement{}) {
		t.Fatal("deleted live anchor")
	}
	other.Visible = false
	sc.Elements[other.ID] = other
	sc.rebuildRuntime()
	p := placementPeer(f, "alice")
	query := *req
	query.Target = nil
	s.sendActionTargets(ss, p, dndActionCommand(ss, sc, "list", 1, &query))
	msg := (<-p.out).(map[string]any)
	options, _ := msg["targets"].([]actionTargetOption)
	if len(options) != 1 || options[0].ElementID != req.Target.ElementID || options[0].CharacterID != "" || options[0].Name != "Щупальце" {
		t.Fatal("private or missing anchors", msg)
	}
	bad := *req
	bad.Target = &ActionInstanceRef{ElementID: other.ID}
	if _, err := s.prepareAction(ss, p, dndActionCommand(ss, sc, "hidden", 1, &bad), "", ""); err == nil {
		t.Fatal("hidden object")
	}
	if _, err := s.prepareAction(ss, placementPeer(f, "bob"), dndActionCommand(ss, sc, "foreign", 1, req), "", ""); err == nil {
		t.Fatal("foreign actor")
	}
	other.Visible = true
	sc.Elements[other.ID] = other
	sc.rebuildRuntime()
	f.rng.values = []int{19, 7}
	store := &recordingCampaignStore{campaignStore: s.campaignStore(), fail: true}
	s.store = store
	s.command(ss, p, dndActionCommand(ss, sc, "strike", 1, req))
	if store.calls == 0 || !ss.movementLinkActive("mira") || !intactAnchor(sc.Elements[req.Target.ElementID], "hp") {
		t.Fatal("failed save broke anchor")
	}
	store.fail = false
	f.rng.next = 0
	placementCommand(t, f, "alice", "strike", req, nil)
	s.command(ss, p, dndActionCommand(ss, sc, "strike", 1, req))
	if ss.movementLinkActive("mira") || !ss.movementLinkActive("radan") || f.rng.next != 2 || sc.Elements[other.ID].Interaction.Attributes["hp"] != float64(10) || sc.Elements[req.Target.ElementID].Interaction.Attributes["hp"] != float64(0) {
		t.Fatalf("links %+v %+v, object %+v rolls %d", ss.CharacterInstances["radan"].TimedEffects, ss.CharacterInstances["mira"].TimedEffects, sc.Elements[req.Target.ElementID].Interaction, f.rng.next)
	}
	if len(sc.Initiative.Entries) != 2 || ss.CharacterInstances["radan"].ResourceCurrent["act"].Integer() != 0 {
		t.Fatal("object took a turn or missing payment")
	}
	s.command(ss, placementPeer(f, "gm"), combatTestRequest(t, ss, false, "restore", 1))
	if !ss.movementLinkActive("mira") || !intactAnchor(sc.Elements[req.Target.ElementID], "hp") {
		t.Fatal("undo anchor", ss.Receipts["gm:restore"].Error)
	}
	s.command(ss, placementPeer(f, "gm"), combatTestRequest(t, ss, true, "restore", 2))
	if ss.movementLinkActive("mira") || intactAnchor(sc.Elements[req.Target.ElementID], "hp") {
		t.Fatal("redo anchor", ss.Receipts["gm:restore"].Error)
	}
	if !ss.validAnchorEdit(sc, req.Target.ElementID, SceneElement{}) {
		t.Fatal("dead anchor still locked")
	}
	if _, err := s.prepareAction(ss, p, dndActionCommand(ss, sc, "broken", 1, req), "", ""); err == nil || f.rng.next != 2 {
		t.Fatal("destroyed target")
	}
	s2 := testServer(t, f.root)
	s2.mu.Lock()
	defer s2.mu.Unlock()
	loaded := s2.sessions[ss.ID]
	if loaded.movementLinkActive("mira") || !loaded.movementLinkActive("radan") || intactAnchor(loaded.Scenes[sc.ID].Elements[req.Target.ElementID], "hp") {
		t.Fatal("release lost on reload")
	}
}

func TestWorkingDNDAnchorEditor(t *testing.T) {
	f := newDiceCommandFixture(t)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	ss, sc := f.session, f.sceneA
	r1Install(t, f, loadWorkingDND(t, f), "roper", "radan")
	setupConditionMap(f)
	gm := placementPeer(f, "gm")
	edit := func(c Command, want string) {
		t.Helper()
		c.SceneID, c.Client, c.Seq = sc.ID, c.Type, ss.Receipts["gm:"+c.Type].Seq+1
		f.server.command(ss, gm, c)
		if rec, ok := ss.Receipts["gm:"+c.Client]; !ok || rec.Error != want {
			t.Fatalf("%s: receipt %v, got %q, want %q", c.Type, ok, rec.Error, want)
		}
	}
	edit(Command{Type: "floorCreate", Floor: board.Floor{Name: "Upper", Order: 1}}, "")
	lower, upper := firstFloorID(sc), orderedFloors(sc)[1].ID
	layer := firstLayerID(sc, lower)
	edit(Command{Type: "elementCreate", SceneObjectPresetID: "tendril", SceneObjectWithoutAsset: true,
		Element: SceneElement{FloorID: lower, LayerID: layer, Visible: true, Opacity: 1,
			Transform: raster.Transform{X: 75, Y: 55, Width: 10, Height: 10}}}, "")
	undo, _, version := ss.editTops(sc.ID, "gm")
	if undo == nil || undo.Kind != "elementCreate" {
		t.Fatal("missing marker creation")
	}
	id := undo.Changes[0].Key.ID
	p := placementCommand(t, f, "gm", "bind", &ActionExecutionRequest{ActionID: "tether", ModeID: "use",
		ActorTokenID: "token-a", CharacterID: "roper", Target: &ActionInstanceRef{ElementID: id}}, nil)
	placementCommand(t, f, "gm", "hold", nil, &actionStepRequest{ExecutionID: p.ID, Version: p.Version,
		StepID: p.StepID, ChoiceID: "hold", TargetTokenID: "victim", Target: &ActionInstanceRef{CharacterID: "radan"}})
	edit(Command{Type: "editorUndo", Editor: &editorRequest{ID: undo.ID, Version: version}}, errAnchorEdit.Error())
	if sc.Elements[id].FloorID != lower || !ss.movementLinkActive("radan") {
		t.Fatal("undo detached a live anchor")
	}
	move := Command{Type: "layerUpdate", Layer: Layer{ID: layer}, LayerProperties: LayerProperties{FloorID: &upper}}
	edit(move, errAnchorEdit.Error())
	if sc.Elements[id].FloorID != lower || sc.Layers[layer].FloorID != lower {
		t.Fatal("layer detached a live anchor")
	}
	placementCommand(t, f, "gm", "release", &ActionExecutionRequest{ActionID: "release_tether", ModeID: "use",
		ActorTokenID: "token-a", CharacterID: "roper", TargetTokenID: "victim", Target: &ActionInstanceRef{CharacterID: "radan"}}, nil)
	if ss.movementLinkActive("radan") || !ss.validAnchorEdit(sc, id, SceneElement{}) {
		t.Fatal("manual release did not unlock the marker")
	}
	edit(move, "")
	if sc.Elements[id].FloorID != upper {
		t.Fatal("released marker did not move with its layer")
	}
}

func TestWorkingDNDPlacement(t *testing.T) {
	f := newDiceCommandFixture(t)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	ss, sc := f.session, f.sceneA
	r1Install(t, f, loadWorkingDND(t, f), "ward_mage", "radan")
	setupConditionMap(f)
	f.server.dirty = true
	if err := f.server.saveLocked(); err != nil {
		t.Fatal(err)
	}
	dndStartCombat(t, f)
	req := &ActionExecutionRequest{CharacterID: "ward_mage", ActorTokenID: "token-a", ActionID: "wolf_pair", ModeID: "use", Point: &ActionMapPoint{firstFloorID(sc), geom.ScenePoint{X: 78, Y: 60}}}
	bad := *req
	bad.Point = &ActionMapPoint{firstFloorID(sc), geom.ScenePoint{X: 10000, Y: 10000}}
	if _, err := r1Prepare(f, "alice", &bad, nil); err == nil {
		t.Fatal("invalid point")
	}
	p := placementCommand(t, f, "alice", "declined", req, nil)
	placementCommand(t, f, "gm", "no", nil, checkReply(t, checkViewFor(f, p, "gm"), "", "decline"))
	if len(sc.Initiative.Entries) != 2 || len(ss.PendingActions) != 0 {
		t.Fatal("decline placed tokens")
	}
	p = placementCommand(t, f, "alice", "silent", req, nil)
	f.server.expireSessionActions(ss, p.Decision.Deadline.Add(time.Second))
	if len(ss.PendingActions) != 0 || len(sc.Initiative.Entries) != 2 || !strings.Contains(strings.Join(ss.ActionHistory[len(ss.ActionHistory)-1].Messages, " "), "не размещены") {
		t.Fatal("silence did not decline")
	}
	p = placementCommand(t, f, "alice", "wolves", req, nil)
	if p == nil || p.Decision == nil || len(p.Payment) != 0 {
		t.Fatal("missing decision or prepaid", p)
	}
	owner := checkViewFor(f, p, "alice")
	gm := checkViewFor(f, p, "gm")
	if gm == nil || !gm.CanContinue || gm.Decision.Role != "gm" || len(gm.Options) != 2 || len(gm.Options[0].Cost) != 1 || owner == nil || owner.CanContinue || len(owner.Options) != 0 || checkViewFor(f, p, "bob") != nil {
		t.Fatalf("projections %+v %+v", owner, gm)
	}
	reply := checkReply(t, gm, "", "place")
	if _, err := r1Prepare(f, "alice", nil, reply); err == nil {
		t.Fatal("initiator approved GM placement")
	}
	if gm.Decision.Point == nil || *gm.Decision.Point != *req.Point {
		t.Fatal("GM cannot verify point")
	}
	actor := sc.Tokens[req.ActorTokenID]
	actor.OwnerIDs = []string{"bob"}
	sc.Tokens[actor.ID] = actor
	if commit, err := r1Prepare(f, "gm", nil, reply); err == nil && (commit.entry.WorkflowState != "interrupted" || commit.plan != nil) {
		t.Fatal("placement continued after the actor changed owners")
	}
	actor.OwnerIDs = []string{"alice"}
	sc.Tokens[actor.ID] = actor
	r1Resource(f, "ward_mage", "act", 0)
	if commit, err := r1Prepare(f, "gm", nil, reply); err != nil || commit.entry.WorkflowState != "interrupted" || commit.plan != nil && commit.plan.placement != nil {
		t.Fatal("stale budget")
	}
	r1Resource(f, "ward_mage", "act", 1)
	s := testServer(t, f.root)
	s.mu.Lock()
	defer s.mu.Unlock()
	ss = s.sessions[ss.ID]
	sc = ss.Scenes[sc.ID]
	f.server, f.session, f.sceneA = s, ss, sc
	if ss.PendingActions[p.ID] == nil {
		t.Fatal("lost GM request")
	}
	pv := placementPeer(f, "gm")
	pv.playerPreview = true
	if audienceForAction(ss, pv).canAnswerChoice(ss.PendingActions[p.ID], ss.Ruleset.actionPlans["wolf_pair"].steps[1].choice) {
		t.Fatal("GM preview confirmed")
	}
	n := len(sc.Tokens)
	replay := dndActionCommand(ss, sc, "confirm", 1, nil)
	replay.ActionStep = reply
	store := &recordingCampaignStore{campaignStore: s.campaignStore(), fail: true}
	s.store = store
	before := len(ss.CharacterInstances)
	s.command(ss, placementPeer(f, "gm"), replay)
	if store.calls == 0 || len(sc.Tokens) != n || len(ss.CharacterInstances) != before || len(sc.Initiative.Entries) != 2 || ss.PendingActions[p.ID] == nil || ss.CharacterInstances["ward_mage"].ResourceCurrent["act"].Integer() == 0 {
		t.Fatal("failed save changed the board or spent the price")
	}
	store.fail = false
	placementCommand(t, f, "gm", "confirm", nil, reply)
	s.command(ss, placementPeer(f, "gm"), replay)
	if len(sc.Tokens) != n+2 || len(sc.Initiative.Entries) != 4 || sc.Initiative.Active != "token-a" || ss.CharacterInstances["ward_mage"].ResourceCurrent["act"].Integer() != 0 || len(ss.PendingActions) != 0 {
		t.Fatalf("placement: %d, %+v", len(sc.Tokens), sc.Initiative)
	}
	var wolves []Token
	for _, entry := range sc.Initiative.Entries {
		tok := sc.Tokens[entry.TokenID]
		if ss.CharacterInstances[tok.CharacterInstanceID].PresetID == "wolf" {
			if !slices.Equal(tok.OwnerIDs, []string{"alice"}) || !ss.inBattle(tok.CharacterInstanceID) || !peerCanControlToken(placementPeer(f, "alice"), tok) || peerCanControlToken(placementPeer(f, "bob"), tok) {
				t.Fatal("owners", tok)
			}
			wolves = append(wolves, tok)
		}
	}
	if len(wolves) != 2 || wolves[0].CharacterInstanceID == wolves[1].CharacterInstanceID || auraPoint(wolves[0]) == auraPoint(wolves[1]) {
		t.Fatal(wolves)
	}
	s.command(ss, placementPeer(f, "gm"), combatTestRequest(t, ss, false, "restore", 1))
	if len(sc.Tokens) != n || len(sc.Initiative.Entries) != 2 {
		t.Fatal("undo", ss.Receipts["gm:restore"].Error)
	}
	s.command(ss, placementPeer(f, "gm"), combatTestRequest(t, ss, true, "restore", 2))
	if len(sc.Tokens) != n+2 || len(sc.Initiative.Entries) != 4 {
		t.Fatal("redo", ss.Receipts["gm:restore"].Error)
	}
	s2 := testServer(t, f.root)
	s2.mu.Lock()
	defer s2.mu.Unlock()
	loaded := s2.sessions[ss.ID]
	if len(loaded.Scenes[sc.ID].Initiative.Entries) != 4 || len(loaded.Scenes[sc.ID].Tokens) != n+2 {
		t.Fatal("lost roster")
	}
	f.server, f.session, f.sceneA = s2, loaded, loaded.Scenes[sc.ID]
	sc = f.sceneA
	s2.command(loaded, placementPeer(f, "gm"), replay)
	if len(sc.Tokens) != n+2 {
		t.Fatal("reload replay created more")
	}
	for _, id := range []string{"token-a", wolves[0].ID} {
		cycleCommand(t, f, "gm", maptools.InitiativeCommand{Operation: "remove", TokenID: id}, false)
	}
	if len(sc.Initiative.Entries) != 2 || sc.Tokens[wolves[1].ID].ID == "" || !slices.ContainsFunc(sc.Initiative.Entries, func(e maptools.InitiativeEntry) bool { return e.TokenID == wolves[1].ID }) {
		t.Fatal("independent roster", sc.Initiative)
	}
	r1Resource(f, wolves[1].CharacterInstanceID, "hp", 5)
	r1Resource(f, wolves[0].CharacterInstanceID, "hp", 1)
	if loaded.CharacterInstances[wolves[1].CharacterInstanceID].ResourceCurrent["hp"].Integer() != 5 {
		t.Fatal("shared hp")
	}
}

func TestWorkingDNDManualReinforcements(t *testing.T) {
	f := newDiceCommandFixture(t)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	ss, sc := f.session, f.sceneA
	r1Install(t, f, loadWorkingDND(t, f), "shadow_dragon", "troll")
	setupConditionMap(f)
	dndStartCombat(t, f)
	for i, preset := range []string{"shadow_spawn", "troll_limb"} {
		batch := npcSpawnRequest{Count: 1, Center: geom.ScenePoint{X: 250 + float64(i)*100, Y: 100}, Placements: []collectionPlacement{{Key: "p:" + preset, Count: 1, Copy: true}}}
		if _, err := sc.spawnTokenBatch(ss, Command{NPCSpawn: &batch, FloorID: firstFloorID(sc)}, &effectClockBatch{ss: ss}, nil); err != nil {
			t.Fatal(err)
		}
		var token string
		for id, tok := range sc.Tokens {
			if c := ss.CharacterInstances[tok.CharacterInstanceID]; c.PresetID == preset && c.ID != preset {
				token = id
			}
		}
		if token == "" {
			t.Fatal("missing preset", preset)
		}
		cycleCommand(t, f, "gm", maptools.InitiativeCommand{Operation: "add", TokenID: token}, false)
	}
	if len(sc.Initiative.Entries) != 4 {
		t.Fatal(sc.Initiative)
	}
}

func TestBrowserDNDPlacement(t *testing.T) {
	chrome := os.Getenv("ATLAS_CHROME")
	if chrome == "" {
		t.Skip("set ATLAS_CHROME for real browser checks")
	}
	f := newDiceCommandFixture(t)
	f.server.mu.Lock()
	r1Install(t, f, loadWorkingDND(t, f), "ward_mage", "radan")
	mage := f.session.CharacterInstances["ward_mage"]
	mage.Name = "Маг рубежа из дозора у северных ворот Серебряной крепости"
	f.session.CharacterInstances[mage.ID] = mage
	for _, tok := range []Token{placeConditionToken(f, "token-a", "ward_mage", "alice", 350, 200), placeConditionToken(f, "victim", "radan", "bob", 510, 200), placeConditionToken(f, "roper", "roper", "gm", 620, 200)} {
		tok.Size = 40
		f.sceneA.Tokens[tok.ID] = tok
	}
	setupConditionMap(f)
	dndStartCombat(t, f)
	f.sceneA.MapTools.Calibration.MetersPerUnit = .03
	placeObjectForAction(t, f, "tendril", "cord", 470, 200, 30)
	f.server.mu.Unlock()
	run, capture := impactBrowserTools(t)
	gm, _, closeGM := openRulesetBrowser(t, chrome, f.host.URL, f.gm)
	defer closeGM()
	player, _, closePlayer := openRulesetBrowser(t, chrome, f.host.URL, f.alice)
	defer closePlayer()
	run(gm, impactBrowserSetup+`
	  q('#board').dispatchEvent(new WheelEvent('wheel',{bubbles:true,cancelable:true,clientX:720,clientY:525,deltaY:Math.log(parseFloat(q('#zoom').textContent)/100)*1000}));
	  await wait(()=>q('#zoom').textContent==='100%','map scale');
	  await click('.combat-hud-toggle');
	  await wait(()=>q('.combat-hud.collapsed'),'collapsed tracker');
	`)
	run(player, impactBrowserSetup+`
	  await select('Маг рубежа');
	  await action('wolf_pair','Тактика');
	  window.dispatchEvent(new Event('pagehide'));
	  await pick(515,425);
	  await wait(()=>q('.rollbox')?.innerText.includes('Ждём решения ГМа'),'player waiting');
	`)
	capture(player, "player-wait")
	run(gm, `const {q,wait}=window.impactUI;
	  await wait(()=>q('.rollbox')?.innerText.includes('Разместить двух Волков'),'GM choice');`)
	capture(gm, "gm-choice")
	run(gm, `const {q,wait}=window.impactUI;
	  if(!q('.rollbox').innerText.includes('Цена')||!q('.rollbox').innerText.includes('Не размещать через')||q('.rollbox .choices').querySelectorAll('button').length!==2)throw new Error('incomplete choice');
	`)
	gm.call("Emulation.setDeviceMetricsOverride", map[string]any{"width": 425, "height": 850, "deviceScaleFactor": 1, "mobile": false})
	run(gm, `await new Promise(r=>setTimeout(r,350))`)
	capture(gm, "gm-narrow")
	run(gm, `const {q,wait}=window.impactUI;
	 [...document.querySelectorAll('.rollbox .choices button')].find(b=>b.textContent.includes('Разместить двух Волков')).click();
	 await wait(()=>!q('.rollbox .choices button'),'resolved');`)
	run(player, `const {q,wait}=window.impactUI;
	  await wait(()=>[...document.querySelectorAll('.token-row')].filter(el=>el.innerText.includes('Волк')).length===2,'wolf tokens');`)
	capture(player, "player-pack")
}

func TestBrowserDNDObjectAnchors(t *testing.T) {
	chrome := os.Getenv("ATLAS_CHROME")
	if chrome == "" {
		t.Skip("set ATLAS_CHROME for real browser checks")
	}
	f := newDiceCommandFixture(t)
	f.server.mu.Lock()
	r1Install(t, f, loadWorkingDND(t, f), "roper", "radan")
	for _, tok := range []Token{placeConditionToken(f, "token-a", "roper", "gm", 350, 200), placeConditionToken(f, "victim", "radan", "bob", 510, 200)} {
		tok.Size = 40
		f.sceneA.Tokens[tok.ID] = tok
	}
	setupConditionMap(f)
	f.sceneA.MapTools.Calibration.MetersPerUnit = .03
	f.session.CombatSettings.ActionRollMode = "manual"
	f.rng.values = []int{19, 7}
	placeObjectForAction(t, f, "tendril", "cord", 470, 200, 30)
	f.server.mu.Unlock()
	run, capture := impactBrowserTools(t)
	gm, _, closeGM := openRulesetBrowser(t, chrome, f.host.URL, f.gm)
	defer closeGM()
	player, _, closePlayer := openRulesetBrowser(t, chrome, f.host.URL, f.bob)
	defer closePlayer()
	run(gm, impactBrowserSetup+`
	  await select('Верёвочник');
	  await action('tether','Тактика');
	  window.dispatchEvent(new Event('pagehide'));
	  await wait(()=>q('.character-action-target-prompt').innerText.includes('доступный объект'),'object admission');
	  await pick(470,200);
	  const button=await wait(()=>[...document.querySelectorAll('button')].find(b=>b.innerText.includes('Выбрать жертву')),'victim');
	  button.click();
	  await wait(()=>q('.character-action-target-prompt').innerText.includes('Выбрать жертву'),'victim prompt');
	  await pick(510,200);
	  await wait(()=>!button.isConnected,'linked');
	`)
	capture(gm, "gm-link")
	run(player, impactBrowserSetup+`
	  await select('Радан');
	  await action('common.break_object','Связи');
	  window.dispatchEvent(new Event('pagehide'));
	  await wait(()=>q('.character-action-target-prompt').innerText.includes('доступный объект'),'object admission');
	`)
	capture(player, "player-target")
	run(player, `const {q,pick,primary,wait}=window.impactUI;
	  await pick(470,200);
	  const button=await wait(primary,'manual roll');
	  if(!q('.rollbox').innerText.includes('Урон объекту'))button.click();
	  await wait(()=>q('.rollbox')?.innerText.includes('Урон объекту')&&primary(),'damage');
	`)
	capture(player, "player-damage")
	f.server.mu.Lock()
	linked := f.session.movementLinkActive("radan")
	f.server.mu.Unlock()
	if !linked {
		t.Fatal("not held before damage")
	}
	run(player, `const {q,primary,wait}=window.impactUI;
	  primary().click();
	  await wait(()=>!primary(),'resolution');
	  await new Promise(r=>setTimeout(r,350));
	`)
	capture(player, "player-released")
	run(player, `const {q,pick,action,wait}=window.impactUI;
	  await action('common.break_object','Связи');
	  window.dispatchEvent(new Event('pagehide'));
	  await wait(()=>q('.character-action-target-prompt').innerText.includes('нет подходящих объектов'),'broken object excluded');
	  await pick(470,200);
	  await wait(()=>q('.character-action-target-prompt').innerText.includes('Действие недоступно для этого объекта'),'reason');
	  const overlay=q('.dice-total-overlay:not([hidden])');
	  if(overlay&&overlay.getBoundingClientRect().bottom>q('.character-action-target-prompt').getBoundingClientRect().top)throw new Error('roll covers rejection');
	`)
	capture(player, "player-unavailable")
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	if f.session.movementLinkActive("radan") || f.sceneA.Elements["cord"].Interaction.Attributes["hp"] != float64(0) {
		t.Fatal("not released")
	}
}

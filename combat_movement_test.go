package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func movementFixture(t *testing.T) (*Session, *Scene, *Member) {
	t.Helper()
	data, err := os.ReadFile("examples/definitions/ruleset-v05-movement.toml")
	if err != nil {
		t.Fatal(err)
	}
	rs, err := ParseRulesetTOML(data)
	if err != nil {
		t.Fatal(err)
	}
	reg, err := MergeDefinitionRegistries(DefinitionRegistries{Ruleset: rs.Registry})
	if err != nil {
		t.Fatal(err)
	}
	chars, err := seedRulesetCharacters(nil, nil, rs, reg)
	if err != nil {
		t.Fatal(err)
	}
	member := &Member{ID: "player", Name: "Player", Role: "player", Secret: "player-key"}
	scene := newScene("arena", "Arena")
	scene.Published = true
	scene.MapTools.Calibration = MapCalibration{MetersPerUnit: .1, CellSize: 10}
	f := firstFloorID(scene)
	token := Token{ID: "a", FloorID: f, LayerID: layerIDByKind(scene, f, layerKindTokens), Size: 80, Opacity: 1, CharacterInstanceID: "runner", OwnerIDs: []string{member.ID}}
	scene.Tokens[token.ID] = token
	scene.Initiative.Entries = []InitiativeEntry{{"a", 10}}
	scene.rebuildRuntime()
	ss := &Session{ID: "movement-test", Name: "Movement", Invite: "invite", Members: map[string]*Member{member.ID: member}, Keys: map[string]string{member.Secret: member.ID}, Assets: map[string]Asset{}, Ruleset: rs, CharacterInstances: chars, Scenes: map[string]*Scene{scene.ID: scene}, RegistryRevision: 1, CharacterRevision: 1, CampaignRevision: 1, LibraryRevision: 1}
	rebuildCharacterReferences(ss)
	return ss, scene, member
}

func movementTurn(t *testing.T, ss *Session, scene *Scene, operation string) {
	t.Helper()
	b := effectClockBatch{ss: ss}
	next, err := b.initiative(scene, &InitiativeCommand{Operation: operation}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	scene.Initiative = next
}

func movementCommand(scene *Scene, token Token, seq uint64, x, y float64) Command {
	return Command{Type: "combatMove", Client: "movement", Seq: seq, SceneID: scene.ID, Token: Token{ID: token.ID, FloorID: token.FloorID, X: x, Y: y}, CombatMove: &CombatMove{Turn: scene.Initiative.MovementTurn, Resource: "movement", From: ScenePoint{token.X, token.Y}, GeometryRevision: scene.Floors[token.FloorID].GeometryRevision, Scale: scene.MapTools.Calibration.MetersPerUnit}}
}

func TestMovementRulesetMarkerAndCost(t *testing.T) {
	ss, _, _ := movementFixture(t)
	r, err := rollRegistry(ss)
	if err != nil {
		t.Fatal(err)
	}
	if movementResourceID(r.Stats) != "movement" {
		t.Fatal("missing marker")
	}
	_, max, err := movementBudget(ss.CharacterInstances["runner"], r, "movement")
	if err != nil || max != 9144 {
		t.Fatalf("30 ft: %d %v", max, err)
	}
	data, _ := os.ReadFile("examples/definitions/ruleset-v05-movement.toml")
	for _, invalid := range []string{string(data) + "\n[stat.other]\nname = \"Other\"\nresource = true\nmovement = true\ndefault = 1\n", strings.Replace(string(data), "resource = true", "resource = false", 1), strings.Replace(string(data), "type = \"integer\"", "type = \"boolean\"", 1), strings.Replace(string(data), "movement = true", "movement = 1", 1)} {
		if _, err := ParseRulesetTOML([]byte(invalid)); err == nil {
			t.Fatal("invalid movement marker accepted")
		}
	}
	for _, tc := range []struct {
		scale, x float64
		want     int64
	}{{.3048, 30, 9144}, {.1, .00000001, 1}, {.1, 50, 5000}, {.1, 0, 0}} {
		if cost, ok := movementCost(MapCalibration{MetersPerUnit: tc.scale}, ScenePoint{}, ScenePoint{X: tc.x}); !ok || cost != tc.want {
			t.Fatalf("cost %d, want %d", cost, tc.want)
		}
	}
	if _, ok := movementCost(MapCalibration{}, ScenePoint{}, ScenePoint{X: 1}); ok {
		t.Fatal("uncalibrated movement accepted")
	}
}

func TestMovementTurnRefillAndAliases(t *testing.T) {
	ss, scene, m := movementFixture(t)
	alias := scene.Tokens["a"]
	alias.ID = "copy"
	scene.Tokens[alias.ID] = alias
	scene.Initiative.Entries = append(scene.Initiative.Entries, InitiativeEntry{"copy", 5})
	scene.rebuildRuntime()
	rebuildCharacterReferences(ss)
	movementTurn(t, ss, scene, "start")
	p := &peer{member: m, sceneID: scene.ID, activeTokenID: "a", floorID: alias.FloorID}
	command := movementCommand(scene, scene.Tokens["a"], 1, 30, 40)
	next, err := validateCombatMove(ss, scene, p, command, scene.Tokens["a"])
	if err != nil || next.ResourceCurrent["movement"].Integer() != 4144 {
		t.Fatalf("debit: %v", err)
	}
	ss.CharacterInstances[next.ID] = next
	movementTurn(t, ss, scene, "next")
	if got := ss.CharacterInstances[next.ID].ResourceCurrent["movement"].Integer(); got != 4144 {
		t.Fatalf("duplicate token refilled: %d", got)
	}
	if _, err := validateCombatMove(ss, scene, p, command, scene.Tokens["a"]); err == nil {
		t.Fatal("stale turn accepted")
	}
	movementTurn(t, ss, scene, "next")
	if got := ss.CharacterInstances[next.ID].ResourceCurrent["movement"].Integer(); got != 9144 {
		t.Fatalf("new round did not refill: %d", got)
	}
}

func TestCombatMoveAtomicReceiptAndRollback(t *testing.T) {
	ss, scene, m := movementFixture(t)
	ss.MovementPolicy.SingleSegment = true
	movementTurn(t, ss, scene, "start")
	s := testServer(t, t.TempDir())
	s.sessions[ss.ID] = ss
	s.dirty = true
	if err := s.saveLocked(); err != nil {
		t.Fatal(err)
	}
	p := &peer{member: m, session: ss.ID, sceneID: scene.ID, activeTokenID: "a", floorID: scene.Tokens["a"].FloorID, out: make(chan any, 64)}
	check := func(x float64, remaining int64) {
		t.Helper()
		if scene.Tokens["a"].X != x || ss.CharacterInstances["runner"].ResourceCurrent["movement"].Integer() != remaining {
			t.Fatalf("position/resource mismatch: %v/%v", scene.Tokens["a"].X, ss.CharacterInstances["runner"].ResourceCurrent)
		}
	}
	// Neither legacy preview nor final can bypass the policy.
	s.command(ss, p, Command{Type: "move", Token: Token{ID: "a", X: 40}})
	check(0, 9144)
	s.command(ss, p, Command{Type: "final", Client: "legacy", Seq: 1, Token: Token{ID: "a", X: 40}})
	check(0, 9144)
	if ss.Receipts[m.ID+":legacy"].Error == "" {
		t.Fatal("legacy final accepted")
	}
	s.command(ss, p, Command{Type: "final", Client: "admin-forged", Seq: 1, AdministrativeMove: true, Token: Token{ID: "a", X: 40}})
	check(0, 9144)
	if ss.Receipts[m.ID+":admin-forged"].Error == "" {
		t.Fatal("player used admin bypass")
	}
	cmd := movementCommand(scene, scene.Tokens["a"], 1, 40, 0)
	blocker := filepath.Join(s.root, "sessions.json.tmp")
	if err := os.Mkdir(blocker, 0755); err != nil {
		t.Fatal(err)
	}
	s.command(ss, p, cmd)
	check(0, 9144)
	if ss.Receipts[m.ID+":movement"].Seq != 0 || len(scene.Initiative.MovementUsed) != 0 {
		t.Fatal("failed save leaked receipt or used segment")
	}
	if err := os.Remove(blocker); err != nil {
		t.Fatal(err)
	}
	s.command(ss, p, cmd)
	check(40, 5144)
	if ss.Receipts[m.ID+":movement"].Error != "" {
		t.Fatal(ss.Receipts[m.ID+":movement"].Error)
	}
	// Reconnect and resend the same reliable request: the receipt is authoritative.
	p2 := &peer{member: m, session: ss.ID, sceneID: scene.ID, activeTokenID: "a", floorID: p.floorID, out: make(chan any, 64)}
	s.command(ss, p2, cmd)
	check(40, 5144)
	second := movementCommand(scene, scene.Tokens["a"], 2, 50, 0)
	s.command(ss, p2, second)
	check(40, 5144)
	if ss.Receipts[m.ID+":movement"].Error == "" {
		t.Fatal("single segment bypassed")
	}
	// Resource editing must not be usable to replenish movement directly.
	val := IntegerStatValue(9144)
	s.command(ss, p2, Command{Type: "characterResourceCurrentSet", Client: "edit", Seq: 1, CharacterID: "runner", StatID: "movement", StatValue: &val})
	check(40, 5144)
}

func TestPaidRotationRuleAndSourceEdit(t *testing.T) {
	ss, _, _ := movementFixture(t)
	if rulesetTurnCost(ss) != nil {
		t.Fatal("turn must be free by default")
	}
	data, err := os.ReadFile("examples/definitions/ruleset-v05-movement.toml")
	if err != nil {
		t.Fatal(err)
	}
	rs, err := ParseRulesetTOML([]byte(strings.Replace(string(data), "movement = true", "movement = true\nturn_cost_percent = 1.0", 1)))
	if err != nil {
		t.Fatal(err)
	}
	ss.Ruleset = rs
	rule := rulesetTurnCost(ss)
	if rule == nil || !rule.Enabled || rule.Percent != 1 || rule.Resource != "movement" {
		t.Fatalf("unexpected turn rule: %+v", rule)
	}
	price, disabled := "2.5", "false"
	next, err := compileMechanicEdits(rs, []mechanicDefinitionEdit{{Kind: "stat", ID: "movement", Fields: []mechanicFieldEdit{{Path: []string{"turn_cost_percent"}, Value: &price}, {Path: []string{"turn_cost_enabled"}, Value: &disabled}}}})
	if err != nil {
		t.Fatal(err)
	}
	ss.Ruleset = next
	if rule := rulesetTurnCost(ss); rule == nil || rule.Enabled || rule.Percent != 2.5 {
		t.Fatalf("unexpected edited turn rule: %+v", rule)
	}
	for _, tc := range []struct {
		maximum           int64
		from, to, percent float64
		want              int64
	}{{9144, 350, 10, 1, 366}, {9144, 0, 90, 2, 3292}, {9144, 0, 5, 1, 92}, {0, 0, 5, 1, 1}, {9144, 0, 90, 0, 0}} {
		got, ok := turnCost(tc.maximum, tc.from, tc.to, tc.percent)
		if !ok || got != tc.want {
			t.Fatalf("turn price: %d != %d", got, tc.want)
		}
	}
}

func TestPaidRotationAtomicManoeuvre(t *testing.T) {
	ss, scene, member := movementFixture(t)
	data, err := os.ReadFile("examples/definitions/ruleset-v05-movement.toml")
	if err != nil {
		t.Fatal(err)
	}
	rs, err := ParseRulesetTOML([]byte(strings.Replace(string(data), "movement = true", "movement = true\nturn_cost_percent = 1.0", 1)))
	if err != nil {
		t.Fatal(err)
	}
	ss.Ruleset = rs
	scene.ObstacleSettings.FieldOfView = true
	ss.VisionVisual = &VisionVisualSettings{AngleOverride: 45}
	ss.MovementPolicy.SingleSegment = true
	movementTurn(t, ss, scene, "start")
	s := testServer(t, t.TempDir())
	s.sessions[ss.ID] = ss
	p := &peer{member: member, session: ss.ID, sceneID: scene.ID, activeTokenID: "a", floorID: scene.Tokens["a"].FloorID, out: make(chan any, 64)}
	from, to := 0.0, 90.0
	s.command(ss, p, Command{Type: "visionDirectionPreview", Client: "preview", Token: Token{ID: "a"}, LookAngle: &to})
	if scene.Tokens["a"].LookAngle != 0 {
		t.Fatal("paid preview changed real heading")
	}
	cmd := movementCommand(scene, scene.Tokens["a"], 1, 0, 0)
	cmd.LookAngle = &to
	cmd.CombatMove.FromAngle = &from
	expected := int64(1646)
	cmd.CombatMove.ExpectedCost = &expected
	s.command(ss, p, cmd)
	if issue := ss.Receipts[member.ID+":movement"].Error; issue != "" {
		t.Fatal(issue)
	}
	if scene.Tokens["a"].LookAngle != to || ss.CharacterInstances["runner"].ResourceCurrent["movement"].Integer() != 7498 || len(scene.Initiative.MovementUsed) != 0 {
		t.Fatal("rotation must charge once without using the movement segment")
	}
	s.command(ss, p, cmd)
	if ss.CharacterInstances["runner"].ResourceCurrent["movement"].Integer() != 7498 {
		t.Fatal("duplicate receipt charged twice")
	}
}

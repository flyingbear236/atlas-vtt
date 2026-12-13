package server

import (
	"strings"
	"testing"

	defs "planar/internal/definition"
)

func TestCharacterParameterUnifiedAddRemoveAndPresetIsolation(t *testing.T) {
	fixture := newCharacterCommandFixture(t)
	fixture.server.mu.Lock()
	defer fixture.server.mu.Unlock()
	session := fixture.session
	preset := session.Ruleset.Registry.Presets["wolf"]
	member := session.Members[session.Keys[fixture.gm["key"]]]
	alice := session.Members[session.Keys[fixture.alice["key"]]]
	linked := NewCharacterInstance("unified-test", &preset)
	session.CharacterInstances[linked.ID] = linked
	apply := func(command Command) error {
		mutation := newCharacterMutation(session)
		err := applyCharacterCommand(session, member, fixture.sceneA.ID, command, mutation)
		if err != nil {
			mutation.rollback()
		}
		return err
	}
	stamina := defs.StatDefinition{ID: "stamina", Name: "Stamina", Type: defs.StatTypeInteger, Kind: defs.StatKindResource}
	if err := apply(Command{Type: "characterParameterAdd", CharacterID: linked.ID, StatID: "stamina", StatValue: statValuePointer(defs.IntegerStatValue(20)), StatDefinition: &stamina}); err != nil {
		t.Fatal(err)
	}
	instance := session.CharacterInstances[linked.ID]
	if instance.Materialized == nil || instance.Materialized.ResourceInitial["stamina"].Integer() != 20 || instance.Materialized.Stats["hp"].Integer() != 11 {
		t.Fatalf("add failed to materialize and retain preset values: %+v", instance)
	}
	if session.Ruleset.Registry.Stats["stamina"].Kind != defs.StatKindResource {
		t.Fatal("missing resource definition")
	}
	instance.ResourceCurrent = map[string]defs.StatValue{"stamina": defs.IntegerStatValue(5)}
	session.CharacterInstances[linked.ID] = instance
	if err := apply(Command{Type: "characterParameterRemove", CharacterID: linked.ID, StatID: "stamina"}); err != nil {
		t.Fatal(err)
	}
	instance = session.CharacterInstances[linked.ID]
	if _, ok := instance.Materialized.ResourceInitial["stamina"]; ok {
		t.Fatal("initial resource survived removal")
	}
	if _, ok := instance.ResourceCurrent["stamina"]; ok {
		t.Fatal("current resource survived removal")
	}
	if _, ok := session.Ruleset.Registry.Stats["stamina"]; !ok {
		t.Fatal("removing value deleted global definition")
	}
	if err := apply(Command{Type: "characterParameterRemove", CharacterID: linked.ID, StatID: "hp"}); err != nil {
		t.Fatal(err)
	}
	if _, ok := session.CharacterInstances[linked.ID].Materialized.Stats["hp"]; ok {
		t.Fatal("inherited stat survived removal")
	}
	if preset.Stats["hp"].Integer() != 11 || session.Ruleset.Registry.Presets["wolf"].Stats["hp"].Integer() != 11 {
		t.Fatal("character removal changed preset")
	}
	if err := apply(Command{Type: "characterParameterAdd", CharacterID: linked.ID, StatID: "hp", StatValue: statValuePointer(defs.IntegerStatValue(8))}); err != nil {
		t.Fatal(err)
	}
	if session.CharacterInstances[linked.ID].Materialized.Stats["hp"].Integer() != 8 {
		t.Fatal("existing definition was not re-added")
	}
	if err := apply(Command{Type: "characterParameterAdd", CharacterID: linked.ID, StatID: "hp", StatValue: statValuePointer(defs.IntegerStatValue(10))}); !strings.Contains(err.Error(), "already assigned") {
		t.Fatalf("duplicate parameter: %v", err)
	}
	mutation := newCharacterMutation(session)
	if err := applyCharacterCommand(session, alice, fixture.sceneA.ID, Command{Type: "characterParameterRemove", CharacterID: linked.ID, StatID: "hp"}, mutation); err == nil {
		t.Fatal("player removed parameter")
	}
	mutation.rollback()
}

func TestCharacterParameterNewFloatDefinitionRejectedAtomically(t *testing.T) {
	fixture := newCharacterCommandFixture(t)
	fixture.server.mu.Lock()
	defer fixture.server.mu.Unlock()
	session := fixture.session
	member := session.Members[session.Keys[fixture.gm["key"]]]
	instance := NewCharacterInstance("float-rejection-test", nil)
	session.CharacterInstances[instance.ID] = instance
	// A character without a preset uses the same add/remove flow.
	add := func(command Command) error {
		mutation := newCharacterMutation(session)
		err := applyCharacterCommand(session, member, fixture.sceneA.ID, command, mutation)
		if err != nil {
			mutation.rollback()
		}
		return err
	}
	if err := add(Command{Type: "characterParameterAdd", CharacterID: instance.ID, StatID: "dexterity", StatValue: statValuePointer(defs.IntegerStatValue(9))}); err != nil {
		t.Fatal(err)
	}
	custom := defs.StatDefinition{ID: "has_luck", Name: "Luck", Type: defs.StatTypeBoolean}
	if err := add(Command{Type: "characterParameterAdd", CharacterID: instance.ID, StatID: "has_luck", StatValue: statValuePointer(defs.BooleanStatValue(true)), StatDefinition: &custom}); err != nil {
		t.Fatal(err)
	}
	if !session.CharacterInstances[instance.ID].Materialized.Stats["has_luck"].Boolean() {
		t.Fatal("boolean parameter not added to empty character")
	}
	if err := add(Command{Type: "characterParameterRemove", CharacterID: instance.ID, StatID: "has_luck"}); err != nil {
		t.Fatal(err)
	}
	if _, ok := session.CharacterInstances[instance.ID].Materialized.Stats["has_luck"]; ok {
		t.Fatal("boolean parameter not removed")
	}
	value := defs.NumberStatValue(1.5)
	def := defs.StatDefinition{ID: "decimal_new", Name: "Decimal", Type: defs.StatTypeNumber}
	mutation := newCharacterMutation(session)
	if err := applyCharacterCommand(session, member, fixture.sceneA.ID, Command{Type: "characterParameterAdd", CharacterID: instance.ID, StatID: def.ID, StatValue: &value, StatDefinition: &def}, mutation); err == nil {
		t.Fatal("float definition accepted")
	}
	mutation.rollback()
	if _, ok := session.Ruleset.Registry.Stats[def.ID]; ok {
		t.Fatal("invalid definition leaked")
	}
	if _, ok := session.CharacterInstances[instance.ID].Materialized.Stats[def.ID]; ok {
		t.Fatal("invalid value leaked")
	}
}

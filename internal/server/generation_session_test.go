package server

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestCharacterGenerationSession(t *testing.T) {
	session, player := executorSession(t)
	gm := &Member{ID: "director", Role: "gm"}
	session.Members[gm.ID] = gm
	example := generationExample(t)
	old, err := ParseRulesetTOML([]byte(example))
	if err != nil {
		t.Fatal(err)
	}
	registry, err := MergeDefinitionRegistries(DefinitionRegistries{Ruleset: old.Registry})
	if err != nil {
		t.Fatal(err)
	}
	session.Ruleset = old
	for _, id := range []string{"hero", "goblin"} {
		c, err := registry.GenerateCharacter(id, "skeleton", GenerationOverrides{}, "session-"+id)
		if err != nil {
			t.Fatal(err)
		}
		session.CharacterInstances[id] = c
	}
	hero := session.CharacterInstances["hero"]
	install := func(extra string) (Session, error) {
		candidate, err := CompileRulesetFiles(map[string]string{"base.toml": example, "extra.toml": extra})
		if err != nil {
			return Session{}, err
		}
		updated, _, err := prepareRulesetInstall(session, candidate)
		return updated, err
	}
	if _, err := install("[generation.broken]\ntrait=true\nname='Bad'\nactions=['action.missing']"); err == nil {
		t.Fatal("broken rules accepted")
	}
	next, err := install("[generation.bold]\ntrait=true\nname='Смелый'\nactions=['action.claws']")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(next.CharacterInstances["hero"], hero) || session.Ruleset.Generation["bold"] != nil {
		t.Fatal("existing character or active rules mutated")
	}
	session = &next
	session.RegistryRevision++
	_, err = characterSnapshotForMember(session, gm, "hero", 1)
	if err != nil || session.Ruleset.Registry.mechanics.generation.traits["bold"].source.Name != "Смелый" {
		t.Fatal("new trait missing", err)
	}
	playerSheet, err := characterSnapshotForMember(session, player, "hero", 1)
	if err != nil || playerSheet.Instance.Generation != nil {
		t.Fatal("player catalog", err)
	}
	cmd := Command{Type: "characterTraitAdd", CharacterID: "hero", TraitID: "rich", ExpectedRegistryRevision: &session.RegistryRevision}
	apply := func(m *Member) error {
		return applyCharacterCommand(session, m, "arena", cmd, newCharacterMutation(session))
	}
	if apply(player) == nil {
		t.Fatal("player added a trait")
	}
	if err := apply(gm); err != nil {
		t.Fatal(err)
	}
	after := session.CharacterInstances["hero"]
	if len(after.Inventory) <= len(hero.Inventory) {
		t.Fatal("no reward")
	}
	if err := apply(gm); err != nil || !reflect.DeepEqual(after, session.CharacterInstances["hero"]) {
		t.Fatal("retry", err)
	}
	session.CombatSceneID = "arena"
	scene := session.Scenes["arena"]
	b := newChangeBuilder(session, "arena", gm.ID, cmd, "", "", currentChangeRevisions(session, "arena"))
	b.character(hero, after)
	step := &combatStep{ChangeSet: b.set}
	same := func(want CharacterInstance) {
		a, _ := json.Marshal(want)
		v, _ := json.Marshal(session.CharacterInstances["hero"])
		if string(a) != string(v) {
			t.Fatal("incorrect history restore")
		}
	}
	applyCombatTestStep(t, session, scene, step, false)
	same(hero)
	applyCombatTestStep(t, session, scene, step, true)
	same(after)
	cmd.TraitID = "tall"
	if err := apply(gm); err != nil {
		t.Fatal(err)
	}
	checkHP := func(want int64) {
		view, err := characterSnapshotForMember(session, gm, "hero", 1)
		if err != nil || view.Effective.Resources["hp"].Initial.Integer() != want || view.Effective.Resources["hp"].Current.Integer() != 18 {
			t.Fatal("trait effect", err, view.Effective.Resources)
		}
	}
	checkHP(28)
	cmd.Type = "characterTraitRemove"
	if err := apply(gm); err != nil {
		t.Fatal(err)
	}
	checkHP(18)
}

func TestCharacterGenerationWardrobe(t *testing.T) {
	base := withAppearancePacks(t, "bandit", "soldier")
	rules, err := base.compileFiles(map[string]string{"sample.toml": generationExample(t) + `
[generation.domain]
domains = { species = ["human", "cat", "orc"], profession = ["bandit", "soldier"] }
[generation.bandit]
when = { profession = "bandit" }
items = [{ id = "tool", object = "object.bow" }]
[preset.guard]
name = "Guard"
tags = { profession = "bandit", species = "human" }
appearance = { outfit = "test.bandit:coat" }
`}, true)
	if err != nil {
		t.Fatal(err)
	}
	r, err := MergeDefinitionRegistries(DefinitionRegistries{Ruleset: rules.Registry})
	if err != nil {
		t.Fatal(err)
	}
	c, err := r.GenerateCharacter("first", "guard", GenerationOverrides{}, "one")
	if err != nil || len(c.Inventory) != 1 || c.Appearance.Outfit != "test.bandit:coat" {
		t.Fatal("source", err)
	}
	other, err := r.GenerateCharacter("second", "guard", GenerationOverrides{Tags: map[string]any{"profession": "soldier"}}, "one")
	if err != nil || len(other.Inventory) != 0 || other.Generation.Warning == "" || other.Appearance.Outfit != "test.soldier:coat" {
		t.Fatal("override", err)
	}
	c.Appearance, err = r.appearance.Change(c.Appearance, "outfit", "test.soldier:coat")
	if err != nil || c.Generation.tag("profession") != "bandit" || c.Appearance.Tag("profession") != "soldier" {
		t.Fatal("visual edit", err)
	}
	saved := c.Appearance
	session := &Session{CharacterInstances: map[string]CharacterInstance{"first": c}, Ruleset: withAppearancePacks(t, "bandit")}
	if _, err = session.refreshAppearances(); err != nil || session.CharacterInstances["first"].OriginalAppearance != saved {
		t.Fatal("original lost", err)
	}
	session.Ruleset = rules
	if _, err = session.refreshAppearances(); err != nil || session.CharacterInstances["first"].Appearance != saved {
		t.Fatal("restoration", err)
	}
}

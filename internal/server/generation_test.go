package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func generationExample(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile("examples/character-generation.toml")
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestCharacterGenerationGuide(t *testing.T) {
	files, err := filepath.Glob("ATLAS-ruleset-authoring-guide-v*.md")
	if err != nil || len(files) != 1 {
		t.Fatal("authoring guide", err)
	}
	data, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatal(err)
	}
	_, section, ok := strings.Cut(strings.ReplaceAll(string(data), "\r\n", "\n"), "### 9.3.2.")
	if !ok {
		t.Fatal("missing generation section")
	}
	section, _, _ = strings.Cut(section, "### 9.4.")
	examples := map[string]string{"common.toml": generationExample(t)}
	for _, fragment := range strings.Split(section, "```toml\n")[1:] {
		source, _, _ := strings.Cut(fragment, "```")
		if strings.HasPrefix(source, "[action.claws]") {
			if !strings.Contains(examples["common.toml"], source) {
				t.Fatal("guide action differs from example")
			}
			continue
		}
		examples["extra.toml"] += source + "\n"
	}
	snapshot, err := CompileRulesetFiles(examples)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := MergeDefinitionRegistries(DefinitionRegistries{Ruleset: snapshot.Registry})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"athlete", "visitor"} {
		c, err := registry.GenerateCharacter("test", id, GenerationOverrides{}, "example")
		if err != nil {
			t.Fatal(err)
		}
		if n := c.ResourceCurrent["hp"].Integer(); id == "athlete" && (n < 12 || n > 18) {
			t.Fatal("initial current", n)
		}
	}
}

func TestCharacterGeneration(t *testing.T) {
	example := generationExample(t)
	snapshot, err := ParseRulesetTOML([]byte(example))
	if err != nil {
		t.Fatal(err)
	}
	r, err := MergeDefinitionRegistries(DefinitionRegistries{Ruleset: snapshot.Registry})
	if err != nil {
		t.Fatal(err)
	}
	generate := func(name, seed string, o GenerationOverrides) CharacterInstance {
		t.Helper()
		c, err := r.GenerateCharacter("hero", name, o, seed)
		if err != nil {
			t.Fatal(err)
		}
		if err := ValidateCharacterInstance(c, r); err != nil {
			t.Fatal(err)
		}
		return c
	}
	skeleton := generate("skeleton", "bare", GenerationOverrides{})
	if len(skeleton.Generation.Tags) != 0 || skeleton.Appearance.Tag("age") != "adult" || len(skeleton.Inventory) != 1 || skeleton.ResourceCurrent["hp"].Integer() != 18 {
		t.Fatal(skeleton)
	}
	a := generate("commoner", "fixed", GenerationOverrides{})
	if !reflect.DeepEqual(a, generate("commoner", "fixed", GenerationOverrides{})) {
		t.Fatal("unstable generation")
	}
	has := func(c CharacterInstance, id string) bool {
		return slices.ContainsFunc(c.Generation.Sources, func(s GenerationSource) bool { return s.Trait == id })
	}
	for i := range 12 {
		draw := generate("commoner", string(rune('a'+i)), GenerationOverrides{Tags: map[string]any{"species": "cat", "age": "any", "variation": "any"}})
		if has(draw, "tall") == has(draw, "rich") || !has(draw, "coward") || draw.Generation.tag("variation") != draw.Appearance.Tag("variation") {
			t.Fatal("incorrect cat distribution")
		}
	}
	opts := GenerationOverrides{Tags: map[string]any{"species": "cat", "age": "child", "gender": nil}, Include: []string{"tall", "rich"}}
	cat := generate("commoner", "cat", opts)
	if cat.Generation.tag("gender") != "" || cat.Generation.tag("species") != "cat" || len(cat.Inventory) < 2 || cat.ResourceCurrent["hp"].Integer() != 50 {
		t.Fatal(cat)
	}
	if !has(cat, "coward") {
		t.Fatal("required trait missing")
	}
	opts.Exclude = []string{"coward"}
	if _, err := r.GenerateCharacter("hero", "commoner", opts, "cat"); err == nil {
		t.Fatal("required trait excluded")
	}
	session, member := executorSession(t)
	session.Ruleset = snapshot
	session.CharacterInstances = map[string]CharacterInstance{"hero": cat, "goblin": skeleton}
	result, err := ExecuteRulesetAction(session, "arena", member, ActionExecutionRequest{CharacterID: "hero", ActionID: "claws"}, &deterministicDiceRNG{values: []int{0}, failAt: 1})
	if err != nil || result.Roll == nil || result.Roll.Total != 3 {
		t.Fatalf("handler: %v", err)
	}
	copy := r.duplicateCharacter(cat, "other", snapshot)
	if copy.Appearance != cat.Appearance || copy.Inventory[0].ID == cat.Inventory[0].ID || !reflect.DeepEqual(copy.Materialized, cat.Materialized) {
		t.Fatal("incorrect copy")
	}
	batch, err := session.collectionTokens(&npcSpawnRequest{Count: 2, Placements: []collectionPlacement{{Key: "p:commoner", Count: 2, Copy: true}}}, r)
	if err != nil || batch[0].character.Generation.Seed == batch[1].character.Generation.Seed {
		t.Fatal("batch", err)
	}
	c := cat
	for _, add := range []bool{false, true, true} {
		c, err = r.setTrait(c, "rich", add)
		if err != nil {
			t.Fatal(err)
		}
		c.Persistent = true
		data, err := EncodeCharacterTOML(c, nil, r)
		if err != nil {
			t.Fatal(err)
		}
		c, err = DecodeCharacterTOML(data, nil, r)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(c.Inventory, cat.Inventory) || has(c, "rich") != add {
			t.Fatal("reward repeated or lost")
		}
	}
	next, err := CompileRulesetFiles(map[string]string{"base.toml": example, "extra.toml": "[generation.bold]\ntrait=true\nname='Смелый'\nactions=['action.claws']"})
	if err != nil {
		t.Fatal(err)
	}
	saved, err := json.Marshal(next)
	if err != nil {
		t.Fatal(err)
	}
	var restored RulesetSnapshot
	if err = json.Unmarshal(saved, &restored); err != nil {
		t.Fatal(err)
	}
	r, err = MergeDefinitionRegistries(DefinitionRegistries{Ruleset: restored.Registry})
	if err != nil {
		t.Fatal(err)
	}
	updated, err := r.setTrait(c, "bold", true)
	if err != nil || has(c, "bold") || !has(updated, "bold") || updated.Appearance != c.Appearance || !reflect.DeepEqual(c.Inventory, updated.Inventory) {
		t.Fatal("ruleset update", err)
	}
	updated, err = r.setTrait(updated, "bold", false)
	if err != nil {
		t.Fatal(err)
	}
	state, err := characterStatsForRegistry(updated, r)
	if err != nil || !slices.Contains(state.ActionSources, ActionSource{ActionID: "claws"}) {
		t.Fatal("lost shared action", err)
	}
	if _, err := ParseRulesetTOML([]byte(strings.Replace(example, "actor.tags.species", "actor.appearance.species", 1))); err == nil {
		t.Fatal("visual bonus accepted")
	}
	for _, bad := range []string{"{ cat = -1 }", "{ cat = inf }", "{ cat = 'x' }", "{ cat = 0 }", "['cat','cat']"} {
		if _, err := ParseRulesetTOML([]byte(strings.Replace(example, "[\"human\", \"cat\", \"orc\"]", bad, 1))); err == nil {
			t.Fatal("accepted", bad)
		}
	}
	cycle := strings.Replace(example, "count = \"stat.luck\"", "count = \"if(trait.tall, 1, 2)\"", 1)
	if _, err := ParseRulesetTOML([]byte(cycle)); err == nil || !strings.Contains(err.Error(), "rule:orc/0 -> rule:orc/0") {
		t.Fatal("cycle", err)
	}
}

func TestCharacterGenerationIndirectVisualBonus(t *testing.T) {
	example := strings.Replace(generationExample(t), `roll = "1d6 + if(actor.tags.species == 'cat', 2, 0)"`, `var.bonus = "if(actor.appearance.species == 'cat', 2, 0)"
roll = "1d6 + var.bonus"`, 1)
	if _, err := ParseRulesetTOML([]byte(example)); err == nil || !strings.Contains(err.Error(), "game tags") {
		t.Fatal("indirect bonus", err)
	}
}

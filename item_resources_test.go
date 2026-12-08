package main

import (
	"strings"
	"testing"
)

const itemResourceRules = `
[action.tap]
name = "Выстрел"
target = "select(character)"
roll = "1d20"
var.rounds = "min(1, source.stock.loaded)"
modes.standard = { name = "Выстрел", when = "source.stock.loaded > 0", cost = {} }
apply = { path = "source.stock.loaded", formula = "value - var.rounds" }
outcomes = [{ id = "hit", name = "Попадание", when = "roll >= 10" }, { id = "miss", name = "Промах" }]
[action.burst]
name = "Очередь"
var.rounds = "min(3, source.stock.loaded)"
apply = { path = "source.stock.loaded", formula = "value - var.rounds" }
[action.reload]
name = "Перезарядить"
target = "source"
modes.standard = { name = "Перезарядка", when = "source.stock.reserve > 0", cost = {} }
apply = [{ path = "target.stock.loaded", formula = "source.stock.capacity" }, { path = "target.stock.reserve", formula = "value - 1" }]
[action.random_spend]
name = "Случайный расход"
roll = "1d6"
apply = { path = "source.stock.loaded", formula = "max(0, value - roll)" }
[action.throw]
name = "Бросить"
consume = "source"
[object.gun]
name = "Оружие"
stock = {loaded = 5, reserve = 2, capacity = 5}
resource_fields = {"stock.loaded" = "Патроны", "stock.reserve" = "Магазины"}
actions = ["action.tap", "action.burst", "action.reload", "action.random_spend"]
[object.grenade]
name = "Граната"
actions = ["action.throw"]
[preset.operator]
name = "Боец"
[[preset.operator.inventory]]
id = "gun"
object = "object.gun"
equipped = true
[character.hero]
name = "Герой"
[[character.hero.inventory]]
id = "first"
object = "object.gun"
equipped = true
stock.loaded = 2
[character.target]
name = "Цель"
`

func TestItemResourcesInitializationProjectionAndSpend(t *testing.T) {
	ruleset, err := ParseRulesetTOML([]byte(itemResourceRules))
	if err != nil {
		t.Fatal(err)
	}
	registry, err := MergeDefinitionRegistries(DefinitionRegistries{Ruleset: ruleset.Registry})
	if err != nil {
		t.Fatal(err)
	}
	instances, err := seedRulesetCharacters(nil, nil, ruleset, registry)
	if err != nil {
		t.Fatal(err)
	}
	member := &Member{ID: "player"}
	scene := newScene("arena", "Arena")
	scene.Published = true
	scene.Tokens = map[string]Token{"a": {ID: "a", CharacterInstanceID: "hero", OwnerIDs: []string{member.ID}}, "t": {ID: "t", CharacterInstanceID: "target"}}
	session := &Session{ID: "session", Members: map[string]*Member{member.ID: member}, CharacterInstances: instances, Ruleset: ruleset, Scenes: map[string]*Scene{scene.ID: scene}}
	rebuildCharacterReferences(session)
	if err := applyCharacterItemAdd(session, Command{Type: "characterItemAdd", CharacterID: "hero", ObjectID: "gun", ItemCount: 2, Equipped: boolPointer(true)}, newCharacterMutation(session)); err != nil {
		t.Fatal(err)
	}
	if err := applyCharacterItemAdd(session, Command{Type: "characterItemAdd", CharacterID: "hero", ObjectID: "grenade", ItemCount: 1, Equipped: boolPointer(true)}, newCharacterMutation(session)); err != nil {
		t.Fatal(err)
	}
	instance := session.CharacterInstances["hero"]
	if len(instance.Inventory) != 4 {
		t.Fatalf("inventory: %+v", instance.Inventory)
	}
	first, second, third, grenade := instance.Inventory[0], instance.Inventory[1], instance.Inventory[2], instance.Inventory[3]
	value := func(item InventoryItem, field string) int64 {
		t.Helper()
		v, ok := numericItemField(item.Fields.values, []string{"stock", field})
		if !ok {
			t.Fatalf("missing %s.%s", item.ID, field)
		}
		return v.Integer()
	}
	if value(first, "loaded") != 2 || value(first, "reserve") != 2 || value(second, "loaded") != 5 || value(third, "loaded") != 5 {
		t.Fatal("wrong independent defaults")
	}
	preset := ruleset.Registry.Presets["operator"]
	if value(preset.Inventory[0], "loaded") != 5 {
		t.Fatal("preset missing initialized resource")
	}
	if capacity, ok := itemFieldValue(registry.itemBindings(first), []string{"stock", "capacity"}); !ok || capacity != int64(5) {
		t.Fatalf("definition-only capacity lost: %v", capacity)
	}
	preview := func(action, source string) ActionPreview {
		t.Helper()
		state := mustEffectiveCharacter(t, instance, nil, registry)
		for _, p := range actionPreviewsForSheet(ruleset, instance, state, registry) {
			if p.ActionID == action && p.SourceID == source {
				return p
			}
		}
		t.Fatalf("preview missing %s %s", action, source)
		return ActionPreview{}
	}
	check := func(action, source, name, amount string, conditional bool) {
		t.Helper()
		p := preview(action, source)
		if len(p.ItemSpends) != 1 || p.ItemSpends[0] != (itemSpendView{Name: name, Amount: amount, Conditional: conditional}) {
			t.Fatalf("%s: %+v", action, p.ItemSpends)
		}
	}
	check("tap", first.ID, "Патроны", "1", false)
	check("burst", first.ID, "Патроны", "2", false)
	check("burst", second.ID, "Патроны", "3", false)
	check("reload", first.ID, "Магазины", "1", false)
	check("random_spend", first.ID, "Патроны", "", true)
	check("throw", grenade.ID, "Граната", "1", false)
	out, err := ExecuteRulesetAction(session, "arena", member, ActionExecutionRequest{CharacterID: "hero", ActionID: "tap", SourceID: first.ID, ModeID: "standard", Target: &ActionInstanceRef{CharacterID: "target"}}, &deterministicDiceRNG{values: []int{0}, failAt: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Outcomes) != 1 || out.Outcomes[0].ID != "miss" || out.Plan == nil {
		t.Fatalf("wrong outcome: %+v", out)
	}
	instance = out.Plan.replacements["hero"]
	if value(instance.Inventory[0], "loaded") != 1 || value(instance.Inventory[1], "loaded") != 5 || value(instance.Inventory[2], "loaded") != 5 {
		t.Fatal("miss did not spend exactly one independent resource")
	}
	session.CharacterInstances["hero"] = instance
	check("burst", first.ID, "Патроны", "1", false)
	out, err = ExecuteRulesetAction(session, "arena", member, ActionExecutionRequest{CharacterID: "hero", ActionID: "reload", SourceID: first.ID, ModeID: "standard"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if out.Plan == nil {
		t.Fatal("missing reload plan")
	}
	instance = out.Plan.replacements["hero"]
	if value(instance.Inventory[0], "loaded") != 5 || value(instance.Inventory[0], "reserve") != 1 || value(instance.Inventory[1], "reserve") != 2 {
		t.Fatal("wrong reload or cross-item mutation")
	}
	details := inventoryDetailsForSheet(registry, instance.Inventory)
	if got := details[first.ID].Resources; len(got) != 2 || got[0].Value == nil || *got[0].Value != "5" || got[1].Value == nil || *got[1].Value != "1" {
		t.Fatalf("resource projection: %+v", got)
	}
}

func TestItemResourceDeclarationsRejectInvalidDefaults(t *testing.T) {
	for _, replacement := range []string{`"stock.missing" = "Патроны"`, `"name" = "Патроны"`, `"stock.loaded" = 5`} {
		input := strings.Replace(itemResourceRules, `"stock.loaded" = "Патроны"`, replacement, 1)
		if _, err := ParseRulesetTOML([]byte(input)); err == nil {
			t.Fatalf("invalid resource accepted: %s", replacement)
		}
	}
}

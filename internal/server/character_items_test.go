package server

import (
	"encoding/json"
	"strings"
	"testing"

	"planar/internal/raster"
)

func itemCommandSession(t *testing.T) *Session {
	t.Helper()
	ruleset, err := CompileRulesetFiles(map[string]string{"items.toml": inventoryRules, "character.toml": inventoryHero})
	if err != nil {
		t.Fatal(err)
	}
	registry, err := MergeDefinitionRegistries(DefinitionRegistries{Ruleset: ruleset.Registry})
	if err != nil {
		t.Fatal(err)
	}
	instance, err := decodeNestedCharacter("hero", ruleset.Characters["hero"], registry)
	if err != nil {
		t.Fatal(err)
	}
	return &Session{Ruleset: ruleset, RegistryRevision: 1, CharacterRevision: 1, CharacterInstances: map[string]CharacterInstance{"hero": instance}, CharacterSources: map[string]CharacterTOMLSource{}}
}

func TestItemGrantInstancesAreIndependentAndProtected(t *testing.T) {
	session := itemCommandSession(t)
	original := len(session.CharacterInstances["hero"].Inventory)
	grant := Command{Type: "characterItemAdd", CharacterID: "hero", ObjectID: "ring", ItemCount: 2, Equipped: boolPointer(false)}
	if err := applyCharacterCommand(session, &Member{Role: "player"}, "", grant, newCharacterMutation(session)); err == nil || !strings.Contains(err.Error(), "GM") {
		t.Fatalf("player was allowed: %v", err)
	}
	if err := applyCharacterCommand(session, &Member{GM: true}, "", grant, newCharacterMutation(session)); err != nil {
		t.Fatal(err)
	}
	inventory := session.CharacterInstances["hero"].Inventory
	if len(inventory) != original+2 || inventory[original].ID == inventory[original+1].ID || inventory[original].Equipped || inventory[original+1].ObjectID != "ring" {
		t.Fatalf("bad grant: %+v", inventory[original:])
	}
	if err := ValidateRulesetSnapshot(session.Ruleset); err != nil {
		t.Fatal(err)
	}
}

func TestItemBatchGrantCommitsTogether(t *testing.T) {
	session := itemCommandSession(t)
	member := &Member{GM: true}
	original := len(session.CharacterInstances["hero"].Inventory)
	command := Command{
		Type: "characterItemAdd", CharacterID: "hero", Equipped: boolPointer(true),
		ItemGrants: []characterItemGrant{{ObjectID: "ring", ItemCount: 2}, {ObjectID: "missing", ItemCount: 1}},
	}
	if err := applyCharacterItemAdd(session, command, newCharacterMutation(session)); err == nil {
		t.Fatal("accepted a batch with a missing definition")
	}
	if len(session.CharacterInstances["hero"].Inventory) != original {
		t.Fatal("invalid batch added some items")
	}
	command.ItemGrants[1].ObjectID = "sword"
	command.ItemGrants[1].ItemCount = 19
	if err := applyCharacterItemAdd(session, command, newCharacterMutation(session)); err == nil {
		t.Fatal("accepted a batch above the command limit")
	}
	command.ItemGrants[1].ItemCount = 1
	if err := applyCharacterCommand(session, member, "", command, newCharacterMutation(session)); err != nil {
		t.Fatal(err)
	}
	items := session.CharacterInstances["hero"].Inventory[original:]
	if len(items) != 3 || items[0].ObjectID != "ring" || items[1].ObjectID != "ring" || items[2].ObjectID != "sword" {
		t.Fatalf("wrong batch: %+v", items)
	}
	ids := map[string]bool{}
	for _, item := range items {
		if !item.Equipped || ids[item.ID] {
			t.Fatalf("bad issued item: %+v", item)
		}
		ids[item.ID] = true
	}
}

func TestCreateObjectWithGrantsRoundTripAndRollback(t *testing.T) {
	session := itemCommandSession(t)
	original := len(session.Ruleset.Registry.Objects)
	cmd := Command{Type: "characterItemCreate", CharacterID: "hero", ItemCount: 1, Equipped: boolPointer(true), ObjectDraft: &CharacterObjectDraft{
		Name: "Настой стойкости", Description: "Усиливает носителя", Properties: map[string]string{"damage": "1d8", "charges": "3"}, Actions: []string{"weapon.attack.hit"}, Effects: []string{"ring_strength"},
	}}
	mutation := newCharacterMutation(session)
	if err := applyCharacterItemAdd(session, cmd, mutation); err != nil {
		t.Fatal(err)
	}
	if len(session.Ruleset.Registry.Objects) != original+1 {
		t.Fatal("new object is missing")
	}
	item := session.CharacterInstances["hero"].Inventory[len(session.CharacterInstances["hero"].Inventory)-1]
	if !item.Equipped || !strings.HasPrefix(item.ObjectID, "campaign.item_") {
		t.Fatalf("wrong item: %+v", item)
	}
	object := session.Ruleset.Registry.Objects[item.ObjectID]
	if object == nil || object.Values()["name"] != "Настой стойкости" || object.Values()["damage"] != "1d8" || object.Values()["charges"] != int64(3) {
		t.Fatalf("incorrect object: %+v", object)
	}
	saved, err := json.Marshal(session.Ruleset)
	if err != nil {
		t.Fatal(err)
	}
	var loaded RulesetSnapshot
	if err := json.Unmarshal(saved, &loaded); err != nil {
		t.Fatal(err)
	}
	if loaded.Registry.Objects[item.ObjectID] == nil || loaded.Registry.mechanics.objects[item.ObjectID].effects[0] != "ring_strength" {
		t.Fatal("object mechanics lost on restart")
	}
	mutation.rollback()
	if len(session.Ruleset.Registry.Objects) != original || len(session.CharacterInstances["hero"].Inventory) != 6 {
		t.Fatal("rollback retained object or item")
	}
}

func TestCreateObjectRejectsInvalidDraftAndKeepsRuleset(t *testing.T) {
	session := itemCommandSession(t)
	objects := len(session.Ruleset.Registry.Objects)
	for _, draft := range []*CharacterObjectDraft{
		{Name: "Bad effect", Effects: []string{"missing"}},
		{Name: "Bad property", Properties: map[string]string{"actions": "bypass"}},
		{Name: "Duplicate", Actions: []string{"weapon.attack.hit", "weapon.attack.hit"}},
	} {
		cmd := Command{Type: "characterItemCreate", CharacterID: "hero", ItemCount: 1, ObjectDraft: draft}
		if err := applyCharacterItemAdd(session, cmd, newCharacterMutation(session)); err == nil {
			t.Fatalf("accepted invalid draft %+v", draft)
		}
		if len(session.Ruleset.Registry.Objects) != objects {
			t.Fatal("ruleset mutated after validation failure")
		}
	}
	if err := applyCharacterItemAdd(session, Command{Type: "characterItemAdd", CharacterID: "hero", ObjectID: "ring", ItemCount: 21}, newCharacterMutation(session)); err == nil {
		t.Fatal("unbounded quantity accepted")
	}
}

func TestItemTemplateUpdateAndCopy(t *testing.T) {
	session := itemCommandSession(t)
	session.Assets = map[string]raster.Asset{"original": testArtworkAsset("original"), "variant": testArtworkAsset("variant")}
	session.Ruleset.Media = map[string]string{"ring.png": "original"}
	session.ItemArtwork = map[string]string{"ring": "original"}
	hero := session.CharacterInstances["hero"]
	hero.Inventory[1].Equipped = true
	session.CharacterInstances["hero"] = hero
	sessionEffectiveHero(t, session, 20)

	gm := &Member{GM: true}
	revision := session.RegistryRevision
	update := Command{
		Type: "characterItemUpdate", CharacterID: "hero", ObjectID: "ring", ExpectedRegistryRevision: &revision,
		ObjectDraft: &CharacterObjectDraft{Name: "Кольцо", Properties: map[string]string{"charges": "3"}},
	}
	if err := applyCharacterCommand(session, &Member{Role: "player"}, "", update, newCharacterMutation(session)); err == nil {
		t.Fatal("player updated shared template")
	}
	if err := applyCharacterCommand(session, gm, "", update, newCharacterMutation(session)); err != nil {
		t.Fatal(err)
	}
	registry, _ := sessionEffectiveHero(t, session, 16)
	if session.Ruleset.Media["ring.png"] != "original" || session.ItemArtwork["ring"] != "original" {
		t.Fatal("updating ruleset lost artwork")
	}
	if !strings.Contains(session.Ruleset.Files["items.toml"].Source, "grip.bonus = 2") {
		t.Fatal("unrelated source changed")
	}
	for _, item := range session.CharacterInstances["hero"].Inventory[:2] {
		if item.ObjectID != "ring" || inventoryItemName(registry.Objects, item) != "Кольцо" {
			t.Fatalf("shared template update missing on %+v", item)
		}
	}

	copy := update
	copy.Type = "characterItemCopy"
	copy.ItemID = "ring-1"
	variantArtwork := "variant"
	copy.ObjectDraft = &CharacterObjectDraft{Name: "Вариант кольца", Effects: []string{"ring_strength"}, ArtworkAssetID: &variantArtwork}
	if err := applyCharacterCommand(session, gm, "", copy, newCharacterMutation(session)); err == nil {
		t.Fatal("stale catalog revision accepted")
	}
	revision = session.RegistryRevision
	mutation := newCharacterMutation(session)
	if err := applyCharacterCommand(session, gm, "", copy, mutation); err != nil {
		t.Fatal(err)
	}
	registry, _ = sessionEffectiveHero(t, session, 18)
	items := session.CharacterInstances["hero"].Inventory
	variant := items[0]
	if variant.ID != "ring-1" || !variant.Equipped || variant.ObjectID == "ring" || items[1].ObjectID != "ring" ||
		registry.Objects[variant.ObjectID].Values()["charges"] != int64(3) ||
		session.ItemArtwork[variant.ObjectID] != "variant" || session.ItemArtwork["ring"] != "original" {
		t.Fatalf("variant did not isolate inventory and artwork: %+v, %v", items[:2], session.ItemArtwork)
	}
	mutation.rollback()
	sessionEffectiveHero(t, session, 16)
	if session.Ruleset.Registry.Objects[variant.ObjectID] != nil || session.ItemArtwork[variant.ObjectID] != "" || session.RegistryRevision != revision {
		t.Fatal("rollback retained variant")
	}
}

func TestItemTemplateSourceEditsPreserveUnrelatedTOML(t *testing.T) {
	for _, body := range []string{
		"[object.ring]\ncharges = 3\nname = \"Ring\" # item comment\n",
		"[object]\nring.charges = 3\nring.name = \"Ring\" # item comment\n",
		"[object]\nring = {name = \"Ring\", charges = 3} # item comment\n",
	} {
		const other = "[effect.spark]\napplication = ['equipment', 'character', 'action', 'area']\ntarget = \"stat.power\"\nformula = \"target + 1\" # effect comment\n[stat.power]\ndefault = 0\n"
		source := body + other
		snapshot, err := CompileRulesetFiles(map[string]string{"rules.toml": source})
		if err != nil {
			t.Fatal(err)
		}
		draft := &CharacterObjectDraft{Name: "Changed ring", Effects: []string{"spark"}, RemovedProperties: []string{"charges"}}
		fields, err := objectDraftFields(draft, snapshot, snapshot.Registry.Objects["ring"])
		if err != nil {
			t.Fatal(err)
		}
		next, _, err := compileObjectChange(snapshot, "ring", fields)
		if err != nil {
			t.Fatalf("%s: %v", body, err)
		}
		patched := next.Files["rules.toml"].Source
		if !strings.HasSuffix(patched, other) || !strings.Contains(patched, "# item comment") ||
			next.Registry.Objects["ring"].Values()["charges"] != nil ||
			next.Registry.mechanics.objects["ring"].effects[0] != "spark" {
			t.Fatalf("incorrect source edit: %s", patched)
		}
	}
}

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
[action.full_burst]
name = "Только полная очередь"
modes.standard = { name = "Очередь", cost = {} }
apply = { path = "source.stock.loaded", when = "source.stock.loaded >= 3", formula = "value - 3" }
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
actions = ["action.tap", "action.burst", "action.full_burst", "action.reload", "action.random_spend"]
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
	scene.ObstacleSettings.SpatialActions = false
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
		v, ok := numericItemField(item.Fields.Values(), []string{"stock", field})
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
	if spends := preview("full_burst", first.ID).ItemSpends; len(spends) != 0 {
		t.Fatal("quoted a skipped conditional write", spends)
	}
	check("full_burst", second.ID, "Патроны", "3", false)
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

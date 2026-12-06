package main

import (
	"encoding/json"
	"testing"
)

func TestRulesetSheetDefaults(t *testing.T) {
	files := map[string]string{
		"sheet.toml": `[sheet]
 default_tab = "checks"
 tab_order = ["stats", "actions", "checks", "effects"]
 [sheet.tabs.checks]
 name = "Checks"
 `,
		"stats.toml": `[stat.dis]
 default = false
 ui.tab = "effects"
 ui.visibility = "conditional"
 ui.visible_when = "stat.dis == true"
 [stat.slots]
 default = 3
 resource = true
 ui.visibility = "conditional"
 ui.visible_when = "stat.slots > 0 OR stat.slots.current > 0"
 `,
		"actions.toml": `[action.checks]
 name = "Checks"
 ui.tab = "checks"
 ui.section = "Skills"
 [action.checks.climb]
 roll = "1d20"
 ui.order = 2
 `,
	}
	s, err := CompileRulesetFiles(files)
	if err != nil {
		t.Fatal(err)
	}
	layout, entries := s.sheetForCharacter(s.Registry.Stats, s.Registry.Actions)
	if layout == nil || layout.DefaultTab != "checks" || entries["action:checks.climb"].Tab != "checks" || entries["action:checks.climb"].Order != 2 {
		t.Fatalf("incorrect metadata: %+v %+v", layout, entries)
	}
	effective := EffectiveCharacter{StatValues: map[string]any{"stat.dis": false, "stat.slots": int64(3), "stat.slots.current": int64(0)}}
	visible := s.sheetVisibility(entries, effective)
	if visible["stat:dis"] || !visible["stat:slots"] {
		t.Fatalf("incorrect visibility: %v", visible)
	}
	effective.StatValues["stat.dis"] = true
	if !s.sheetVisibility(entries, effective)["stat:dis"] {
		t.Fatal("active disadvantage is hidden")
	}
	if _, ok := s.Registry.statPlan.constants["stat.dis.ui"]; ok {
		t.Fatal("UI leaked into mechanics")
	}
	raw, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	var restored RulesetSnapshot
	if err = json.Unmarshal(raw, &restored); err != nil {
		t.Fatal(err)
	}
	if err = restored.prepareRulesetExpressions(); err != nil {
		t.Fatal(err)
	}
	if restored.sheetPlan == nil || restored.sheetPlan.layout.DefaultTab != "checks" {
		t.Fatal("lost sheet on reload")
	}
	exported, err := ExportRulesetSnapshotTOML(s)
	if err != nil {
		t.Fatal(err)
	}
	round, err := CompileRulesetFiles(map[string]string{"all.toml": string(exported)})
	if err != nil {
		t.Fatal(err)
	}
	if !equalRulesetV04Documents(s.v04Document(nil), round.v04Document(nil)) {
		t.Fatal("lost metadata during TOML round trip")
	}
}

func TestRulesetSheetInvalidConditions(t *testing.T) {
	for _, formula := range []string{"1d20 > 1", "stat.missing == true", "1"} {
		_, err := CompileRulesetFiles(map[string]string{"stats.toml": "[stat.dis]\ndefault = false\nui.visibility = 'conditional'\nui.visible_when = '" + formula + "'\n"})
		if err == nil {
			t.Fatalf("accepted invalid visibility formula %q", formula)
		}
	}
}

package server

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

const r1Guide = "ATLAS-ruleset-authoring-guide-v13-2026-12-27.md"

func TestR1GuideImport(t *testing.T) {
	lines := strings.Split(r1Read(t, r1Guide), "\n")
	fixture := newDiceCommandFixture(t)
	// Preserve the existing negative cases by diagnostic, even if another is added.
	missing := map[string]bool{"expected boolean": true, "output.ok": true, "counts.hits.group": true}
	valid, invalid := 0, 0
	start := 0 // 1-based opening line, also the index of the first body line
	for i, raw := range lines {
		fence := strings.TrimSpace(raw)
		if !strings.HasPrefix(fence, "```") {
			continue
		}
		switch fence {
		case "```toml", "```toml-error":
			if start != 0 {
				t.Errorf("%s:%d: unclosed block before line %d", r1Guide, start, i+1)
			}
			start = i + 1
			continue
		case "```":
			if start == 0 {
				t.Errorf("%s:%d: unexpected closing fence", r1Guide, i+1)
				continue
			}
		default:
			t.Errorf("%s:%d: unexpected fence %q", r1Guide, i+1, fence)
			continue
		}
		line := start
		start = 0
		source := strings.Join(lines[line:i], "\n") + "\n"
		negative := strings.TrimSpace(lines[line-1]) == "```toml-error"
		block := valid + invalid
		var want string
		if negative {
			invalid++
			first, _, _ := strings.Cut(source, "\n")
			if label, ok := strings.CutPrefix(first, "# "); ok {
				want = strings.TrimSpace(label)
				delete(missing, want)
			}
		} else {
			valid++
		}
		t.Run(fmt.Sprintf("block_%02d_line_%d", block, line), func(t *testing.T) {
			if strings.TrimSpace(source) == "" {
				t.Fatal("empty TOML block")
			}
			files := map[string][]byte{"example.toml": []byte(source)}
			if strings.HasPrefix(source, "# Нужен каталог appearance dlc") {
				packs, err := filepath.Glob("appearance dlc/atlas-appearance-*.json")
				if err != nil || len(packs) == 0 {
					t.Fatal("appearance packs unavailable", err)
				}
				for _, path := range packs {
					data, err := os.ReadFile(path)
					if err != nil {
						t.Fatal(err)
					}
					files["appearance/"+filepath.Base(path)] = data
				}
			}
			_, err := importWorkingDND(t, fixture, files)
			if negative {
				if want == "" {
					t.Fatal("toml-error needs a first-line comment with the expected diagnostic")
				}
				if err == nil || !strings.Contains(err.Error(), want) {
					t.Fatalf("expected %q, got %v", want, err)
				}
			} else if err != nil {
				t.Fatal(err)
			}
		})
	}
	if start != 0 {
		t.Errorf("%s:%d: unclosed TOML block", r1Guide, start)
	}
	if valid < 74 {
		t.Errorf("%s: found %d valid examples, expected at least 74", r1Guide, valid)
	}
	for want := range missing {
		t.Errorf("%s: missing toml-error example for %q", r1Guide, want)
	}
	t.Logf("%d positive and %d negative examples", valid, invalid)
}

func r1Example(t *testing.T, name string) string {
	t.Helper()
	doc := strings.ReplaceAll(r1Read(t, r1Guide), "\r\n", "\n")
	_, body, ok := strings.Cut(doc, "```toml\n# "+name+"\n")
	if !ok {
		t.Fatal("missing example", name)
	}
	source, _, _ := strings.Cut(body, "\n```")
	return source + "\n"
}

// Only the handbook example and its public authoring instructions are used
// here. No definition or action graph is copied from the D&D package.
func TestR1GuideExtension(t *testing.T) {
	source := r1Example(t, "Тренировка с оружием")
	source = strings.Replace(source, "[character.student]", "[character.student]\nactions = [\"action.tracking\"]", 1)
	source += `
[action.tracking]
name = "Выслеживание"
roll = "2d6 + stat.attack"

[object.pike]
name = "Пика"
precision = 0
damage = "1d8"
actions = ["action.strike"]

[preset.hunter]
name = "Охотник"
kind = "monster"
stat.attack.base = 5
actions = ["action.tracking"]
inventory = [{id="spear", object="object.pike", equipped=true}]
`
	f := newDiceCommandFixture(t)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	rs, err := importWorkingDND(t, f, map[string][]byte{"training.toml": []byte(source)})
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		id, item     string
		bonus, total int64
	}{
		{"hunter", "spear", 5, 15}, {"student", "first", 2, 13}, {"student", "second", 2, 12},
	} {
		r1Install(t, f, rs, test.id, "dummy")
		f.rng.values = []int{2, 3, 9, 3}
		f.session.CombatSettings.ActionRollMode = "manual"
		req := &ActionExecutionRequest{ActionID: "tracking", CharacterID: test.id, ActorTokenID: "token-a"}
		skill, err := ExecuteRulesetAction(f.session, f.sceneA.ID, f.session.Members["alice"], *req, f.rng)
		if err != nil || skill.progress != nil || skill.Roll.Total != 7+test.bonus {
			t.Fatal(test.id, err, skill.Roll)
		}
		req.ActionID, req.SourceID, req.TargetTokenID, req.Target = "strike", test.item, "victim", &ActionInstanceRef{CharacterID: "dummy"}
		p := checkCommand(t, f, "alice", req, nil)
		if activeActionProgress(p).StepID != "die" {
			t.Fatal("missing attack roll")
		}
		p = checkCommand(t, f, "alice", nil, checkReply(t, checkViewFor(f, p, "alice"), "", ""))
		if p.StepID != "damage" || p.Call != nil || len(p.Results) != 5 || p.Locals["bonus"].Text != fmt.Sprint(test.total-10) {
			t.Fatalf("frame was not released: %+v", p)
		}
		for id, want := range map[string]string{"die": "10", "total": fmt.Sprint(test.total), "hit": "true", "critical": "false"} {
			if p.Results[returnKey("test", id)].Text != want {
				t.Fatal(p.Results)
			}
		}
		// Serialize the parent's named values while the damage roll is pending.
		data, err := json.Marshal(p)
		if err != nil {
			t.Fatal(err)
		}
		var saved actionProgress
		if err = json.Unmarshal(data, &saved); err != nil {
			t.Fatal(err)
		}
		f.session.PendingActions[p.ID] = &saved
		if err = validatePendingActions(f.session); err != nil {
			t.Fatal(err)
		}
		checkCommand(t, f, "alice", nil, checkReply(t, checkViewFor(f, &saved, "alice"), "", ""))
		if f.rng.next != 4 || len(f.session.PendingActions) != 0 || f.session.CharacterInstances["dummy"].ResourceCurrent["hp"].Integer() != 16 ||
			f.session.CharacterInstances[test.id].ResourceCurrent["action_points"].Integer() != 0 {
			t.Fatal("failed damage or repeated roll")
		}
		if _, err := r1Prepare(f, "alice", req, nil); err == nil || f.rng.next != 4 {
			t.Fatal("unfunded attack admitted", err)
		}
	}
}

func TestR1GuideWorkshop(t *testing.T) {
	body := r1Example(t, "Мастерская")
	f := newDiceCommandFixture(t)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	for _, test := range []struct {
		enabled       bool
		choice, total string
	}{{true, "add", "8"}, {true, "skip", "6"}, {false, "", "6"}} {
		rs := r1Import(t, strings.Replace(body, "enabled=true", fmt.Sprintf("enabled=%t", test.enabled), 1))
		r1Install(t, f, rs, "mechanic", "mechanic")
		f.rng.values = []int{1, 2}
		f.session.CombatSettings.ActionRollMode = "automatic"
		req := &ActionExecutionRequest{ActionID: "repair", CharacterID: "mechanic", SourceID: "kit", ActorTokenID: "token-a"}
		p := checkCommand(t, f, "alice", req, nil)
		if test.enabled {
			if activeActionProgress(p).Params["ask"].Text != "true" {
				t.Fatal("missing choice")
			}
			p = checkCommand(t, f, "alice", nil, checkReply(t, checkViewFor(f, p, "alice"), "", test.choice))
		}
		var messages []string
		for _, e := range f.session.ActionHistory {
			messages = append(messages, e.Messages...)
		}
		if p.Status != "completed" || f.rng.next != 2 || strings.Join(messages, "") != "Набор мастера. Ремонт на "+test.total+"." {
			t.Fatal(p.Status, messages)
		}
	}
}

func TestR1GuideExpressions(t *testing.T) {
	doc := r1Read(t, r1Guide)
	_, pairs, _ := strings.Cut(doc, "### 3.2.")
	pairs, _, _ = strings.Cut(pairs, "## 4.")
	rows := regexp.MustCompile("(?m)^\\| [^|]+ \\| `([^`]+)` \\| `([^`]+)`").FindAllStringSubmatch(pairs, -1)
	if len(rows) != 6 {
		t.Fatalf("got %d expression pairs", len(rows))
	}
	f := newDiceCommandFixture(t)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	for _, x := range []int{-1, 0, 9, 10, 14, 15, 20} {
		text := fmt.Sprintf(`
[stat.x]
default = %d
[stat.ready]
default = %t
[character.reader]
name = "Испытатель"
actions = ["action.verify"]
[action.verify]
name = "Сравнение"
roll = "1d20"
var.copy = "roll"
`, x, x > 0)
		var refs []string
		for i, row := range rows {
			text += fmt.Sprintf("var.eq%d = %q\n", i, "("+row[1]+") == ("+row[2]+")")
			refs = append(refs, fmt.Sprintf("{var.eq%d}", i))
		}
		text += fmt.Sprintf("message = %q\n", strings.Join(refs, ","))
		r1Install(t, f, r1Import(t, text), "reader", "reader")
		f.rng.values = []int{14}
		result, err := ExecuteRulesetAction(f.session, f.sceneA.ID, f.session.Members["alice"], ActionExecutionRequest{CharacterID: "reader", ActorTokenID: "token-a", ActionID: "verify"}, f.rng)
		if err != nil || f.rng.next != 1 || strings.Join(result.Messages, "") != "true,true,true,true,true,true" {
			t.Fatal(x, err, result.Messages)
		}
	}
}

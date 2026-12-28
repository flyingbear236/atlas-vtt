package server

import (
	"encoding/json"
	"strings"
	"testing"

	defs "planar/internal/definition"
)

func TestWorkingDNDImpact(t *testing.T) {
	f := newDiceCommandFixture(t)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	rs := loadWorkingDND(t, f)
	for _, tc := range []struct {
		name, actor, action, target string
		before, after               int64
		dice                        []int
		text                        string
	}{
		{"heal", "ward_mage", "acid_strike", "clay_golem", 115, 122, []int{17, 2, 3}, "Кислота превращена в лечение. Изменение хитов 7"},
		{"cap", "ward_mage", "acid_strike", "clay_golem", 131, 133, []int{17, 2, 3}, "Изменение хитов 2"},
		{"full", "ward_mage", "acid_strike", "clay_golem", 133, 133, []int{17, 2, 3}, "Изменение хитов 0"},
		{"ordinary", "ward_mage", "acid_strike", "harpy", 38, 31, []int{17, 2, 3}, "кислотный урон 7"},
		{"excess", "ward_mage", "acid_strike", "skeleton", 3, 0, []int{17, 2, 3}, "урон 7. Изменение хитов -3"},
		{"weak", "zombie", "slam", "skeleton", 13, 3, []int{17, 3}, "урон 10. Уязвимость."},
		{"critical", "clay_golem", "clay_fist", "skeleton", 13, 0, []int{19, 0, 1, 2, 3}, "урон 30. Уязвимость. Изменение хитов -13"},
		{"miss", "ward_mage", "acid_strike", "clay_golem", 115, 115, []int{0}, "Кислотный удар по цели Глиняный голем. Промах"},
		{"immune", "linn", "mock", "clay_golem", 115, 115, []int{0, 3}, "психический урон 0. Иммунитет. Помеха на следующую атаку. Изменение хитов 0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r1Install(t, f, rs, tc.actor, tc.target)
			placeConditionToken(f, "token-a", tc.actor, "alice", 50, 60)
			victim := placeConditionToken(f, "victim", tc.target, "bob", 54, 60)
			setupConditionMap(f)
			ss := f.session
			r1Resource(f, tc.target, "hp", tc.before)
			ss.CombatSettings.ActionRollMode = "automatic"
			f.rng.values = tc.dice
			req := &ActionExecutionRequest{ActionID: tc.action, ModeID: "use", ActorTokenID: "token-a", CharacterID: tc.actor, TargetTokenID: "victim", Target: &ActionInstanceRef{CharacterID: tc.target}}
			if tc.name == "heal" {
				for _, change := range []func(*ActionExecutionRequest){
					func(r *ActionExecutionRequest) { r.TargetTokenID = "token-a" },
					func(r *ActionExecutionRequest) { r.Target = &ActionInstanceRef{CharacterID: "skeleton"} },
					func(r *ActionExecutionRequest) { r.ActionID = "natural_strike"; r.ModeID = "" },
					func(r *ActionExecutionRequest) { r.SourceID = "blade_one" },
				} {
					bad := *req
					change(&bad)
					if _, err := r1Prepare(f, "alice", &bad, nil); err == nil || f.rng.next != 0 || len(ss.ActionHistory) != 0 {
						t.Fatal("forged impact accepted", bad)
					}
				}
			}
			p := checkCommand(t, f, "alice", req, nil)
			if p.Status != "completed" || f.rng.next != len(tc.dice) || ss.CharacterInstances[tc.target].ResourceCurrent["hp"].Integer() != tc.after {
				t.Fatal(tc.name, p.Status, f.rng.next, ss.CharacterInstances[tc.target].ResourceCurrent)
			}
			writes := 0
			var messages []string
			for i := range ss.ActionHistory {
				e := &ss.ActionHistory[i]
				var details actionDetails
				if len(e.Details) > 0 {
					if err := json.Unmarshal(e.Details, &details); err != nil {
						t.Fatal(err)
					}
				}
				for _, c := range details.Changes {
					if c.Field == "stat.hp.current" {
						writes++
						if c.Instance.CharacterID != tc.target || c.Before.Integer() != tc.before || c.After.Integer() != tc.after {
							t.Fatalf("wrong HP change %+v", c)
						}
					}
				}
				if len(e.Messages) == 0 {
					continue
				}
				for _, who := range []string{"alice", "bob", "gm"} {
					view, ok := audienceForAction(ss, dndPeer(ss, f.sceneA, who, "")).project(e)
					if !ok || len(view.Messages) != len(e.Messages) || who != "gm" && view.Trace != nil {
						t.Fatal("wrong journal projection", who, view.Messages)
					}
				}
				messages = append(messages, strings.Join(e.Messages, " "))
			}
			wantWrites := 1
			if tc.name == "miss" {
				wantWrites = 0
			}
			if len(messages) != 1 || !strings.Contains(messages[0], tc.text) || writes != wantWrites {
				t.Fatal(messages, writes)
			}
			victim.Hidden = true
			f.sceneA.Tokens[victim.ID] = victim
			if history, _ := actionHistoryPageForPeer(ss, dndPeer(ss, f.sceneA, "alice", "token-a"), 0); len(history) != 0 {
				t.Fatal("hidden target leaked in history")
			}
		})
	}
}

// The same two groups share one hit. Two values of the recipient's
// resistance are sufficient to change which part is rounded down.
func TestWorkingDNDImpactGroups(t *testing.T) {
	f := newDiceCommandFixture(t)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	rs := loadWorkingDND(t, f, func(src string) string {
		return strings.Replace(src, `"action.ward_step", "action.ward_weave"`, `"action.mixed", "action.ward_step", "action.ward_weave"`, 1) + `
[action.mixed]
name = "Удар и кислота"
target = "select(character)"
modes.use = {name="Удар", cost={act=1}}
steps = [
 {id="target", kind="target", next="blow"},
 {id="blow", kind="call", name="Удар", source="none", target="same", commit="one", candidates=[{id="run", action="action.impact", args={kind="'дробящий'", amount=5,critical=false}}], next="acid"},
 {id="acid", kind="call", name="Кислота", source="none", target="same", commit="one", candidates=[{id="run", action="action.impact", args={kind="'кислотный'", amount=3,critical=false}}], next="apply"},
 {id="apply", kind="apply", message="{result.blow.damage} + {result.acid.damage}", next="done"},
 {id="done", kind="finish"}
]
`
	})
	for _, tc := range []struct {
		resist, parts string
		hp            int64
	}{{"дробящий", "4 + 3", 6}, {"кислотный", "10 + 1", 2}} {
		reg := r1Install(t, f, rs, "ward_mage", "skeleton")
		ss := f.session
		preset := reg.Presets["skeleton"]
		victim := MaterializeCharacter(ss.CharacterInstances["skeleton"], &preset, reg)
		ss.CharacterInstances["skeleton"] = WithStatOverride(victim, "damage_resistance", defs.StringStatValue(tc.resist))
		placeConditionToken(f, "victim", "skeleton", "bob", 54, 60)
		setupConditionMap(f)
		r1Resource(f, "skeleton", "hp", 13)
		dndStartCombat(t, f)
		req := &ActionExecutionRequest{ActionID: "mixed", ModeID: "use", ActorTokenID: "token-a", CharacterID: "ward_mage", TargetTokenID: "victim", Target: &ActionInstanceRef{CharacterID: "skeleton"}}
		p := checkCommand(t, f, "alice", req, nil)
		last := ss.ActionHistory[len(ss.ActionHistory)-1]
		var details actionDetails
		if p.Status != "completed" || p.Compound.Calls != 3 || f.rng.next != 0 || ss.CharacterInstances["ward_mage"].ResourceCurrent["act"].Integer() != 0 ||
			ss.CharacterInstances["skeleton"].ResourceCurrent["hp"].Integer() != tc.hp || len(last.Messages) != 1 || !strings.HasPrefix(last.Messages[0], tc.parts+" Изменение хитов ") ||
			json.Unmarshal(last.Details, &details) != nil || len(details.Changes) != 4 || details.Changes[0].Field != "stat.hp.current" || details.Changes[0].After.Integer() != tc.hp {
			t.Fatal(tc, p.Status, last.Messages, details.Changes)
		}
	}
}

// Series control on a copy of the real preset. Only the six ordinary blade
// strikes are modelled here. Substitutions and the tail are table decisions.
func TestWorkingDNDMarilithSeries(t *testing.T) {
	f := newDiceCommandFixture(t)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	rs := loadWorkingDND(t, f, func(src string) string {
		return strings.Replace(src, `actions = ["action.weapon_melee", "action.opportunity_blade"]
strike = "Клинок марилит"`, `actions = ["action.weapon_melee", "action.opportunity_blade", "action.series"]
strike = "Клинок марилит"`, 1) + `
[action.series]
name = "Серия ударов"
modes.use = {name="Начать", cost={act=1}, requirements=[{when="stat.hp.can_act", message="Исполнитель не может действовать."}]}
steps = [
 {id="strikes", kind="call", name="Выберите цель", count="6", optional=true, commit="each", source="same", target="choose", candidates=[{id="blade", action="action.slash", objects=["object.marilith_blade"]}], next="done"},
 {id="done", kind="finish"}
]

[action.slash]
name = "Клинок"
call_only = true
target = "select(character)"
target_when = "target.stat.hp.current > 0 AND NOT actor.effect.source_charm.from_target"
range = {formula="source.reach", unit="ft"}
spatial_category = "melee"
steps = [
 {id="target", kind="target", next="die"},
 {id="die", kind="roll", name="Попадание", formula="1d20 + stat.pb + stat.str.modifier", roll_info={kind="attack", face=true}, check={role="actor", threshold="target.stat.ac", hide_threshold=true, success="hit", win_face=20, lose_face=1}, next="compare"},
 {id="compare",kind="branch",cases=[{id="hit", name="Попадание", when="result.hit", next="damage"}], otherwise={id="miss", name="Промах", next="done"}},
 {id="damage", kind="roll", name="Урон", formula="dice(source.damage) + stat.str.modifier", next="apply"},
 {id="apply", kind="apply", apply={path="target.stat.hp.current", formula="max(0, value - result.damage)"}, message="{target.name} · рубящий урон {result.damage}.", next="done"},
 {id="done", kind="finish"}
]
`
	})
	for _, n := range []int{3, 6} {
		r1Install(t, f, rs, "marilith", "harpy")
		placeConditionToken(f, "token-a", "marilith", "alice", 50, 60)
		placeConditionToken(f, "victim", "harpy", "bob", 54, 60)
		placeConditionToken(f, "other", "clay_golem", "gm", 46, 60)
		setupConditionMap(f)
		dndStartCombat(t, f)
		ss := f.session
		f.rng.values = []int{16, 3, 0, 17, 5, 0, 0, 0}
		req := &ActionExecutionRequest{ActionID: "series", ModeID: "use", ActorTokenID: "token-a", CharacterID: "marilith", SourceID: "blade_one"}
		p := checkCommand(t, f, "alice", req, nil)
		for i, token := range []string{"victim", "other", "other", "victim", "other", "victim"}[:n] {
			in := checkReply(t, checkViewFor(f, p, "alice"), "", "blade")
			in.TargetTokenID = token
			in.Target = &ActionInstanceRef{CharacterID: f.sceneA.Tokens[token].CharacterInstanceID}
			if _, err := r1Prepare(f, "bob", nil, in); err == nil {
				t.Fatal("target stole the next strike")
			}
			p = checkCommand(t, f, "alice", nil, in)
			if len(p.Compound.History) != i+1 || p.Compound.History[i].Outcome.ID != []string{"hit", "miss", "hit", "miss", "miss", "miss"}[i] ||
				i < 5 && (p.Status != "waiting" || p.Call.Done != i+1) {
				t.Fatal("wrong strike", i, p.Status, p.Compound)
			}
			if _, err := r1Prepare(f, "alice", nil, in); err == nil {
				t.Fatal("replayed strike")
			}
		}
		if n < 6 {
			stop := checkReply(t, checkViewFor(f, p, "alice"), "", "")
			stop.Stop = true
			p = checkCommand(t, f, "alice", nil, stop)
		}
		if p.Status != "completed" || f.rng.next != n+2 || len(ss.PendingActions) != 0 || ss.CharacterInstances["marilith"].ResourceCurrent["act"].Integer() != 0 ||
			ss.CharacterInstances["harpy"].ResourceCurrent["hp"].Integer() != 30 || ss.CharacterInstances["clay_golem"].ResourceCurrent["hp"].Integer() != 123 {
			t.Fatal("lost or repeated a strike", p.Status, f.rng.next)
		}
	}
}

// A caller can pass the same dice either literally or by inspecting a
// private target field. Only the former belongs on the manual roll button.
func TestWorkingDNDImpactPreview(t *testing.T) {
	f := newDiceCommandFixture(t)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	for _, private := range []bool{false, true} {
		rs := loadWorkingDND(t, f, func(src string) string {
			if !private {
				return src
			}
			return strings.Replace(src, `dice_set="'2d6'", kind="'кислотный'"`, `dice_set="if(target.stat.ac > 10, '2d6', '1d6')", kind="'кислотный'"`, 1)
		})
		r1Install(t, f, rs, "ward_mage", "clay_golem")
		placeConditionToken(f, "token-a", "ward_mage", "alice", 50, 60)
		placeConditionToken(f, "victim", "clay_golem", "bob", 54, 60)
		setupConditionMap(f)
		f.session.CombatSettings.ActionRollMode = "manual"
		f.rng.values = []int{17, 2, 3}
		req := &ActionExecutionRequest{ActionID: "acid_strike", ModeID: "use", ActorTokenID: "token-a", CharacterID: "ward_mage", TargetTokenID: "victim", Target: &ActionInstanceRef{CharacterID: "clay_golem"}}
		p := checkCommand(t, f, "alice", req, nil)
		p = checkCommand(t, f, "alice", nil, checkReply(t, checkViewFor(f, p, "alice"), "", ""))
		v := checkViewFor(f, p, "alice")
		if v == nil || v.StepID != "damage" || (len(v.Parts) == 0) != private || f.rng.next != 1 {
			t.Fatalf("private=%v, unexpected preview %+v", private, v)
		}
		p = checkCommand(t, f, "alice", nil, checkReply(t, v, "", ""))
		if p.Status != "completed" || f.rng.next != 3 {
			t.Fatal("preview changed the roll")
		}
	}
}

func TestR1GuideImpact(t *testing.T) {
	f := newDiceCommandFixture(t)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	rs := r1Import(t, r1Example(t, "Объединённое воздействие")+`
[character.actor]
name = "Атакующий"
actions = ["action.combined_impact"]
[character.target]
name = "Цель"
`)
	for _, tc := range []struct {
		hp, want int64
		message  string
	}{{30, 20, "потеря здоровья 10."}, {6, 0, "потеря здоровья 6."}} {
		r1Install(t, f, rs, "actor", "target")
		r1Resource(f, "target", "hp", tc.hp)
		f.rng.values = []int{7, 6}
		f.session.CombatSettings.ActionRollMode = "automatic"
		req := &ActionExecutionRequest{ActionID: "combined_impact", CharacterID: "actor", ActorTokenID: "token-a", Target: &ActionInstanceRef{CharacterID: "target"}, TargetTokenID: "victim"}
		p := checkCommand(t, f, "alice", req, nil)
		h := f.session.ActionHistory
		msg := strings.Join(h[len(h)-1].Messages, " ")
		if p.Status != "completed" || f.rng.next != 2 || f.session.CharacterInstances["target"].ResourceCurrent["hp"].Integer() != tc.want || !strings.Contains(msg, "суммарный вклад 15, после защиты 10, "+tc.message) {
			t.Fatal(tc, p.Status, msg)
		}
	}
}

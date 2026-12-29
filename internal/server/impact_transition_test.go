package server

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pelletier/go-toml/v2"

	defs "planar/internal/definition"
	"planar/internal/rulesource"
)

func TestImpactTickEndsFocus(t *testing.T) {
	base := newDiceCommandFixture(t)
	rs := loadWorkingDND(t, base, func(src string) string {
		return src + `
[effect.collapse]
name="Обвал"
kind="periodic"
application=["action","area"]
tick_at="turn_end"
apply={path="target.stat.hp.current",formula="18"}
impact={action="action.impact",amount="amount",args={kind="дробящий",critical=false}}
`
	})
	for _, mode := range []string{"area", "entry", "crossing", "personal"} {
		t.Run(mode, func(t *testing.T) {
			f := newDiceCommandFixture(t)
			f.server.mu.Lock()
			defer f.server.mu.Unlock()
			ss := f.session
			ss.AppearancePacks = base.session.AppearancePacks
			impactSetup(t, f, rs, "skeleton", true)
			r1Resource(f, "ward_mage", "hp", 1)
			c := ss.CharacterInstances["ward_mage"]
			ref := ActionInstanceRef{CharacterID: c.ID}
			b := effectClockBatch{ss: ss}
			a := AreaEffect{ID: id(), EffectID: "collapse", Source: ref}
			switch mode {
			case "area":
				if err := b.areaTickRecipients(f.sceneA, a, []string{c.ID, "skeleton"}); err != nil {
					t.Fatal(err)
				}
				if ss.CharacterInstances["skeleton"].ResourceCurrent["hp"].Integer() != 0 {
					t.Fatal("removing the ward overwrote the recipient's damage")
				}
			case "entry":
				reg, err := b.areaRegistry()
				if err != nil {
					t.Fatal(err)
				}
				if err := b.stageAreaGrants(c, c, reg, []TimedEffect{a.timed(c.ID, -1)}, nil); err != nil {
					t.Fatal(err)
				}
			case "crossing":
				var hit crossingHit
				hit.Rule.Effect, hit.Rule.Duration = "collapse", new(int64)
				if err := b.applyMovementGrants(f.sceneA, f.sceneA.Tokens["mage"], []crossingHit{hit}, 0, 1); err != nil {
					t.Fatal(err)
				}
			case "personal":
				// The concentration effect precedes the ticking effect.
				c.TimedEffects = append(c.TimedEffects, TimedEffect{ID: id(), EffectID: "collapse", Source: ref, Recipient: c.ID, RemainingMS: 12000})
				ss.CharacterInstances[c.ID] = c
				if err := b.advance(c.ID, time.Now(), 6000, true, false, false); err != nil {
					t.Fatal(err)
				}
				if effects := ss.CharacterInstances[c.ID].TimedEffects; len(effects) != 1 || effects[0].EffectID != "collapse" || effects[0].RemainingMS != 6000 {
					t.Fatal("wrong surviving tick", effects)
				}
			}
			if ss.CharacterInstances[c.ID].ResourceCurrent["hp"].Integer() != 0 || len(ss.CharacterInstances["skeleton"].TimedEffects) != 0 {
				t.Fatal("focus ended but ward survived", ss.CharacterInstances[c.ID].TimedEffects, ss.CharacterInstances["skeleton"].TimedEffects)
			}
			b.rollback()
			if !ss.effectLinks[c.ID]["skeleton"] || ss.CharacterInstances[c.ID].ResourceCurrent["hp"].Integer() != 1 || len(ss.CharacterInstances["skeleton"].TimedEffects) != 1 {
				t.Fatal("rollback lost original ward")
			}
		})
	}
}

func TestImpactJointChoice(t *testing.T) {
	base := newDiceCommandFixture(t)
	rs := loadWorkingDND(t, base, func(src string) string {
		// Only the bow attack needs a choice. Leave automatic damage (including
		// swallowed and replies) on the original transition.
		doc, _, err := rulesource.V04Source([]byte(src))
		if err != nil {
			t.Fatal(err)
		}
		receive, _ := r1FixtureRow(t, doc["action"]["receive"], "steps", "resolve")
		steps := receive["steps"].([]any)
		index := func(id string) int {
			i := slices.IndexFunc(steps, func(v any) bool { return v.(map[string]any)["id"] == id })
			if i < 0 {
				t.Fatal("missing receive step", id)
			}
			return i
		}
		var replacement map[string]any
		if err := toml.Unmarshal([]byte(`steps=[
 {id="resolve",kind="choice",name="Устоять",decision={role="target",fallback="take"},options=[
    {id="take",name="Принять",next="state"},
    {id="spend",name="Заплатить хитом",cost={hp=1},next="avoid"},
    {id="pay",name="Устоять",cost={reaction=1},next="avoid"}]},
 {id="avoid",kind="apply",next="done",apply={path="target.stat.hp.current",formula="value"}}]`), &replacement); err != nil {
			t.Fatal(err)
		}
		receive["steps"] = slices.Replace(steps, index("resolve"), index("state"), replacement["steps"].([]any)...)
		impact, target := r1FixtureRow(t, doc["action"]["impact"], "steps", "target")
		target["impact"].(map[string]any)["transition"] = "action.joint_receive"
		return editDND(t, src, "action", "weapon", func(body map[string]any) {
			dndRun(t, body, "impact")["action"] = "action.joint_impact"
		}) + "\n[action.joint_impact]\n" + sheetFields(t, impact).TOML() + "\n[action.joint_receive]\n" + sheetFields(t, receive).TOML()
	})
	for _, mode := range []string{"pay", "changed", "cancel", "spend"} {
		t.Run(mode, func(t *testing.T) {
			f := newDiceCommandFixture(t)
			f.server.mu.Lock()
			defer f.server.mu.Unlock()
			ss := f.session
			ss.AppearancePacks = base.session.AppearancePacks
			req := impactSetup(t, f, rs, "skeleton", true)
			for _, cid := range []string{"skeleton", "ward_mage"} {
				r1Resource(f, cid, "reaction", 1)
			}
			f.rng.values = []int{17, 5, 16}
			p := checkCommand(t, f, "alice", req, nil)
			p = checkCommand(t, f, "bob", nil, checkReply(t, checkViewFor(f, p, "bob"), "", "pay"))
			if err := validatePendingActions(ss); err != nil {
				t.Fatal(err)
			}
			if ss.CharacterInstances["skeleton"].ResourceCurrent["reaction"].Integer() != 1 {
				t.Fatal("first recipient paid before the second decision")
			}
			in := checkReply(t, checkViewFor(f, p, "gm"), "", "pay")
			want, first, second := "completed", int64(0), int64(0)
			switch mode {
			case "spend":
				in.ChoiceID, second = "spend", 1
			case "changed":
				r1Resource(f, "skeleton", "reaction", 0)
				want, second = "interrupted", 1
			case "cancel":
				in.Cancel, in.ChoiceID = true, ""
				want, first, second = "cancelled", 1, 1
			}
			m, err := r1Prepare(f, "gm", nil, in)
			if err != nil {
				t.Fatal(err)
			}
			m.apply(ss)
			p = m.progress
			if mode == "spend" && ss.CharacterInstances["ward_mage"].ResourceCurrent["hp"].Integer() != 23 {
				t.Fatal("expected only the personal cost")
			}
			if p.Status != want || ss.CharacterInstances["skeleton"].ResourceCurrent["reaction"].Integer() != first ||
				ss.CharacterInstances["ward_mage"].ResourceCurrent["reaction"].Integer() != second || ss.CharacterInstances["iska"].ResourceCurrent["ammo"].Integer() != 19 || f.rng.next != 2 {
				t.Fatal("inconsistent joint payment", p.Status, ss.CharacterInstances["skeleton"].ResourceCurrent, ss.CharacterInstances["ward_mage"].ResourceCurrent)
			}
		})
	}
}

func TestImpactSources(t *testing.T) {
	f := newDiceCommandFixture(t)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	rs := loadWorkingDND(t, f, func(src string) string {
		return grantDND(t, src, "preset", "ward_mage", "hazard", "burst") + `
[effect.hazard]
name = "Обвал"
kind = "periodic"
application = ["action", "area"]
tick_at = "immediate"
apply = {path="target.stat.hp.current",formula="18"}
impact = {action="action.impact",amount="amount",args={kind="дробящий",critical=false}}

[action.hazard]
name = "Камень"
target = "select(character)"
spatial = false
grant = {effect="effect.hazard",duration=1}

[action.burst]
name = "Обвал"
target = "select(point)"
area.shape = "circle"
area.radius = {formula="5",unit="ft"}
area.mode = "instant"
area.grant = {effect="effect.hazard",duration=1}
`
	})
	for _, tc := range []struct {
		actor, action, target string
		dice                  []int
		hp                    int64
	}{
		{"ward_mage", "hazard", "zombie", []int{19}, 1},
		{"ward_mage", "burst", "zombie", []int{19}, 1},
		{"ward_mage", "burst", "zombie", []int{18}, 0},
		{"ward_mage", "hazard", "skeleton", nil, 0},
		{"ward_mage", "hazard", "ward_mage", []int{0}, 6},
		{"mira", "flame", "zombie", []int{0, 3}, 0},
		{"clay_golem", "clay_fist", "zombie", []int{19, 0, 1, 2, 3}, 0},
	} {
		r1Install(t, f, rs, tc.actor, tc.target)
		placeConditionToken(f, "token-a", tc.actor, "alice", 50, 60)
		x := 54.
		if tc.action == "burst" {
			x = 65
		}
		target := placeConditionToken(f, "victim", tc.target, "bob", x, 60)
		setupConditionMap(f)
		if tc.target == "ward_mage" {
			m, err := r1Prepare(f, "bob", &ActionExecutionRequest{ActionID: "ward_weave.start", CharacterID: tc.target, ActorTokenID: "victim"}, nil)
			if err != nil {
				t.Fatal(err)
			}
			m.apply(f.session)
			r1Resource(f, tc.target, "hp", 24)
		} else {
			r1Resource(f, tc.target, "hp", 2)
		}
		f.rng.values = tc.dice
		req := &ActionExecutionRequest{ActionID: tc.action, ActorTokenID: "token-a", CharacterID: tc.actor, TargetTokenID: "victim", Target: &ActionInstanceRef{CharacterID: tc.target}}
		switch tc.action {
		case "burst":
			req.TargetTokenID, req.Target = "", nil
			req.Point = &ActionMapPoint{FloorID: target.FloorID, ScenePoint: auraPoint(target)}
		case "hazard":
		default:
			req.ModeID = "use"
		}
		m, err := r1Prepare(f, "alice", req, nil)
		if err != nil {
			t.Fatal(tc, err)
		}
		m.apply(f.session)
		if tc.target == "ward_mage" && len(f.session.CharacterInstances[tc.target].TimedEffects) != 0 {
			t.Fatal("lost concentration still active")
		}
		if got := f.session.CharacterInstances[tc.target].ResourceCurrent["hp"].Integer(); got != tc.hp || f.rng.next != len(tc.dice) {
			t.Fatal(tc, got, f.rng.next)
		}
	}
}

func TestImpactBoundaryReload(t *testing.T) {
	f := newDiceCommandFixture(t)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	r1Install(t, f, loadWorkingDND(t, f), "clay_golem", "zombie")
	placeConditionToken(f, "token-a", "clay_golem", "alice", 50, 60)
	placeConditionToken(f, "victim", "zombie", "bob", 54, 60)
	setupConditionMap(f)
	r1Resource(f, "zombie", "hp", 2)
	dndStartCombat(t, f)
	ss := f.session
	ss.CombatSettings.ActionRollMode = "manual"
	f.rng.values = []int{14, 5, 6, 19}
	req := &ActionExecutionRequest{ActionID: "clay_fist", ModeID: "use", ActorTokenID: "token-a", CharacterID: "clay_golem", TargetTokenID: "victim", Target: &ActionInstanceRef{CharacterID: "zombie"}}
	p := checkCommand(t, f, "alice", req, nil)
	for i := 0; i < 2 && activeActionProgress(p).StepID != "save"; i++ {
		p = checkCommand(t, f, "alice", nil, checkReply(t, checkViewFor(f, p, "alice"), "", ""))
	}
	q := activeActionProgress(p)
	if q.Request.ActionID != "receive" || q.Check == nil || *q.Check.Threshold != 23 || f.rng.next != 3 || ss.CharacterInstances["zombie"].ResourceCurrent["hp"].Integer() != 2 || ss.CharacterInstances["clay_golem"].ResourceCurrent["act"].Integer() != 0 {
		t.Fatal(q.StepID, q.Check, f.rng.next)
	}
	in := checkReply(t, checkViewFor(f, p, "bob"), "target", "")
	if _, err := r1Prepare(f, "alice", nil, in); err == nil {
		t.Fatal("attacker could make the save")
	}
	if err := validatePendingActions(ss); err != nil {
		t.Fatal(err)
	}
	f.server.dirty = true
	if err := f.server.saveLocked(); err != nil {
		t.Fatal(err)
	}
	live := testServer(t, f.root)
	live.mu.Lock()
	defer live.mu.Unlock()
	live.rollService = f.server.rollService
	ss = live.sessions[ss.ID]
	f.server, f.session, f.sceneA = live, ss, ss.Scenes[f.sceneA.ID]
	p = ss.PendingActions[p.ID]
	if p == nil {
		t.Fatal("missing save after restart")
	}
	in = checkReply(t, checkViewFor(f, p, "bob"), "target", "")
	r1Resource(f, "zombie", "hp", 10)
	if b := p.Call.Child.Call.Boundary; !b.stale(ss, p.Call.Child, ss.Ruleset.actionPlans["natural_strike"]) {
		t.Fatal("obsolete request")
	}
	if m, err := r1Prepare(f, "bob", nil, in); err == nil && m.progress.Status != "interrupted" || f.rng.next != 3 {
		t.Fatal("stale save accepted")
	}
	r1Resource(f, "zombie", "hp", 2)
	p = checkCommand(t, f, "bob", nil, in)
	if _, err := r1Prepare(f, "bob", nil, in); err == nil || p.Status != "completed" || f.rng.next != 4 || ss.CharacterInstances["zombie"].ResourceCurrent["hp"].Integer() != 1 {
		t.Fatal("duplicated save or stale payment")
	}
	writes := 0
	for _, entry := range ss.ActionHistory {
		var details actionDetails
		if len(entry.Details) > 0 && json.Unmarshal(entry.Details, &details) != nil {
			t.Fatal("details")
		}
		for _, w := range details.Changes {
			if w.Field == "stat.hp.current" {
				writes++
				if w.Instance.CharacterID != "zombie" || w.Before.Integer() != 2 || w.After.Integer() != 1 || !strings.Contains(strings.Join(entry.Messages, " "), "Потеря хитов 1.") {
					t.Fatal(w, entry.Messages)
				}
			}
		}
	}
	if writes != 1 {
		t.Fatal(writes)
	}
}

func TestImpactDeathOnce(t *testing.T) {
	f := newDiceCommandFixture(t)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	r1Install(t, f, loadWorkingDND(t, f), "clay_golem", "radan")
	placeConditionToken(f, "token-a", "clay_golem", "alice", 50, 60)
	placeConditionToken(f, "victim", "radan", "bob", 54, 60)
	setupConditionMap(f)
	r1Resource(f, "radan", "hp", 2)
	ss := f.session
	ss.CharacterInstances["radan"] = WithStatOverride(ss.CharacterInstances["radan"], "bad", defs.IntegerStatValue(0))
	f.rng.values = []int{18, 9, 9, 18, 0, 0}
	req := &ActionExecutionRequest{ActionID: "clay_fist", ModeID: "use", ActorTokenID: "token-a", CharacterID: "clay_golem", TargetTokenID: "victim", Target: &ActionInstanceRef{CharacterID: "radan"}}
	for range 2 {
		p := checkCommand(t, f, "alice", req, nil)
		if p.Status != "completed" || ss.CharacterInstances["radan"].Materialized.Stats["bad"].Integer() != 3 {
			t.Fatal("missing fatal outcome", p.Status)
		}
	}
	f.server.dirty = true
	if err := f.server.saveLocked(); err != nil {
		t.Fatal(err)
	}
	saved := testServer(t, f.root).sessions[ss.ID]
	n := 0
	for _, entry := range saved.ActionHistory {
		for _, o := range entry.Outcomes {
			if o.ID == "dead" {
				n++
			}
		}
	}
	if n != 1 || saved.CharacterInstances["radan"].ID == "" || saved.CharacterInstances["radan"].Materialized.Stats["bad"].Integer() != 3 {
		t.Fatal(n)
	}
}

func TestImpactScales(t *testing.T) {
	const source = `
[stat.light]
name="Поверхностные"
default=7
resource=true
[stat.severe]
name="Тяжёлые"
default=7
resource=true

[action.press]
name="Повреждение"
target="select(character)"
spatial=false
steps=[
 {id="target",kind="target",next="force"},
 {id="force",kind="call",name="Обработка",source="none",target="same",commit="one",candidates=[{id="do",action="action.convert",args={raw=3}}],next="apply"},
 {id="apply",kind="apply",next="done",message="Обработано {result.force.amount}."},
 {id="done",kind="finish"}
]
[action.convert]
name="Обработка"
call_only=true
target="select(character)"
spatial=false
params={raw="number"}
returns={amount="number"}
steps=[
 {id="target",kind="target",next="done",impact={resource="stat.light",transition="action.fill"}},
 {id="done",kind="finish",output={amount="ceil(param.raw / 2)"}}
]
[action.fill]
name="Заполнение"
call_only=true
target="select(character)"
spatial=false
params={amount="number"}
steps=[
 {id="target",kind="target",next="check"},
 {id="check",kind="branch",locals={
 free={type="number",formula="max(0,target.stat.light - target.stat.light.current - target.stat.severe.current)"},
 raised={type="number",formula="min(target.stat.light.current,max(0,param.amount - local.free))"},
 heavy={type="number",formula="target.stat.severe.current + local.raised"}
 },cases=[{id="full",name="Предел",when="local.heavy >= target.stat.severe AND target.stat.severe.current < target.stat.severe",next="write"}],otherwise={id="change",name="Изменение",next="write"}},
 {id="write",kind="apply",next="done",apply=[
 {path="target.stat.light.current",formula="value + min(local.free,param.amount) - local.raised"},
 {path="target.stat.severe.current",formula="local.heavy"}
 ]},
 {id="done",kind="finish"}
]
[action.restore]
name="Восстановление"
target="select(character)"
spatial=false
apply={path="target.stat.severe.current",formula="max(0,value - 1)"}
`
	for _, tc := range []struct {
		light, severe, cap string
		n                  int64
	}{{"light", "severe", "7", 7}, {"strain", "trauma", "5", 5}} {
		src := strings.Replace(checkExample(t), `actions = [`, `actions = ["action.press","action.restore",`, 1)
		f := checkFixture(t, src+strings.NewReplacer("light", tc.light, "severe", tc.severe, "default=7", "default="+tc.cap).Replace(source), false)
		f.server.mu.Lock()
		defer f.server.mu.Unlock()
		ss := f.session
		r1Resource(f, "goblin", tc.light, tc.n-1)
		r1Resource(f, "goblin", tc.severe, 1)
		check := func(l, h int64) {
			c := ss.CharacterInstances["goblin"]
			if c.ResourceCurrent[tc.light].Integer() != l || c.ResourceCurrent[tc.severe].Integer() != h || c.ID == "" {
				t.Fatal(c.ResourceCurrent, l, h)
			}
		}
		for i := int64(3); i <= tc.n; i += 2 {
			p := checkCommand(t, f, "alice", checkRequest("press"), nil)
			check(tc.n-i, i)
			if len(p.Outcomes) != 1 || (p.Outcomes[0].ID == "full") != (i == tc.n) {
				t.Fatal(p.Outcomes)
			}
		}
		m, err := r1Prepare(f, "alice", checkRequest("restore"), nil)
		if err != nil {
			t.Fatal(err)
		}
		m.apply(ss)
		check(0, tc.n-1)
		count := len(ss.ActionHistory)
		v := defs.IntegerStatValue(1)
		f.server.command(ss, dndPeer(ss, f.sceneA, "gm", ""), Command{Type: "characterResourceCurrentSet", Client: "correct", Seq: 1, CharacterID: "goblin", StatID: tc.severe, StatValue: &v})
		check(0, 1)
		if len(ss.ActionHistory) != count || f.rng.next != 0 {
			t.Fatal("correction emitted an attack")
		}
	}
}

func TestImpactChoice(t *testing.T) {
	src := strings.Replace(checkExample(t), `actions = [`, `actions = ["action.risk",`, 1) + `
[action.risk]
name="Испытание"
target="select(character)"
spatial=false
steps=[
 {id="target",kind="target",next="power"},
 {id="power",kind="call",name="Сила",source="none",target="same",commit="one",candidates=[{id="do",action="action.power",args={raw=22}}],next="apply"},
 {id="apply",kind="apply",next="done",message="Урон {result.power.loss}."},
 {id="done",kind="finish"}
]
[action.power]
name="Сила"
target="select(character)"
call_only=true
spatial=false
params={raw="number"}
returns={loss="number"}
steps=[
 {id="target",kind="target",next="done",impact={resource="stat.hp",transition="action.survive"}},
 {id="done",kind="finish",output={loss="param.raw"}}
]
[action.survive]
name="Устоять"
target="select(character)"
call_only=true
spatial=false
params={loss="number"}
steps=[
 {id="target",kind="target",next="test"},
 {id="test",kind="branch",cases=[{id="edge",name="Последний шанс",when="param.loss >= target.stat.hp.current",next="choose"}],otherwise={id="normal",name="Урон",next="take"}},
 {id="choose",kind="choice",name="Ответ",decision={role="target",fallback="free"},options=[
 {id="free",name="Принять",next="take"},
 {id="pay",name="Устоять",cost={luck=1},next="stay"}]},
 {id="take",kind="apply",apply={path="target.stat.hp.current",formula="max(0,value - param.loss)"},next="done"},
 {id="stay",kind="apply",apply={path="target.stat.hp.current",formula="1"},next="done"},
 {id="done",kind="finish"}
]
`
	for _, bad := range []string{
		strings.Replace(src, `message="Урон {result.power.loss}."`, `apply={path="target.stat.hp.current",formula="0"}`, 1),
		strings.Replace(src, `name="Принять",next="take"`, `name="Принять",next="done"`, 1),
		strings.Replace(src, `path="target.stat.hp.current",formula="1"`, `path="actor.stat.hp.current",formula="1"`, 1),
	} {
		if _, err := ParseRulesetTOML([]byte(bad)); err == nil {
			t.Fatal("unsafe transition compiled")
		}
	}
	f := checkFixture(t, src, false)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	p := checkCommand(t, f, "alice", checkRequest("risk"), nil)
	if err := validatePendingActions(f.session); err != nil {
		t.Fatal(err)
	}
	input := checkReply(t, checkViewFor(f, p, "bob"), "", "pay")
	if _, err := r1Prepare(f, "alice", nil, input); err == nil {
		t.Fatal("attacker chose for recipient")
	}
	p = checkCommand(t, f, "bob", nil, input)
	c := f.session.CharacterInstances["goblin"]
	if p.Status != "completed" || c.ResourceCurrent["hp"].Integer() != 1 || c.ResourceCurrent["luck"].Type() == "" || c.ResourceCurrent["luck"].Integer() != 0 {
		t.Fatal(p.Status, c.ResourceCurrent)
	}
}

func TestImpactTwoSaves(t *testing.T) {
	f := newDiceCommandFixture(t)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	req := impactSetup(t, f, loadWorkingDND(t, f), "zombie", true)
	ss := f.session
	reg, _ := rollRegistry(ss)
	c := ss.CharacterInstances["ward_mage"]
	preset := reg.Presets[c.PresetID]
	ss.CharacterInstances[c.ID] = WithStatOverride(MaterializeCharacter(c, &preset, reg), "fortitude", defs.BooleanStatValue(true))
	r1Resource(f, "zombie", "hp", 2)
	r1Resource(f, c.ID, "hp", 1)
	ss.CombatSettings.ActionRollMode = "manual"
	f.rng.values = []int{17, 5, 19, 19}
	p := checkCommand(t, f, "alice", req, nil)
	for range 2 {
		p = checkCommand(t, f, "alice", nil, checkReply(t, checkViewFor(f, p, "alice"), "", ""))
	}
	if q := activeActionProgress(p); q.StepID != "save" || *q.Check.Threshold != 10 {
		t.Fatal(q.StepID, q.Check)
	}
	p = checkCommand(t, f, "bob", nil, checkReply(t, checkViewFor(f, p, "bob"), "target", ""))
	if err := validatePendingActions(ss); err != nil {
		t.Fatal(err)
	}
	if q := activeActionProgress(p); q.StepID != "save" || *q.Check.Threshold != 9 || ss.CharacterInstances["zombie"].ResourceCurrent["hp"].Integer() != 2 {
		t.Fatal(q.StepID, q.Check)
	}
	data, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	var saved actionProgress
	if err = json.Unmarshal(data, &saved); err != nil {
		t.Fatal(err)
	}
	ss.PendingActions[p.ID] = &saved
	p = checkCommand(t, f, "gm", nil, checkReply(t, checkViewFor(f, &saved, "gm"), "target", ""))
	if p.Status != "completed" || f.rng.next != 4 || ss.CharacterInstances["zombie"].ResourceCurrent["hp"].Integer() != 1 || ss.CharacterInstances[c.ID].ResourceCurrent["hp"].Integer() != 1 {
		t.Fatal(p.Status, f.rng.next)
	}
}

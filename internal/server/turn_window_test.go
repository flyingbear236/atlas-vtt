package server

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"planar/internal/maptools"
	"planar/internal/vision"
)

const turnFixture = `
[stat.psi]
name="Кость"
default=2
resource=true
[stat.focus_points]
name="Сосредоточенность"
default=3
resource=true
[stat.extra_hits]
name="Временные хиты"
default=0
[stat.rage_bonus]
default=2
[effect.venom]
name="Отравление"
tags=["effect.modifier"]
application=["action"]
target="stat.hindered"
formula="true"
[effect.rage]
name="Ярость"
tags=["effect.modifier"]
application=["action"]
target="stat.song"
formula="target"
[effect.protection]
name="Совершенная защита"
tags=["effect.modifier"]
application=["action"]
target="stat.damage_resistance"
formula="'огненный'"

[action.clear_charm]
call_only=true
target="self"
remove_effect={effect="effect.source_charm",from_any=true}
[action.mind]
name="Защищённый разум"
at="turn_start"
target="self"
modes.use={name="Снять",cost={psi=1},when="actor.effect.source_charm.any OR actor.effect.ward_dread.any"}
steps=[
 {id="charm",kind="call",name="Очарование",source="none",target="none",commit="each",count="1",candidates=[{id="clear",action="action.clear_charm"}],next="fear"},
 {id="fear",kind="apply",remove_effect={effect="effect.ward_dread",from_any=true},next="done"},
 {id="done",kind="finish"}
]

[action.vitality]
name="Живительная сила"
at="turn_start"
target="select(character)"
target_when="target.id != actor.id"
range={formula="10",unit="ft"}
modes.use={name="Поддержать",cost={},when="actor.effect.rage.any"}
roll="if(stat.rage_bonus == 4, 4d6, if(stat.rage_bonus == 3, 3d6, 2d6))"
apply={path="target.stat.extra_hits.base",formula="max(value,roll)"}

[action.perfect]
name="Совершенная защита"
at="turn_start"
target="self"
cost={focus_points=3}
grant={effect="effect.protection",duration=60}

[action.restore_self]
name="Самовосстановление"
at="turn_end"
target="self"
modes.use={name="Снять одно состояние",cost={},when="actor.effect.source_charm.any OR actor.effect.venom.any OR actor.effect.ward_dread.any"}
steps=[
 {id="condition",kind="choice",name="Какое состояние снять?",decision={role="actor",fallback="skip"},options=[
  {id="poison",name="Отравление",when="actor.effect.venom.any",next="poison"},
  {id="charm",name="Очарование",when="actor.effect.source_charm.any",next="charm"},
  {id="fear",name="Испуг",when="actor.effect.ward_dread.any",next="fear"},
  {id="skip",name="Не снимать",next="done"}]},
 {id="poison",kind="apply",remove_effect={effect="effect.venom",from_any=true},next="done"},
 {id="charm",kind="apply",remove_effect={effect="effect.source_charm",from_any=true},next="done"},
 {id="fear",kind="apply",remove_effect={effect="effect.ward_dread",from_any=true},next="done"},
 {id="done",kind="finish"}
]

[action.heat]
name="Огненная аура"
at="turn_end"
target="self"
steps=[
 {id="fire",kind="roll",name="Урон огнём",formula="2d6",next="burn"},
 {id="burn",kind="call",name="Кого обжечь?",source="none",target="choose",optional=true,commit="each",area={shape="circle",radius={formula="5",unit="ft"}},candidates=[{id="burn",action="action.burn",args={amount="result.fire"}}],next="done"},
 {id="done",kind="finish"}
]
[action.burn]
call_only=true
target="select(character)"
target_when="target.id != actor.id"
spatial=false
params={amount="number"}
steps=[
 {id="target",kind="target",next="impact"},
 {id="impact",kind="call",name="Защита",source="none",target="same",commit="one",candidates=[{id="run",action="action.impact",args={kind="'огненный'",amount="param.amount",critical=false}}],next="apply"},
 {id="apply",kind="apply",message="{target.name} получает {result.impact.damage} урона.",next="done"},
 {id="done",kind="finish"}
]

[action.free_hit]
name="Промах"
ui={tab="actions",section="Тактика",view="list"}
roll="1d20"
roll_info={kind="attack",face=true}
message="Промах"
[preset.student]
name="Ученик"
kind="monster"
stat.hits.base=200
actions=["action.free_hit","action.perfect","action.restore_self"]
[preset.tree]
name="Варвар"
kind="monster"
actions=["action.free_hit","action.vitality"]
[preset.psi]
name="Воин"
kind="monster"
actions=["action.free_hit","action.mind"]
[preset.fire]
name="Саламандра"
kind="monster"
actions=["action.free_hit","action.heat"]
[preset.both]
name="Участник"
kind="monster"
actions=["action.free_hit","action.perfect","action.mind","action.restore_self","action.heat"]
`

func newTurnGame(t *testing.T, actor string, effects ...string) *centerGame {
	f := newDiceCommandFixture(t)
	f.server.mu.Lock()
	t.Cleanup(f.server.mu.Unlock)
	extra := turnFixture
	if actor == "queen" {
		actor = "fire"
		extra = editDND(t, extra, "action", "heat", func(body map[string]any) {
			dndStep(t, body, "fire")["formula"] = "3d6"
			area, _ := dndStep(t, body, "burn")["area"].(map[string]any)
			radius, _ := area["radius"].(map[string]any)
			if radius == nil || radius["unit"] != "ft" {
				t.Fatal("missing fire radius in feet")
			}
			radius["formula"] = "10"
		})
	}
	r1Install(t, f, loadWorkingDND(t, f, func(src string) string { return src + extra }), actor, "radan")
	placeConditionToken(f, "token-a", actor, "bob", 50, 50)
	placeConditionToken(f, "victim", "radan", "alice", 55, 50)
	setupConditionMap(f)
	g := &centerGame{t, f}
	g.conditions(actor, effects...)
	dndStartCombat(t, f)
	r1Resource(f, actor, "focus_points", 3)
	r1Resource(f, actor, "psi", 2)
	r1Resource(f, "radan", "hp", 12)
	return g
}
func (g *centerGame) conditions(actor string, effects ...string) {
	c := g.session.CharacterInstances[actor]
	for i, e := range effects {
		source := []string{"radan", "iska"}[i%2]
		x := TimedEffect{ID: id(), EffectID: e, Recipient: actor, Source: ActionInstanceRef{CharacterID: source}, RemainingMS: -1}
		if e == "ward_dread" {
			x.MovementLink = &movementLinkAddress{Scene: g.sceneA.ID, Source: "victim", Recipient: "token-a"}
		}
		c.TimedEffects = append(c.TimedEffects, x)
	}
	g.session.CharacterInstances[actor] = c
	g.session.trackTimedCharacter(actor, time.Now())
}
func (g *centerGame) has(actor, e string) bool {
	return slices.ContainsFunc(g.session.CharacterInstances[actor].TimedEffects, func(x TimedEffect) bool { return x.EffectID == e })
}
func (g *centerGame) options(who string) []string {
	v := g.session.turnWindow(g.sceneA, dndPeer(g.session, g.sceneA, who, g.sceneA.Initiative.Active))
	var ids []string
	if v != nil {
		for _, o := range v.Options {
			ids = append(ids, o.ActionID)
		}
	}
	return ids
}
func (g *centerGame) request(action string) *ActionExecutionRequest {
	v := g.sceneA.Initiative
	req := &ActionExecutionRequest{CharacterID: g.sceneA.Tokens[v.Active].CharacterInstanceID, ActorTokenID: v.Active, ActionID: action}
	plan := g.session.Ruleset.actionPlans[action]
	if plan.turnAt != "" {
		req.TurnID, req.TurnVersion = v.TurnID, v.WindowVersion
	}
	if len(plan.modes) > 0 {
		req.ModeID = "use"
	}
	return req
}
func (g *centerGame) execute(who string, req *ActionExecutionRequest, reject bool) {
	g.Helper()
	g.send(who, dndActionCommand(g.session, g.sceneA, "turn", 1, req), reject)
}
func (g *centerGame) pending() *actionProgress {
	g.Helper()
	for _, p := range g.session.PendingActions {
		return p
	}
	g.Fatal("no decision", g.sceneA.Initiative)
	return nil
}
func (g *centerGame) reply(who string, in *actionStepRequest, reject bool) {
	g.Helper()
	c := dndActionCommand(g.session, g.sceneA, "turn", 1, nil)
	c.ActionStep = in
	g.send(who, c, reject)
}
func (g *centerGame) finish(who string, version uint64, reject bool) {
	g.Helper()
	v := g.sceneA.Initiative
	g.send(who, Command{Type: "initiativeUpdate", InitiativeCommand: &maptools.InitiativeCommand{Operation: "next", TokenID: v.Active, Round: v.Round, TurnID: v.TurnID, SkipVersion: version}}, reject)
}
func (g *centerGame) reload() {
	g.Helper()
	state, err := g.server.campaignStore().Load()
	if err != nil {
		g.Fatal(err)
	}
	g.session = state.Sessions[g.session.ID]
	g.server.sessions[g.session.ID] = g.session
	rebuildCharacterReferences(g.session)
	g.session.rebuildTimedRecipients(time.Now())
	g.sceneA = g.session.Scenes[g.sceneA.ID]
}

func TestTurnWindowMonk(t *testing.T) {
	g := newTurnGame(t, "student", "venom", "source_charm")
	if !slices.Equal(g.options("bob"), []string{"perfect"}) || len(g.options("alice")) != 0 {
		t.Fatal(g.options("bob"), g.options("alice"))
	}
	p := g.request("perfect")
	g.execute("alice", p, true)
	g.execute("bob", p, false)
	g.execute("bob", p, true)
	if !g.has("student", "protection") || g.session.CharacterInstances["student"].ResourceCurrent["focus_points"].Integer() != 0 {
		t.Fatal("shield price")
	}
	g.execute("bob", g.request("free_hit"), false)
	g.execute("bob", g.request("restore_self"), true)
	g.finish("bob", 0, false)
	g.finish("bob", 0, true)
	g.walk("bob", "token-a", 51, true)
	g.execute("gm", g.request("free_hit"), true)
	if !slices.Equal(g.options("bob"), []string{"restore_self"}) {
		t.Fatal(g.options("bob"), g.sceneA.Initiative)
	}
	g.execute("bob", g.request("restore_self"), false)
	g.reload()
	v := checkViewFor(g.diceCommandFixture, g.pending(), "bob")
	if v == nil || len(v.Options) != 3 {
		t.Fatalf("choice %+v", v)
	}
	answer := checkReply(t, v, "", "poison")
	g.reply("alice", answer, true)
	g.reply("bob", answer, false)
	g.reply("gm", answer, true)
	if g.sceneA.Initiative.Active != "victim" || g.has("student", "venom") || !g.has("student", "source_charm") || !g.has("student", "protection") {
		t.Fatal(g.sceneA.Initiative, g.session.CharacterInstances["student"].TimedEffects)
	}
}

func TestTurnWindowFire(t *testing.T) {
	for _, actor := range []string{"fire", "queen"} {
		t.Run(actor, func(t *testing.T) {
			g := newTurnGame(t, actor)
			amt := 2
			if actor == "queen" {
				amt = 3
			}
			f := g.diceCommandFixture
			placeConditionToken(f, "ally", "iska", "bob", 50, 53)
			placeConditionToken(f, "guard", "djinni", "alice", 53, 50)
			placeConditionToken(f, "far", "skeleton", "alice", 61, 50)
			hidden := placeConditionToken(f, "secret", "ward_mage", "gm", 50, 47)
			hidden.Hidden = true
			g.sceneA.Tokens["secret"] = hidden
			setupConditionMap(f)
			g.conditions("djinni", "protection")
			r1Resource(f, "djinni", "hp", 40)
			g.rng.values = []int{1}
			g.finish("bob", 0, false)
			g.execute("bob", g.request("heat"), false)
			choose := func(cid, token string, reject bool) {
				t.Helper()
				v := checkViewFor(g.diceCommandFixture, g.pending(), "bob")
				in := checkReply(t, v, "", "burn")
				in.Target = &ActionInstanceRef{CharacterID: cid}
				in.TargetTokenID = token
				g.reply("bob", in, reject)
			}
			v := checkViewFor(f, g.pending(), "bob")
			if n := len(v.Call.Candidates[0].AreaTargets); n != 3 {
				t.Fatal(v.Call.Candidates[0].AreaTargets)
			}
			choose("skeleton", "far", true)
			choose("ward_mage", "secret", true)
			choose("radan", "victim", false)
			choose("radan", "victim", true)
			choose("djinni", "guard", false)
			in := checkReply(t, checkViewFor(f, g.pending(), "bob"), "", "")
			in.Stop = true
			g.reply("bob", in, false)
			hp := func(cid string) int { return int(g.session.CharacterInstances[cid].ResourceCurrent["hp"].Integer()) }
			if hp("radan") != 12-2*amt || hp("djinni") != 40-amt || g.rng.next != amt || g.sceneA.Initiative.Active != "victim" {
				t.Fatal(hp("radan"), hp("djinni"), g.rng.next, g.sceneA.Initiative)
			}
		})
	}
}

func TestTurnWindowRotation(t *testing.T) {
	g := newTurnGame(t, "student")
	sc := g.sceneA
	sc.ObstacleSettings.FieldOfView = true
	g.session.VisionVisual = &vision.VisionVisualSettings{AngleOverride: 45}
	from, to := 15., 30.
	g.send("bob", Command{Type: "visionDirectionFinal", Token: Token{ID: "token-a"}, LookAngle: &from}, false)
	if sc.Tokens["token-a"].LookAngle != from || len(g.options("bob")) == 0 {
		t.Fatal("visual rotation")
	}
	g.session.Ruleset = loadWorkingDND(t, g.diceCommandFixture, func(src string) string {
		return editDND(t, src, "stat", "movement", func(body map[string]any) {
			body["turn_cost_percent"] = 1.0
		}) + turnFixture
	})
	c := movementCommand(sc, sc.Tokens["token-a"], 1, 50, 50)
	c.LookAngle = &to
	c.CombatMove.FromAngle = &from
	g.send("bob", c, false)
	if len(g.options("bob")) != 0 || sc.Tokens["token-a"].LookAngle != to {
		t.Fatal("paid rotation")
	}
}

func TestTurnWindowConditionsChange(t *testing.T) {
	g := newTurnGame(t, "student", "venom", "source_charm")
	g.finish("bob", 0, false)
	g.execute("bob", g.request("restore_self"), false)
	answer := checkReply(t, checkViewFor(g.diceCommandFixture, g.pending(), "bob"), "", "poison")
	g.session.CharacterInstances["student"] = filterTimedEffects(g.session.CharacterInstances["student"], func(e TimedEffect) bool { return e.EffectID == "venom" })
	g.reply("bob", answer, false)
	v := checkViewFor(g.diceCommandFixture, g.pending(), "bob")
	if len(v.Options) != 2 || !g.has("student", "source_charm") {
		t.Fatal("stale choice", v)
	}
	g.reply("bob", checkReply(t, v, "", "fear"), true)
	g.reply("bob", checkReply(t, v, "", "charm"), false)
	if g.has("student", "source_charm") || g.sceneA.Initiative.Active != "victim" {
		t.Fatal("choice")
	}
}

func TestTurnWindowFinalPosition(t *testing.T) {
	g := newTurnGame(t, "fire")
	g.walk("bob", "token-a", 47, false)
	g.finish("bob", 0, false)
	g.execute("bob", g.request("heat"), true)
	if g.rng.next != 0 || g.sceneA.Initiative.Window != "turn_end" {
		t.Fatal("empty selection")
	}
	g.finish("bob", g.sceneA.Initiative.WindowVersion, false)
	g.next()
	g.walk("bob", "token-a", 50, false)
	g.finish("bob", 0, false)
	g.execute("bob", g.request("heat"), false)
	v := checkViewFor(g.diceCommandFixture, g.pending(), "bob")
	in := checkReply(t, v, "", "burn")
	in.Target = &ActionInstanceRef{CharacterID: "radan"}
	in.TargetTokenID = "victim"
	placeConditionToken(g.diceCommandFixture, "victim", "radan", "alice", 56, 50)
	setupConditionMap(g.diceCommandFixture)
	g.reply("bob", in, true)
	stop := checkReply(t, v, "", "")
	stop.Stop = true
	g.reply("bob", stop, false)
	if g.session.CharacterInstances["radan"].ResourceCurrent["hp"].Integer() != 12 || g.sceneA.Initiative.Active != "victim" {
		t.Fatal("stale target")
	}
}

func TestTurnWindowAuthorityRollback(t *testing.T) {
	g := newTurnGame(t, "student", "venom")
	ss, sc := g.session, g.sceneA
	gm := dndPeer(ss, sc, "gm", "victim")
	gm.playerPreview = true
	if ss.turnWindow(sc, gm) != nil {
		t.Fatal("preview exposed another turn")
	}
	gm.activeTokenID = "token-a"
	if ss.turnWindow(sc, gm) == nil {
		t.Fatal("no own preview")
	}
	placeConditionToken(g.diceCommandFixture, "alias", "student", "bob", 70, 50)
	setupConditionMap(g.diceCommandFixture)
	req := g.request("perfect")
	req.ActorTokenID = "alias"
	g.execute("bob", req, true)
	req.ActorTokenID = "token-a"
	req.ModeID = "forged"
	g.execute("bob", req, true)
	req.ModeID = ""
	req.SourceID = "forged"
	g.execute("bob", req, true)
	req.SourceID = ""
	g.finish("bob", 0, false)
	g.execute("bob", req, true)
	if ss.CharacterInstances["student"].ResourceCurrent["focus_points"].Integer() != 3 {
		t.Fatal("skipped price")
	}
	g.execute("bob", g.request("restore_self"), false)
	p := g.pending()
	in := checkReply(t, checkViewFor(g.diceCommandFixture, p, "bob"), "", "poison")
	store := &recordingCampaignStore{campaignStore: g.server.campaignStore(), fail: true}
	g.server.store = store
	cmd := dndActionCommand(ss, sc, "failed", 1, nil)
	cmd.ActionStep = in
	g.server.command(ss, dndPeer(ss, sc, "bob", "token-a"), cmd)
	if sc.Initiative.Window != "turn_end" || !g.has("student", "venom") || ss.PendingActions[p.ID] != p || ss.Receipts["bob:failed"].Seq != 0 {
		t.Fatal("failed save leaked transition")
	}
	store.fail = false
	g.reply("bob", in, false)
	if sc.Initiative.Active != "victim" {
		t.Fatal("retry")
	}
	g.send("gm", Command{Type: "initiativeUpdate", InitiativeCommand: &maptools.InitiativeCommand{Operation: "end"}}, false)
	g.execute("gm", req, true)
	g.send("gm", Command{Type: "initiativeUpdate", InitiativeCommand: &maptools.InitiativeCommand{Operation: "start"}}, false)
	g.execute("gm", req, true)
}

func TestTurnWindowValidation(t *testing.T) {
	const base = `
[action.test]
name="Граница"
message="Готово"
`
	if _, err := ParseRulesetTOML([]byte(base + `at="turn_end"`)); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{`at="round_end"`, `at="turn_end"
off_turn=true`, `at="turn_start"
call_only=true`, `at="turn_end"
turn_prompt="reminder"`, `target="select(point)"
movement={kind="walk",distance_m=3,at="turn_start"}`, `at="turn_end"
[action.wrapper]
steps=[
 {id="ask",kind="call",name="Вызов",source="none",target="none",commit="each",candidates=[{id="use",action="action.test"}],next="done"},
 {id="done",kind="finish"}
]`} {
		if _, err := ParseRulesetTOML([]byte(base + bad)); err == nil {
			t.Fatal(bad)
		}
	}
}

func TestTurnWindowOrder(t *testing.T) {
	for _, reverse := range []bool{false, true} {
		g := newTurnGame(t, "both", "source_charm", "venom")
		begin, end := []string{"perfect", "mind"}, []string{"restore_self", "heat"}
		if reverse {
			slices.Reverse(begin)
			slices.Reverse(end)
		}
		g.rng.values = []int{0}
		for i, action := range begin {
			if len(g.options("bob")) != 2-i {
				t.Fatal(g.options("bob"))
			}
			req := g.request(action)
			g.execute("bob", req, false)
			g.execute("gm", req, true)
		}
		g.finish("bob", 0, false)
		stale := g.sceneA.Initiative.WindowVersion
		for i, action := range end {
			if len(g.options("bob")) != 2-i {
				t.Fatal(g.options("bob"))
			}
			if i == 1 {
				g.finish("gm", stale, true)
			}
			g.execute("bob", g.request(action), false)
			p := g.pending()
			v := checkViewFor(g.diceCommandFixture, p, "bob")
			if action == "heat" {
				in := checkReply(t, v, "", "burn")
				in.Target = &ActionInstanceRef{CharacterID: "radan"}
				in.TargetTokenID = "victim"
				g.reply("bob", in, false)
			} else {
				g.reply("bob", checkReply(t, v, "", "poison"), false)
			}
			if i == 0 {
				g.reload()
				g.finish("bob", 0, true)
			}
		}
		if g.sceneA.Initiative.Active != "victim" || g.rng.next != 2 || g.has("both", "venom") {
			t.Fatal("end", g.sceneA.Initiative)
		}
	}
}

func TestTurnWindowEmptySkipTimeout(t *testing.T) {
	g := newTurnGame(t, "student")
	r1Resource(g.diceCommandFixture, "student", "focus_points", 2)
	if len(g.options("gm")) != 0 {
		t.Fatal("unaffordable")
	}
	g.finish("bob", 0, false)
	if g.sceneA.Initiative.Active != "victim" {
		t.Fatal("empty end")
	}
	g.next()
	g.conditions("student", "ward_dread")
	g.server.dirty = true
	if err := g.server.saveLocked(); err != nil {
		t.Fatal(err)
	}
	early := g.request("perfect")
	g.finish("bob", 0, false)
	g.execute("bob", early, true)
	g.reload()
	v := g.sceneA.Initiative
	if v.Window != "turn_end" || len(g.options("bob")) != 1 {
		t.Fatal(v)
	}
	g.finish("alice", v.WindowVersion, true)
	g.finish("gm", v.WindowVersion, false)
	if !g.has("student", "ward_dread") || g.sceneA.Initiative.Active != "victim" {
		t.Fatal("skip")
	}
	g.next()
	g.finish("bob", 0, false)
	g.server.expireCombatManeuver(g.session, time.Now().Add(actionStepLifetime+time.Minute))
	if !g.has("student", "ward_dread") || g.sceneA.Initiative.Active != "victim" {
		t.Fatal("deadline", g.sceneA.Initiative)
	}
}

func TestTurnWindowMany(t *testing.T) {
	for _, tc := range []struct{ total, available int }{{15, 15}, {16, 16}, {17, 17}, {32, 32}, {64, 64}, {17, 2}} {
		t.Run(fmt.Sprintf("%d-of-%d", tc.available, tc.total), func(t *testing.T) {
			f := newDiceCommandFixture(t)
			f.server.mu.Lock()
			defer f.server.mu.Unlock()
			var src, grants strings.Builder
			for i := range tc.total {
				fmt.Fprintf(&grants, `"action.skill%d",`, i)
				fmt.Fprintf(&src, "\n[action.skill%d]\nname='Skill %d'\nat='%s'\nmessage='OK'\n", i, i, []string{"turn_start", "turn_end"}[i%2])
				if i >= tc.available {
					src.WriteString("modes.use={name='Unavailable',cost={},when='false'}\n")
				}
			}
			fmt.Fprintf(&src, `
[action.note]
turn_prompt="reminder"
message="Note"
[action.required]
turn_prompt="check"
roll="1d6"
[character.hero]
name="Hero"
actions=[%s"action.note","action.required"]
[character.other]
name="Other"
`, grants.String())
			r1Install(t, f, r1Import(t, src.String()), "hero", "other")
			g := &centerGame{t, f}
			dndStartCombat(t, f)
			if len(g.sceneA.Initiative.TurnActions) != 2 || len(g.sceneA.Initiative.TurnUsed) != 0 {
				t.Fatal("optional grants stored as prompts")
			}
			prompts := turnActionViews(g.session, g.sceneA, dndPeer(g.session, g.sceneA, "gm", "token-a"))
			if len(prompts) != 2 || !slices.ContainsFunc(prompts, func(v *actionProgressView) bool { return v.BlocksTurn }) {
				t.Fatal("lost mandatory check or reminder", prompts)
			}
			g.finish("gm", 0, true)
			g.execute("gm", g.request("required"), false)
			for phase, n := range []int{(tc.available + 1) / 2, tc.available / 2} {
				if phase == 1 {
					g.finish("gm", 0, false)
				}
				options := g.options("gm")
				last := fmt.Sprintf("skill%d", 2*(n-1)+phase)
				if len(options) != n || !slices.Contains(options, last) {
					t.Fatal("missing option", last, options)
				}
				g.execute("gm", g.request(last), false)
				if n > 1 {
					g.execute("gm", g.request(last), true)
					if len(g.options("gm")) != n-1 {
						t.Fatal("use count", g.options("gm"))
					}
				}
			}
			if tc.available > 2 {
				g.finish("gm", g.sceneA.Initiative.WindowVersion, false)
			}
			if g.sceneA.Initiative.Active != "victim" || g.rng.next != 1 {
				t.Fatal("turn blocked or check repeated", g.sceneA.Initiative)
			}
		})
	}
}

func TestTurnWindowOrdinaryCost(t *testing.T) {
	f, p, cmd := movingPicker(t, "G")
	ss, sc := f.session, f.sceneA
	ss.CombatSceneID, sc.Initiative.Active = sc.ID, cmd.Action.ActorTokenID
	allocs := testing.AllocsPerRun(100, func() {
		if ss.turnWindow(sc, p) != nil || ss.turnOptions(sc, "turn_end", false) != nil || ss.hasTurnPrompt(sc) {
			t.Fatal("unexpected offer")
		}
	})
	if allocs != 0 {
		t.Fatalf("idle turn checks: %v allocations", allocs)
	}
}

func TestTurnWindowInterruptedRoll(t *testing.T) {
	g := newTurnGame(t, "both", "venom")
	g.finish("bob", 0, false)
	g.execute("bob", g.request("heat"), false)
	// The shared roll is committed even if the player leaves during targeting.
	g.pending().Deadline = time.Now().Add(-time.Minute)
	g.server.expireSessionActions(g.session, time.Now())
	if len(g.session.PendingActions) != 0 || !slices.Equal(g.options("bob"), []string{"restore_self"}) || g.rng.next != 2 {
		t.Fatal(g.options("bob"), g.rng.next, g.sceneA.Initiative)
	}
}

func TestTurnWindowHeld(t *testing.T) {
	for _, skip := range []bool{false, true} {
		f := newDiceCommandFixture(t)
		f.server.mu.Lock()
		t.Cleanup(f.server.mu.Unlock)
		r1Install(t, f, loadWorkingDND(t, f, func(src string) string {
			return grantDND(t, src, "preset", "djinni", "perfect") + turnFixture
		}), "djinni", "student")
		placeConditionToken(f, "token-a", "djinni", "gm", 50, 50)
		placeConditionToken(f, "victim", "student", "alice", 175, 50)
		setupConditionMap(f)
		g := &centerGame{t, f}
		g.conditions("student", "venom")
		dndStartCombat(t, f)
		r1Resource(f, "student", "hp", 200)
		r1Resource(f, "djinni", "act", 1)
		g.act("gm", "djinni_whirlwind", 150, false)
		g.next()
		g.finish("alice", 0, false)
		g.finish("alice", g.sceneA.Initiative.WindowVersion, false)
		r1Resource(f, "djinni", "focus_points", 3)
		g.act("gm", "whirlwind_move", 170, false)
		g.answer("alice", "", 0)
		g.answer("gm", "continue", 0)
		if !slices.Equal(g.options("gm"), []string{"perfect"}) {
			t.Fatal(g.options("gm"))
		}
		g.execute("gm", g.request("perfect"), false)
		g.next()
		hp := f.session.CharacterInstances["student"].ResourceCurrent["hp"].Integer()
		if hp < 164 || hp > 194 || g.rng.next != 1 {
			t.Fatal("start tick", g.rng.next, hp)
		}
		g.finish("alice", 0, false)
		if g.sceneA.Maneuver == nil || len(g.options("alice")) != 0 {
			t.Fatal("check first")
		}
		g.reload()
		g.answer("alice", "", 0)
		g.finish("alice", 0, true)
		if !g.held() || !slices.Equal(g.options("alice"), []string{"restore_self"}) {
			t.Fatal("optional after save", g.sceneA.Initiative, g.sceneA.Maneuver)
		}
		if skip {
			g.finish("alice", g.sceneA.Initiative.WindowVersion, false)
		} else {
			g.execute("alice", g.request("restore_self"), false)
			g.reply("alice", checkReply(t, checkViewFor(g.diceCommandFixture, g.pending(), "alice"), "", "poison"), false)
		}
		if !g.held() || g.has("student", "venom") != skip || g.rng.next != 2 || g.sceneA.Initiative.Active != "token-a" || g.sceneA.Maneuver != nil || g.session.CharacterInstances["student"].ResourceCurrent["hp"].Integer() != hp {
			t.Fatal("resolution", g.sceneA.Initiative, g.sceneA.Maneuver, g.rng.next)
		}
	}
}

func TestTurnWindowMind(t *testing.T) {
	for _, effects := range [][]string{nil, {"source_charm"}, {"ward_dread"}, {"source_charm", "source_charm", "ward_dread", "venom"}} {
		g := newTurnGame(t, "psi", effects...)
		r1Resource(g.diceCommandFixture, "psi", "psi", 0)
		if len(g.options("bob")) != 0 {
			t.Fatal("empty budget")
		}
		g.execute("bob", g.request("mind"), true)
		r1Resource(g.diceCommandFixture, "psi", "psi", 2)
		if len(effects) == 0 {
			if len(g.options("bob")) != 0 {
				t.Fatal("healthy")
			}
			g.execute("bob", g.request("mind"), true)
			continue
		}
		if len(g.options("bob")) != 1 {
			t.Fatal(effects, g.options("bob"))
		}
		g.execute("bob", g.request("mind"), false)
		c := g.session.CharacterInstances["psi"]
		if g.has("psi", "source_charm") || g.has("psi", "ward_dread") || g.has("psi", "venom") != (len(effects) > 2) || c.ResourceCurrent["psi"].Integer() != 1 || c.ResourceCurrent["act"].Integer() != 1 {
			t.Fatal(effects, c.TimedEffects, c.ResourceCurrent)
		}
	}
	g := newTurnGame(t, "psi", "source_charm")
	req := g.request("mind")
	g.execute("bob", g.request("free_hit"), false)
	g.execute("bob", req, true)
	if !g.has("psi", "source_charm") || g.session.CharacterInstances["psi"].ResourceCurrent["psi"].Integer() != 2 {
		t.Fatal("ignored mind")
	}
}

func TestTurnWindowVitality(t *testing.T) {
	g := newTurnGame(t, "tree")
	g.rng.values = []int{0}
	if len(g.options("bob")) != 0 {
		t.Fatal("no rage")
	}
	g.conditions("tree", "rage")
	placeConditionToken(g.diceCommandFixture, "ally", "iska", "bob", 60, 50)
	// Give the player write access so range and visibility are the only
	// reasons these direct requests can fail.
	placeConditionToken(g.diceCommandFixture, "far", "djinni", "bob", 60.1, 50)
	hidden := placeConditionToken(g.diceCommandFixture, "hidden", "skeleton", "bob", 53, 50)
	hidden.Hidden = true
	g.sceneA.Tokens[hidden.ID] = hidden
	setupConditionMap(g.diceCommandFixture)
	req := g.request("vitality")
	use := func(tok string, reject bool) {
		req.TargetTokenID = tok
		req.Target = &ActionInstanceRef{CharacterID: g.sceneA.Tokens[tok].CharacterInstanceID}
		g.execute("bob", req, reject)
	}
	use("token-a", true)
	use("far", true)
	use("hidden", true)
	if g.rng.next != 0 || len(g.options("bob")) != 1 {
		t.Fatal("rejected aim")
	}
	use("ally", false)
	use("ally", true)
	c := g.session.CharacterInstances["iska"]
	if g.rng.next != 2 || c.Materialized.Stats["extra_hits"].Integer() != 2 || g.session.CharacterInstances["tree"].ResourceCurrent["act"].Integer() != 1 {
		t.Fatal(g.rng.next, c.Materialized.Stats["extra_hits"])
	}
	g.next()
	g.next()
	if len(g.options("bob")) != 1 {
		t.Fatal("next turn")
	}
	use("ally", true)
	g.walk("bob", "token-a", 51, false)
	if len(g.options("bob")) != 0 {
		t.Fatal("walk")
	}
}

func TestBrowserTurnVitality(t *testing.T) {
	chrome := os.Getenv("ATLAS_CHROME")
	if chrome == "" {
		t.Skip("set ATLAS_CHROME")
	}
	for _, route := range []string{"ordinary", "hud", "sheet"} {
		t.Run(route, func(t *testing.T) {
			f := newDiceCommandFixture(t)
			f.server.mu.Lock()
			t.Cleanup(f.server.mu.Unlock)
			extra := editDND(t, turnFixture, "action", "vitality", func(body map[string]any) {
				body["ui"] = map[string]any{"tab": "actions", "section": "Тактика", "view": "list"}
				if route == "ordinary" {
					delete(body, "at")
				}
			})
			r1Install(t, f, loadWorkingDND(t, f, func(src string) string { return src + extra }), "tree", "radan")
			for _, tok := range []Token{
				placeConditionToken(f, "token-a", "tree", "bob", 350, 200),
				placeConditionToken(f, "victim", "radan", "bob", 450, 200),
				placeConditionToken(f, "far", "iska", "bob", 500, 200),
				placeConditionToken(f, "hidden", "skeleton", "gm", 400, 200),
			} {
				tok.Size, tok.Hidden = 30, tok.ID == "hidden"
				f.sceneA.Tokens[tok.ID] = tok
			}
			setupConditionMap(f)
			g := &centerGame{t, f}
			g.conditions("tree", "rage")
			dndStartCombat(t, f)
			f.sceneA.MapTools.Calibration.MetersPerUnit = .03048
			f.rng.values = []int{0}
			f.server.mu.Unlock()
			defer f.server.mu.Lock()
			page, _, closeBrowser := openRulesetBrowser(t, chrome, f.host.URL, f.bob)
			defer closeBrowser()
			run, _ := impactBrowserTools(t)
			run(page, fmt.Sprintf("const route=%q;", route)+`
 const lists=[],sent=[],received=[],send=WebSocket.prototype.send;
 let actorLoaded=false,focused=false;
 WebSocket.prototype.send=function(data){
  if(typeof data==='string'){
   const m=JSON.parse(data);
   if(m.type==='actionTargets')lists.push(m);
   if(m.type==='actionExecute')sent.push(m);
  }
  if(!this.watched){
   this.watched=true;
   this.addEventListener('message',e=>{
    if(typeof e.data==='string'){
     const m=JSON.parse(e.data);
     if(m.type==='actionTargets')received.push(m);
     if(m.type==='characterSnapshot'&&m.characterId==='tree')actorLoaded=true;
     if(m.type==='snapshot'&&m.activeTokenId==='token-a')focused=true;
    }
   });
  }
  return send.call(this,data);
 };
`+conditionBrowserSetup+`
 if(route!=='ordinary')await wait(()=>q('.combat-hud-options [data-action="vitality"]'),'turn option');
 if(lists.length)throw Error('eager target search');
 if(route==='hud'){
  focused=false;
  (await wait(()=>[...document.querySelectorAll('.combat-hud button')].find(b=>b.innerText==='Найти на карте'),'center')).click();
  await wait(()=>focused&&actorLoaded,'active character subscription');
  if(q('#characterPanel').checkVisibility())await click('#characterClose');
  await click('.combat-hud-options [data-action="vitality"]');
 }else{
  await select('Варвар');
  await action('vitality','Тактика');
 }
 await wait(()=>q('.character-action-target-prompt:not([hidden])'),'aim');
 window.dispatchEvent(new Event('pagehide'));
 if(lists.length!==1)throw Error('target lists on aim: '+lists.length);
 const result=await wait(()=>received[0],'target admission');
 if(result.targets?.length!==1||result.targets[0].tokenId!=='victim'||result.rangeMeters!==3.048)throw Error(JSON.stringify(result));
 const view=JSON.parse(localStorage.getItem(Object.keys(localStorage).find(k=>k.startsWith('atlas-viewport-v1/'))));
 const board=q('#board'),rect=board.getBoundingClientRect();
 for(const x of [350,500,450]){
  const clientX=rect.left+q('#workspace').getBoundingClientRect().width/2+(x-view.cx)*view.scale;
  const clientY=rect.top+rect.height/2+(200-view.cy)*view.scale;
  board.dispatchEvent(new PointerEvent('pointermove',{bubbles:true,pointerId:++pointer,clientX,clientY}));
  const guide=await wait(()=>q('.combat-movement-guide:not([hidden])'),'guide');
  await new Promise(done=>requestAnimationFrame(()=>requestAnimationFrame(done)));
  const color=guide.querySelector('svg').getAttribute('color');
  if(color==='#efc581'||(x!==450)!==(color==='#f29c91'))throw Error(x+' '+color+' '+guide.innerText);
 }
 await pick(450,200);
 await wait(()=>sent.length,'first click');
 if(lists.length!==1||sent.length!==1||sent[0].action.targetTokenId!=='victim'||!!sent[0].action.turnId!==(route!=='ordinary'))throw Error(JSON.stringify([lists,sent]));
 `)
			for deadline := time.Now().Add(4 * time.Second); ; {
				f.server.mu.Lock()
				ok := f.rng.next == 2 && f.session.CharacterInstances["radan"].Materialized.Stats["extra_hits"].Integer() == 2
				f.server.mu.Unlock()
				if ok {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("missing vitality grant")
				}
				time.Sleep(25 * time.Millisecond)
			}
		})
	}
}

func TestBrowserTurnWindow(t *testing.T) {
	chrome := os.Getenv("ATLAS_CHROME")
	if chrome == "" {
		t.Skip("set ATLAS_CHROME")
	}
	for _, actor := range []string{"student", "fire"} {
		t.Run(actor, func(t *testing.T) {
			g := newTurnGame(t, actor, "source_charm", "venom")
			f := g.diceCommandFixture
			for _, tok := range []Token{placeConditionToken(f, "token-a", actor, "bob", 350, 200), placeConditionToken(f, "victim", "radan", "alice", 395, 200)} {
				tok.Size = 30
				f.sceneA.Tokens[tok.ID] = tok
			}
			setupConditionMap(f)
			f.sceneA.MapTools.Calibration.MetersPerUnit = .03
			f.rng.values = []int{0}
			f.server.mu.Unlock()
			defer f.server.mu.Lock()
			player, _, closePlayer := openRulesetBrowser(t, chrome, f.host.URL, f.bob)
			defer closePlayer()
			gm, _, closeGM := openRulesetBrowser(t, chrome, f.host.URL, f.gm)
			defer closeGM()
			player.call("Emulation.setDeviceMetricsOverride", map[string]any{"width": 425, "height": 780, "deviceScaleFactor": 1, "mobile": false})
			run, _ := impactBrowserTools(t)
			const setup = impactBrowserSetup + `
 if(q('#characterPanel').checkVisibility())await click('#characterClose');
 window.opt=id=>q('.combat-hud-options [data-action="'+id+'"]');
 window.clickOpt=async id=>{
 const b=await wait(()=>opt(id)?.checkVisibility()&&opt(id),id),box=b.closest('.combat-hud-options'),r=box.getBoundingClientRect();
 if(q('#characterPanel').checkVisibility()||r.left<0||r.right>innerWidth||box.scrollWidth>box.clientWidth+1)throw Error('clipped '+box.innerText);
 b.click();
 };
 await wait(()=>q('.combat-hud-end')?.checkVisibility(),'HUD');
 `
			run(player, setup)
			run(gm, setup)
			if actor == "student" {
				viewer, _, closeViewer := openRulesetBrowser(t, chrome, f.host.URL, f.alice)
				defer closeViewer()
				run(viewer, impactBrowserSetup+`
 await wait(()=>q('.combat-hud')?.checkVisibility(),'foreign turn');
 if(!q('.combat-hud-options').hidden||q('.combat-hud-options').textContent)throw Error('foreign offer');
 `)
				run(player, `
 const {q,click,wait,select}=impactUI;
 await clickOpt('perfect');await wait(()=>!opt('perfect'),'consumed');
 await select('Ученик');
 await click('#characterLayoutContent [data-action-id="free_hit"] .character-source-roll-content');
 await click('#characterClose');
 `)
				for deadline := time.Now().Add(4 * time.Second); ; {
					f.server.mu.Lock()
					rolled := f.rng.next == 1 && f.session.ActionHistory[len(f.session.ActionHistory)-1].ActionID == "free_hit"
					f.server.mu.Unlock()
					if rolled {
						break
					}
					if time.Now().After(deadline) {
						t.Fatal("sheet attack did not reach the server")
					}
					time.Sleep(25 * time.Millisecond)
				}
				run(player, `
 const {q,wait}=impactUI;
 const enter=()=>document.dispatchEvent(new KeyboardEvent('keydown',{key:'Enter',code:'Enter',bubbles:true,cancelable:true}));
 enter();await wait(()=>opt('restore_self'),'end');enter();
 await clickOpt('restore_self');
 const btn=await wait(()=>[...document.querySelectorAll('button')].find(b=>b.offsetWidth&&!b.disabled&&b.innerText.includes('Отравление')),'choice');
 btn.click();
 await wait(()=>!opt('restore_self')&&!btn.isConnected,'next');
 `)
			} else {
				run(gm, `
 const {q,wait,click,pick}=impactUI;
 await click('.combat-hud-end');await clickOpt('heat');
 const button=await wait(()=>[...document.querySelectorAll('.action-progress-controls button')].find(b=>b.offsetWidth&&!b.disabled&&b.innerText.includes('выбрать цель')),'choose');
 button.click();
 await wait(()=>q('.character-action-target-prompt')?.innerText.includes('исходной области'),'map');
 window.dispatchEvent(new Event('pagehide'));
 await pick(395,200);
 await wait(()=>q('.character-action-target-prompt').hidden&&!opt('heat')&&!button.isConnected,'chosen');
 `)
			}
			run(player, `const {q,wait}=impactUI;await wait(()=>q('.combat-hud-options').hidden&&!q('.combat-hud-end')?.checkVisibility(),'ordinary turn');`)
			f.server.mu.Lock()
			defer f.server.mu.Unlock()
			if f.sceneA.Initiative.Active != "victim" || actor == "student" && (g.rng.next != 1 || g.has(actor, "venom") || !g.has(actor, "source_charm") || !g.has(actor, "protection")) || actor == "fire" && f.session.CharacterInstances["radan"].ResourceCurrent["hp"].Integer() != 10 {
				t.Fatal("end", f.sceneA.Initiative, f.session.CharacterInstances[actor].TimedEffects)
			}
		})
	}
}

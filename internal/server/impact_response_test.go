package server

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	defs "planar/internal/definition"
	"planar/internal/maptools"
)

func impactSetup(t *testing.T, f diceCommandFixture, rs RulesetSnapshot, target string, ward bool) *ActionExecutionRequest {
	t.Helper()
	r1Install(t, f, rs, "iska", target)
	placeConditionToken(f, "token-a", "iska", "alice", 50, 60)
	placeConditionToken(f, "victim", target, "bob", 70, 60)
	placeConditionToken(f, "mage", "ward_mage", "gm", 80, 60)
	setupConditionMap(f)
	run := func(req ActionExecutionRequest) {
		m, err := r1Prepare(f, "gm", &req, nil)
		if err != nil {
			t.Fatal(req.ActionID, err)
		}
		m.apply(f.session)
	}
	if ward {
		run(ActionExecutionRequest{ActionID: "ward_weave.start", CharacterID: "ward_mage", ActorTokenID: "mage"})
		run(ActionExecutionRequest{ActionID: "ward_weave.guard", ModeID: "use", CharacterID: "ward_mage", ActorTokenID: "mage", TargetTokenID: "victim", Target: &ActionInstanceRef{CharacterID: target}})
	}
	if target == "mira" {
		run(ActionExecutionRequest{ActionID: "focus.start", CharacterID: target, ActorTokenID: "victim"})
	}
	dndStartCombat(t, f)
	f.sceneA.Initiative.Entries = append(f.sceneA.Initiative.Entries, maptools.InitiativeEntry{TokenID: "mage", Score: 2})
	return workingWeaponRequest(weaponCase{actor: "iska", action: "bow", item: "bow", target: target})
}

func TestImpactReduction(t *testing.T) {
	base := newDiceCommandFixture(t)
	rs := loadWorkingDND(t, base)
	for _, tc := range []struct {
		name, policy string
		face         int
		loss, price  int64
	}{
		{"full", "ask", 2, 0, 1}, {"partial", "ask", 5, 2, 1},
		{"pass", "ask", 5, 9, 0}, {"timeout", "ask", 5, 9, 0}, {"owner", "ask", 5, 9, 0},
		{"automatic", "auto", 5, 2, 1}, {"manual", "manual", 5, 9, 0},
		{"early", "manual", 5, 2, 1}, {"withdraw", "manual", 5, 9, 0}, {"cancel", "manual", 5, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newDiceCommandFixture(t)
			f.server.mu.Lock()
			defer f.server.mu.Unlock()
			ss := f.session
			ss.AppearancePacks = base.session.AppearancePacks
			req := impactSetup(t, f, rs, "stone_giant", false)
			edit := Command{Type: "characterReactionSet", CharacterID: "stone_giant", ReactionPolicy: &reactionPolicyEdit{TokenID: "victim", ActionSource: ActionSource{ActionID: "catch_projectile"}, Mode: tc.policy}}
			if err := applyCharacterCommand(ss, ss.Members["bob"], f.sceneA.ID, edit, newCharacterMutation(ss)); err != nil {
				t.Fatal(err)
			}
			f.rng.values = []int{17, tc.face}
			r1Resource(f, "stone_giant", "reaction", 1)
			early := tc.name == "early" || tc.name == "withdraw" || tc.name == "cancel"
			if early {
				ss.CombatSettings.ActionRollMode = "manual"
			}
			p := checkCommand(t, f, "alice", req, nil)
			if early {
				p = checkCommand(t, f, "alice", nil, checkReply(t, checkViewFor(f, p, "alice"), "", ""))
				v := checkViewFor(f, p, "bob")
				p = checkCommand(t, f, "bob", nil, helpReply(t, v, "join"))
				if tc.name == "withdraw" {
					p = checkCommand(t, f, "bob", nil, helpReply(t, checkViewFor(f, p, "bob"), "withdraw"))
				}
				in := checkReply(t, checkViewFor(f, p, "alice"), "", "")
				in.Cancel = tc.name == "cancel"
				p = checkCommand(t, f, "alice", nil, in)
				if in.Cancel {
					if p.Status != "cancelled" || len(ss.PendingActions) != 0 || f.rng.next != 1 || ss.CharacterInstances["stone_giant"].ResourceCurrent["reaction"].Integer() != 1 || ss.CharacterInstances["iska"].ResourceCurrent["ammo"].Integer() != 19 {
						t.Fatal("cancellation after declaration", p.Status)
					}
					return
				}
			}
			if tc.policy == "ask" {
				if err := validatePendingActions(ss); err != nil {
					t.Fatal(err)
				}
				v := checkViewFor(f, p, "bob")
				in := helpReply(t, v, "accept")
				if got := v.Help[0].AlternativeTotal; got == nil || *got != max(0, int64(tc.face-3)) {
					t.Fatal("wrong preview", v.Help)
				}
				if v.Help[0].Total != int64(tc.face+4) || v.Help[0].Price.Amount != "1" || len(checkViewFor(f, p, "alice").Help) != 0 || f.rng.next != 2 {
					t.Fatal("preliminary total or payment", v)
				}
				if _, err := r1Prepare(f, "alice", nil, in); err == nil {
					t.Fatal("shooter spent victim reaction")
				}
				if tc.name == "pass" {
					in.ChoiceID = "skip"
				}
				if tc.name == "owner" {
					token := f.sceneA.Tokens["victim"]
					token.OwnerIDs = []string{"alice"}
					f.sceneA.Tokens[token.ID] = token
					if _, err := r1Prepare(f, "bob", nil, in); err == nil {
						t.Fatal("changed owner")
					}
				}
				if tc.name == "timeout" || tc.name == "owner" {
					f.server.expireSessionActions(ss, activeActionProgress(p).answerDeadline().Add(time.Second))
				} else {
					checkCommand(t, f, "bob", nil, in)
				}
				if _, err := r1Prepare(f, "bob", nil, in); err == nil {
					t.Fatal("replayed reply")
				}
			}
			giant := ss.CharacterInstances["stone_giant"]
			if len(ss.PendingActions) != 0 || giant.ResourceCurrent["hp"].Integer() != 126-tc.loss || giant.ResourceCurrent["reaction"].Integer() != 1-tc.price || ss.CharacterInstances["iska"].ResourceCurrent["ammo"].Integer() != 19 || f.rng.next != 2 {
				t.Fatal(tc, giant.ResourceCurrent, len(ss.PendingActions), f.rng.next)
			}
		})
	}
}

func TestImpactPersistence(t *testing.T) {
	f := newDiceCommandFixture(t)
	s, ss := f.server, f.session
	s.mu.Lock()
	defer s.mu.Unlock()
	req := impactSetup(t, f, loadWorkingDND(t, f), "stone_giant", true)
	f.rng.values = []int{17, 5, 18, 18}
	r1Resource(f, "stone_giant", "reaction", 1)
	r1Resource(f, "stone_giant", "hp", 126)
	r1Resource(f, "ward_mage", "hp", 24)
	s.dirty = true
	if err := s.saveLocked(); err != nil {
		t.Fatal(err)
	}
	s.command(ss, dndPeer(ss, f.sceneA, "alice", "token-a"), dndActionCommand(ss, f.sceneA, "attack", 1, req))
	p := ss.PendingActions[ss.battle.Open]
	if p == nil {
		t.Fatal(ss.Receipts)
	}
	c := dndActionCommand(ss, f.sceneA, "catch", 1, nil)
	c.ActionStep = helpReply(t, checkViewFor(f, p, "bob"), "accept")
	assertState := func(loss int64) {
		t.Helper()
		giant, mage, iska := ss.CharacterInstances["stone_giant"], ss.CharacterInstances["ward_mage"], ss.CharacterInstances["iska"]
		reg, _ := rollRegistry(ss)
		resource := func(c CharacterInstance, key string) int64 {
			preset := reg.Presets[c.PresetID]
			state, err := resourceState(c, &preset, reg)
			if err != nil {
				t.Fatal(err)
			}
			return state.Resources[key].Current.Integer()
		}
		if resource(giant, "hp") != 126-loss || resource(mage, "hp") != 24-loss || resource(giant, "reaction") != 1-loss || iska.ResourceCurrent["ammo"].Integer() != 19 || iska.ResourceCurrent["act"].Integer() != 0 || len(ss.PendingActions) != 1-int(loss) {
			t.Fatal("partial commit", giant.ResourceCurrent, mage.ResourceCurrent, iska.ResourceCurrent, ss.Receipts)
		}
	}
	assertState(0)
	if err := setWriteFailure(f.root, true); err != nil {
		t.Fatal(err)
	}
	history := len(ss.ActionHistory)
	s.command(ss, dndPeer(ss, f.sceneA, "bob", "victim"), c)
	if err := setWriteFailure(f.root, false); err != nil {
		t.Fatal(err)
	}
	assertState(0)
	if len(ss.ActionHistory) != history || ss.Receipts["bob:catch"].Seq != 0 {
		t.Fatal("published failed hit")
	}
	live := testServer(t, f.root)
	live.mu.Lock()
	defer live.mu.Unlock()
	live.rollService = s.rollService
	ss = live.sessions[ss.ID]
	scene := ss.Scenes[p.SceneID]
	assertState(0)
	bob := dndPeer(ss, scene, "bob", "victim")
	live.command(ss, bob, c)
	assertState(1)
	history = len(ss.ActionHistory)
	dice := f.rng.next
	live.command(ss, bob, c)
	assertState(1)
	if receipt := ss.Receipts["bob:catch"]; receipt.Seq != 1 || receipt.Error != "" || len(ss.ActionHistory) != history || f.rng.next != dice {
		t.Fatal("duplicate response", receipt)
	}
}

func TestImpactRevalidate(t *testing.T) {
	base := newDiceCommandFixture(t)
	rs := loadWorkingDND(t, base)
	for _, scenario := range []string{"owner", "link", "price", "empty", "recipient"} {
		t.Run(scenario, func(t *testing.T) {
			f := newDiceCommandFixture(t)
			f.server.mu.Lock()
			defer f.server.mu.Unlock()
			ss := f.session
			ss.AppearancePacks = base.session.AppearancePacks
			req := impactSetup(t, f, rs, "stone_giant", true)
			// A mandatory intervening save gives the table time to change
			// the link or the authorization after accepting the reduction.
			reg, _ := rollRegistry(ss)
			c := ss.CharacterInstances["stone_giant"]
			preset := reg.Presets[c.PresetID]
			c = MaterializeCharacter(c, &preset, reg)
			ss.CharacterInstances[c.ID] = WithStatOverride(c, "fortitude", defs.BooleanStatValue(true))
			r1Resource(f, c.ID, "reaction", 1)
			r1Resource(f, c.ID, "hp", 1)
			r1Resource(f, "ward_mage", "hp", 24)
			ss.CombatSettings.ActionRollMode = "manual"
			f.rng.values = []int{17, 5, 17}
			p := checkCommand(t, f, "alice", req, nil)
			for i := 0; i < 2; i++ {
				p = checkCommand(t, f, "alice", nil, checkReply(t, checkViewFor(f, p, "alice"), "", ""))
			}
			p = checkCommand(t, f, "bob", nil, helpReply(t, checkViewFor(f, p, "bob"), "accept"))
			if err := validatePendingActions(ss); err != nil {
				t.Fatal(err)
			}
			active := activeActionProgress(p)
			hit := p.Call.Child
			if active.StepID != "save" || active.Request.ActionID != "receive" || len(hit.Shares) != 1 || hit.Reduction == nil || ss.CharacterInstances[c.ID].ResourceCurrent["reaction"].Integer() != 1 {
				t.Fatal("wrong pause", active.StepID)
			}
			hp, price := int64(24), int64(1)
			who := "bob"
			switch scenario {
			case "owner":
				tok := f.sceneA.Tokens["mage"]
				tok.OwnerIDs = []string{"alice"}
				f.sceneA.Tokens[tok.ID] = tok
			case "recipient":
				tok := f.sceneA.Tokens["victim"]
				tok.OwnerIDs = []string{"alice"}
				f.sceneA.Tokens[tok.ID] = tok
				who = "alice"
			case "link":
				mage := ss.CharacterInstances["ward_mage"]
				mage.TimedEffects = nil
				ss.CharacterInstances[mage.ID] = mage
			case "price":
				price = 0
				r1Resource(f, c.ID, "reaction", price)
			case "empty":
				hp = 0
				r1Resource(f, "ward_mage", "hp", hp)
			}
			m, err := r1Prepare(f, who, nil, checkReply(t, checkViewFor(f, p, who), "target", ""))
			if err != nil {
				t.Fatal(err)
			}
			m.apply(ss)
			giant := ss.CharacterInstances[c.ID]
			if m.progress.Status != "interrupted" || giant.ResourceCurrent["hp"].Integer() != 1 || giant.ResourceCurrent["reaction"].Integer() != price || ss.CharacterInstances["ward_mage"].ResourceCurrent["hp"].Integer() != hp || ss.CharacterInstances["iska"].ResourceCurrent["ammo"].Integer() != 19 {
				t.Fatal("stale authorization", m.progress.Status, giant.ResourceCurrent)
			}
		})
	}
}

func TestImpactSharedLoss(t *testing.T) {
	f := newDiceCommandFixture(t)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	ss := f.session
	req := impactSetup(t, f, loadWorkingDND(t, f), "mira", true)
	ss.CombatSettings.ActionRollMode = "manual"
	f.rng.values = []int{17, 5, 16, 0}
	p := checkCommand(t, f, "alice", req, nil)
	p = checkCommand(t, f, "alice", nil, checkReply(t, checkViewFor(f, p, "alice"), "", ""))
	p = checkCommand(t, f, "alice", nil, checkReply(t, checkViewFor(f, p, "alice"), "", ""))
	if err := validatePendingActions(ss); err != nil {
		t.Fatal(err)
	}
	if ss.CharacterInstances["mira"].ResourceCurrent["hp"].Integer() != 7 || ss.CharacterInstances["ward_mage"].ResourceCurrent["hp"].Integer() != 20 || f.rng.next != 2 {
		t.Fatal(ss.CharacterInstances["mira"].ResourceCurrent, ss.CharacterInstances["ward_mage"].ResourceCurrent, f.rng.next)
	}
	in := checkReply(t, checkViewFor(f, p, "bob"), "target", "")
	if _, err := r1Prepare(f, "alice", nil, in); err == nil {
		t.Fatal("shooter answered concentration")
	}
	p = checkCommand(t, f, "bob", nil, in)
	if _, err := r1Prepare(f, "bob", nil, in); err == nil {
		t.Fatal("first save repeated")
	}
	if err := validatePendingActions(ss); err != nil {
		t.Fatal(err)
	}
	if activeActionProgress(p).Params["loss"].Text != "4" {
		t.Fatal("wrong share", activeActionProgress(p).Params)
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
		t.Fatal("missing saved check")
	}
	p = checkCommand(t, f, "gm", nil, checkReply(t, checkViewFor(f, p, "gm"), "target", ""))
	if p.Status != "completed" || f.rng.next != 4 || len(ss.CharacterInstances["ward_mage"].TimedEffects) != 0 || len(ss.CharacterInstances["mira"].TimedEffects) != 2 {
		t.Fatal("wrong focus or effects", p.Status, f.rng.next, ss.CharacterInstances["mira"].TimedEffects, ss.CharacterInstances["ward_mage"].TimedEffects)
	}
	packets := 0
	for i := range ss.ActionHistory {
		e := &ss.ActionHistory[i]
		var details actionDetails
		if err := json.Unmarshal(e.Details, &details); err != nil {
			t.Fatal(err)
		}
		writes := 0
		for _, change := range details.Changes {
			if change.Field == "stat.hp.current" {
				writes++
			}
		}
		if writes == 0 {
			continue
		}
		if writes != 2 || !strings.Contains(strings.Join(e.Messages, " "), "доля 4") {
			t.Fatal("partial hit", e.Messages)
		}
		packets++
		tok := f.sceneA.Tokens["mage"]
		tok.Hidden = true
		f.sceneA.Tokens[tok.ID] = tok
		if _, ok := audienceForAction(ss, dndPeer(ss, f.sceneA, "bob", "victim")).project(e); ok {
			t.Fatal("hidden source in replay")
		}
	}
	if packets != 1 {
		t.Fatal("wrong hit count", packets)
	}
}

func TestImpactEndedListener(t *testing.T) {
	f := newDiceCommandFixture(t)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	ss := f.session
	req := impactSetup(t, f, loadWorkingDND(t, f), "mira", true)
	ss.CombatSettings.ActionRollMode = "manual"
	f.rng.values = []int{17, 5, 16}
	p := checkCommand(t, f, "alice", req, nil)
	for range 2 {
		p = checkCommand(t, f, "alice", nil, checkReply(t, checkViewFor(f, p, "alice"), "", ""))
	}
	stale := checkReply(t, checkViewFor(f, p, "bob"), "target", "")
	first := p.activeLoss()
	if first == nil || first.Target.Character != "mira" {
		t.Fatal("expected the first recipient's check")
	}
	remove := Command{Type: "characterTimedEffectRemove", CharacterID: "mira", TimedEffectID: first.Effect}
	if err := applyCharacterCommand(ss, ss.Members["gm"], f.sceneA.ID, remove, newCharacterMutation(ss)); err != nil {
		t.Fatal(err)
	}
	f.server.expireSessionActions(ss, time.Now())
	p = ss.PendingActions[p.ID]
	if p == nil || p.activeLoss() == nil || p.activeLoss().Target.Character != "ward_mage" || f.rng.next != 2 {
		t.Fatal("removing one listener lost the other recipient's check")
	}
	if _, err := r1Prepare(f, "bob", nil, stale); err == nil {
		t.Fatal("stale answer accepted for a different recipient")
	}
	p = checkCommand(t, f, "gm", nil, checkReply(t, checkViewFor(f, p, "gm"), "target", ""))
	if p.Status != "completed" || f.rng.next != 3 || ss.CharacterInstances["mira"].ResourceCurrent["hp"].Integer() != 7 || ss.CharacterInstances["ward_mage"].ResourceCurrent["hp"].Integer() != 20 {
		t.Fatal("repeated impact or missing second save")
	}
}

func TestImpactPowerGrid(t *testing.T) {
	// No attack, HP, concentration or dice. Each station filters its own
	// share of a surge, and the supplier reports only energy actually spent.
	const grid = `
[stat.charge]
name="Энергия"
default=12
resource=true
[stat.filter]
name="Фильтр"
default=1
[effect.online]
name="Реле включено"
application=["action"]
target="stat.filter"
formula="target + 1"
[effect.cable]
name="Кабель"
application=["action"]
target="stat.filter"
formula="target + 2"
[action.connect]
name="Подать питание"
grant={effect="effect.online",duration=-1,group="line"}
[action.plug]
name="Подключить"
target="select(character)"
spatial=false
grant={effect="effect.cable",duration=-1,parent="effect.online"}
[action.surge]
name="Перегрузка"
target="select(character)"
spatial=false
steps=[
 {id="target",kind="target",next="net"},
 {id="net",kind="call",name="Фильтр",commit="one",source="none",target="same",candidates=[{id="do",action="action.filter",args={input="13"}}],next="write"},
 {id="write",kind="apply",apply={path="target.stat.charge.current",formula="max(0,value - result.net.drain)"},next="done"},
 {id="done",kind="finish"}
]
[action.filter]
name="Фильтр"
call_only=true
target="select(character)"
spatial=false
params={input="number"}
returns={drain="number"}
steps=[
 {id="target",kind="target",next="done",impact={resource="stat.charge",amount="input",share="floor(param.input / 3)",link="effect.cable",loss="drain",watch="effect.online",after="action.report"}},
 {id="done",kind="finish",output={drain="max(0,param.input - target.stat.filter)"}}
]
[action.report]
name="Датчик"
call_only=true
target="select(character)"
spatial=false
params={loss="number"}
steps=[
 {id="target",kind="target",next="signal"},
 {id="signal",kind="apply",message="Расход сети {param.loss}",next="done"},
 {id="done",kind="finish"}
]
[character.hero]
name="Генератор"
actions=["action.surge"]
[character.goblin]
name="Приёмник"
[character.relay]
name="Реле"
actions=["action.connect","action.plug"]
`
	for _, tc := range []struct {
		share  string
		left   int64
		signal string
	}{
		{"floor(param.input / 3)", 6, "Расход сети 1"},
		{"floor(param.input / 6)", 4, ""},
		{"param.input", 12, "Расход сети 1"},
	} {
		t.Run(tc.share, func(t *testing.T) {
			f := checkFixture(t, strings.Replace(grid, "floor(param.input / 3)", tc.share, 1), false)
			f.server.mu.Lock()
			defer f.server.mu.Unlock()
			ss := f.session
			placeConditionToken(f, "relay", "relay", "gm", 130, 80)
			setupConditionMap(f)
			r1Resource(f, "relay", "charge", 1)
			target := &ActionInstanceRef{CharacterID: "goblin"}
			for _, req := range []ActionExecutionRequest{
				{ActionID: "connect", CharacterID: "relay", ActorTokenID: "relay"},
				{ActionID: "plug", CharacterID: "relay", ActorTokenID: "relay", TargetTokenID: "guard", Target: target},
			} {
				m, err := r1Prepare(f, "gm", &req, nil)
				if err != nil {
					t.Fatal(err)
				}
				m.apply(ss)
			}
			checkCommand(t, f, "alice", &ActionExecutionRequest{ActionID: "surge", CharacterID: "hero", ActorTokenID: "token-a", TargetTokenID: "guard", Target: target}, nil)
			var reports []string
			for _, e := range ss.ActionHistory {
				if e.ActionID == "report" {
					reports = append(reports, e.Messages...)
				}
			}
			charge := int64(0)
			if tc.signal == "" {
				charge = 1
			}
			if strings.Join(reports, " ") != tc.signal || ss.CharacterInstances["relay"].ResourceCurrent["charge"].Integer() != charge || ss.CharacterInstances["goblin"].ResourceCurrent["charge"].Integer() != tc.left {
				t.Fatal(reports, ss.CharacterInstances["relay"].ResourceCurrent, ss.CharacterInstances["goblin"].ResourceCurrent)
			}
		})
	}
	for _, bad := range []string{"1d6", "param.unknown"} {
		if _, err := ParseRulesetTOML([]byte(strings.Replace(grid, "floor(param.input / 3)", bad, 1))); err == nil {
			t.Fatal("invalid share", bad)
		}
	}
}

func TestImpactMixedShare(t *testing.T) {
	f := newDiceCommandFixture(t)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	rs := loadWorkingDND(t, f, func(src string) string {
		return strings.ReplaceAll(src, `"action.heroes"]`, `"action.heroes", "action.mixed"]`) + `
[action.mixed]
name="Стрела с кислотой"
target="select(character)"
spatial=false
steps=[
 {id="target",kind="target",next="arrow"},
 {id="arrow",kind="call",name="Стрела",source="none",target="same",commit="one",candidates=[{id="run",action="action.impact",args={critical=false,kind="'колющий'",amount=9}}],next="acid"},
 {id="acid",kind="call",name="Кислота",source="none",target="same",commit="one",candidates=[{id="run",action="action.impact",args={critical=false,kind="'кислотный'",amount=1}}],next="apply"},
 {id="apply",kind="apply",message="{result.arrow.damage} + {result.acid.damage}",next="done"},
 {id="done",kind="finish"}
]
`
	})
	req := impactSetup(t, f, rs, "skeleton", true)
	req.ActionID, req.SourceID, req.ModeID = "mixed", "", ""
	f.rng.values = []int{16}
	checkCommand(t, f, "alice", req, nil)
	var messages []string
	for _, entry := range f.session.ActionHistory {
		messages = append(messages, entry.Messages...)
	}
	log := strings.Join(messages, " ")
	// The acid point stays on the skeleton. Five is only the retained
	// portion of the arrow, not the total before defenses.
	if f.session.CharacterInstances["skeleton"].ResourceCurrent["hp"].Integer() != 7 ||
		!strings.Contains(log, "доля 4") || !strings.Contains(log, "Разделено до защиты 9. Цели 5.") || !strings.Contains(log, "5 + 1") {
		t.Fatal("incorrect split of mixed hit", log)
	}
}

func TestImpactShareDefense(t *testing.T) {
	base := newDiceCommandFixture(t)
	rs := loadWorkingDND(t, base)
	for _, tc := range []struct {
		name           string
		target, source int64
		dice           int
	}{
		{"separate", 8, 22, 3}, {"immune", 8, 24, 2}, {"absent", 4, 24, 2},
		{"exhausted", 4, 0, 2}, {"capped", 8, 0, 2}, {"hidden", 4, 24, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newDiceCommandFixture(t)
			f.server.mu.Lock()
			defer f.server.mu.Unlock()
			ss := f.session
			ss.AppearancePacks = base.session.AppearancePacks
			req := impactSetup(t, f, rs, "skeleton", true)
			reg, _ := rollRegistry(ss)
			c := ss.CharacterInstances["ward_mage"]
			preset := reg.Presets[c.PresetID]
			c = MaterializeCharacter(c, &preset, reg)
			field := "damage_resistance"
			if tc.name == "immune" {
				field = "damage_immunity"
			}
			ss.CharacterInstances[c.ID] = WithStatOverride(c, field, defs.StringStatValue("колющий"))
			r1Resource(f, "ward_mage", "hp", 24)
			if tc.name == "exhausted" {
				r1Resource(f, "ward_mage", "hp", 0)
			}
			if tc.name == "capped" {
				r1Resource(f, "ward_mage", "hp", 1)
			}
			if tc.name == "hidden" {
				token := f.sceneA.Tokens["mage"]
				token.Hidden = true
				f.sceneA.Tokens[token.ID] = token
			}
			if tc.name == "absent" {
				delete(f.sceneA.Tokens, "mage")
				setupConditionMap(f)
			}
			f.rng.values = []int{17, 5, 18}
			p := checkCommand(t, f, "alice", req, nil)
			if tc.name == "capped" && len(ss.CharacterInstances["ward_mage"].TimedEffects) != 0 {
				t.Fatal("zero charge retained concentration")
			}
			if p.Status != "completed" || f.rng.next != tc.dice || ss.CharacterInstances["skeleton"].ResourceCurrent["hp"].Integer() != tc.target || ss.CharacterInstances["ward_mage"].ResourceCurrent["hp"].Integer() != tc.source {
				t.Fatal("wrong defenses", p.Status, f.rng.next, ss.CharacterInstances["skeleton"].ResourceCurrent, ss.CharacterInstances["ward_mage"].ResourceCurrent)
			}
		})
	}
}

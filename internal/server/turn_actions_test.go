package server

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	defs "planar/internal/definition"
	"planar/internal/maptools"
)

func TestTurnPrompt(t *testing.T) {
	f := newDiceCommandFixture(t)
	s, ss, sc := f.server, f.session, f.sceneA
	s.mu.Lock()
	defer s.mu.Unlock()
	r1Install(t, f, loadWorkingDND(t, f), "radan", "iska")
	r1Resource(f, "radan", "hp", 0)
	dndStartCombat(t, f)
	f.rng.values = []int{9, 8}
	owner := dndPeer(ss, sc, "alice", "token-a")
	gm := dndPeer(ss, sc, "gm", "token-a")
	other := dndPeer(ss, sc, "bob", "victim")
	views := turnActionViews(ss, sc, owner)
	if len(views) != 1 || !views[0].CanContinue || !views[0].BlocksTurn || len(turnActionViews(ss, sc, other)) != 0 || f.rng.next != 0 {
		t.Fatalf("unpaid addressed prompt: %+v", views)
	}
	first := views[0].ID
	initiative := func(seq uint64, operation, token string) Command {
		cmd := Command{Type: "initiativeUpdate", SceneID: sc.ID, Client: "initiative", Seq: seq, BattleContext: ss.combatContext(),
			InitiativeCommand: &maptools.InitiativeCommand{Operation: operation, TokenID: token}}
		if operation == "next" {
			cmd.InitiativeCommand.Round, cmd.InitiativeCommand.TurnID = sc.Initiative.Round, sc.Initiative.TurnID
		}
		s.command(ss, gm, cmd)
		return cmd
	}
	initiative(2, "next", "token-a")
	if ss.Receipts["gm:initiative"].Error != errRequiredTurnAction.Error() || f.rng.next != 0 {
		t.Fatal("skipped required roll", ss.Receipts["gm:initiative"].Error)
	}
	alias := sc.Tokens["token-a"]
	alias.ID = "alias"
	sc.Tokens[alias.ID] = alias
	sc.rebuildRuntime()
	initiative(3, "add", alias.ID)
	initiative(4, "set", "victim")
	if next := turnActionViews(ss, sc, owner); len(next) != 1 || next[0].ID != first {
		t.Fatal("edit changed the prompt", next)
	}
	cmd := dndActionCommand(ss, sc, "turn-prompt", 1, nil)
	cmd.ActionStep = &actionStepRequest{ExecutionID: first, StepID: views[0].StepID, Version: views[0].Version}
	s.command(ss, other, cmd)
	if f.rng.next != 0 || ss.Receipts["bob:turn-prompt"].Error == "" {
		t.Fatal("another player rolled or command failed before validation", f.rng.next, ss.Receipts, other.out)
	}
	s.command(ss, owner, cmd)
	s.command(ss, owner, cmd)
	if f.rng.next != 1 || len(sc.Initiative.TurnActions) != 0 || ss.Receipts["alice:turn-prompt"].Error != "" ||
		ss.CharacterInstances["radan"].Materialized.Stats["good"].Integer() != 1 {
		t.Fatal("check was not resolved precisely once", f.rng.next, ss.Receipts["alice:turn-prompt"].Error)
	}
	initiative(5, "next", "token-a")
	advance := initiative(6, "next", "victim")
	s.command(ss, gm, advance)
	if sc.Initiative.Active != "alias" || len(sc.Initiative.TurnActions) != 0 {
		t.Fatal("second token reopened the personal turn check", sc.Initiative)
	}
	initiative(7, "next", "alias")
	if next := turnActionViews(ss, sc, owner); len(next) != 1 || next[0].ID == first {
		t.Fatal("next round did not open a new check", next)
	}
	for seq, hp := range []int64{1, 0} {
		command := Command{Type: "characterResourceCurrentSet", Seq: uint64(seq + 1), Client: "correct", SceneID: sc.ID, BattleContext: ss.combatContext(),
			CharacterID: "radan", StatID: "hp", StatValue: statValuePointer(defs.IntegerStatValue(hp))}
		s.command(ss, gm, command)
		if receipt := ss.Receipts["gm:correct"]; receipt.Seq != command.Seq || receipt.Error != "" {
			t.Fatal(receipt)
		}
	}
	if len(turnActionViews(ss, sc, owner)) != 0 || len(sc.Initiative.TurnActions) != 0 {
		t.Fatal("healing did not invalidate the check")
	}
	initiative(8, "next", "token-a")
	if ss.Receipts["gm:initiative"].Error != "" {
		t.Fatal("obsolete check still blocks the turn", ss.Receipts["gm:initiative"].Error)
	}
	if err := s.saveLocked(); err != nil {
		t.Fatal(err)
	}
	loaded := testServer(t, f.root)
	loaded.mu.Lock()
	defer loaded.mu.Unlock()
	live := loaded.sessions[ss.ID]
	restored := live.Scenes[sc.ID]
	fresh := dndPeer(live, restored, "alice", "token-a")
	if next := turnActionViews(live, restored, fresh); len(next) != 0 {
		t.Fatal("restore recovered an obsolete prompt", next)
	}

}

func TestTurnPromptRestart(t *testing.T) {
	f := newDiceCommandFixture(t)
	first := func() string {
		f.server.mu.Lock()
		defer f.server.mu.Unlock()
		r1Install(t, f, loadWorkingDND(t, f), "radan", "iska")
		r1Resource(f, "radan", "hp", 0)
		dndStartCombat(t, f)
		return f.sceneA.Initiative.TurnID
	}()
	if err := f.server.stop(); err != nil {
		t.Fatal(err)
	}
	s := testServer(t, f.root)
	s.mu.Lock()
	defer s.mu.Unlock()
	ss := s.sessions[f.session.ID]
	scene := ss.Scenes[f.sceneA.ID]
	views := turnActionViews(ss, scene, dndPeer(ss, scene, "alice", "token-a"))
	if len(views) != 1 || scene.Initiative.TurnID != first || !views[0].BlocksTurn || !views[0].CanContinue {
		t.Fatal("restart lost or changed the required check", views)
	}
}

func TestTurnPromptLimit(t *testing.T) {
	source := checkExample(t)
	const reminders = 16
	var grants []string
	var actions strings.Builder
	for i := 0; i < reminders; i++ {
		grants = append(grants, fmt.Sprintf("note%d", i))
		fmt.Fprintf(&actions, "\n[action.note%d]\nname=\"Уточнить\"\nturn_prompt=\"reminder\"\nmessage=\"Решено\"\n", i)
	}
	grants = append(grants, "required")
	actions.WriteString("\n[action.required]\nname=\"Проверка\"\nturn_prompt=\"check\"\nroll=\"1d6\"\n")
	f := checkFixture(t, grantDND(t, source, "character", "hero", grants...)+actions.String(), true)
	s, ss, sc := f.server, f.session, f.sceneA
	s.mu.Lock()
	defer s.mu.Unlock()
	sc.Initiative.Entries = []maptools.InitiativeEntry{{TokenID: "token-a"}, {TokenID: "guard"}}
	s.command(ss, dndPeer(ss, sc, "gm", "token-a"), Command{Type: "initiativeUpdate", SceneID: sc.ID, Client: "init", Seq: 1,
		InitiativeCommand: &maptools.InitiativeCommand{Operation: "start"}})
	views := turnActionViews(ss, sc, dndPeer(ss, sc, "gm", "token-a"))
	if ss.Receipts["gm:init"].Error != "" || ss.CombatSceneID != sc.ID || sc.Initiative.TurnID == "" || f.rng.next != 0 ||
		len(views) != reminders+1 || !(&effectClockBatch{ss: ss}).requiredTurnAction(sc) {
		t.Fatal("turn started with a truncated list of checks", ss.Receipts["gm:init"].Error, sc.Initiative.TurnActions)
	}
}

func TestTurnPromptBrowser(t *testing.T) {
	chrome := os.Getenv("ATLAS_CHROME")
	if chrome == "" {
		t.Skip("set ATLAS_CHROME for real browser checks")
	}
	f := newDiceCommandFixture(t)
	f.server.mu.Lock()
	r1Install(t, f, loadWorkingDND(t, f), "radan", "iska")
	c := f.session.CharacterInstances["radan"]
	c.Name = "Радан у северных ворот сторожевой башни"
	f.session.CharacterInstances[c.ID] = c
	r1Resource(f, "radan", "hp", 0)
	dndStartCombat(t, f)
	f.session.CombatSettings.ActionRollMode = "manual"
	f.rng.values = []int{19}
	f.server.mu.Unlock()

	const setup = `
 const q=s=>document.querySelector(s);
 const wait=async(fn,label)=>{
  for(let i=0;i<150;i++){const value=fn();if(value)return value;await new Promise(r=>setTimeout(r,40));}
  throw Error(label+' '+document.body.innerText.slice(-700));
 };
 const click=async selector=>(await wait(()=>q(selector),selector)).click();
 await click('#resumeList button');await click('.scene-card .primary');
 await wait(()=>!q('#workspace').hidden&&q('.combat-hud-mode')?.textContent.includes('Бой'),'map');
 `
	run := func(page *profileCDP, js string) {
		t.Helper()
		if got := page.eval("(async()=>{" + js + ";return true})()"); string(got) != "true" || len(page.Errors) > 0 {
			t.Fatalf("browser: %s %v", got, page.Errors)
		}
	}
	player, _, closePlayer := openRulesetBrowser(t, chrome, f.host.URL, f.alice)
	defer closePlayer()
	gm, _, closeGM := openRulesetBrowser(t, chrome, f.host.URL, f.gm)
	defer closeGM()
	run(gm, setup+`
 await wait(()=>q('.combat-hud-end')?.disabled&&q('.combat-hud-end')?.textContent.includes('проверка'),'GM end guard');
 await wait(()=>q('.rollbox .primary')?.textContent.includes('Бросить'),'GM can assist');
 `)
	capture := func(page *profileCDP, file string) {
		t.Helper()
		dir := os.Getenv("ATLAS_TURN_SCREENSHOTS")
		if dir == "" {
			return
		}
		var shot struct{ Data string }
		if err := json.Unmarshal(page.call("Page.captureScreenshot", map[string]any{"format": "png"}), &shot); err != nil {
			t.Fatal(err)
		}
		if err := writeScreenshot(filepath.Join(dir, file+".png"), shot.Data); err != nil {
			t.Fatal(err)
		}
	}
	run(player, setup+`
 await wait(()=>q('.rollbox .primary')?.textContent.includes('Бросить'),'owner roll');
 const card=q('.rollbox');
 if(!card.textContent.includes('Спасбросок от смерти')||!card.textContent.includes('Цена')||!q('#characterPanel').hidden)throw Error(card.textContent);
 `)
	capture(player, "player")
	navigateBrowser(t, player.call, f.host.URL, false, func() []string { return player.Errors })
	run(player, setup+`
 await wait(()=>document.querySelectorAll('.rollbox .primary').length===1,'one prompt after reconnect');
 `)
	player.call("Emulation.setDeviceMetricsOverride", map[string]any{"width": 425, "height": 780, "deviceScaleFactor": 1, "mobile": false})
	const assertions = `
 const q=s=>document.querySelector(s), card=q('.rollbox');
 const rect=card.getBoundingClientRect();
 const click=s=>q(s).click();
 if(rect.left<0||rect.right>innerWidth)throw Error('card clips horizontally');
 `
	run(player, assertions+`
 click('.combat-hud-toggle');
 click('.rollbox header button');
 if(q('.rollbox .primary'))throw Error('fold left response visible');
 click('.rollbox header button');
 `)
	capture(player, "player-narrow")
	run(player, assertions+`
 click('.rollbox .primary');
 for(let i=0;i<100&&q('.rollbox .primary')?.textContent.includes('Бросить');i++)await new Promise(r=>setTimeout(r,40));
 if(q('.rollbox .primary')?.textContent.includes('Бросить'))throw Error('prompt still shown');
 `)
	if reference := os.Getenv("ATLAS_TURN_REFERENCE"); reference != "" {
		gm.call("Page.navigate", map[string]any{"url": reference})
		run(gm, `
  for(let i=0;i<100&&!document.querySelector('#example option[value=charm]');i++)await new Promise(r=>setTimeout(r,40));
  const select=document.querySelector('#example');select.value='charm';select.dispatchEvent(new Event('change'));
  document.querySelector('.rollbox button[data-cmd=roll]').click();
  const role=document.querySelector('#role');role.value='1';role.dispatchEvent(new Event('change'));
  if(document.querySelector('#brief').hidden)document.querySelector('#characterClose').click();
    if(!document.querySelector('#brief .rollbox')?.textContent.includes('Обязательная проверка'))throw Error('reference scenario not open');
  `)
		capture(gm, "reference")
	}
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	if f.rng.next != 1 || f.session.CharacterInstances["radan"].ResourceCurrent["hp"].Integer() != 1 {
		t.Fatal("browser did not execute the expected roll", f.rng.next)
	}
}

func TestTurnBoundaryRefill(t *testing.T) {
	for _, phase := range []string{"each_turn_start", "other_turn_start", "round_start"} {
		t.Run(phase, func(t *testing.T) {
			f := newDiceCommandFixture(t)
			s, ss, sc := f.server, f.session, f.sceneA
			s.mu.Lock()
			defer s.mu.Unlock()
			r1Install(t, f, loadWorkingDND(t, f), "radan", "marilith")
			target := sc.Tokens["victim"]
			target.X = sc.Tokens["token-a"].X + 4
			sc.Tokens[target.ID] = target
			sc.rebuildRuntime()
			ss.CombatSettings.Refills = map[string]string{"reactive_charge": phase}
			ss.rebuildBoundaryRefills()
			dndStartCombat(t, f)
			f.rng.values = []int{0, 0}
			req := &ActionExecutionRequest{CharacterID: "marilith", ActorTokenID: "victim", ActionID: "opportunity_blade", ModeID: "use", SourceID: "blade_one", TargetTokenID: "token-a", Target: &ActionInstanceRef{CharacterID: "radan"}}
			turn := sc.Initiative.TurnID
			p := dndPeer(ss, sc, "bob", "victim")
			s.command(ss, p, dndActionCommand(ss, sc, "reactive", 1, req))
			if receipt := ss.Receipts["bob:reactive"]; receipt.Error != "" || f.rng.next != 1 || sc.Initiative.TurnID != turn || len(ss.PendingActions) != 0 {
				t.Fatal("paid off-turn action", receipt.Error, f.rng.next, len(ss.PendingActions))
			}
			s.command(ss, p, dndActionCommand(ss, sc, "reactive", 2, req))
			if receipt := ss.Receipts["bob:reactive"]; receipt.Error == "" || f.rng.next != 1 {
				t.Fatal("a second answer spent the same resource", receipt.Error, f.rng.next)
			}
			check := func(want bool) {
				t.Helper()
				_, held := ss.CharacterInstances["marilith"].ResourceCurrent["reactive_charge"]
				if held == want {
					t.Fatalf("expected refilled=%t, override=%t", want, held)
				}
			}
			check(false)
			gm := dndPeer(ss, sc, "gm", "token-a")
			s.command(ss, gm, Command{Type: "initiativeUpdate", SceneID: sc.ID, Client: "initiative", Seq: 2, BattleContext: ss.combatContext(), InitiativeCommand: &maptools.InitiativeCommand{Operation: "set", TokenID: "victim", Score: 9}})
			check(false)
			for i := uint64(3); i <= 4; i++ {
				s.command(ss, gm, Command{Type: "initiativeUpdate", SceneID: sc.ID, Client: "initiative", Seq: i, BattleContext: ss.combatContext(), InitiativeCommand: &maptools.InitiativeCommand{Operation: "next", TokenID: sc.Initiative.Active, Round: sc.Initiative.Round, TurnID: sc.Initiative.TurnID}})
				if receipt := ss.Receipts["gm:initiative"]; receipt.Error != "" {
					t.Fatal(receipt.Error)
				}
				check(i == 4 || strings.HasPrefix(phase, "each"))
			}
		})
	}
}

func turnReminderExample(t *testing.T) string {
	source := strings.Replace(checkExample(t), `actions = [`, `actions = ["action.consult", `, 1)
	return source + `

[action.consult]
name = "Уточнить исход"
description = "ГМ уточняет результат разговора за столом."
turn_prompt = "reminder"
message = "Исход разговора согласован за столом."
`
}

func TestTurnPromptOutsideAndReminder(t *testing.T) {
	source := turnReminderExample(t)
	f := checkFixture(t, source, true, 9)
	s, ss, sc := f.server, f.session, f.sceneA
	s.mu.Lock()
	defer s.mu.Unlock()
	talk := checkCommand(t, f, "alice", checkRequest("voice"), nil)
	if checkViewFor(f, talk, "alice").CanContinue || len(turnActionViews(ss, sc, dndPeer(ss, sc, "alice", "token-a"))) != 0 {
		t.Fatal("outside check lost its addressee or opened a turn card")
	}
	talk = checkCommand(t, f, "bob", nil, checkReply(t, checkViewFor(f, talk, "bob"), "target", ""))
	if talk.Status != "completed" || f.rng.next != 1 || sc.Initiative.TurnID != "" || ss.CombatSceneID != "" {
		t.Fatal("outside check opened combat or drew an extra die")
	}
	gm := dndPeer(ss, sc, "gm", "token-a")
	req := &ActionExecutionRequest{CharacterID: "hero", ActorTokenID: "token-a", ActionID: "consult"}
	s.command(ss, gm, dndActionCommand(ss, sc, "consult", 1, req))
	if receipt := ss.Receipts["gm:consult"]; receipt.Error != "" || receipt.Action == nil || len(receipt.Action.Messages) != 1 || f.rng.next != 1 || sc.Initiative.TurnID != "" {
		t.Fatal("manual resolution outside combat", receipt.Error, receipt.Action)
	}
	sc.Initiative.Entries = []maptools.InitiativeEntry{{TokenID: "token-a"}, {TokenID: "guard"}}
	s.command(ss, gm, Command{Type: "initiativeUpdate", SceneID: sc.ID, Client: "init", Seq: 1, InitiativeCommand: &maptools.InitiativeCommand{Operation: "start"}})
	views := turnActionViews(ss, sc, gm)
	if len(views) != 1 || views[0].BlocksTurn || !views[0].CanContinue {
		t.Fatal("reminder blocks the table or cannot be marked", views)
	}
	p := dndPeer(ss, sc, "alice", "token-a")
	if own := turnActionViews(ss, sc, p); len(own) != 1 || own[0].CanContinue {
		t.Fatal("reminder granted GM rights", own)
	}
	command := dndActionCommand(ss, sc, "consult", 2, nil)
	command.ActionStep = &actionStepRequest{ExecutionID: views[0].ID, StepID: views[0].StepID, Version: views[0].Version}
	s.command(ss, gm, command)
	if len(sc.Initiative.TurnActions) != 0 || f.rng.next != 1 || ss.Receipts["gm:consult"].Error != "" {
		t.Fatal("marking the reminder changed the roll or did not close the card")
	}
	if err := validateCombatSettings(ss, maptools.CombatSettings{Costs: map[string]map[string]float64{"consult": {"effort": 1}}}); err == nil {
		t.Error("a reminder can silently charge an action")
	}
	if _, ok := combatSettingsView(ss)["actions"].(map[string]any)["consult"]; ok {
		t.Error("reminder offered in GM cost settings")
	}
	if _, err := ParseRulesetTOML([]byte(source + `
[action.bypass]
name = "Заявка"
steps = [
  {id="ask", kind="call", name="Решить", source="none", target="none", commit="each", candidates=[{id="mark",action="action.consult"}], next="done"},
  {id="done", kind="finish"}
]`)); err == nil || !strings.Contains(err.Error(), "turn_prompt") {
		t.Errorf("a child call bypasses the turn prompt: %v", err)
	}
}

func TestTurnReminderBrowser(t *testing.T) {
	chrome := os.Getenv("ATLAS_CHROME")
	if chrome == "" {
		t.Skip("set ATLAS_CHROME for real browser checks")
	}
	f := checkFixture(t, turnReminderExample(t), true)
	s, ss, sc := f.server, f.session, f.sceneA
	s.mu.Lock()
	sc.Initiative.Entries = []maptools.InitiativeEntry{{TokenID: "token-a"}, {TokenID: "guard"}}
	s.command(ss, dndPeer(ss, sc, "gm", "token-a"), Command{Type: "initiativeUpdate", SceneID: sc.ID, Client: "init", Seq: 1, InitiativeCommand: &maptools.InitiativeCommand{Operation: "start"}})
	turn := sc.Initiative.TurnID
	s.mu.Unlock()
	const setup = `async()=>{
 const q=s=>document.querySelector(s), wait=async fn=>{
   for(let i=0;i<150;i++){const value=fn();if(value)return value;await new Promise(r=>setTimeout(r,40));}
   throw Error(document.body.innerText.slice(-500));
 };
 (await wait(()=>q('#resumeList button'))).click();
 (await wait(()=>q('.scene-card .primary'))).click();
 const box=await wait(()=>q('.rollbox'));
 if(!q('#characterPanel').hidden||!box.innerText.includes('Напоминание')||!box.innerText.includes('разговора')||q('.combat-hud-end').disabled)throw Error(box.innerText);
 `
	runRulesetBrowser(t, chrome, f.host.URL, f.alice, setup+`
 if(!box.innerText.includes('Решение отмечает ГМ')||box.querySelector('.primary'))throw Error(box.innerText);
 return true;}`)
	runRulesetBrowser(t, chrome, f.host.URL, f.gm, setup+`
 const button=box.querySelector('.primary');
 if(button?.innerText!=='Решено за столом')throw Error(box.innerText);
 button.click();await wait(()=>!q('.rollbox')?.innerText.includes('Напоминание'));
 return true;}`)
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(sc.Initiative.TurnActions) != 0 || sc.Initiative.TurnID != turn || f.rng.next != 0 || len(ss.ActionHistory) != 1 {
		t.Fatal("unexpected reminder result")
	}
}

func TestTurnPromptNestedHealUndo(t *testing.T) {
	source := strings.Replace(checkExample(t), `actions = [`, `actions = ["action.save", "action.heal", `, 1)
	f := checkFixture(t, source+`
[action.save]
name = "Проверка раны"
turn_prompt = "check"
roll = "1d6"
modes.use = {name="Бросить",cost={},requirements=[{when="stat.hp.current < 22",message="Здоров"}]}

[action.heal]
name = "Лечение"
steps = [
  {id="heal",kind="call",name="Лечение",source="none",target="none",commit="each",candidates=[{id="use",action="action.recover"}],next="done"},
  {id="done", kind="finish"}
]
[action.recover]
name = "Восстановление"
call_only = true
apply = {path="actor.stat.hp.current",formula="22"}
`, false)
	s, ss, sc := f.server, f.session, f.sceneA
	s.mu.Lock()
	defer s.mu.Unlock()
	r1Resource(f, "hero", "hp", 10)
	sc.Initiative.Entries = []maptools.InitiativeEntry{{TokenID: "token-a"}}
	gm := dndPeer(ss, sc, "gm", "token-a")
	s.command(ss, gm, Command{Type: "initiativeUpdate", SceneID: sc.ID, Client: "init", Seq: 1, InitiativeCommand: &maptools.InitiativeCommand{Operation: "start"}})
	offers := turnActionViews(ss, sc, gm)
	if len(offers) != 1 {
		t.Fatal("missing initial check", ss.Receipts)
	}
	req := &ActionExecutionRequest{CharacterID: "hero", ActorTokenID: "token-a", ActionID: "heal"}
	s.command(ss, gm, dndActionCommand(ss, sc, "heal", 1, req))
	if len(sc.Initiative.TurnActions) != 0 || ss.CharacterInstances["hero"].ResourceCurrent["hp"].Integer() != 22 {
		t.Fatal("healing did not clear the prompt", ss.Receipts)
	}
	s.command(ss, gm, combatTestRequest(t, ss, false, "history", 1))
	if got := turnActionViews(ss, sc, gm); len(got) != 1 || got[0].ID != offers[0].ID || ss.CharacterInstances["hero"].ResourceCurrent["hp"].Integer() != 10 {
		t.Fatal("Undo lost the required check", ss.Receipts["gm:history"].Error)
	}
	s.command(ss, gm, combatTestRequest(t, ss, true, "history", 2))
	if len(sc.Initiative.TurnActions) != 0 || f.rng.next != 0 {
		t.Fatal("Redo did not clear the check")
	}
}

func TestTurnParryCompetes(t *testing.T) {
	f := newDiceCommandFixture(t)
	s, ss, sc := f.server, f.session, f.sceneA
	s.mu.Lock()
	defer s.mu.Unlock()
	r1Install(t, f, loadWorkingDND(t, f), "radan", "marilith")
	tkn := sc.Tokens["victim"]
	tkn.X, tkn.OwnerIDs = sc.Tokens["token-a"].X+4, []string{"bob"}
	sc.Tokens[tkn.ID] = tkn
	sc.rebuildRuntime()
	ss.rebuildBoundaryRefills()
	dndStartCombat(t, f)
	f.rng.values = []int{13}
	turn := sc.Initiative.TurnID
	req := workingWeaponRequest(weaponCase{actor: "radan", action: "longsword", item: "longsword", target: "marilith"})
	p := checkCommand(t, f, "alice", req, nil)
	view := checkViewFor(f, p, "bob")
	if view == nil || len(view.Help) != 1 || view.Help[0].Bonus != -5 {
		t.Fatalf("parry missing from melee response: %+v", view)
	}
	p = checkCommand(t, f, "bob", nil, helpReply(t, view, "accept"))
	if p.Status != "completed" || f.rng.next != 1 || ss.CharacterInstances["marilith"].ResourceCurrent["reactive_charge"].Integer() != 0 ||
		ss.CharacterInstances["radan"].ResourceCurrent["act"].Integer() != 0 || sc.Initiative.TurnID != turn {
		t.Fatal("parry did not resolve attack with one payment", p.Status, f.rng.next)
	}
	other := &ActionExecutionRequest{CharacterID: "marilith", ActorTokenID: "victim", ActionID: "opportunity_blade", ModeID: "use", SourceID: "blade_one", TargetTokenID: "token-a", Target: &ActionInstanceRef{CharacterID: "radan"}}
	if _, err := r1Prepare(f, "bob", other, nil); err == nil || f.rng.next != 1 {
		t.Fatal("the second response did not respect the shared resource", err)
	}
}

func TestTurnManualReaction(t *testing.T) {
	f := newDiceCommandFixture(t)
	s, ss, sc := f.server, f.session, f.sceneA
	s.mu.Lock()
	defer s.mu.Unlock()
	r1Install(t, f, loadWorkingDND(t, f), "radan", "marilith")
	ss.rebuildBoundaryRefills()
	dndStartCombat(t, f)
	gm := dndPeer(ss, sc, "gm", "token-a")
	checkHUD := func(want string) {
		t.Helper()
		hud := combatHUD(ss, sc, gm.member, gm)
		count := 0
		for _, r := range hud.Resources {
			if r.ID == "reaction" || r.ID == "reactive_charge" {
				count++
				if r.ID != want || r.Resource.Current.Integer() != 1 {
					t.Errorf("expected one available %s, got %+v", want, r)
				}
			}
		}
		if count != 1 {
			t.Errorf("expected one reaction on HUD, got %d", count)
		}
	}
	checkHUD("reaction")
	for _, tc := range []struct{ actor, token, owner, resource string }{
		{"marilith", "victim", "bob", "reactive_charge"},
		{"radan", "token-a", "alice", "reaction"},
	} {
		req := &ActionExecutionRequest{CharacterID: tc.actor, ActorTokenID: tc.token, ActionID: "common.react", ModeID: "use"}
		p := dndPeer(ss, sc, tc.owner, tc.token)
		s.command(ss, p, dndActionCommand(ss, sc, "manual", 1, req))
		value, spent := ss.CharacterInstances[tc.actor].ResourceCurrent[tc.resource]
		if receipt := ss.Receipts[tc.owner+":manual"]; receipt.Error != "" || !spent || value.Integer() != 0 || f.rng.next != 0 {
			t.Errorf("%s manual payment: %v, %v", tc.actor, value, receipt.Error)
		}
	}
	s.command(ss, gm, Command{Type: "initiativeUpdate", SceneID: sc.ID, Client: "initiative", Seq: 2, BattleContext: ss.combatContext(),
		InitiativeCommand: &maptools.InitiativeCommand{Operation: "next", TokenID: "token-a", Round: sc.Initiative.Round, TurnID: sc.Initiative.TurnID}})
	checkHUD("reactive_charge")
}

func TestTurnMarilithBrowser(t *testing.T) {
	chrome := os.Getenv("ATLAS_CHROME")
	if chrome == "" {
		t.Skip("set ATLAS_CHROME for real browser checks")
	}
	f := newDiceCommandFixture(t)
	s, ss, sc := f.server, f.session, f.sceneA
	s.mu.Lock()
	r1Install(t, f, loadWorkingDND(t, f), "radan", "marilith")
	for id, cid := range map[string]string{"token-a": "radan", "victim": "marilith"} {
		token := sc.Tokens[id]
		token.Name = ss.CharacterInstances[cid].Name
		token.Size = 55
		if id == "victim" {
			token.X = 150
		}
		sc.Tokens[id] = token
	}
	sc.rebuildRuntime()
	ss.rebuildBoundaryRefills()
	dndStartCombat(t, f)
	sc.MapTools.Calibration.MetersPerUnit = .01
	f.rng.values = []int{0}
	turn := sc.Initiative.TurnID
	s.mu.Unlock()
	runRulesetBrowser(t, chrome, f.host.URL, f.bob, `async()=>{
 const q=s=>document.querySelector(s),wait=async(fn,label)=>{
  for(let i=0;i<150;i++){const value=fn();if(value)return value;await new Promise(r=>setTimeout(r,40));}
  throw Error(label+' '+document.body.innerText.slice(-650));
 };
 const click=async selector=>(await wait(()=>q(selector),selector)).click();
 await click('#resumeList button');await click('.scene-card .primary');
 const row=await wait(()=>[...document.querySelectorAll('.token-row')].find(row=>row.textContent.includes('Марилит')),'Марилит');
 row.querySelector('.token-row-main').click();
 await click('#characterLayoutTabs [data-tab-id="actions"]');
 const attack=await wait(()=>{
  const button=q('[data-action-id="opportunity_blade"] .character-source-roll-content');
  if(button)return button;
  const tabs=[...document.querySelectorAll('.character-action-section-tabs [role="tab"]')];
  for(const tab of tabs)if(tab.textContent.includes('Оружие')||tab.textContent.includes('Атаки'))tab.click();
 },'атака по возможности');
 if(attack.disabled||attack.getAttribute('aria-disabled')==='true')throw Error('off-turn action disabled');
 attack.click();
 await wait(()=>q('.character-action-target-prompt:not([hidden])'),'target prompt');
 // Let the character dock resize the canvas before centering on Marilith.
 await new Promise(resolve=>requestAnimationFrame(()=>requestAnimationFrame(resolve)));
 await click('#characterCenter:not([hidden])');
 const board=q('#board'),rect=board.getBoundingClientRect();
 const scale=parseFloat(q('#zoom').textContent)/100;
 const x=rect.left+rect.width/2-100*scale;
 const y=rect.top+rect.height/2;
 board.dispatchEvent(new PointerEvent('pointerdown',{bubbles:true,cancelable:true,button:0,pointerId:71,clientX:x,clientY:y}));
 await wait(()=>q('.character-action-target-prompt').hidden,JSON.stringify({scale,x,y,hint:q('.character-action-target-prompt').textContent}));
 await click('#characterClose');await click('#diceJournalToggle');
 await wait(()=>q('#diceJournal')?.textContent.includes('Промах'),'result in journal');
 return true;
 }`)
	s.mu.Lock()
	defer s.mu.Unlock()
	if f.rng.next != 1 || sc.Initiative.TurnID != turn || ss.CharacterInstances["marilith"].ResourceCurrent["reactive_charge"].Integer() != 0 {
		t.Fatal("wrong paid result from browser", f.rng.next)
	}
}

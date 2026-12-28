package server

import (
	"encoding/json"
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

func TestTurnPromptOutsideAndReminder(t *testing.T) {
	source := strings.Replace(checkExample(t), `actions = [`, `actions = ["action.consult", `, 1)
	source += `

[action.consult]
name = "Уточнить исход"
description = "ГМ уточняет результат разговора за столом."
turn_prompt = "reminder"
message = "Исход разговора согласован за столом."
`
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
 await click('.combat-hud-find');
 await new Promise(requestAnimationFrame);
 const board=q('#board'),rect=board.getBoundingClientRect();
 const x=rect.left+rect.width/2;
 const y=rect.top+rect.height/2;
 board.dispatchEvent(new PointerEvent('pointerdown',{bubbles:true,cancelable:true,button:0,pointerId:71,clientX:x,clientY:y}));
 await wait(()=>q('.character-action-target-prompt').hidden,JSON.stringify({x,y,hint:q('.character-action-target-prompt').textContent}));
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

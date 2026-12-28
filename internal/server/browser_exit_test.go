package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"planar/internal/maptools"
)

func TestBrowserMovementExit(t *testing.T) {
	chrome := os.Getenv("ATLAS_CHROME")
	if chrome == "" {
		t.Skip("set ATLAS_CHROME for real browser checks")
	}
	f := newDiceCommandFixture(t)
	f.server.mu.Lock()
	reg := r1Install(t, f, loadWorkingDND(t, f), "radan", "goblin")
	ss, sc := f.session, f.sceneA
	a, g := sc.Tokens["token-a"], sc.Tokens["victim"]
	a.Name, a.X, a.Y, a.Size = "Радан", 300, 300, 48
	guard := ss.CharacterInstances["goblin"]
	guard.Name = "Гоблин-воитель из дальнего караула у северных ворот"
	ss.CharacterInstances[guard.ID] = guard
	g.Name, g.X, g.Y, g.Size, g.OwnerIDs = "Гоблин-воитель", 230, 300, 48, nil
	sc.Tokens[a.ID], sc.Tokens[g.ID] = a, g
	sc.rebuildRuntime()
	dndStartCombat(t, f)
	sc.MapTools.Calibration.MetersPerUnit = .0127
	sc.MapTools.Calibration.CellSize = 120
	ss.CombatSettings.ActionRollMode = "manual"
	f.rng.values = []int{0}
	f.server.mu.Unlock()
	player, _, closePlayer := openRulesetBrowser(t, chrome, f.host.URL, f.alice)
	defer closePlayer()
	gm, _, closeGM := openRulesetBrowser(t, chrome, f.host.URL, f.gm)
	defer closeGM()
	capture := func(page *profileCDP, file string) {
		t.Helper()
		dir := os.Getenv("ATLAS_EXIT_SCREENSHOTS")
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
	run := func(page *profileCDP, js string) {
		t.Helper()
		if got := page.eval(`(async()=>{
   const q=s=>document.querySelector(s),box=()=>q('.rollbox'),primary=()=>q('.rollbox .primary');
   const wait=async(fn,label)=>{
    for(let i=0;i<130;i++){const value=fn();if(value)return value;await new Promise(r=>setTimeout(r,40));}
    throw Error(label+' '+document.body.innerText.slice(0,200));
   };
   const click=async selector=>(await wait(()=>q(selector),selector)).click();
   ` + js + `;return true})().catch(err=>err.message)`); string(got) != "true" || len(page.Errors) > 0 {
			capture(page, "failure")
			t.Fatalf("browser: %s %v", got, page.Errors)
		}
	}
	const setup = `
 await click('#resumeList button');await click('.scene-card .primary');
 await wait(()=>!q('#workspace').hidden&&q('.combat-hud-mode')?.textContent.includes('Бой'),'map');
 `
	run(gm, setup)
	run(player, setup+`

 await new Promise(r=>setTimeout(r,300));
 await click('.combat-hud-find');
 await new Promise(r=>setTimeout(r,300));
 `)
	var point struct{ X, Y float64 }
	if err := json.Unmarshal(player.eval(`(()=>{const rect=document.querySelector('#board').getBoundingClientRect();
 return {X:rect.left+document.querySelector('#workspace').getBoundingClientRect().width/2,Y:rect.top+rect.height/2}})()`), &point); err != nil {
		t.Fatal(err)
	}
	mouse := func(kind string, offset float64, buttons int) {
		player.call("Input.dispatchMouseEvent", map[string]any{"type": kind, "x": point.X + offset, "y": point.Y, "button": "left", "buttons": buttons, "clickCount": 1})
	}
	mouse("mousePressed", 0, 1)
	mouse("mouseMoved", 115, 1)
	run(player, `await wait(()=>q('.combat-movement-guide:not([hidden])')?.textContent.includes('Возможен'),'risk');`)
	capture(player, "path")
	mouse("mouseReleased", 115, 0)
	run(gm, `await wait(()=>primary()&&box().innerText.includes('Пропустить'),'offer');
 if(primary().innerText!=='Ударить'||!box().innerText.includes('северных ворот')||!box().innerText.includes('Радан')||!box().innerText.includes('Гоблин')||!box().innerText.includes('реакц')||!q('#characterPanel').hidden)throw Error(box().innerText);`)
	capture(gm, "offer")
	run(player, `await wait(()=>document.body.innerText.includes('Ожидается ответ'),'waiting');
 if(primary())throw Error('wrong owner');`)
	capture(player, "waiting")
	gm.call("Emulation.setDeviceMetricsOverride", map[string]any{"width": 425, "height": 780, "deviceScaleFactor": 1, "mobile": false})
	run(gm, `
 q('.combat-hud-toggle').click();
 q('.rollbox header button').click();
 if(primary())throw Error('fold left response visible');
 q('.rollbox header button').click();
 const rect=box().getBoundingClientRect();if(rect.left<0||rect.right>innerWidth)throw Error('clipped');
 `)
	capture(gm, "narrow")
	run(gm, `primary().click();await wait(()=>primary()?.innerText.includes('Бросить'),'manual roll');`)
	capture(gm, "roll")
	run(gm, `primary().click();await wait(()=>!primary(),'closed');`)
	run(player, `await wait(()=>!document.body.innerText.includes('Ожидается ответ'),'resume');`)
	f.server.mu.Lock()
	ok := sc.Maneuver == nil && sc.Tokens[a.ID].X > 350 && f.rng.next == 1
	f.server.mu.Unlock()
	if !ok {
		t.Fatal("failed to resume after one attack")
	}
	// Reverse the roles. The player can answer with the sheet closed,
	// while the GM can skip the offer but cannot spend the player's reaction.
	run(player, `if(q('#characterPanel').checkVisibility())await click('#characterClose');
 await wait(()=>!q('#characterPanel').checkVisibility(),'closed sheet');`)
	f.server.mu.Lock()
	leader := dndPeer(ss, sc, "gm", g.ID)
	f.server.command(ss, leader, Command{Type: "initiativeUpdate", Client: "initiative", Seq: 2, SceneID: sc.ID,
		BattleContext: ss.combatContext(), InitiativeCommand: &maptools.InitiativeCommand{
			Operation: "next", TokenID: a.ID, Round: sc.Initiative.Round, TurnID: sc.Initiative.TurnID}})
	move := movementCommand(sc, g, 1, 640, g.Y)
	move.BattleContext, move.CombatMove.Turn = ss.combatContext(), combatMovementTurn(sc)
	f.server.command(ss, leader, move)
	issue := ss.Receipts["gm:movement"].Error
	f.server.mu.Unlock()
	if issue != "" {
		t.Fatal(issue)
	}
	run(player, `await wait(()=>primary()?.innerText==='Ударить','player offer');
 if(q('#characterPanel').checkVisibility()||!box().innerText.includes('Гоблин')||!box().innerText.includes('Радан'))throw Error(box().innerText);`)
	capture(player, "player-offer")
	run(gm, `await wait(()=>q('.rollbox .choices')?.innerText.includes('Пропустить'),'GM skip');
 if(box().innerText.includes('Ударить'))throw Error('GM can spend player reaction');`)
	run(player, `q('.rollbox .choices .quiet').click();await wait(()=>!primary(),'declined');`)
	f.server.mu.Lock()
	paused, end, rolls := sc.Maneuver != nil, sc.Tokens[g.ID].X, f.rng.next
	hero := cloneCharacterInstance(ss.CharacterInstances["radan"])
	f.server.mu.Unlock()
	remaining := effectiveCharacterForTest(t, hero, reg).Resources["reaction"].Current.Integer()
	if paused || end != 640 || remaining != 1 || rolls != 1 {
		t.Fatal("unexpected state after player decline", paused, end, remaining, rolls)
	}
	if mock := os.Getenv("ATLAS_EXIT_MOCK"); mock != "" {
		gm.call("Page.navigate", map[string]any{"url": mock})
		time.Sleep(300 * time.Millisecond)
		run(gm, `const example=await wait(()=>q('#example option[value=exit]')?.parentElement,'mock');
   example.value='exit';example.dispatchEvent(new Event('change'));
   q('#lab [data-ui=hide]').click();
   const button=text=>[...document.querySelectorAll('button')].find(n=>n.textContent.includes(text));
   button('Идти к отметке')?.click();button('Рен идёт')?.click();
   const role=q('#role');role.value='1';role.dispatchEvent(new Event('change'));
   await wait(()=>button('Ударить'),'reference offer');`)
		capture(gm, "ref-narrow")
		gm.call("Emulation.setDeviceMetricsOverride", map[string]any{"width": 1440, "height": 1000, "deviceScaleFactor": 1, "mobile": false})
		time.Sleep(200 * time.Millisecond)
		capture(gm, "ref")
	}
}

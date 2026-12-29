package server

import (
	"os"
	"testing"

	"planar/internal/maptools"
)

func TestBrowserItemMove(t *testing.T) {
	chrome := os.Getenv("ATLAS_CHROME")
	if chrome == "" {
		t.Skip("set ATLAS_CHROME for real browser checks")
	}
	f := newDiceCommandFixture(t)
	f.server.mu.Lock()
	r1Install(t, f, loadWorkingDND(t, f), "shield_guardian", "linn")
	linn := f.session.CharacterInstances["linn"]
	linn.Name = "Линн · странствующий бард с очень длинным именем для проверки выбора адресата"
	f.session.CharacterInstances[linn.ID] = linn
	f.session.CombatSettings.ActionRollMode = "manual"
	f.rng.values = []int{17, 1}
	for _, tok := range []Token{
		placeConditionToken(f, "token-a", "shield_guardian", "gm", 350, 200),
		placeConditionToken(f, "victim", "linn", "alice", 420, 200),
		placeConditionToken(f, "other", "kuo_toa", "gm", 490, 200),
	} {
		tok.Size = 76
		f.sceneA.Tokens[tok.ID] = tok
	}
	setupConditionMap(f)
	f.sceneA.MapTools.Calibration.MetersPerUnit = .02
	err := f.server.saveLocked()
	f.server.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	gm, _, closeGM := openRulesetBrowser(t, chrome, f.host.URL, f.gm)
	defer closeGM()
	player, _, closePlayer := openRulesetBrowser(t, chrome, f.host.URL, f.alice)
	defer closePlayer()
	run, capture := impactBrowserTools(t)
	const setup = conditionBrowserSetup + `
 window.inv={q,wait,action,pick,click,select,open:async name=>{
  await select(name);
  await click('#characterCenter');
  await click('[data-tab-id="inventory"]');
  await wait(()=>q('#characterInventoryBrowse'),'inventory');
 },press:async label=>{
  const b=await wait(()=>[...document.querySelectorAll('.inventory-move button')].find(b=>b.textContent===label&&b.offsetWidth&&!b.disabled),label);
  b.click();
 }};
 `
	run(player, setup+`await inv.open('Линн');`)
	run(gm, setup+`await inv.open('Страж-щитоносец');
 await click('[data-inventory-id="amulet"] .character-table-pick');
 await inv.press('Передать…');
 if(!q('.character-item-drawer select')?.selectedOptions[0].text.includes('проверки выбора адресата'))throw Error('wrong recipient');
 const drawer=q('.character-item-drawer');
 if(drawer.scrollWidth>drawer.clientWidth)throw Error('recipient overflow');
 `)
	capture(gm, "give")
	run(gm, `await inv.press('Отмена');await inv.press('Передать…');await inv.press('Передать');
 await inv.wait(()=>!inv.q('[data-inventory-id="amulet"]'),'sent');`)
	player.call("Emulation.setDeviceMetricsOverride", map[string]any{"width": 860, "height": 700, "deviceScaleFactor": 1, "mobile": false})
	run(player, `const {q,click,wait}=inv;
 await click('[data-inventory-id="amulet"] .character-table-pick');
 const drawer=q('.character-item-drawer'),equip=drawer.querySelector('.equipment-switch');
 if(equip.getAttribute('aria-checked')!=='false'||drawer.scrollWidth>drawer.clientWidth)throw Error('equipment or overflow');
 equip.click();
 await wait(()=>q('[data-inventory-id="amulet"][data-equipped="true"]'),'equipped');
 `)
	capture(player, "worn")
	run(player, `const {click,action,pick,wait,q}=inv;
 await click('.character-item-drawer-close');
 await click('[data-tab-id="actions"]');await action('amulet_bond','Связи');await pick(350,200);
 await wait(()=>q('.character-action-target-prompt').hidden,'target selected');
 `)
	run(player, `const result=await inv.wait(()=>inv.q('.dice-total-overlay.dice-message-only:not([hidden])'),'bond result');
 const dock=inv.q('#sceneDock'),box=result.getBoundingClientRect();
 if(box.right>dock.getBoundingClientRect().left&&Number(getComputedStyle(result).zIndex)<=Number(getComputedStyle(dock).zIndex))throw Error('bond result behind sheet');`)
	capture(player, "bond-result")
	run(gm, `await inv.click('[data-tab-id="effects"]');await inv.wait(()=>inv.q('#characterLayoutContent')?.innerText.includes('Охрана носителя амулета'),'bond');`)
	capture(gm, "bond")
	run(player, `await inv.click('[data-tab-id="inventory"]');await inv.click('[data-inventory-id="amulet"] .character-table-pick');
 await inv.press('На землю');await inv.wait(()=>!inv.q('[data-inventory-id="amulet"]'),'dropped');`)
	run(gm, `await inv.wait(()=>!inv.q('#characterLayoutContent')?.innerText.includes('Охрана носителя амулета'),'unlinked');`)
	run(player, `await inv.press('Подобрать…');await inv.wait(()=>inv.q('.inventory-move select'),'pickup');`)
	capture(player, "pickup")
	run(player, `await inv.press('Подобрать');await inv.wait(()=>inv.q('[data-inventory-id="amulet"][data-equipped="false"]'),'picked up');
 await inv.wait(()=>inv.q('.inventory-move-status')?.innerText.includes('Предмет в инвентаре'),'pickup feedback');`)
	capture(player, "received")
	run(player, `await inv.click('#characterClose');`)
	run(gm, `await inv.select('Куо-тоа');await inv.action('stick_weapon','Связи');
 await inv.wait(()=>inv.q('.character-action-target-prompt').innerText.includes('Выберите доступную цель'),'allowed targets');
 // On desktop the sheet takes part of the workspace. The actor is
 // centered on the remaining map, and Linn is 70 world units to the left.
 const board=inv.q('#board'),rect=board.getBoundingClientRect();
 const scale=JSON.parse(localStorage.getItem(Object.keys(localStorage).find(k=>k.startsWith('atlas-viewport-v1/')))).scale;
 const center=(rect.left+inv.q('#sceneDock').getBoundingClientRect().left)/2;
 board.dispatchEvent(new PointerEvent('pointerdown',{bubbles:true,cancelable:true,button:0,pointerId:100,clientX:center-70*scale,clientY:rect.top+rect.height/2}));
 await inv.wait(()=>inv.q('.character-action-target-prompt').hidden,'target selected');`)
	run(player, `const {q,click,wait}=inv;
 await wait(()=>!q('#characterClose')?.offsetWidth,'closed character sheet');
 await inv.select('Линн');
 const release=await wait(()=>{
  const b=q('[data-action-id="common.unstick"] .character-source-roll-content');
  if(b)return b;
  const tab=[...document.querySelectorAll('.character-action-section-tabs [role="tab"]')].find(t=>t.textContent.includes('Связи'));
  if(tab?.getAttribute('aria-selected')==='false')tab.click();
 },'release');
 window.releaseWeapon=()=>release.click();`)
	capture(player, "release")
	run(player, `window.releaseWeapon();
 await inv.wait(()=>!inv.q('[data-action-id="common.unstick"]'),'released');`)
	func() {
		f.server.mu.Lock()
		defer f.server.mu.Unlock()
		f.sceneA.Initiative.Entries = []maptools.InitiativeEntry{{TokenID: "victim", Score: 20}, {TokenID: "other", Score: 10}}
		itemCommand(t, f, "gm", Command{Type: "initiativeUpdate", InitiativeCommand: &maptools.InitiativeCommand{Operation: "start"}}, true)
	}()
	run(player, `await inv.wait(()=>inv.q('.combat-hud-turn')?.innerText.includes('Твой ход'),'player turn');
 await inv.click('.combat-hud-toggle');
 await inv.wait(()=>inv.q('.combat-hud.collapsed'),'collapsed combat bar');
 await inv.action('throw','Атаки');
 await inv.pick(490,200);
 await inv.wait(()=>inv.q('.character-action-target-prompt').hidden,'throw target selected');
 await inv.click('#characterClose');
 const roll=await inv.wait(()=>inv.q('.rollbox .primary:enabled'),'throw roll');
 if(!roll.offsetWidth||inv.q('#characterClose')?.offsetWidth||!inv.q('.combat-hud.collapsed'))throw Error('manual roll hidden');
 `)
	capture(player, "throw")
	run(player, `inv.q('.rollbox .primary:enabled').click();
 await inv.wait(()=>!inv.q('.rollbox .choices .primary'),'resolved throw');`)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	if len(f.sceneA.Elements) != 1 || f.rng.next != 2 {
		t.Fatal("throw not resolved", f.rng.next, len(f.sceneA.Elements))
	}
}

package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestBrowserReaction(t *testing.T) {
	chrome := os.Getenv("ATLAS_CHROME")
	if chrome == "" {
		t.Skip("set ATLAS_CHROME for real browser checks")
	}
	for _, scenario := range []string{"mira", "oracle", "gm", "early", "seer", "interrupt", "parry", "ray", "riposte", "declare", "flame"} {
		t.Run(scenario, func(t *testing.T) {
			oracle := scenario == "oracle" || scenario == "gm"
			var f diceCommandFixture
			var req *ActionExecutionRequest
			recipient := scenario == "parry" || scenario == "ray" || scenario == "riposte" || scenario == "declare" || scenario == "flame"
			if recipient {
				f = newDiceCommandFixture(t)
				f.server.mu.Lock()
				rs := loadWorkingDND(t, f)
				if scenario == "flame" {
					req = setupReplyCombat(t, f, rs, "flame", 19, 4)
				} else if scenario == "ray" || scenario == "declare" {
					req = setupReplyCombat(t, f, rs, "bolt", 0, 4)
				} else if scenario == "parry" {
					req = setupReplyCombat(t, f, rs, "bow", 10)
				} else {
					req = setupReplyCombat(t, f, rs, "bow", 0, 16)
					token := f.sceneA.Tokens["victim"]
					token.OwnerIDs = nil
					commander := f.session.CharacterInstances["commander"]
					commander.Name = "Командир караула у дальних ворот северной крепости"
					f.session.CharacterInstances[commander.ID] = commander
					f.sceneA.Tokens[token.ID] = token
					f.sceneA.rebuildRuntime()
				}
				token := f.sceneA.Tokens["token-a"]
				token.Name = ""
				f.sceneA.Tokens[token.ID] = token
				// Separate the 80-unit tokens while retaining the same distances.
				f.sceneA.MapTools.Calibration.MetersPerUnit /= 25
				for id, tkn := range f.sceneA.Tokens {
					tkn.X = token.X + (tkn.X-token.X)*25
					f.sceneA.Tokens[id] = tkn
				}
				if scenario == "ray" {
					guard := f.session.CharacterInstances["bandit"]
					guard.Name = "Страж"
					f.session.CharacterInstances[guard.ID] = guard
					other := f.sceneA.Tokens["other"]
					other.Y += 240
					f.sceneA.Tokens[other.ID] = other
					other.ID, other.CharacterInstanceID, other.X = "second", "bandit", other.X+100
					f.sceneA.Tokens[other.ID] = other
					rebuildCharacterReferences(f.session)
				}
				f.sceneA.rebuildRuntime()
			} else if oracle {
				f = newDiceCommandFixture(t)
				f.server.mu.Lock()
				r1Install(t, f, loadWorkingDND(t, f), "bandit", "radan")
				startHelpCombat(t, f, "cyclops_oracle", "victim")
				f.rng.values = []int{7, 13, 1}
				req = workingWeaponRequest(weaponCase{actor: "bandit", action: "crossbow", item: "crossbow", target: "radan"})
			} else if scenario == "seer" {
				f = checkFixture(t, r1Example(t, "Помощь в проверке"), false, 7, 12)
				f.server.mu.Lock()
				startHelpCombat(t, f, "seer", "guard")
				token := f.sceneA.Tokens["seer"]
				token.X = f.sceneA.Tokens["guard"].X + 5
				f.sceneA.Tokens[token.ID] = token
				f.sceneA.rebuildRuntime()
				req = checkRequest("voice")
			} else if scenario == "interrupt" {
				f = checkFixture(t, r1Example(t, "Помощь в проверке"), false)
				f.server.mu.Lock()
				startCounterCombat(t, f, "accept")
				req = &ActionExecutionRequest{ActionID: "spell", CharacterID: "goblin", ActorTokenID: "guard", Target: &ActionInstanceRef{CharacterID: "hero"}, TargetTokenID: "token-a"}
			} else {
				f = checkFixture(t, helpExample(t), false, 6, 2)
				f.server.mu.Lock()
				startHelpCombat(t, f, "helper", "guard")
				req = checkRequest("lucky")
			}
			attacker := "alice"
			credentials, initiator := f.bob, f.alice
			if scenario == "riposte" {
				credentials = f.gm
			}
			if scenario == "interrupt" {
				attacker = "bob"
				credentials, initiator = f.alice, f.bob
			}
			if scenario == "gm" {
				credentials = f.gm
				attacker = "gm"
				bandit := f.sceneA.Tokens["token-a"]
				bandit.OwnerIDs = nil
				f.sceneA.Tokens[bandit.ID] = bandit
				tkn := f.sceneA.Tokens["seer"]
				tkn.OwnerIDs = nil
				tkn.Name = "Циклоп-оракул из заброшенной башни на высоком северном утёсе"
				f.sceneA.Tokens[tkn.ID] = tkn
				f.sceneA.rebuildRuntime()
			}
			f.session.CombatSettings.ActionRollMode = "automatic"
			if scenario == "early" || scenario == "declare" || scenario == "flame" {
				f.session.CombatSettings.ActionRollMode = "manual"
			}
			f.server.mu.Unlock()
			helper, _, closeHelper := openRulesetBrowser(t, chrome, f.host.URL, credentials)
			defer closeHelper()
			actor, _, closeActor := openRulesetBrowser(t, chrome, f.host.URL, initiator)
			defer closeActor()
			run := func(page *profileCDP, js string) {
				t.Helper()
				script := `(async()=>{
          const q=s=>document.querySelector(s),box=()=>q('.rollbox'),primary=()=>q('.rollbox .choices .primary:not(:disabled)');
          const wait=async(fn,label)=>{
            for(let i=0;i<120;i++){const value=fn();if(value)return value;await new Promise(r=>setTimeout(r,40));}
            throw Error(label+' '+(box()||q('#characterPanel')||document.body).innerText.slice(-650));
          };
          const click=async s=>(await wait(()=>q(s),s)).click();
        ` + js + `;return true})()`
				if result := page.eval(script); string(result) != "true" || len(page.Errors) > 0 {
					t.Fatal(string(result), page.Errors)
				}
			}
			capture := func(name string) {
				if dir := os.Getenv("ATLAS_HELP_SCREENSHOTS"); dir != "" {
					var shot struct{ Data string }
					if err := json.Unmarshal(helper.call("Page.captureScreenshot", map[string]any{"format": "png"}), &shot); err != nil {
						t.Fatal(err)
					}
					if err := writeScreenshot(filepath.Join(dir, name+".png"), shot.Data); err != nil {
						t.Fatal(err)
					}
				}
			}
			for _, page := range []*profileCDP{helper, actor} {
				run(page, `await click('#resumeList button');await click('.scene-card .primary');await wait(()=>!q('#workspace').hidden,'map');
        if(q('#bestiaryToggle')?.offsetWidth){
            await click('#bestiaryToggle');
            await wait(()=>q('[data-card]'),'catalog');
        }else await wait(()=>q('.token-row'),'scene');`)
			}
			if scenario == "parry" {
				run(helper, `
        const token=await wait(()=>[...document.querySelectorAll('.token-row')].find(row=>row.textContent.includes('Командир')),'commander token');
        token.querySelector('.token-row-main').click();
        await click('#characterLayoutTabs [data-tab-id="actions"]');
        await wait(()=>{
          const row=q('[data-action-id="parry"]');
          if(row)return row.innerText.includes('До итога')&&row.querySelector('details.reaction-policy').innerText.includes('Спрашивать');
          const tab=[...document.querySelectorAll('.character-action-section-tabs [role="tab"]')].find(tab=>/Защита|Реакц/.test(tab.textContent));
          if(tab?.getAttribute('aria-selected')==='false')tab.click();
        },'parry policy');`)
				capture("commander-sheet")
				run(helper, `q('#characterClose').click();`)
			}
			if oracle {
				run(helper, `
        const token=await wait(()=>[...document.querySelectorAll('.token-row,[data-card]')].find(row=>row.textContent.includes('Циклоп')),'oracle token');
        if(token.dataset.card)token.dispatchEvent(new KeyboardEvent('keydown',{key:'Enter',bubbles:true}));else token.querySelector('.token-row-main').click();
        await click('#characterLayoutTabs [data-tab-id="actions"]');
        const policy=await wait(()=>{
          const control=q('[data-action-id="foresight"] details.reaction-policy');
          if(control)return control;
          const tab=[...document.querySelectorAll('.character-action-section-tabs [role="tab"]')].find(tab=>/Защита|Реакц/.test(tab.textContent));
          if(tab?.getAttribute('aria-selected')==='false')tab.click();
        },'policy');
        if(policy.open||!policy.innerText.includes('Спрашивать'))throw Error('default mode');
        policy.open=true;
        const change=async(mode,label)=>{
          const select=q('.reaction-policy select');
          if(select.options.length!==4)throw Error('policy count');
          select.value=mode;select.dispatchEvent(new Event('change'));
          await wait(()=>q('.reaction-policy summary')?.textContent.includes(label),label);
        };
        await change('manual','Вручную');
        await change('auto','Автоматически');
        await change('','Спрашивать');
        q('.reaction-policy').open=true;`)
				capture(scenario + "-sheet")
				run(helper, `q('#characterClose').click();`)
			}
			if scenario == "parry" {
				run(actor, `
					const iska=await wait(()=>[...document.querySelectorAll('.token-row')].find(row=>row.textContent.includes('Иска')),'Iska');
					iska.querySelector('.token-row-main').click();
					await click('#characterLayoutTabs [data-tab-id="actions"]');
					const bow=await wait(()=>{
					  const row=q('[data-action-id="weapon_shoot"][data-source-id="bow_one"] .character-source-roll-content');
					  if(row)return row;
					  const tab=[...document.querySelectorAll('.character-action-section-tabs [role="tab"]')].find(tab=>tab.textContent.includes('Атаки'));
					  if(tab?.getAttribute('aria-selected')==='false')tab.click();
					},'shortbow');
					await click('#characterCenter');
					bow.click();
					await wait(()=>q('.character-action-target-prompt:not([hidden])'),'target prompt');
					const board=q('#board'),rect=board.getBoundingClientRect();
					const scale=parseFloat(q('#zoom').textContent)/100;
					const x=rect.left+rect.width/2+100*scale;
					const y=rect.top+rect.height/2;
					board.dispatchEvent(new PointerEvent('pointerdown',{bubbles:true,cancelable:true,button:0,pointerId:71,clientX:x,clientY:y}));
					await wait(()=>q('.character-action-target-prompt').hidden,'target selected');
					await click('#characterClose');`)
			} else {
				f.server.mu.Lock()
				f.server.command(f.session, dndPeer(f.session, f.sceneA, attacker, "token-a"), dndActionCommand(f.session, f.sceneA, "first", 1, req))
				f.server.mu.Unlock()
			}
			if scenario == "declare" {
				run(helper, `
					const select=()=>[...document.querySelectorAll('.rollbox button:enabled')].find(b=>b.innerText.includes('Заявить · Страж'));
					(await wait(select,'declare')).click();
					const undo=()=>[...document.querySelectorAll('.rollbox button:enabled')].find(b=>b.innerText.includes('Отозвать заявку'));
					(await wait(undo,'withdraw')).click();
					(await wait(select,'declare again')).click();
					await wait(undo,'reserved');
					if(!box().innerText.includes('Цель · Страж'))throw Error(box().innerText);`)
				capture(scenario)
				run(actor, `(await wait(primary,'manual roll')).click();`)
				run(helper, `await wait(()=>!box()?.innerText.includes('Отозвать заявку'),'done');`)
				f.server.mu.Lock()
				defer f.server.mu.Unlock()
				if len(f.session.PendingActions) != 0 || f.rng.next != 2 || f.session.CharacterInstances["twin"].ResourceCurrent["hp"].Integer() != 34 {
					t.Fatal("manual reply", f.session.Receipts)
				}
				return
			}
			if recipient {
				if scenario == "flame" {
					run(helper, `await wait(()=>primary()&&box().innerText.includes('Ловкость'),'mandatory save');
					if(q('#characterClose')?.offsetWidth||primary().innerText.includes('Заявить'))throw Error(box().innerText);`)
					capture("flame-save")
					run(helper, `primary().click();await wait(()=>box()?.innerText.includes('Пропустить'),'reply after save');`)
				}
				run(helper, `await wait(primary,'recipient');if(q('#characterClose')?.offsetWidth||!box().innerText.includes('Пропустить')||!/оплачен[ао]/i.test(box().innerText)||box().innerText.includes('Скрытая цель'))throw Error(box().innerText);`)
				run(actor, `await wait(()=>box()?.innerText.includes('Оплачено'),'price');if(primary()||box().innerText.includes('Страж')||!(/Итог зафиксирован|Итог ещё не определён/.test(box().innerText)))throw Error(box().innerText);`)
				if scenario == "ray" {
					run(helper, `if(!box().innerText.includes('Страж №1')||!box().innerText.includes('Страж №2'))throw Error(box().innerText);`)
				}
				capture(scenario)
				helper.call("Emulation.setDeviceMetricsOverride", map[string]any{"width": 800, "height": 650, "deviceScaleFactor": 1, "mobile": false})
				run(helper, `await new Promise(r=>setTimeout(r,200));await click('.combat-hud-toggle');box().querySelector('header button').click();if(primary())throw Error('fold');box().querySelector('header button').click();await wait(primary,'unfold');
				const rect=box().getBoundingClientRect();if(rect.right>innerWidth||rect.bottom>innerHeight||box().scrollWidth>box().clientWidth)throw Error('overflow');`)
				capture(scenario + "-narrow")
				run(helper, `const buttons=[...box().querySelectorAll('button.primary')];(buttons.find(b=>b.textContent.includes('Страж'))||buttons[0]).click();await wait(()=>!box()?.innerText.includes('Пропустить'),'done');`)
				run(actor, `await wait(()=>!box()?.innerText.includes('Ждём'),'resume');`)
				f.server.mu.Lock()
				defer f.server.mu.Unlock()
				_, paid := f.session.CharacterInstances[req.Target.CharacterID].ResourceCurrent["reaction"]
				if !paid || len(f.session.PendingActions) != 0 || (scenario == "ray" || scenario == "flame") && f.session.CharacterInstances["twin"].ResourceCurrent["hp"].Integer() != 34 {
					t.Fatal("reaction not resolved", scenario, f.rng.next)
				}
				return
			}
			if scenario == "interrupt" {
				run(helper, `await wait(()=>primary()&&box().innerText.includes('Контрприём')&&box().innerText.includes('Пропуск'),'interrupt');`)
				capture("interrupt")
				run(helper, `primary().click();await wait(()=>!box()?.innerText.includes('Использовать реакцию'),'interrupted');`)
				f.server.mu.Lock()
				defer f.server.mu.Unlock()
				if f.sceneA.Maneuver != nil || len(f.sceneA.Preparations) != 0 || f.session.CharacterInstances["hero"].ResourceCurrent["hp"].Integer() == 17 {
					t.Fatal("counter failed")
				}
				return
			}
			if scenario == "seer" {
				run(helper, `await wait(()=>box()?.innerText.includes('Перебросить'),'personal');box().querySelector('.choices .quiet').click();
                    await wait(()=>primary()&&box().innerText.includes('лучший из двух итогов'),'help');`)
				capture("seer")
				run(helper, `primary().click();await wait(()=>box()?.innerText.includes('Итог помощника 17'),'comparison');`)
				capture("seer-result")
				return
			}
			if scenario == "early" {
				run(helper, `
                    const option=await wait(primary,'early');
                    option.click();await wait(()=>box().innerText.includes('Отозвать помощь'),'joined');
                `)
				capture("early")
				run(helper, `
                    const button=()=>[...box().querySelectorAll('button:enabled')].find(b=>b.innerText.includes('Отозвать помощь'));
                    (await wait(button,'withdraw')).click();
                    (await wait(primary,'join again')).click();
                    await wait(()=>box().innerText.includes('Отозвать помощь'),'joined again');
                `)
				run(actor, `(await wait(primary,'shoot')).click();await wait(()=>primary()&&box().innerText.includes('Урон'),'damage');primary().click();await wait(()=>!primary(),'done');`)
				run(helper, `await wait(()=>!box()?.innerText.includes('Отозвать помощь'),'no reservation');`)
				f.server.mu.Lock()
				defer f.server.mu.Unlock()
				if len(f.session.PendingActions) != 0 || f.rng.next != 2 {
					t.Fatal("early action did not finish", f.session.Receipts)
				}
				return
			}
			if scenario != "gm" {
				run(actor, `await wait(()=>box()?.innerText.includes('Ждём решения о помощи'),'waiting');if(primary())throw Error('actor sees invitation');`)
			} else {
				run(actor, `if(primary()||box()?.innerText.includes('помощи'))throw Error('spectator prompt');`)
			}
			run(helper, `await wait(primary,'invitation');if(q('#characterClose')?.offsetWidth)throw Error('sheet open');
       if(!box().innerText.includes('Пропустить'))throw Error(box().innerText);
       box().querySelector('header button').click();
       if(primary())throw Error('not folded');
       box().querySelector('header button').click();await wait(primary,'unfold');`)
			if oracle {
				run(helper, `primary().click();await wait(()=>primary()?.innerText.includes('Выбрать 14'),'paid choice');if(!box().innerText.includes('оплачено')||!box().innerText.includes('Оставить 8')||!box().querySelector('header b')?.textContent.includes('Лёгкий арбалет'))throw Error(box().innerText);`)
				if scenario == "gm" {
					run(helper, `await click('.combat-hud-toggle');await wait(()=>q('.combat-hud-toggle').getAttribute('aria-expanded')==='false','combat folded');if(!primary())throw Error('decision folded with combat HUD');`)
				}
				capture(scenario + "-choice")
			} else {
				capture("help")
			}
			helper.call("Emulation.setDeviceMetricsOverride", map[string]any{"width": 800, "height": 650, "deviceScaleFactor": 1, "mobile": false})
			run(helper, `await new Promise(r=>setTimeout(r,180));const rect=box().getBoundingClientRect();if(rect.right>innerWidth||rect.bottom>innerHeight||box().scrollWidth>box().clientWidth)throw Error('overflow');`)
			if oracle {
				capture(scenario + "-narrow")
			} else {
				capture("help-narrow")
			}
			run(helper, `primary().click();await wait(()=>!primary(),'closed');`)
			run(actor, `await wait(()=>!box()?.innerText.includes('Ждём решения о помощи'),'resume');`)
			f.server.mu.Lock()
			if len(f.session.PendingActions) != 0 {
				f.server.mu.Unlock()
				t.Fatal("did not resume")
			}
			f.server.mu.Unlock()
			if mock := os.Getenv("ATLAS_HELP_MOCK"); mock != "" && !oracle {
				helper.call("Page.navigate", map[string]any{"url": mock})
				run(helper, `
        const example=await wait(()=>q('#example option[value=aid]')?.parentElement,'mock');
        example.value='aid';example.dispatchEvent(new Event('change'));
        const branch=q('#branch');branch.value='2';branch.dispatchEvent(new Event('change'));
        q('#characterClose')?.click();q('#lab [data-ui=hide]').click();
        const button=text=>[...document.querySelectorAll('button')].find(n=>n.textContent.includes(text));
        button('Спросить меня')?.click();button('Рен стреляет')?.click();
        await wait(()=>box()?.innerText.includes('Пропустить'),'mock response');
        `)
				capture("reference-narrow")
				helper.call("Emulation.setDeviceMetricsOverride", map[string]any{"width": 1440, "height": 1000, "deviceScaleFactor": 1, "mobile": false})
				run(helper, `await new Promise(r=>setTimeout(r,180));`)
				capture("reference")
			}

		})
	}
}

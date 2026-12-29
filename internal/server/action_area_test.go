package server

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"planar/internal/board"
	geom "planar/internal/geometry"
)

func TestAreaGroupBrowser(t *testing.T) {
	chrome := os.Getenv("ATLAS_CHROME")
	if chrome == "" {
		t.Skip("set ATLAS_CHROME for real browser checks")
	}
	f := newDiceCommandFixture(t)
	f.server.mu.Lock()
	r1Install(t, f, loadWorkingDND(t, f), "ward_mage", "radan")
	radan := f.session.CharacterInstances["radan"]
	radan.Name = "Радан из дозора у северных ворот Серебряной крепости"
	f.session.CharacterInstances[radan.ID] = radan
	for _, token := range []Token{placeConditionToken(f, "token-a", "ward_mage", "gm", 350, 200), placeConditionToken(f, "victim", "radan", "alice", 420, 200)} {
		token.Size = 30
		f.sceneA.Tokens[token.ID] = token
	}
	setupConditionMap(f)
	f.sceneA.MapTools.Calibration.MetersPerUnit = .03
	f.session.CombatSettings.ActionRollMode = "manual"
	r1Resource(f, "radan", "heroic", 0)
	f.rng.values = []int{2, 4, 0}
	f.server.mu.Unlock()
	run, capture := impactBrowserTools(t)
	gm, _, closeGM := openRulesetBrowser(t, chrome, f.host.URL, f.gm)
	defer closeGM()
	player, _, closePlayer := openRulesetBrowser(t, chrome, f.host.URL, f.alice)
	defer closePlayer()
	player.call("Emulation.setDeviceMetricsOverride", map[string]any{"width": 780, "height": 680, "deviceScaleFactor": 1, "mobile": false})
	run(player, impactBrowserSetup)
	run(gm, impactBrowserSetup+`
 await select('Маг рубежа');
 await action('ward_circle','Атаки');
 window.dispatchEvent(new Event('pagehide'));
 await wait(()=>q('.character-action-target-prompt')?.innerText.includes('Центр круга · Кислотный круг'),'circle');
 const view=JSON.parse(localStorage.getItem(Object.keys(localStorage).find(k=>k.startsWith('atlas-viewport-v1/'))));
 const board=q('#board'),rect=board.getBoundingClientRect();
 board.dispatchEvent(new PointerEvent('pointermove',{bubbles:true,clientX:rect.left+q('#workspace').getBoundingClientRect().width/2+(420-view.cx)*view.scale,clientY:rect.top+rect.height/2+(200-view.cy)*view.scale}));
 await new Promise(resolve=>requestAnimationFrame(()=>requestAnimationFrame(resolve)));
 `)
	capture(gm, "circle-target")
	run(gm, `
 const {q,pick,wait,click}=window.impactUI;
 await pick(420,200);
 await wait(()=>q('.character-action-target-prompt').hidden,'chosen');
 await click('#characterClose');
 await wait(()=>q('.rollbox')?.innerText.includes('Бросок цели'),'waiting');
 `)
	capture(gm, "circle-wait")
	run(player, `
 const {q,wait,primary}=window.impactUI;
 await wait(primary,'save');
 const text=q('.rollbox').innerText;
 for (const label of ['Маг рубежа','Радан','Ловкость','13','без затрат','Автоматический бросок'])if(!text.includes(label))throw Error(text);
 if(q('#characterClose')?.offsetWidth)throw Error('sheet opened');
 const box=q('.rollbox');
 if(box.scrollWidth>box.clientWidth||box.getBoundingClientRect().bottom>innerHeight)throw Error('overflow');
 q('.rollbox [aria-label="Свернуть без ответа"]').click();
 if(primary())throw Error('folded');
 q('.rollbox [aria-label="Развернуть"]').click();
 await wait(primary,'reopen');
 `)
	capture(player, "circle-save")
	run(player, `const {wait,primary}=window.impactUI; primary().click();await wait(()=>!primary(),'done');`)
	run(gm, `const {q,wait}=window.impactUI;await wait(()=>!q('.rollbox')?.innerText.includes('Бросок цели'),'complete');`)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	if len(f.session.PendingActions) != 0 || f.rng.next != 3 {
		t.Fatal("circle did not complete", f.rng.next)
	}
}

func TestAreaShapesBrowser(t *testing.T) {
	chrome := os.Getenv("ATLAS_CHROME")
	if chrome == "" {
		t.Skip("set ATLAS_CHROME for real browser checks")
	}
	f := newDiceCommandFixture(t)
	ss, sc := f.session, f.sceneA
	f.server.mu.Lock()
	r1Install(t, f, loadWorkingDND(t, f), "shadow_dragon", "radan")
	for _, token := range []Token{
		placeConditionToken(f, "token-a", "shadow_dragon", "gm", 350, 200),
		placeConditionToken(f, "victim", "radan", "alice", 420, 200),
		placeConditionToken(f, "mage", "ward_mage", "gm", 350, 240),
		placeConditionToken(f, "behind", "iska", "bob", 500, 200),
	} {
		token.Size = 30
		sc.Tokens[token.ID] = token
	}
	setupConditionMap(f)
	sc.MapTools.Calibration.MetersPerUnit = .05
	floorID := firstFloorID(sc)
	floor := sc.Floors[floorID]
	magic := map[string]bool{"magic": true}
	floor.Obstacles = &board.ObstacleGeometry{
		Nodes:    map[string]geom.ScenePoint{"a": {X: 470, Y: 120}, "b": {X: 470, Y: 300}},
		Segments: map[string]board.ObstacleSegment{"wall": {A: "a", B: "b", Kind: "wall", Overrides: board.ObstacleProperties{Areas: &magic}}},
	}
	sc.Floors[floorID] = floor
	ss.CombatSettings.ActionRollMode = "manual"
	r1Resource(f, "radan", "heroic", 0)
	r1Resource(f, "radan", "hp", 14)
	r1Resource(f, "iska", "hp", 8)
	f.rng.values = []int{0, 0, 0, 0, 0, 0, 0, 0, 19, 2, 4, 0}
	f.server.mu.Unlock()

	run, capture := impactBrowserTools(t)
	gm, _, closeGM := openRulesetBrowser(t, chrome, f.host.URL, f.gm)
	defer closeGM()
	player, _, closePlayer := openRulesetBrowser(t, chrome, f.host.URL, f.alice)
	defer closePlayer()
	player.call("Emulation.setDeviceMetricsOverride", map[string]any{"width": 780, "height": 680, "deviceScaleFactor": 1, "mobile": false})
	run(player, impactBrowserSetup)
	run(gm, impactBrowserSetup+`
 window.hoverArea=async(x,y)=>{
  const view=JSON.parse(localStorage.getItem(Object.keys(localStorage).find(k=>k.startsWith('atlas-viewport-v1/'))));
  const board=q('#board'),rect=board.getBoundingClientRect();
  board.dispatchEvent(new PointerEvent('pointermove',{bubbles:true,clientX:rect.left+q('#workspace').getBoundingClientRect().width/2+(x-view.cx)*view.scale,clientY:rect.top+rect.height/2+(y-view.cy)*view.scale}));
  await new Promise(resolve=>requestAnimationFrame(()=>requestAnimationFrame(resolve)));
  const prompt=q('.character-action-target-prompt').getBoundingClientRect();
  const rolls=q('.roll-hud:not([hidden])')?.getBoundingClientRect();
  if(rolls&&prompt.left<rolls.right&&prompt.right>rolls.left&&prompt.top<rolls.bottom&&prompt.bottom>rolls.top)throw Error('roll HUD covers area prompt');
 };
 await select('Теневой дракон');
 await action('shadow_breath','Тактика');
 window.dispatchEvent(new Event('pagehide'));
 await wait(()=>q('.character-action-target-prompt')?.innerText.includes('Направление конуса'),'cone prompt');
 await window.hoverArea(500,200);
 `)
	capture(gm, "10.2-cone")
	run(gm, `
 const {q,pick,wait,click}=window.impactUI;
 await pick(500,200);
 await wait(()=>q('.character-action-target-prompt').hidden,'confirmed');
 await click('#characterClose');
 await wait(()=>q('.rollbox')?.innerText.includes('Бросок цели'),'recipient');
 `)
	run(player, `
 const {q,wait,primary}=window.impactUI;
 await wait(primary,'Dexterity save');
 const box=q('.rollbox');
 for(const label of ['Радан','Ловкость','15','без затрат'])if(!box.innerText.includes(label))throw Error(box.innerText);
 if(q('#characterClose')?.offsetWidth||box.scrollWidth>box.clientWidth||box.getBoundingClientRect().bottom>innerHeight)throw Error('card unavailable in narrow HUD');
 `)
	capture(player, "10.2-save")
	run(player, `const {wait,primary}=window.impactUI;(await wait(primary,'ready after animation')).click();await wait(()=>!primary(),'done');`)
	run(gm, `
  const {q,select,action,wait}=window.impactUI;
 await wait(()=>!q('.rollbox')?.innerText.includes('Бросок цели'),'breath done');
 await select('Маг рубежа');
 await action('ward_line','Атаки');
 window.dispatchEvent(new Event('pagehide'));
 await wait(()=>q('.character-action-target-prompt')?.innerText.includes('Направление линии'),'line prompt');
  await window.hoverArea(420,200);
 `)
	capture(gm, "10.2-line")
	run(gm, `
 const {q,pick,wait,click}=window.impactUI;
 await pick(420,200);
 await wait(()=>q('.character-action-target-prompt').hidden,'line confirmed');
 await click('#characterClose');
 await wait(()=>q('.rollbox')?.innerText.includes('Бросок цели'),'recipient');
 `)
	run(player, `const {wait,primary}=window.impactUI;await wait(primary,'line save');primary().click();await wait(()=>!primary(),'done');`)
	run(gm, `
 const {q,select,action,wait,pick}=window.impactUI;
 await wait(()=>!q('.rollbox')?.innerText.includes('Бросок цели'),'line done');
 await select('Маг рубежа');
 await action('ward_square','Тактика');
 window.dispatchEvent(new Event('pagehide'));
 await wait(()=>q('.character-action-target-prompt')?.innerText.includes('Центр квадрата'),'square prompt');
 await window.hoverArea(420,260);
 `)
	capture(gm, "10.2-square")
	run(gm, `const {q,pick,wait}=window.impactUI;await pick(420,260);await wait(()=>q('.character-action-target-prompt').hidden,'square confirmed');`)
	run(gm, `
 const {q,wait}=window.impactUI;
 const areas=await wait(()=>q('[aria-label="Области"]'),'area menu');
 const menu=areas.closest('details');
 if(menu&&!menu.open)menu.querySelector('summary').click();
 areas.click();
 const areaButton=label=>[...document.querySelectorAll('.map-area-list button')].find(b=>b.textContent===label&&b.offsetWidth);
 (await wait(()=>areaButton('Геометрия'),'area geometry')).click();
 await wait(()=>[...document.querySelectorAll('.map-area-form:not([hidden])')].some(form=>form.innerText.includes('Половина стороны (м)')),'square size field');
 (await wait(()=>areaButton('Действие'),'area action')).click();
 const shape=await wait(()=>q('dialog.mechanic-editor[open] [aria-label="Форма"]'),'shape editor');
 const angle=q('dialog.mechanic-editor [aria-label="Угол конуса (°)"]'),width=q('dialog.mechanic-editor [aria-label="Ширина линии (м)"]');
 if(shape.value!=='square'||angle.offsetWidth||width.offsetWidth)throw Error('square editor fields');
 shape.value='line';shape.dispatchEvent(new Event('change'));
 if(angle.offsetWidth||!width.offsetWidth)throw Error('line editor fields');
 `)
	capture(gm, "10.2-editor")
	for i := 0; i < 80; i++ {
		f.server.mu.Lock()
		if len(sc.Areas) == 1 {
			area := sc.Areas[0]
			radan := ss.CharacterInstances["radan"].ResourceCurrent["hp"].Integer()
			iska := ss.CharacterInstances["iska"].ResourceCurrent["hp"].Integer()
			charge := ss.CharacterInstances["shadow_dragon"].ResourceCurrent["dragon_breath"].Integer()
			rolled, pending := f.rng.next, len(ss.PendingActions)
			f.server.mu.Unlock()
			if area.Shape != "square" || radan != 2 || iska != 8 || charge != 0 || rolled != 12 || pending != 0 {
				t.Fatal(area.Shape, radan, iska, charge, rolled, pending)
			}
			return
		}
		f.server.mu.Unlock()
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("square action did not create an area")
}

const areaTerrain = `
[effect.mud]
name="Труднопроходимая местность"
preview_text="Стоимость движения ×2"
application=["area"]
target="stat.movement.cost_multiplier"
formula="target * 2"
stack="unique"
`

func TestAreaGroupTerrain(t *testing.T) {
	ss, sc, member := movementFixture(t)
	src := strings.Replace(r1Read(t, "testdata/diagnostics/movement.toml"), "movement = true", "movement = true\ncost_multiplier = 1", 1)
	rs, err := ParseRulesetTOML([]byte(src + areaTerrain))
	if err != nil {
		t.Fatal(err)
	}
	ss.Ruleset = rs
	movementTurn(t, ss, sc, "start")
	old := sc.Tokens["a"]
	p := &peer{member: member, session: ss.ID, sceneID: sc.ID, activeTokenID: old.ID, floorID: old.FloorID}
	zone := AreaEffect{ID: "first", FloorID: old.FloorID, Center: geom.ScenePoint{X: 25}, RadiusMeters: 1, EffectID: "mud", RemainingMS: -1, Visible: true, AreaSpatial: AreaSpatial{PublicPreview: true}}
	second := zone
	second.ID, second.Center.X = "second", 35
	for _, tc := range []struct {
		areas []AreaEffect
		want  int64
	}{{nil, 6000}, {[]AreaEffect{zone}, 8000}, {[]AreaEffect{zone, second}, 9000}, {[]AreaEffect{second}, 8000}} {
		sc.Areas = tc.areas
		cmd := movementCommand(sc, old, 1, 60, 0)
		var preview movementPreviewResult
		if _, err := planCombatMove(ss, sc, p, cmd, old, &preview); err != nil || preview.Cost != tc.want || (preview.Model == nil) != (len(tc.areas) > 0) {
			t.Fatal(tc.want, preview, err)
		}
		cmd.CombatMove.ExpectedCost = &tc.want
		next, err := validateCombatMove(ss, sc, p, cmd, old)
		if err != nil || next.ResourceCurrent["movement"].Integer() != 9144-tc.want {
			t.Fatal(tc.want, next.ResourceCurrent, err)
		}
	}
	sc.Areas = []AreaEffect{zone, second}
	guide := projectMovementAreas(ss, sc, old.FloorID, nil, true, []areaView{{ID: zone.ID, FloorID: old.FloorID}, {ID: second.ID, FloorID: old.FloorID}})
	if !guide.Complete || len(guide.Areas) != 2 || !guide.Areas[0].Exact {
		t.Fatal(guide)
	}
	sc.Areas[1].Visible = false
	if private := projectMovementAreas(ss, sc, old.FloorID, nil, true, nil); private.Complete || len(private.Areas) != 0 {
		t.Fatal(private)
	}
	sc.Areas[1].Visible = true
	// Enter the overlap, remove only one area, then leave the remaining one.
	inside := old
	inside.X = 30
	checkPrice := func(from Token, x float64, want int64) {
		cmd := movementCommand(sc, from, 1, x, 0)
		var preview movementPreviewResult
		if _, err := planCombatMove(ss, sc, p, cmd, from, &preview); err != nil || preview.Cost != want {
			t.Fatal(from.X, x, preview, err)
		}
		cmd.CombatMove.ExpectedCost = &want
		if _, err := validateCombatMove(ss, sc, p, cmd, from); err != nil {
			t.Fatal(err)
		}
	}
	checkPrice(old, 30, 4500)
	clock := effectClockBatch{ss: ss, clockTime: time.Now()}
	membership := func(token Token, n int) {
		sc.Tokens[token.ID] = token
		sc.rebuildRuntime()
		if err := clock.reconcileAreaModifiers(true); err != nil || len(ss.CharacterInstances["runner"].TimedEffects) != n {
			t.Fatal(n, err, ss.CharacterInstances["runner"].TimedEffects)
		}
	}
	membership(inside, 2)
	sc.Areas = sc.Areas[1:]
	membership(inside, 1)
	checkPrice(inside, 60, 4500)
	membership(old, 0)
	sc.Areas = []AreaEffect{zone, second}
	cmd := movementCommand(sc, old, 1, 80, 0)
	b := effectClockBatch{ss: ss, clockTime: time.Now()}
	to, err := b.beginManeuver(sc, p, cmd, maneuverPath(old, cmd), nil)
	if err != nil || math.Abs(to.X-61.44) > 1e-8 || b.maneuver.Paid != 9144 {
		t.Fatal(to.X, b.maneuver, err)
	}
}

func TestAreaGroupWorkingDND(t *testing.T) {
	f := newDiceCommandFixture(t)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	ss, sc := f.session, f.sceneA
	r1Install(t, f, loadWorkingDND(t, f), "ward_mage", "iska")
	placeConditionToken(f, "token-a", "ward_mage", "gm", 50, 60)
	for i, cid := range []string{"iska", "linn", "mira", "clay_golem", "radan"} {
		x := float64(70 + i)
		if cid == "radan" {
			x += 30
		}
		placeConditionToken(f, fmt.Sprintf("t%d", i), cid, "alice", x, 60)
		r1Resource(f, cid, "heroic", 0)
		r1Resource(f, cid, "hp", 10)
	}
	delete(sc.Tokens, "victim")
	placeConditionToken(f, "victim", "iska", "alice", 70, 60)
	setupConditionMap(f)
	dndStartCombat(t, f)
	r1Resource(f, "ward_mage", "act", 1)
	f.rng.values = []int{2, 4, 0, 0, 19, 0}
	r := &ActionExecutionRequest{ActionID: "ward_circle", CharacterID: "ward_mage", ActorTokenID: "token-a", ModeID: "use", Point: &ActionMapPoint{FloorID: firstFloorID(sc), ScenePoint: geom.ScenePoint{X: 70, Y: 60}}}
	gm := dndPeer(ss, sc, "gm", "token-a")
	cmd := dndActionCommand(ss, sc, "circle", 1, r)
	f.server.command(ss, gm, cmd)
	if f.rng.next != 6 || ss.CharacterInstances["ward_mage"].ResourceCurrent["act"].Integer() != 0 || len(sc.Areas) != 0 || len(ss.PendingActions) != 0 {
		t.Fatal(f.rng.next, ss.Receipts, ss.PendingActions)
	}
	placeConditionToken(f, "late", "radan", "alice", 70, 60)
	setupConditionMap(f)
	f.server.command(ss, gm, cmd)
	for cid, want := range map[string]int64{"clay_golem": 18, "iska": 2, "linn": 6, "mira": 2, "radan": 10} {
		if got := ss.CharacterInstances[cid].ResourceCurrent["hp"].Integer(); got != want {
			t.Error(cid, got, want)
		}
	}
	if f.rng.next != 6 {
		t.Fatal("replayed circle rolled again")
	}
}

const areaControl = `
[stat.ammo]
default=7
resource=true
[stat.hp]
default=100
resource=true
[stat.guard]
default=0
[stat.ally]
default=false
[action.fire]
target="select(point)"
cost_scope="always"
cost={ammo="stat.ammo.current"}
steps=[
 {id="point",kind="target",next="base"},
 {id="base",kind="roll",name="Общий урон",formula="1d8",next="shots"},
 {id="shots",kind="call",name="Ближайшие",source="none",target="area",commit="each",count="floor(stat.ammo.current / 2)",area={shape="circle",radius={formula="15",unit="m"},nearest="actor",ties="random"},candidates=[{id="shot",action="action.shot",args={damage="result.base"}}],next="done"},
 {id="done",kind="finish"}
]
[action.shot]
call_only=true
target="select(character)"
target_when="target.id != actor.id AND target.stat.hp.current > 0"
params={damage="number"}
steps=[
 {id="target",kind="target",next="attack"},
 {id="attack",kind="roll",name="Атака",formula="1d20",next="hit"},
 {id="hit",kind="branch",cases=[{id="hit",name="Попадание",when="result.attack >= 10",next="apply"}],otherwise={id="miss",name="Промах",next="done"}},
 {id="apply",kind="apply",apply={path="target.stat.hp.current",formula="value - max(0, param.damage - target.stat.guard)"},next="done"},
 {id="done",kind="finish"}
]
[action.pulse]
target="select(point)"
steps=[
 {id="point",kind="target",next="pulse"},
 {id="pulse",kind="call",name="Лечение",source="none",target="area",commit="each",count="2",area={shape="circle",radius={formula="15",unit="m"},nearest="center",visible_only=true},candidates=[{id="heal",action="action.heal",args={amount=5}}],next="done"},
 {id="done",kind="finish"}
]
[action.heal]
call_only=true
target="select(character)"
target_when="target.stat.ally AND target.stat.hp.current < target.stat.hp"
params={amount="number"}
steps=[
 {id="target",kind="target",next="heal"},
 {id="heal",kind="apply",apply={path="target.stat.hp.current",formula="min(target.stat.hp,value + param.amount)"},next="done"},
 {id="done",kind="finish"}
]
[character.hero]
actions=["action.fire","action.pulse"]
[character.a]
name="Противник А"
[character.goblin]
name="Скрытый союзник"
stat.ally.base=true
[character.b]
name="Противник Б"
stat.guard.base=3
[character.c]
name="Противник В"
[character.d]
name="Противник Г"
`

func controlArea(t *testing.T, src string, manual bool, values ...int) (diceCommandFixture, *ActionExecutionRequest) {
	t.Helper()
	f := checkFixture(t, src, manual, values...)
	f.server.mu.Lock()
	t.Cleanup(f.server.mu.Unlock)
	sc := f.sceneA
	delete(sc.Tokens, "guard")
	placeConditionToken(f, "token-a", "hero", "alice", 50, 60)
	for i, cid := range []string{"a", "goblin", "b", "c", "d"} {
		placeConditionToken(f, cid, cid, "bob", 50+[]float64{3, 5, 7, 9, 12}[i], 60)
		r1Resource(f, cid, "hp", 100)
	}
	setupConditionMap(f)
	sc.MapTools.Calibration.MetersPerUnit = 1
	r1Resource(f, "hero", "ammo", 7)
	return f, &ActionExecutionRequest{ActionID: "fire", CharacterID: "hero", ActorTokenID: "token-a", Point: &ActionMapPoint{FloorID: firstFloorID(sc), ScenePoint: geom.ScenePoint{X: 59, Y: 60}}}
}

func TestAreaGroupNearest(t *testing.T) {
	for _, shape := range []struct {
		x    float64
		cone bool
	}{{50, false}, {59, false}, {59, true}} {
		src := areaControl
		if shape.cone {
			src = areaControlCone(src)
		}
		f, req := controlArea(t, src, false, 7, 14, 0, 14)
		ss, sc := f.session, f.sceneA
		req.Point.X = shape.x
		if shape.cone {
			// This opponent is closer than any of the three recipients.
			placeConditionToken(f, "c", "c", "bob", 50, 62)
		}
		tok := sc.Tokens["goblin"]
		tok.Hidden = true
		sc.Tokens[tok.ID] = tok
		sc.rebuildRuntime()
		if _, err := r1Prepare(f, "bob", req, nil); err == nil || f.rng.next != 0 || ss.CharacterInstances["hero"].ResourceCurrent["ammo"].Integer() != 7 {
			t.Fatal("foreign shooter")
		}
		alice := dndPeer(ss, sc, "alice", "token-a")
		f.server.sendActionTargets(ss, alice, Command{SceneID: sc.ID, Action: req})
		if msg := (<-alice.out).(map[string]any); msg["radiusMeters"] != float64(15) || len(msg["targets"].([]actionTargetOption)) != 0 || msg["count"] != nil {
			t.Fatal(msg)
		}
		part, err := r1Prepare(f, "alice", req, nil)
		if err != nil {
			t.Fatal(err)
		}
		part.apply(ss)
		if f.rng.next != 4 || ss.CharacterInstances["hero"].ResourceCurrent["ammo"].Integer() != 0 || part.progress.Status != "completed" {
			t.Fatal(f.rng.next, part.progress.Status, ss.CharacterInstances["hero"].ResourceCurrent)
		}
		var targets []string
		view := audienceForAction(ss, alice)
		bursts := 0
		for _, e := range part.earlier {
			if e.plan != nil {
				bursts += len(e.plan.areaBursts)
			}
			if e.entry.Target == nil {
				continue
			}
			targets = append(targets, e.entry.Target.CharacterID)
			projected, visible := view.project(&e.entry)
			if visible == (e.entry.Target.CharacterID == "goblin") || projected.Iteration != 0 {
				t.Fatal("projection leaked target or order", projected, visible)
			}
		}
		if !slices.Equal(targets, []string{"a", "goblin", "b"}) || bursts != 1 {
			t.Fatal(targets, bursts)
		}
		for cid, want := range map[string]int64{"a": 92, "b": 95, "goblin": 100, "c": 100, "d": 100} {
			if got := ss.CharacterInstances[cid].ResourceCurrent["hp"].Integer(); got != want {
				t.Fatal(cid, got)
			}
		}
	}
}

func areaControlCone(src string) string {
	return strings.Replace(src, `shape="circle",radius={formula="15",unit="m"},nearest="actor"`, `shape="cone",angle_deg=60,radius={formula="15",unit="m"},nearest="actor"`, 1)
}

func TestAreaGroupPulse(t *testing.T) {
	for _, amount := range []int64{5, 9} {
		src := strings.Replace(areaControl, "amount=5", fmt.Sprintf("amount=%d", amount), 1)
		if amount == 9 {
			src = strings.Replace(src, `shape="circle",radius={formula="15",unit="m"},nearest="center"`, `shape="square",radius={formula="15",unit="m"},nearest="center"`, 1)
		}
		for _, cid := range []string{"a", "c", "d"} {
			src = strings.Replace(src, "[character."+cid+"]", "[character."+cid+"]\nstat.ally.base=true", 1)
		}
		f, req := controlArea(t, src, true)
		req.ActionID = "pulse"
		req.Point.X = 57
		for _, id := range []string{"a", "goblin", "b", "c", "d"} {
			r1Resource(f, id, "hp", 80)
		}
		token := f.sceneA.Tokens["goblin"]
		token.Hidden = true
		f.sceneA.Tokens[token.ID] = token
		f.sceneA.rebuildRuntime()
		result := checkCommand(t, f, "alice", req, nil)
		if f.rng.next != 0 || len(f.session.PendingActions) != 0 || !slices.Equal(result.Area.Targets, []areaMember{{"c", "c"}, {"a", "a"}}) {
			t.Fatal(result.Area)
		}
		for _, id := range []string{"a", "goblin", "b", "c", "d"} {
			want := int64(80)
			if id == "c" || id == "a" {
				want += amount
			}
			if got := f.session.CharacterInstances[id].ResourceCurrent["hp"].Integer(); got != want {
				t.Fatal(id, got, want)
			}
		}
	}
}

func TestAreaGroupTie(t *testing.T) {
	for i, want := range []string{"b", "c"} {
		f, req := controlArea(t, areaControlCone(areaControl), true, i, 7, 14, 0, 14)
		ss, sc := f.session, f.sceneA
		placeConditionToken(f, "c", "c", "bob", 57, 60)
		setupConditionMap(f)
		sc.MapTools.Calibration.MetersPerUnit = 1
		cmd := dndActionCommand(ss, sc, "tie", 1, req)
		play := func() { f.server.command(ss, dndPeer(ss, sc, "alice", "token-a"), cmd) }
		play()
		pending := func() *actionProgress {
			for _, p := range ss.PendingActions {
				if p.Area == nil || len(p.Area.Targets) != 3 || p.Area.Targets[2].Character != want || f.rng.next != 1 || ss.CharacterInstances["hero"].ResourceCurrent["ammo"].Integer() != 0 {
					t.Fatal(p.Area, f.rng.next)
				}
				return p
			}
			t.Fatal("no pending roll", f.rng.next, ss.Receipts)
			return nil
		}
		pending()
		placeConditionToken(f, "d", "d", "bob", 51, 60)
		sc.rebuildRuntime()
		play()
		pending()
		f.server.dirty = true
		if err := f.server.saveLocked(); err != nil {
			t.Fatal(err)
		}
		reopened := testServer(t, f.root)
		reopened.mu.Lock()
		defer reopened.mu.Unlock()
		reopened.rollService = f.server.rollService
		ss = reopened.sessions[ss.ID]
		sc = ss.Scenes[sc.ID]
		f.server, f.session, f.sceneA = reopened, ss, sc
		play()
		p := pending()
		for k := 0; p.Status == "waiting" && k < 5; k++ {
			p = checkCommand(t, f, "alice", nil, checkReply(t, checkViewFor(f, p, "alice"), "", ""))
		}
		if p.Status != "completed" || f.rng.next != 5 || ss.CharacterInstances[want].ResourceCurrent["hp"].Integer() >= 100 || ss.CharacterInstances["d"].ResourceCurrent["hp"].Integer() != 100 {
			t.Fatal(p.Status, f.rng.next, ss.CharacterInstances[want].ResourceCurrent)
		}
	}
}

func TestAreaShapesFootprint(t *testing.T) {
	_, sc, _ := movementFixture(t)
	f := firstFloorID(sc)
	floor := sc.Floors[f]
	walls := map[string]bool{"magic": true}
	floor.Obstacles = &board.ObstacleGeometry{
		Nodes:    map[string]geom.ScenePoint{"a": {X: 14, Y: -50}, "b": {X: 14, Y: 50}},
		Segments: map[string]board.ObstacleSegment{"wall": {A: "a", B: "b", Overrides: board.ObstacleProperties{Areas: &walls}}},
	}
	sc.Floors[f] = floor
	p := func(x, y float64) geom.ScenePoint { return geom.ScenePoint{X: x, Y: y} }
	for _, tc := range []struct {
		form       areaForm
		edge, miss geom.ScenePoint
	}{
		{areaForm{}, p(20, 0), p(20.1, 0)},
		{areaForm{Shape: "cone", AngleDeg: 60}, p(10, 10/math.Sqrt(3)), p(10, 5.8)},
		{areaForm{Shape: "cone", AngleDeg: 3}, p(10, 10*math.Tan(math.Pi/120)), p(10, .27)},
		{areaForm{Shape: "line", WidthM: 1}, p(20, 5), p(20, 5.1)},
		{areaForm{Shape: "square"}, p(20, 20), p(20, 20.1)},
	} {
		a := AreaEffect{ID: "test", areaForm: tc.form, FloorID: f, RadiusMeters: 2, AreaSpatial: AreaSpatial{Category: "magic", IgnoreObstacles: true}}
		if !a.containsPoint(sc, tc.edge) || a.containsPoint(sc, tc.miss) {
			t.Fatalf("%v: boundary %v outside %v", tc.form, tc.edge, tc.miss)
		}
		if !areaIntersectsAction(a, sc, nil, p(-35, 0), p(35, 0)) {
			t.Fatalf("%v: complete transit missed", tc.form)
		}
		a.IgnoreObstacles = false
		g := a.geometry(sc, nil)
		if !g.contains(p(10, 0)) || g.contains(p(18, 0)) || len(g.contour) < 3 {
			t.Fatalf("%v: wall failed to clip", tc.form)
		}
		if areaIntersectsAction(a, sc, nil, p(18, -1), p(18, 1)) {
			t.Fatalf("%v: false contact behind wall", tc.form)
		}
	}
	for _, tc := range []map[string]any{
		{"shape": "cone", "angle_deg": int64(181)},
		{"shape": "line"},
		{"shape": "circle", "width_m": int64(1)},
		{"shape": []any{}},
	} {
		if _, err := readAreaForm(tc); err == nil {
			t.Fatal("invalid area accepted", tc)
		}
	}
}

func TestAreaShapesSquareTerrain(t *testing.T) {
	ss, sc, member := movementFixture(t)
	src := strings.Replace(r1Read(t, "testdata/diagnostics/movement.toml"), "movement = true", "movement = true\ncost_multiplier = 1", 1)
	rs, err := ParseRulesetTOML([]byte(src + areaTerrain))
	if err != nil {
		t.Fatal(err)
	}
	ss.Ruleset = rs
	movementTurn(t, ss, sc, "start")
	old := sc.Tokens["a"]
	old.Y = 11
	sc.Tokens[old.ID] = old
	sc.rebuildRuntime()
	p := &peer{member: member, session: ss.ID, sceneID: sc.ID, activeTokenID: old.ID, floorID: old.FloorID}
	a := AreaEffect{ID: "square", areaForm: areaForm{Shape: "square"}, FloorID: old.FloorID, Center: geom.ScenePoint{X: 25}, RadiusMeters: 1.25, EffectID: "mud", RemainingMS: -1, Visible: true}
	saved, err := json.Marshal(a)
	var loaded AreaEffect
	if err != nil || json.Unmarshal(saved, &loaded) != nil || !loaded.validShape() || loaded.areaForm != a.areaForm {
		t.Fatal("square failed geometry round trip", string(saved), err)
	}
	sc.Areas = []AreaEffect{loaded}
	cmd := movementCommand(sc, old, 1, 60, old.Y)
	var preview movementPreviewResult
	want := int64(8500)
	if _, err := planCombatMove(ss, sc, p, cmd, old, &preview); err != nil || preview.Cost != want {
		t.Fatal(preview, err)
	}
	cmd.CombatMove.ExpectedCost = &want
	next, err := validateCombatMove(ss, sc, p, cmd, old)
	if err != nil || next.ResourceCurrent["movement"].Integer() != 644 {
		t.Fatal(next.ResourceCurrent, err)
	}
}

func TestAreaGroupCS2(t *testing.T) {
	src := strings.NewReplacer("application = [\"area\"]", "application = [\"area\",\"action\"]", "actions = [\"action.wait_for_shop\"]", "actions = [\"action.wait_for_shop\",\"action.he\",\"action.shot\"]").Replace(r1Read(t, "testdata/cs2/time.toml"))
	f := checkFixture(t, src+`
stat.vest.base=true
[character.other]
name="Боец без брони"
[stat.hp]
resource=true
default=100
[stat.armor]
resource=true
default=50
[stat.vest]
default=false
[effect.he]
application=["area"]
kind="periodic"
tick_at="immediate"
apply={path="target.stat.hp.current",formula="max(0, value - if(stat.vest AND stat.armor.current > 0, 25, 45))"}
[action.he]
target="select(point)"
area={mode="instant",effect="effect.he",shape="circle",radius={formula="3",unit="m"},category="blast"}
[action.shot]
target="select(character)"
spatial_category="projectile"
roll="1d100 + stat.aim"
`, false, 59, 59, 59, 59, 59)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	ss, sc := f.session, f.sceneA
	placeConditionToken(f, "token-a", "hero", "alice", 20, 60)
	placeConditionToken(f, "guard", "goblin", "bob", 40, 60)
	placeConditionToken(f, "second", "other", "bob", 41, 60)
	setupConditionMap(f)
	sc.MapTools.Calibration.MetersPerUnit = 1
	sc.ObstacleSettings.SpatialActions = true
	floor := firstFloorID(sc)
	r1Resource(f, "goblin", "armor", 10)
	for _, cid := range []string{"goblin", "other"} {
		r1Resource(f, cid, "hp", 100)
	}
	he := ActionExecutionRequest{ActionID: "he", CharacterID: "hero", ActorTokenID: "token-a", Point: &ActionMapPoint{FloorID: floor, ScenePoint: geom.ScenePoint{X: 40, Y: 60}}}
	part, err := r1Prepare(f, "alice", &he, nil)
	if err != nil {
		t.Fatal(err)
	}
	part.apply(ss)
	if len(sc.Areas) != 0 || ss.CharacterInstances["goblin"].ResourceCurrent["hp"].Integer() != 75 || ss.CharacterInstances["other"].ResourceCurrent["hp"].Integer() != 55 {
		t.Fatal(ss.CharacterInstances["goblin"].ResourceCurrent, ss.CharacterInstances["other"].ResourceCurrent)
	}
	smoke := AreaEffect{ID: "first", FloorID: floor, Center: geom.ScenePoint{X: 30, Y: 60}, RadiusMeters: 5, RemainingMS: 18000, EffectID: "smoke", AreaSpatial: AreaSpatial{ActorEffects: &[]string{"smoke"}}}
	second := smoke
	second.ID, second.Center.X = "second", 32
	sc.Areas = []AreaEffect{smoke, second}
	for i, coords := range [][2]float64{{20, 40}, {30, 40}, {20, 30}, {20, 40}, {20, 24}} {
		if i == 3 {
			sc.Areas = sc.Areas[1:]
		}
		placeConditionToken(f, "token-a", "hero", "alice", coords[0], 60)
		placeConditionToken(f, "guard", "goblin", "bob", coords[1], 60)
		sc.rebuildRuntime()
		out, err := ExecuteRulesetAction(ss, sc.ID, ss.Members["alice"], *checkRequest("shot"), f.rng)
		want := 35
		if i == 4 {
			want = 60
		}
		if err != nil || out.Roll == nil || int(out.Roll.Total) != want {
			t.Fatal(i, out.Roll, err)
		}
	}
}

func TestAreaGroupChoose(t *testing.T) {
	src := strings.NewReplacer(`target="area",commit="each",count="2"`, `target="choose",optional=true,commit="each",count="2"`, `,nearest="center"`, "", "[character.c]", "[character.c]\nstat.ally.base=true").Replace(areaControl)
	f, req := controlArea(t, src, true)
	req.ActionID = "pulse"
	r1Resource(f, "goblin", "hp", 80)
	r1Resource(f, "c", "hp", 80)
	p := checkCommand(t, f, "alice", req, nil)
	selectTarget := func(id string) *actionStepRequest {
		in := checkReply(t, checkViewFor(f, p, "alice"), "", "heal")
		in.Target = &ActionInstanceRef{CharacterID: id}
		in.TargetTokenID = id
		return in
	}
	if _, err := r1Prepare(f, "alice", nil, selectTarget("b")); err == nil {
		t.Fatal("unlisted target")
	}
	if _, err := r1Prepare(f, "bob", nil, selectTarget("c")); err == nil {
		t.Fatal("foreign answer")
	}
	r1Resource(f, "goblin", "hp", 100)
	if _, err := r1Prepare(f, "alice", nil, selectTarget("goblin")); err == nil {
		t.Fatal("stale admission")
	}
	r1Resource(f, "goblin", "hp", 80)
	p = checkCommand(t, f, "alice", nil, selectTarget("c"))
	if _, err := r1Prepare(f, "alice", nil, selectTarget("c")); err == nil {
		t.Fatal("duplicate target")
	}
	view := checkViewFor(f, p, "alice")
	if got := view.Call.Candidates[0].AreaTargets; len(got) != 1 || got[0].TokenID != "goblin" {
		t.Fatal(got)
	}
	end := checkReply(t, view, "", "")
	end.Stop = true
	p = checkCommand(t, f, "alice", nil, end)
	if p.Status != "completed" || f.session.CharacterInstances["c"].ResourceCurrent["hp"].Integer() != 85 || f.session.CharacterInstances["goblin"].ResourceCurrent["hp"].Integer() != 80 {
		t.Fatal("manual selection")
	}
}

func TestAreaGroupAdmission(t *testing.T) {
	for _, tc := range []struct {
		source string
		ammo   int64
	}{
		{strings.NewReplacer(`target.stat.hp.current",formula="value - max(0, param.damage - target.stat.guard)`, `target.stat.guard.base",formula="value + 1`, `name="Промах",next="done"`, `name="Промах",next="apply"`).Replace(areaControl), 7},
		{areaControl, 1},
	} {
		f, req := controlArea(t, tc.source, false)
		r1Resource(f, "hero", "ammo", tc.ammo)
		if _, err := r1Prepare(f, "alice", req, nil); err == nil || f.rng.next != 0 || f.session.CharacterInstances["hero"].ResourceCurrent["ammo"].Integer() != tc.ammo {
			t.Fatal("unsafe or empty selection took payment", tc.ammo, err)
		}
	}
	for _, bad := range []string{
		strings.Replace(areaControl, `nearest="actor",ties="random"`, `ties="random"`, 1),
		strings.Replace(areaControl, `floor(stat.ammo.current / 2)`, `result.base`, 1),
		strings.Replace(areaControl, `formula="15"`, `formula="1d20"`, 1),
		strings.Replace(areaControl, `[action.shot]`, "[action.shot]\ncost={ammo=1}", 1),
	} {
		if _, err := ParseRulesetTOML([]byte(bad)); err == nil {
			t.Fatal("unsafe area configuration accepted")
		}
	}
}

// Compare the same circle and target_when on the same actor. The full
// preparation control deliberately omits geometry, favouring the control.
func BenchmarkAreaAdmission(b *testing.B) {
	for _, n := range []int{10, 50, 100} {
		b.Run(fmt.Sprintf("n=%d", n), func(b *testing.B) {
			f := newDiceCommandFixture(b)
			r1Install(b, f, loadWorkingDND(b, f), "ward_mage", "iska")
			sc, ss := f.sceneA, f.session
			placeConditionToken(f, "token-a", "ward_mage", "gm", 50, 60)
			delete(sc.Tokens, "victim")
			var candidates []ActionExecutionRequest
			for i := range n {
				id := fmt.Sprintf("target-%03d", i)
				ch := cloneCharacterInstance(ss.CharacterInstances["iska"])
				ch.ID, ch.Name = id, id
				ss.CharacterInstances[id] = ch
				placeConditionToken(f, id, id, "alice", 70, 60)
				candidates = append(candidates, ActionExecutionRequest{ActionID: "circle_save", CharacterID: "ward_mage", ActorTokenID: "token-a", Target: &ActionInstanceRef{CharacterID: id}, TargetTokenID: id})
			}
			setupConditionMap(f)
			a := audienceForAction(ss, dndPeer(ss, sc, "gm", "token-a"))
			req := ActionExecutionRequest{ActionID: "ward_circle", CharacterID: "ward_mage", ActorTokenID: "token-a", ModeID: "use", Point: &ActionMapPoint{FloorID: firstFloorID(sc), ScenePoint: geom.ScenePoint{X: 70, Y: 60}}}
			b.Run("full", func(b *testing.B) {
				b.ReportAllocs()
				for b.Loop() {
					for _, c := range candidates {
						r := actionExecution{callContext: &actionCallContext{child: true, audience: &a}}
						if err := r.prepare(ss, sc.ID, a.peer.member, c, nil); err != nil {
							b.Fatal(err)
						}
						if err := r.checkTargetAdmission(ss.Ruleset.actionPlans[c.ActionID]); err != nil {
							b.Fatal(err)
						}
					}
				}
			})
			b.Run("area", func(b *testing.B) {
				b.ReportAllocs()
				for b.Loop() {
					r := actionExecution{callContext: &actionCallContext{audience: &a}}
					if err := r.prepare(ss, sc.ID, a.peer.member, req, nil); err != nil {
						b.Fatal(err)
					}
					roster, err := r.selectArea(ss.Ruleset.actionPlans[req.ActionID].areaCall, req)
					if err != nil || len(roster.Targets) != n {
						b.Fatal(roster, err)
					}
				}
			})
		})
	}
}

func TestAreaGroupListeners(t *testing.T) {
	f := newDiceCommandFixture(t)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	ss, sc := f.session, f.sceneA
	r1Install(t, f, loadWorkingDND(t, f), "harpy", "iska")
	placeConditionToken(f, "token-a", "harpy", "gm", 50, 60)
	placeConditionToken(f, "victim", "iska", "alice", 55, 60)
	bandit := placeConditionToken(f, "npc", "bandit", "gm", 60, 60)
	bandit.OwnerIDs = nil
	sc.Tokens[bandit.ID] = bandit
	// A GM or a revoked player in the owner list does not make an NPC a player.
	secondBandit := cloneCharacterInstance(ss.CharacterInstances["bandit"])
	secondBandit.ID = "bandit2"
	ss.CharacterInstances[secondBandit.ID] = secondBandit
	placeConditionToken(f, "npc2", secondBandit.ID, "gm", 65, 60)
	setupConditionMap(f)
	ss.CombatSettings.ActionRollMode = "manual"
	f.rng.values = []int{19, 19, 19}
	req := &ActionExecutionRequest{ActionID: "siren.sing", CharacterID: "harpy", ActorTokenID: "token-a", ModeID: "use"}
	p := checkCommand(t, f, "gm", req, nil)
	if f.rng.next != 2 || p.areaToken() != "victim" {
		t.Fatal("NPC stalled the group", f.rng.next, p.Area)
	}
	reply := checkReply(t, checkViewFor(f, p, "alice"), "target", "")
	if _, err := r1Prepare(f, "bob", nil, reply); err == nil {
		t.Fatal("foreign save")
	}
	placeConditionToken(f, "late", "radan", "bob", 54, 60)
	other := f.sceneB
	mage := sc.Tokens["token-a"]
	mage.ID, mage.CharacterInstanceID, mage.FloorID, mage.LayerID = "mage", "ward_mage", firstFloorID(other), layerIDByKind(other, firstFloorID(other), layerKindTokens)
	other.Tokens[mage.ID] = mage
	other.MapTools.Calibration = sc.MapTools.Calibration
	other.rebuildRuntime()
	setupConditionMap(f)
	second := f
	second.sceneA = other
	independent := checkCommand(t, second, "gm", &ActionExecutionRequest{ActionID: "ward_circle", CharacterID: "ward_mage", ActorTokenID: "mage", ModeID: "use", Point: &ActionMapPoint{FloorID: mage.FloorID, ScenePoint: auraPoint(mage)}}, nil)
	if len(ss.PendingActions) != 2 || independent.SceneID == p.SceneID {
		t.Fatal("other scene blocked")
	}
	f.server.dirty = true
	if err := f.server.saveLocked(); err != nil {
		t.Fatal(err)
	}
	loaded := testServer(t, f.root)
	loaded.mu.Lock()
	defer loaded.mu.Unlock()
	loaded.rollService = f.server.rollService
	ss = loaded.sessions[ss.ID]
	f.server, f.session, f.sceneA = loaded, ss, ss.Scenes[sc.ID]
	done := checkCommand(t, f, "alice", nil, reply)
	if done.Status != "completed" || f.rng.next != 3 || len(ss.CharacterInstances["radan"].TimedEffects) != 0 || ss.PendingActions[independent.ID] == nil {
		t.Fatal(done.Status, f.rng.next)
	}
	retry := &ActionExecutionRequest{CharacterID: "harpy", ActorTokenID: "token-a", ActionID: "siren.listener", ModeID: "use", Target: &ActionInstanceRef{CharacterID: "radan"}, TargetTokenID: "late"}
	if _, err := r1Prepare(f, "gm", retry, nil); err == nil || f.rng.next != 3 {
		t.Fatal("late listener admitted", err)
	}
}

func TestAreaGroupBrowserChoice(t *testing.T) {
	chrome := os.Getenv("ATLAS_CHROME")
	if chrome == "" {
		t.Skip("set ATLAS_CHROME for real browser checks")
	}
	f := newDiceCommandFixture(t)
	f.server.mu.Lock()
	rs := loadWorkingDND(t, f, func(src string) string {
		return editDND(t, src, "action", "ward_circle", func(body map[string]any) {
			step := dndStep(t, body, "circle")
			step["target"], step["count"] = "choose", "1"
		})
	})
	r1Install(t, f, rs, "ward_mage", "radan")
	for _, token := range []Token{placeConditionToken(f, "token-a", "ward_mage", "gm", 350, 200), placeConditionToken(f, "victim", "radan", "alice", 520, 200), placeConditionToken(f, "second", "iska", "alice", 585, 200)} {
		token.Size = 30
		f.sceneA.Tokens[token.ID] = token
	}
	setupConditionMap(f)
	f.sceneA.MapTools.Calibration.MetersPerUnit = .03
	f.session.CombatSettings.ActionRollMode = "automatic"
	r1Resource(f, "radan", "heroic", 0)
	r1Resource(f, "radan", "hp", 10)
	r1Resource(f, "iska", "hp", 10)
	f.rng.values = []int{2, 4, 0}
	f.server.mu.Unlock()
	gm, _, closeGM := openRulesetBrowser(t, chrome, f.host.URL, f.gm)
	defer closeGM()
	run, capture := impactBrowserTools(t)
	run(gm, impactBrowserSetup+`
 await select('Маг рубежа');
 await action('ward_circle','Атаки');
 window.dispatchEvent(new Event('pagehide'));
 await pick(520,200);
 await wait(()=>q('.character-action-target-prompt').hidden,'chosen');
 await click('#characterClose');
 const selectButton=()=>[...document.querySelectorAll('.action-progress-controls button')].find(b=>b.offsetWidth&&!b.disabled&&b.innerText.includes('выбрать цель'));
 const card=(await wait(selectButton,'choose participant')).closest('.action-progress-card');
 if(q('#characterPanel').checkVisibility()||card.innerText.split('Кислотный круг').length!==2)throw Error(card.innerText);
 for(const label of ['Маг рубежа','без затрат','Без ответа'])if(!card.innerText.includes(label))throw Error(card.innerText);
 window.selectAreaButton=selectButton;
 `)
	capture(gm, "circle-request")
	run(gm, `
 const {q,pick,wait}=window.impactUI;
 window.selectAreaButton().click();
 await wait(()=>q('.character-action-target-prompt')?.innerText.includes('исходной области'),'target inside');
 await pick(350,200);
 await wait(()=>q('.character-action-target-prompt')?.innerText.includes('вне исходного списка'),'outside');
 `)
	capture(gm, "circle-choice")
	run(gm, `
 const {q,pick,wait}=window.impactUI;
 await pick(520,200);
 await wait(()=>q('.character-action-target-prompt').hidden,'done');
 await wait(()=>![...document.querySelectorAll('.action-progress-controls button')].some(b=>b.innerText.includes('выбрать цель')),'finished');
 `)
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	if len(f.session.PendingActions) != 0 || f.rng.next != 3 || f.session.CharacterInstances["radan"].ResourceCurrent["hp"].Integer() != 2 || f.session.CharacterInstances["iska"].ResourceCurrent["hp"].Integer() != 10 {
		t.Fatal("manual choice failed", f.rng.next)
	}
}

func TestAreaGroupBrowserTerrain(t *testing.T) {
	testAreaTerrainBrowser(t, areaForm{}, 300)
}

func TestAreaShapesSquareBrowserTerrain(t *testing.T) {
	testAreaTerrainBrowser(t, areaForm{Shape: "square"}, 345)
}

func testAreaTerrainBrowser(t *testing.T, form areaForm, zoneY float64) {
	t.Helper()
	chrome := os.Getenv("ATLAS_CHROME")
	if chrome == "" {
		t.Skip("set ATLAS_CHROME for real browser checks")
	}
	f := newDiceCommandFixture(t)
	f.server.mu.Lock()
	r1Install(t, f, loadWorkingDND(t, f, func(src string) string { return src + areaTerrain }), "radan", "iska")
	sc := f.sceneA
	runner := placeConditionToken(f, "token-a", "radan", "alice", 300, 300)
	runner.Size = 48
	sc.Tokens[runner.ID] = runner
	placeConditionToken(f, "victim", "iska", "bob", 100, 300)
	setupConditionMap(f)
	dndStartCombat(t, f)
	sc.MapTools.Calibration.MetersPerUnit = .02
	sc.MapTools.Calibration.CellSize = 50
	for i, x := range []float64{425, 475} {
		sc.Areas = append(sc.Areas, AreaEffect{ID: fmt.Sprintf("zone%d", i), areaForm: form, FloorID: runner.FloorID, Center: geom.ScenePoint{X: x, Y: zoneY}, RadiusMeters: 1, EffectID: "mud", RemainingMS: -1, Visible: true, Color: "#e4bf70", AreaSpatial: AreaSpatial{PublicPreview: true}})
	}
	f.server.mu.Unlock()
	player, _, closePlayer := openRulesetBrowser(t, chrome, f.host.URL, f.alice)
	defer closePlayer()
	run, capture := impactBrowserTools(t)
	run(player, impactBrowserSetup+`
 await wait(()=>q('.combat-hud-mode')?.textContent.includes('Бой'),'combat');
 await click('.combat-hud-find');
 await new Promise(resolve=>setTimeout(resolve,350));
 window.dispatchEvent(new Event('pagehide'));
 `)
	var point struct{ X, Y, Scale float64 }
	if err := json.Unmarshal(player.eval(`(()=>{const rect=document.querySelector('#board').getBoundingClientRect();
 const view=JSON.parse(localStorage.getItem(Object.keys(localStorage).find(k=>k.startsWith('atlas-viewport-v1/'))));
 return {X:rect.left+document.querySelector('#workspace').getBoundingClientRect().width/2,Y:rect.top+rect.height/2,Scale:view.scale}})()`), &point); err != nil {
		t.Fatal(err)
	}
	mouse := func(kind string, offset float64, buttons int) {
		player.call("Input.dispatchMouseEvent", map[string]any{"type": kind, "x": point.X + offset*point.Scale, "y": point.Y, "button": "left", "buttons": buttons, "clickCount": 1})
	}
	mouse("mousePressed", 0, 1)
	mouse("mouseMoved", 300, 1)
	run(player, `const {q,wait}=window.impactUI;await wait(()=>q('.combat-movement-guide:not([hidden])')?.textContent.includes('Стоимость движения')&&document.body.innerText.includes('0,144 м'),'price');`)
	capture(player, "terrain-"+form.Shape)
	mouse("mouseReleased", 300, 0)
	for i := 0; i < 60; i++ {
		f.server.mu.Lock()
		x, remaining := sc.Tokens[runner.ID].X, f.session.CharacterInstances["radan"].ResourceCurrent["movement"].Integer()
		f.server.mu.Unlock()
		if x != runner.X {
			if math.Abs(x-600) > .001 || remaining != 144 {
				t.Fatal(x, remaining)
			}
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("move not committed")
}

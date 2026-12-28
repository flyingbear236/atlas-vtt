package server

import (
	"fmt"
	"os"
	"strings"
	"testing"

	geom "planar/internal/geometry"
)

func TestBrowserTargetPicker(t *testing.T) {
	chrome := os.Getenv("ATLAS_CHROME")
	if chrome == "" {
		t.Skip("set ATLAS_CHROME for real browser checks")
	}
	f := newDiceCommandFixture(t)
	f.server.mu.Lock()
	s, ss, sc := f.server, f.session, f.sceneA
	rules := strings.Replace(pickerRules, "[action.pick]", "[action.pick]\ncost_scope='always'\ncost={hp=1}", 1)
	r1Install(t, f, r1Import(t, rules), "hero", "other")
	ss.ResourceOverlays = []ResourceOverlayConfig{{StatID: "hp", Enabled: true, Position: "top", Slot: 1, Color: "#00ff00", Mode: "bar"}}
	sc.ObstacleSettings.SpatialActions = true
	sc.ObstacleSettings.FieldOfView = false
	placeConditionToken(f, "victim", "other", "bob", 550, 200)
	for id, x := range map[string]float64{"token-a": 350, "victim": 550} {
		token := sc.Tokens[id]
		token.X, token.Y, token.Size = x, 200, 30
		sc.Tokens[id] = token
	}
	setupConditionMap(f)
	sc.MapTools.Calibration.MetersPerUnit = .025
	bonus := []string{"extend"}
	sc.Areas = []AreaEffect{{ID: "field", FloorID: firstFloorID(sc), Center: geom.ScenePoint{X: 510, Y: 200}, RadiusMeters: .4, Manual: true, Color: "#ff0000", EffectID: "extend", RemainingMS: -1}}
	sc.Areas[0].ActorEffects = &bonus
	f.rng.values = []int{0, 1, 2, 3, 4, 5, 6}
	save := func() {
		t.Helper()
		if err := s.saveLocked(); err != nil {
			s.mu.Unlock()
			t.Fatal(err)
		}
	}
	save()
	f.server.mu.Unlock()

	page, _, closeBrowser := openRulesetBrowser(t, chrome, f.host.URL, f.alice)
	defer closeBrowser()
	run, _ := impactBrowserTools(t)
	run(page, `
 const admissions=[],checks=[],executions=[],acks=[],events=[],send=WebSocket.prototype.send;
 WebSocket.prototype.send=function(data){
  if(typeof data==='string'){
   const msg=JSON.parse(data);
   if(msg.type==='actionExecute')executions.push(msg);
   if(msg.type==='actionTargets')checks.push(msg.tokenId);
  }
  if(!this.watched){
   this.watched=true;
   this.addEventListener('message',e=>{
    if(typeof e.data==='string'){
     const msg=JSON.parse(e.data);
     if(msg.type==='actionTargets')admissions.push(msg);
     if(msg.type==='ack')acks.push(msg);
     events.push(msg);
    }
   });
  }
  return send.call(this,data);
 };
`+conditionBrowserSetup+`
 await select('Hero');
 window.openPick=async (allowed,meters=3)=>{
  const index=admissions.length;
  await action('pick','');
  window.dispatchEvent(new Event('pagehide')); // flush the centered viewport used by pick()
  const reply=await wait(()=>admissions[index],'admission');
  if(checks[index]||reply.rangeMeters!==meters||reply.targets?.some(t=>t.tokenId==='victim')!==allowed)throw Error(JSON.stringify(reply));
 };
 window.afterChange=async (kind,id)=>{
  await wait(()=>events.some(m=>m.type===kind&&(m.id===id||m.characterId===id)),'update '+kind+' '+id+' '+events.map(m=>m.type));
  events.length=0;
  await new Promise(done=>setTimeout(done,250));
 };
 const hover=async x=>{
  const view=await wait(()=>JSON.parse(localStorage.getItem(Object.keys(localStorage).find(k=>k.startsWith('atlas-viewport-v1/')))),'viewport');
  const board=q('#board'),rect=board.getBoundingClientRect();
  const clientX=rect.left+q('#workspace').getBoundingClientRect().width/2+(x-view.cx)*view.scale;
  const clientY=rect.top+rect.height/2+(200-view.cy)*view.scale;
  board.dispatchEvent(new PointerEvent('pointermove',{bubbles:true,pointerId:++pointer,clientX,clientY}));
  const guide=await wait(()=>q('.combat-movement-guide:not([hidden])'),'aim');
  await new Promise(done=>requestAnimationFrame(()=>requestAnimationFrame(done)));
  return guide;
 };
 window.aimAt=async(x,expected)=>{
  if(q('.character-action-target-prompt').hidden)throw Error('closed on update');
  const count=checks.length,guide=await hover(x);
  const color=guide.querySelector('svg').getAttribute('color');
  const hint=q('.character-action-target-prompt').innerText;
  if(checks.length!==count||checks.filter(id=>!id).length!==executions.length+1)throw Error('unexpected admission requests '+JSON.stringify(checks));
  if(!(Number(guide.querySelector('svg>circle').getAttribute('r'))>0))throw Error('missed token '+x+' '+guide.querySelector('svg').outerHTML.slice(0,800));
  if(expected==='valid'&&(guide.innerText.includes('Цель')||guide.innerText.includes('при выборе')||color==='#f29c91')||
     expected==='denied'&&color!=='#f29c91'||
     expected==='changed'&&(color!=='#efc581'||!guide.innerText.includes('при выборе')))throw Error(expected+' '+x+' '+color+' '+guide.innerText+' '+hint);
  events.length=0;
 };
 window.shoot=async(x,success,recheck=true)=>{
  const sent=executions.length,index=admissions.length;
  await pick(x,200);
  if(recheck){
   const reply=await wait(()=>admissions[index],'missing single check '+q('.character-action-target-prompt').innerText);
   if(checks[index]!=='victim'||reply.targets?.some(t=>t.tokenId==='victim')!==success)throw Error(JSON.stringify(reply));
  }
  if(success){
   const cmd=await wait(()=>executions[sent],'execution');
   const ack=await wait(()=>acks.find(m=>m.seq===cmd.seq&&m.client===cmd.client),'ack');
   if(ack.error||cmd.action.targetTokenId!=='victim')throw Error(JSON.stringify(ack));
  }else if(q('.character-action-target-prompt').hidden||executions.length!==sent)throw Error('rejection');
  if(checks.length!==index+Number(recheck))throw Error('extra check');
  events.length=0;
 };
 await openPick(true);
 await aimAt(550,'valid');
 await shoot(550,true,false);
 `)
	checkCost := func(count int) {
		t.Helper()
		s.mu.Lock()
		defer s.mu.Unlock()
		if got := ss.CharacterInstances["hero"].ResourceCurrent["hp"].Integer(); f.rng.next != count || got != int64(10-count) {
			t.Fatalf("after %d successes: %d rolls, hp=%d", count, f.rng.next, got)
		}
	}
	move := func(id string, x float64) {
		t.Helper()
		s.mu.Lock()
		old := sc.Tokens[id]
		next := old
		next.X = x
		sc.Tokens[id] = next
		sc.Revision++
		sc.applyTokenRuntimeChange(old, true, next, true)
		save()
		s.publish(ss, sc.ID, "move", old, true, next)
		s.mu.Unlock()
		run(page, fmt.Sprintf("await afterChange('move',%q)", id))
	}
	change := func(id string, on bool) {
		t.Helper()
		s.mu.Lock()
		if id == "hero" {
			hero := ss.CharacterInstances[id]
			hero.TimedEffects = nil
			if on {
				hero.TimedEffects = []TimedEffect{{ID: "bonus", EffectID: "extend", Source: ActionInstanceRef{CharacterID: id}, Recipient: id, RemainingMS: 60000}}
			}
			ss.CharacterInstances[id] = hero
		} else if on {
			r1Resource(f, id, "hp", 10)
		} else {
			r1Resource(f, id, "hp", 0)
		}
		ss.CharacterRevision++
		save()
		changed := map[string]bool{id: false}
		s.refreshCharacterWatches(ss, changed, false)
		s.publishCharacterDisplayChanged(ss, changed)
		s.mu.Unlock()
		run(page, fmt.Sprintf("await afterChange('characterDisplayChanged',%q)", id))
	}
	checkCost(1)
	move("victim", 630)
	run(page, `await openPick(false);await aimAt(630,'denied')`)
	checkCost(1)
	move("victim", 430)
	run(page, `await aimAt(430,'changed');await shoot(430,true)`)
	checkCost(2)
	run(page, `await openPick(true);await aimAt(430,'valid')`)
	move("victim", 630)
	run(page, `await aimAt(630,'changed');await shoot(630,false)`)
	checkCost(2)
	move("victim", 430)
	run(page, `await aimAt(430,'changed');await shoot(430,true)`)
	checkCost(3)
	run(page, `await openPick(true);await aimAt(430,'valid')`)
	move("token-a", 230)
	run(page, `await aimAt(430,'changed');await shoot(430,false)`)
	checkCost(3)
	change("hero", true)
	run(page, `await aimAt(430,'changed');await shoot(430,true)`)
	checkCost(4)
	run(page, `await openPick(true,6);await aimAt(430,'valid')`)
	change("hero", false)
	run(page, `await aimAt(430,'changed');await shoot(430,false)`)
	checkCost(4)
	move("victim", 310)
	run(page, `await aimAt(310,'changed');await shoot(310,true)`)
	checkCost(5)
	run(page, `await openPick(true);await aimAt(310,'valid')`)
	change("other", false)
	run(page, `await aimAt(310,'changed');await shoot(310,false)`)
	checkCost(5)
	change("other", true)
	run(page, `await aimAt(310,'changed');await shoot(310,true)`)
	checkCost(6)
	change("other", false)
	run(page, `await openPick(false);await aimAt(310,'denied')`)
	change("other", true)
	run(page, `await aimAt(310,'changed');await shoot(310,true)`)
	checkCost(7)
}

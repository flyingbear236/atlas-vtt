import assert from 'node:assert/strict';
import {test} from 'node:test';
import {runInNewContext} from 'node:vm';
import {trafficData,trafficHTML} from './npc-traffic.js';
import {NPCRecording,npcReportText} from './npc-recording.js';

function pack(legs){
 const buffer=Buffer.alloc(legs.length*40);
 legs.forEach((leg,i)=>leg.forEach((v,j)=>buffer.writeDoubleLE(v,40*i+8*j)));
 return buffer.toString('base64');
}
function fixture(){
 // 0→1 open, 1→0 blocked, 1→2 open, 2→0 open. All other pairs untested.
 const matrix=Buffer.alloc(8);
 for(const [k,v] of [[1,2],[3,1],[5,2],[6,2]])matrix[k>>2]|=v<<((k&3)*2);
 return {nodes:[{x:0,y:0},{x:10,y:0},{x:10,y:10}],matrix2bit:matrix.toString('base64'),
  edges:[[0,1,3,2],[1,2,1,0]],legsF64LE:pack([[0,0,10,0,4],[0,0,10,0,8],[10,10,5,5,2]]),
  zones:[{bounds:{left:1,top:2,right:3,bottom:4},planned:0,attempts:1}],walls:[[0,0,0,10,0]]};
}

test('links preserve direction and distinguish choices, shortcuts, walks and unknowns',()=>{
 const {summary:s,local,grid}=trafficData(fixture());
 assert.deepEqual([s.open,s.blocked,s.unknown,s.unusedBySearch,s.unused],[3,1,2,1,1]);
 assert.deepEqual([s.raw.total,s.planned.total,s.walked.total],[4,2,2]);
 assert.equal(s.walked.top[0].walked,2);
 assert.deepEqual(local.map(e=>[e.i,e.j]),[[2,0]]);
 assert.ok(Math.abs(grid.reduce((a,b)=>a+b,0)-20-Math.sqrt(50))<1e-8);
});

test('packed matrix preserves the last row of a 1070-node floor across word boundaries',()=>{
 const n=1070,nodes=Array.from({length:n},(_,x)=>({x,y:0}));
 const matrix=Buffer.alloc(Math.ceil(n*n/32)*8);
 for(const [k,v] of [[31,1],[32,2],[n*n-2,2]])matrix[k>>2]|=v<<((k&3)*2);
 const {summary:s,local}=trafficData({nodes,matrix2bit:matrix.toString('base64'),edges:[[0,32,1,1]]});
 assert.deepEqual([s.open,s.blocked,s.unknown],[2,1,n*(n-1)-3]);
 assert.deepEqual(local.map(e=>[e.i,e.j]),[[1069,1068]]);
});

test('distance is independent of sampling, speed and direction, including negative coordinates',()=>{
 const grid=legs=>trafficData({legsF64LE:pack(legs)}).grid;
 const a=grid([[-10,1,10,1,1]]),b=grid([[10,1,3,1,5],[3,1,-10,1,9]]);
 for(let i=0;i<a.length;i++)assert.ok(Math.abs(a[i]-b[i])<1e-9);
 assert.equal(trafficData({}).summary.legs,0);
 assert.equal(trafficData({geometryChanged:true,graphLimited:true,legsLimited:true}).summary.warnings.length,5);
});

test('standalone map runs without app state and renders each layer',()=>{
 const data={...fixture(),dummy:'</script><img src=x>'};
 const html=trafficHTML(data);
 assert.ok(!html.includes('<img'));
 const elements={},ctx=new Proxy({},{get:()=>()=>{}});
 const document={getElementById:id=>elements[id]??={checked:true,value:'heat',clientWidth:800,clientHeight:600,getContext:()=>ctx}};
 document.getElementById('data').textContent=html.match(/id="data">([\s\S]*?)<\/script>/)[1];
 const callbacks=[];
 runInNewContext(html.match(/<script>([\s\S]*?)<\/script>/)[1],{document,window:{},atob,requestAnimationFrame:cb=>callbacks.push(cb)});
 for(const layer of ['legs','raw','planned','walked','quiet','heat']){
  elements.layer.value=layer;
  elements.layer.onchange();
  callbacks.shift()();
  elements.map.onpointermove({offsetX:400,offsetY:27});
  if(layer==='raw')assert.match(elements.pos.textContent,/0 → 1  ×3/);
  assert.ok(elements.guide.textContent);
 }
 assert.equal(elements.edges.textContent,'3');
});

test('routing counters remain available without recording map coordinates',()=>{
 const report={elapsedSeconds:5,measuredZoneResamples:17,measuredGoalRejects:13,measuredRegionRejects:7,
  measuredTrips:5,measuredTripLegs:17,measuredFarLinks:4,measuredRetainedTurns:1,measuredBusyLegs:6,
  measuredSearchUS:2345,measuredEdgeChecks:81,measuredCacheHits:101,measuredWidenings:0,
  measuredBudgetStops:3,measuredOffsetPaths:23,measuredRoundedTurns:31,measuredOffsetChecks:89};
 const header=npcReportText(report,[]).split('Сводка (JSON)')[0];
 assert.match(header,/Новая точка в зоне  17 .*до поиска  13/);
 assert.match(header,/Раздельные области при поиске  7 .*бюджет поиска  3/);
 assert.match(header,/Путей со смещением  23 .*Скруглений  31 .*отрезков  89/);
 assert.match(header,/Принято маршрутов  5 .*на маршрут  3\.40/);
 assert.match(header,/Дальних связей A\*  4 .*поворотов  1 .*ячейкам  6/);
 assert.match(header,/Время поиска, мс  2\.3 .*Проверок  81/);
 assert.doesNotMatch(header,/Карта движения/);
});

test('coordinates are opt-in, included just once in TXT and absent from periodic samples',()=>{
 const sent=[];
 const monitor={manager:{getState:()=>({})},startRecording(){},text:()=>''};
 const recorder=new NPCRecording({mount:{querySelector:()=>({})},monitor,scene:()=>'sc',send:c=>sent.push(c),fov:{}});
 recorder.request();
 assert.equal(sent[0].npcTraffic,undefined);
 recorder.traffic.checked=true;
 recorder.request();
 assert.equal(sent[1].npcTraffic,true);
 recorder.receive({type:'npcRecording',phase:'started'},0);
 recorder.receive({type:'npcRecording',phase:'stopped',report:{elapsedSeconds:1,traffic:fixture()}},1);
 assert.equal(recorder.map.hidden,false);
 assert.equal(recorder.traffic.checked,false);
 assert.equal(recorder.samples[0].traffic,undefined);
 const txt=npcReportText(recorder.report,recorder.samples);
 assert.equal(txt.split('legsF64LE"').length,2);
 assert.match(txt,/trafficSummary/);
});

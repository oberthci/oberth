import {readFile} from 'node:fs/promises';
import vm from 'node:vm';
import assert from 'node:assert/strict';
import {test} from 'node:test';

const ui = new URL('../../internal/api/ui/',import.meta.url);
const source = await readFile(new URL('run.js',ui),'utf8');
const app = await readFile(new URL('app.js',ui),'utf8');
const h = (tag,attrs={},...children) => ({
 tag, attrs, children:children.flat(Infinity).filter(n=>n!=null && n!==false), classList:{add(){}},
 append(...nodes){this.children.push(...nodes);},
 get textContent(){return this.children.map(n=>typeof n==='object'?n.textContent:String(n)).join('');}
});
const nodes = n => typeof n==='object' ? [n,...n.children.flatMap(nodes)] : [];
const iso = time => '2026-12-20T'+time+'Z';
const now = Date.parse(iso('19:02:04'));
const first = {step:'build',node_id:'first',pod_uid:'pod',hold_generation:1,held_since:iso('18:52:13'),
 end:iso('19:22:45'),actionable:true,hold_reason:'held; no agent waiting; ends 19:22 UTC'};
const repair = {actor:'repair-account',label:'repair-helper',working:true,told_at:iso('18:52:17'),expected_at:iso('19:07:19'),
 actions:{looked:iso('18:52:18'),claimed:iso('18:52:19'),exec:iso('18:52:33')}};
const context = () => {
 const box = {h, plainReason: String, notEvidence:()=>false, button:label=>h('button',{},label),
  action:label=>h('button',{},label), Date:class extends Date {static now(){return now;}}};
 vm.createContext(box);
 vm.runInContext(app.slice(app.indexOf('function duration('),app.indexOf('function refreshTimes('))+source,box);
 return box;
};
const step = {plan_path:'build',name:'Build',status:'held',started_at:iso('18:46:17'), display_reason:'held for a fix',
 attempt_count:1,attempts:[{node_id:'first'}]};
const render = (box,selected,holds,holdEnds=[],logAttempt) => h('main',{},box.stepHeader(selected,
 {run:{id:'12345678',held:holds.length>0,steps:[selected]},holds,holdEnds,logAttempt}));
const labels = root => nodes(root).filter(n=>n.attrs.class?.startsWith('hold-event ')).map(n=>n.children[2].textContent);

test('hold reason keeps server words for nobody, told, working, ended session and ended hold',()=>{
 const box = context();
 const fresh = render(box,step,[first]);
 assert.deepEqual(labels(fresh),['started','failed, kept open for repair','now','closes by itself if nobody goes on']);
 assert.doesNotMatch(fresh.textContent,/UTC|sec left|assist window/);
 const told = render(box,step,[{...first,participants:[{...repair,actions:{},working:false}]}]);
 assert.ok(labels(told).includes('repair-helper told'));
 const resumed = render(box,{...step,status:'failed'},[],[{...first,participants:[repair],at:iso('18:55:00'),outcome:'resumed, failed'}]);
 assert.equal(labels(resumed).at(-1),'resumed, then failed');
 assert.ok(!labels(resumed).some(label=>/^(closes by itself|estimated end passed|now)/.test(label)));
 const older = render(box,{...step,attempt_count:2,attempts:[{node_id:'first'},{node_id:'second'}]},
  [{...first,node_id:'second'}],[{...first,at:iso('18:55:00'),outcome:'released'}],0);
 assert.equal(labels(older).at(-1),'hold released');
 assert.ok(!labels(older).includes('started')&&!labels(older).includes('now'));
});

test('hold header measures run time and the current hold from held_since',()=>{
 const box = context();
 const facts = root => nodes(root).find(n=>n.attrs.class==='hold-duration-facts').textContent;
 assert.equal(facts(render(box,step,[first])),'ran 5m 56s · held 9m 51s');
 const previous = {...first,at:iso('18:58:31'),outcome:'resumed, failed'};
 const again = {...first,held_since:iso('18:59:28'),hold_generation:2};
 const root = render(box,step,[again],[previous]);
 assert.equal(facts(root),'ran 6m 53s · held 2m 36s');
 assert.deepEqual(labels(root),['started','failed, kept open for repair','resumed',
  'failed, kept open for repair','now','closes by itself if nobody goes on']);
});

test('a resume says who resumed and leaves the result to its own time',()=>{
 const box = context(), at = iso('18:55:00'), finished_at = iso('18:56:10');
 const end = {...first,participants:[{...repair,actions:{...repair.actions,resumed:at}}],at,outcome:'resumed, passed'};
 const rows = ends => nodes(render(box,{...step,status:'passed',finished_at},[],ends)).filter(n=>n.attrs.class?.startsWith('hold-event '))
  .map(n=>n.children[2].textContent);
 assert.deepEqual(rows([end]).slice(-2),['resumed by repair-helper','passed']);
 assert.ok(!rows([end]).some(text=>text.includes('requested resume')));
 const two = {...end,participants:[...end.participants,{...repair,actor:'other',label:'other-helper',actions:{resumed:at}}]};
 for (const unsure of [two,{...end,refusal_count:1}]) {
  assert.ok(rows([unsure]).includes('resumed')&&rows([unsure]).includes('repair-helper requested resume'));
 }
 const released = {...first,participants:[{...repair,actions:{released:at}}],at,outcome:'released'};
 assert.equal(rows([released]).at(-1),'hold released by repair-helper');
 assert.equal(rows([{...first,at,outcome:'failed'}]).at(-1),'hold lost');
});

test('hold timeline puts elapsed estimates above now and coalesces repeated lookers',()=>{
 const box = context();
 const duplicate = {...repair,working:false,told_at:null,actions:{looked:iso('18:54:01')}};
 const hold = {...first,participants:[repair,duplicate]};
 const upcoming = box.holdTimelineEvents(step.started_at,hold,[],now);
 assert.deepEqual(Array.from(upcoming.planned, row=>row.text),
  ['done, as estimated by repair-helper','closes by itself if nobody goes on']);
 assert.equal(upcoming.past.filter(row=>row.text==='repair-helper looked').length,1);
 const passed = box.holdTimelineEvents(step.started_at,hold,[],Date.parse(iso('19:09:25')));
 assert.equal(passed.past.at(-1).text,'estimated end passed');
 assert.equal(passed.planned.length,1);
 const takeover = {...repair,actor:'another-account',label:'another-helper',actions:{claimed:iso('18:58:00')}};
 const handedOff = render(box,step,[{...first,participants:[{...repair,ended_at:iso('18:57:30')},takeover]}]);
 assert.ok(labels(handedOff).includes('another-helper took over'));
});

test('hold timeline keeps an end and stops planning when the clock is missing or paused',()=>{
 const box = context();
 for(const hold of [{...first,end:undefined,open_by:first.end},{...first,ttl_paused:true}])
  assert.deepEqual(labels(render(box,step,[hold])).slice(-1),['now']);
 for(const outcome of ['released','expired','cancelled','resumed'])
  assert.match(labels(render(box,{...step,status:'failed'},[],[{...first,at:iso('19:00:00'),outcome}])).at(-1),new RegExp(outcome));
});

test('run hold history follows full end pages and keeps the live snapshot',async()=>{
 const box = context();
 vm.runInContext(await readFile(new URL('run-views.js',ui),'utf8'),box);
 const ends = Array.from({length:32},(_,i)=>({...first,hold_generation:i+1,outcome:'resumed'}));
 const latest = {...ends[0],hold_generation:33,outcome:'released'};
 const calls = [];
 box.call = async (name,args) => {
  calls.push([name,args.hold_end_cursor]);
  return args.hold_end_cursor ? {holds:[],hold_ends:[latest],hold_end_cursor:98} :
   {holds:[first],hold_ends:ends,hold_end_cursor:94};
 };
 const page = await box.runHoldPage('run',new AbortController().signal);
 assert.deepEqual(calls,[['run_hold_list',undefined],['run_hold_list',94]]);
 assert.equal(page.hold_ends.length,33);
 assert.equal(page.hold_ends.at(-1),latest);
 assert.equal(page.holds[0],first);
});

test('hold timeline distinguishes failure from the first offer after an outage',()=>{
 const box = context(), root = render(box,step,[{...first,offered_at:iso('19:01:13')}]);
 assert.ok(labels(root).includes('failed, kept open for repair'));
 assert.ok(labels(root).includes('first offered for repair'));
 const events = nodes(root).filter(n=>n.attrs.class?.startsWith('hold-event '));
 assert.ok(events.some(n=>n.children[0].textContent===box.holdClockTime(Date.parse(iso('18:52:13')))&&n.textContent.includes('failed')));
 assert.ok(events.some(n=>n.children[0].textContent===box.holdClockTime(Date.parse(iso('19:01:13')))&&n.textContent.includes('first offered')));
});

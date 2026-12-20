import {fixtureIssueCounts} from './workspace-fixture.mjs';
import {uiSource} from '../test-support/ui-source.mjs';
import {readFile} from 'node:fs/promises';
import vm from 'node:vm';
import assert from 'node:assert/strict';
function element(tag,attrs={}) {return {tag,attrs,children:[],style:{setProperty(k,v){this[k]=v;}},get firstChild(){return this.children[0]},setAttribute(key,value){this.attrs[key]=value},addEventListener(){},append(...nodes){this.children.push(...nodes)},replaceChildren(...nodes){this.children=nodes},get textContent(){return this.children.map(x=>typeof x==='object'?x.textContent:String(x)).join('')}};}
const glyph={cloneNode:()=>({...element('svg'),querySelector:()=>({setAttribute(){}})})};
const box={URLSearchParams,upstreamURL:path=>path,document:{createElement:element,querySelector:()=>({content:{firstElementChild:glyph}})},main:element('main'),location:{search:'?working=true'},fullTime:x=>x,
 params:values=>new URLSearchParams(Object.entries(values).filter(([,v])=>v!=null&&v!=='')).toString(),replace:(node,children)=>node.replaceChildren(...children),button:()=>element('button'),get:async()=>({}),empty:()=>element('empty'),hasViewFilters:()=>true,copy:{}};
box.statusGlossary={};box.statusInfo=()=>null;box.tabGlossary=()=>null;vm.createContext(box);
const source=uiSource;
const app=await source('app.js');vm.runInContext(app.slice(app.indexOf('function h('),app.indexOf('\nfunction detail(')),box);
vm.runInContext(app.slice(app.indexOf('function time('),app.indexOf('function fullTimes(')),box);
const countTextStart=app.indexOf('function countText(');
vm.runInContext(app.slice(countTextStart,app.indexOf('\n',countTextStart)),box);
for(const name of ['issue-data.js','issue-views.js','issues.js','milestones.js'])vm.runInContext(await source(name),box);
const now=Date.parse('2026-11-16T20:22:00Z');
const lock={agent:'agent-b',host:'builder',vendor:'chatgpt',owner:'shared',account:'dev*@ex*.com',expires_at:'2026-11-16T20:25:00Z'};
const issue=box.workspaceIssue({id:71,title:'Task',state:'open',view:'working',updated_at:'2026-11-16T20:20:00Z',lock});
const worker=box.holder(issue,now);
assert.equal(worker.textContent,'agent-b@builder · 3m left');
assert.ok(worker.attrs.title.includes('dev*@ex*.com'));
for(const view of ['all','working','review','blocked','idle','merged','backlog','closed']){
 const row=box.issueRow(issue,'',now,view);
 assert.equal(row.children.at(-2).textContent,worker.textContent,view+' must use the same Agent');
 assert.equal(row.children.at(-2).attrs.title,worker.attrs.title);
}
const detail=await readFile(new URL('../../internal/api/ui/issues.js',import.meta.url),'utf8');
assert.equal(detail.match(/pageFact\("Agent", issueAgentFact\(issue, now\)\)/g)?.length,1,'detail draws one Agent fact');
assert.equal(box.issueAgentFact(issue,now).textContent,worker.textContent,'detail keeps the shared holder text');
const [detailWorker,online]=box.issueAgentFact({...issue,agents:{count:2,by_vendor:{chatgpt:2}}},now);
assert.equal(detailWorker.textContent,worker.textContent);
assert.equal(online.textContent,' · 2 agents online');
const bookings=[{agent:'worker-a',host:'runner'},{agent:'worker-b'}];
const labels=rows=>Array.from(box.issueBookingFacts({...issue,agents:{rows}}),row=>row.textContent);
assert.deepEqual(labels(bookings),['worker-a@runner','worker-b']);
assert.deepEqual(labels(bookings.slice(1)),['worker-b']);
assert.deepEqual(labels([]),[]);
for(const source of ['issues.js','issue-views.js'])assert.doesNotMatch(await readFile(new URL('../../internal/api/ui/'+source,import.meta.url),'utf8'),/"(?:Holder|Assignee|Account)"|function (?:agentCell|lockLine|issueWorker)\(/);
for(const prior of [
 {last_worker:{...lock,expires_at:'2026-11-16T17:22:00Z'}},
 {lock:{...lock,ended_at:'2026-11-16T17:22:00Z'}},
 {lock:{...lock,expires_at:'2026-11-16T17:22:00Z'}},
])assert.equal(box.holder(prior,now).textContent,'was agent-b@builder, 3h');
const priorIssue={...issue,lock:null,last_worker:{...lock,ended_at:'2026-11-16T17:22:00Z'}};
for(const view of ['all','working','review','blocked','idle','merged','backlog','closed']) {
 const priorRow=box.issueRow({...priorIssue,work_status:view==='blocked'?'waiting':'',delivery:view==='merged'?'released':'none',released_in:'refs/tags/v0.30.46'},'',now,view);
 assert.ok(!priorRow.children[1].textContent.includes('was agent-b@builder'),'prior Agent must stay out of the title');
 assert.equal(priorRow.children.at(-2).textContent,'was agent-b@builder, 3h',view+' prior Agent belongs in the Agent cell');
}
assert.equal(box.holder({},now).textContent,'—');
assert.equal(box.workChip('closed').textContent,'Closed');
console.log('Shared Agent renderer: live, expired and ended leases, all tabs, account title and one detail fact passed.');

for(const [evidence,expires,expected] of [
 [{run_live:true,run_id:'covering-run',run_state:'held'},'2026-11-16T20:20:00Z','agent-b@builder · live run'],
 [{run_live:false,run_id:'cancelled-run',run_state:'cancelled'},'2026-11-16T20:25:00Z','agent-b@builder · 3m left'],
 [{run_live:true},'2026-11-16T20:25:00Z','agent-b@builder · 3m left'],
 [{run_live:true},'2026-11-16T20:20:00Z','agent-b@builder'],
]){
 const claim={...issue,lock:{...lock,...evidence,expires_at:expires}};
 const row=box.issueRow(claim,'',now,'working').children.at(-2);
 const detail=box.holder(claim,now);
 for(const holder of [row,detail]){
  assert.equal(holder.textContent,expected);
  assert.equal(holder.attrs.title.includes('live run'),!!(evidence.run_live && evidence.run_id));
  assert.ok(holder.attrs.title.includes('unverified'));
  assert.doesNotMatch(holder.attrs.class,/muted/);
 }
}
assert.equal(fixtureIssueCounts([
 {lock:{...lock,agent:'',host:'node-a'}},
 {lock:{...lock,agent:lock.owner,host:'node-b'}},
 {lock:{...lock,agent:lock.owner,host:'node-b',owner:'another'}},
 {lock:{...lock,agent:'helper-a',host:'node-a'}},
 {lock:{...lock,agent:'ended',ended_at:'2026-11-16T20:21:00Z'}},
]).agents,3);

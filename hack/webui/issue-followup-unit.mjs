import {uiSource} from '../test-support/ui-source.mjs';
import vm from 'node:vm';
import assert from 'node:assert/strict';
import {test} from 'node:test';
const source=uiSource;
const node=(tag,attrs={},...children)=>({tag,attrs,children:children.flat().filter(x=>x!=null),style:{setProperty(k,v){this[k]=v;}},append(...nodes){this.children.push(...nodes);},replaceChildren(...nodes){this.children=nodes;}});
const textContent=n=>n&&typeof n==='object'?(n.children||[]).map(textContent).join(''):String(n??'');
async function context(){const box={URLSearchParams,document:{createDocumentFragment:()=>node("fragment")},location:{search:'',pathname:'/issues'},h:node,main:node('main'),number:String,params:v=>new URLSearchParams(Object.entries(v).filter(([,v])=>v!=null&&v!=='')).toString(),vendorName:{other:'Other'},fullTime:String,time:String,empty:words=>node("p",{},...words),visibleIssue:()=>true};box.statusGlossary={};box.statusInfo=()=>null;box.tabGlossary=()=>null;vm.createContext(box);for(const file of ['issue-data.js','issue-views.js','milestones.js','issues.js','jump.js'])vm.runInContext(await source(file),box);return box;}
test('detail uses milestone context from the issue without an aggregate read',async()=>{
 for(const milestone of [undefined,7]) {
  const box=await context();let calls=0;
  box.readWorkspaceIssue=async()=>({id:1,title:'Ready issue',kind:'manual',state:'open',status:'backlog',code:{},milestone,milestone_summary:milestone?{id:7,title:'Plan',counts:{open:1,closed:0,views:{backlog:1}}}:null,activityRows:[],occurrences:1});
  box.readIssuePage=async()=>{calls++;throw Error('aggregate must not be read');};
  const view={controller:new AbortController()};box.issueScreen(view,1);await view.read();
  assert.equal(calls,0);assert.match(JSON.stringify(box.main),/Ready issue/);if(milestone){assert.match(JSON.stringify(box.main),/Plan/);assert.match(JSON.stringify(box.main),/0\/1/,'detail fraction reads the server views');}
 }
});
test('workspace lease counts select working independently of stale and active counts',async()=>{
 const box=await context();assert.equal(box.issueViewCount({views:{working:60},working:60,open:400,idle:340},'working'),60);
});
test('working rows use one server selection for arbitrary stale stretches and cursors',async()=>{
 const box=await context(),calls=[];box.readIssuePage=async q=>{calls.push(q);return {issues:[{id:1,view:'working'}],total:1,offset:50};};
 for(const choice of [{},{before:10},{after:1}]){calls.length=0;const page=await box.readIssueView(choice,'working');assert.equal(calls.length,1);assert.equal(calls[0].view,'working');assert.equal(Object.hasOwn(calls[0],'work_status'),false);assert.equal(Object.hasOwn(calls[0],'stale'),false);assert.equal(page.total,1);assert.equal(page.offset,50);}
});
test('repository jump preserves its page and search return view follows explicit navigation',async()=>{
 const box=await context();box.visibleRepo=()=>true;vm.runInContext('jumpRepos=[{repo:"origin/team/api"}]',box);
 for(const page of ['issues','runs','repos','status']){const result=box.jumpSuggestions('api',{jumpData:{choice:{view:'working'}}},page).find(o=>o.kind==='repo');assert.equal(result.href,page==='issues'?'/issues?view=working&repo=origin%2Fteam%2Fapi':'/runs?repos=origin%2Fteam%2Fapi');}
 let url=new URL(box.issueViewURL({view:'all',query:'test',returnView:'working'},{view:'blocked'}),'http://test');assert.equal(url.searchParams.get('returnView'),'blocked');
 url=new URL(box.issueViewURL({view:'blocked',query:null,returnView:'working'}),'http://test');assert.equal(url.searchParams.has('returnView'),false);
});
test('group issue and agent counts consistently describe this page; presence is singular',async()=>{
 const box=await context();box.issueRow=()=>node('row');
 const group=box.groupIssues({issues:[{id:1,milestone:7,lock:{owner:'one'}}],total:400,milestones:[{id:7,title:'Plan',state:'open',counts:{working:400,views:{working:400}}}]},0,{milestone:'7',view:'working'})[0];
 const text=JSON.stringify(group);assert.equal(group.children[1].children[1].children[0],'1');assert.match(text,/on this page/);assert.doesNotMatch(text,/400 working/);
 assert.match(textContent(box.milestoneAgents({online:1,vendors:{other:1}})),/1 agent online/);assert.doesNotMatch(textContent(box.milestoneAgents({online:1,vendors:{}})),/1 agents/);
});
test('unused upstream helper functions have no surviving definitions',async()=>{
 const text=await source('upstreams.js');assert.doesNotMatch(text,/function (hasViewFilters|upstreamCounts)\(/);
});

test('unlinked detail preserves released zero-aggregate first paint',async()=>{
 const box=await context();let reads=0;
 box.readWorkspaceIssue=async()=>({id:1,title:'Ready issue',kind:'manual',state:'open',status:'backlog',code:{},activityRows:[],occurrences:1});
 box.readIssuePage=()=>{reads++;return new Promise(()=>{});};
 const view={controller:new AbortController()};box.issueScreen(view,1);view.read();await new Promise(setImmediate);
 assert.equal(reads,0,'unlinked detail must not read workspace');assert.match(JSON.stringify(box.main),/Ready issue/);
});
test('late issue response cannot update an aborted detail',async()=>{
 const box=await context();let finish;
 box.readWorkspaceIssue=()=>new Promise(resolve=>{finish=()=>resolve({id:1,title:'Late issue'});});
 const view={controller:new AbortController()};box.issueScreen(view,1);const pending=view.read();view.controller.abort();finish();await pending;
 assert.doesNotMatch(JSON.stringify(box.main),/Late issue/);
});

test('detail Agent preserves live lease fields and the previous worker on the shared side row',async()=>{
 for(const live of [true,false]){
  const box=await context(),lock={agent:'lane-2',owner:'shared',host:'builder',run_id:'22222222abcdef',run_state:'held',run_live:true,expires_at:'2026-11-16T20:20:00Z'};
  box.vendorGlyph=()=>node('svg');box.span=()=> '2m';
  box.readWorkspaceIssue=async()=>({id:1,title:'Ready issue',kind:'manual',state:'open',status:'backlog',code:{},activityRows:[],occurrences:1,...(live?{lock}:{last_worker:lock})});
  const view={controller:new AbortController()};box.issueScreen(view,1);await view.read();
  const text=JSON.stringify(box.main);assert.match(text,/lane-2@builder/);
  if(live){assert.match(text,/22222222abcdef/);assert.match(text,/held/);assert.match(text,/live run/);}else assert.match(text,/was lane-2@builder, 2m/);
 }
});

import {readFile} from 'node:fs/promises';
import vm from 'node:vm';
import assert from 'node:assert/strict';
import {test} from 'node:test';
const source=async name=>readFile(new URL('../../internal/api/ui/'+name,import.meta.url),'utf8');
const node=(tag,attrs={},...children)=>({tag,attrs,children:children.flat().filter(x=>x!=null),style:{setProperty(k,v){this[k]=v;}},append(...nodes){this.children.push(...nodes);},replaceChildren(...nodes){this.children=nodes;}});
const textContent=n=>n&&typeof n==='object'?(n.children||[]).map(textContent).join(''):String(n??'');
async function context(){const box={URLSearchParams,document:{createDocumentFragment:()=>node("fragment")},location:{search:'',pathname:'/issues'},h:node,main:node('main'),number:String,params:v=>new URLSearchParams(Object.entries(v).filter(([,v])=>v!=null&&v!=='')).toString(),vendorName:{other:'Other'},fullTime:String,time:String,empty:words=>node("p",{},...words),visibleIssue:()=>true};box.statusGlossary={};box.statusInfo=()=>null;box.tabGlossary=()=>null;vm.createContext(box);for(const file of ['issue-views.js','milestones.js','issues.js','jump.js'])vm.runInContext(await source(file),box);return box;}
test('detail paints before milestone context, skips it without a milestone and survives rejection',async()=>{
 for(const milestone of [undefined,7])for(const fails of [false,true]){
  const box=await context(),issue={id:1,title:'Ready issue',kind:'manual',state:'open',status:'todo',code:{},milestone,activityRows:[],occurrences:1};
  box.readWorkspaceIssue=async()=>issue;let finish,calls=0;
  box.readIssuePage=()=>{calls++;return new Promise((resolve,reject)=>{finish=()=>fails?reject(Error('aggregate unavailable')):resolve({milestones:[{id:7,title:'Plan'}]});});};
  const view={controller:new AbortController()};box.issueScreen(view,1);const pending=view.read();await new Promise(setImmediate);
  assert.match(JSON.stringify(box.main),/Ready issue/,'issue must paint before aggregate settles');
  assert.equal(calls,milestone?1:0,'only linked issues load milestone context');if(finish)finish();await pending;
  const stray=n=>n&&typeof n==='object'&&(n.children||[]).some(child=>child===null||stray(child));assert.equal(stray(box.main),false,'Description must not append a null placeholder');
  assert.match(JSON.stringify(box.main),/Ready issue/);if(milestone&&!fails)assert.match(JSON.stringify(box.main),/Plan/);
 }
});
test('workspace lease counts select working independently of stale and active counts',async()=>{
 const box=await context();assert.equal(box.issueViewCount({views:{working:60},working:60,active:400,stale_active:340},'working'),60);
});
test('working rows use one server selection for arbitrary stale stretches and cursors',async()=>{
 const box=await context(),calls=[];box.readIssuePage=async q=>{calls.push(q);return {issues:[{id:1,stale:false}],total:1,offset:50};};
 for(const choice of [{},{before:10},{after:1}]){calls.length=0;const page=await box.readIssueView(choice,'working');assert.equal(calls.length,1);assert.equal(calls[0].view,'working');assert.equal(calls[0].work_status,null);assert.equal(calls[0].stale,null);assert.equal(page.total,1);assert.equal(page.offset,50);}
});
test('repository jump keeps Issues and search return view follows explicit navigation',async()=>{
 const box=await context();box.visibleRepo=()=>true;vm.runInContext('jumpRepos=[{repo:"origin/team/api"}]',box);
 for(const page of ['issues','runs','repos','status']){const result=box.jumpSuggestions('api',{jumpData:{choice:{view:'working'}}},page).find(o=>o.kind==='repo');const url=new URL(result.href,'http://test');assert.equal(url.pathname,page==='issues'?'/issues':'/runs');assert.equal(url.searchParams.get('repo'),'origin/team/api');if(page==='issues')assert.equal(url.searchParams.get('view'),'working');}
 let url=new URL(box.issueViewURL({view:'all',query:'test',returnView:'working'},{view:'blocked'}),'http://test');assert.equal(url.searchParams.get('returnView'),'blocked');
 url=new URL(box.issueViewURL({view:'blocked',query:null,returnView:'working'}),'http://test');assert.equal(url.searchParams.has('returnView'),false);
});
test('group issue and agent counts consistently describe this page; presence is singular',async()=>{
 const box=await context();box.issueViewRow=()=>node('row');
 const group=box.groupIssues({issues:[{id:1,milestone:7,lock:{owner:'one'}}],total:400,milestones:[{id:7,title:'Plan',state:'open',counts:{active:400}}]},0,{milestone:'7',view:'working'})[0];
 const text=JSON.stringify(group);assert.equal(group.children[1].children[1].children[0],'1');assert.match(text,/on this page/);assert.doesNotMatch(text,/400 working/);
 assert.match(textContent(box.milestoneAgents({online:1,vendors:{other:1}})),/1 agent online/);assert.doesNotMatch(textContent(box.milestoneAgents({online:1,vendors:{}})),/1 agents/);
});
test('unused upstream helper functions have no surviving definitions',async()=>{
 const text=await source('upstreams.js');assert.doesNotMatch(text,/function (hasViewFilters|upstreamCounts)\(/);
});

test('unlinked detail preserves released zero-aggregate first paint',async()=>{
 const box=await context();let reads=0;
 box.readWorkspaceIssue=async()=>({id:1,title:'Ready issue',kind:'manual',state:'open',status:'todo',code:{},activityRows:[],occurrences:1});
 box.readIssuePage=()=>{reads++;return new Promise(()=>{});};
 const view={controller:new AbortController()};box.issueScreen(view,1);view.read();await new Promise(setImmediate);
 assert.equal(reads,0,'unlinked detail must not read workspace');assert.match(JSON.stringify(box.main),/Ready issue/);
});
test('late milestone context cannot update an aborted detail',async()=>{
 const box=await context();box.readWorkspaceIssue=async()=>({id:1,title:'Ready issue',kind:'manual',state:'open',status:'todo',code:{},milestone:7,activityRows:[],occurrences:1});
 let finish;box.readIssuePage=()=>new Promise(resolve=>{finish=()=>resolve({milestones:[{id:7,title:'Late plan'}]});});
 const view={controller:new AbortController()};box.issueScreen(view,1);const pending=view.read();await new Promise(setImmediate);assert.match(JSON.stringify(box.main),/Ready issue/);view.controller.abort();finish();await pending;
 assert.doesNotMatch(JSON.stringify(box.main),/Late plan/);assert.match(JSON.stringify(box.main),/Ready issue/);
});

test('detail Holder preserves live lease fields and the previous worker on the shared side row',async()=>{
 for(const live of [true,false]){
  const box=await context(),lock={agent:'lane-2',owner:'shared',host:'builder',run_id:'22222222abcdef',run_state:'held',run_live:true,expires_at:'2026-11-16T20:20:00Z'};
  vm.runInContext(await source('issue-data.js'),box);box.vendorGlyph=()=>node('svg');box.span=()=> '2m';
  box.readWorkspaceIssue=async()=>({id:1,title:'Ready issue',kind:'manual',state:'open',status:'todo',code:{},activityRows:[],occurrences:1,...(live?{lock}:{last_worker:lock})});
  const view={controller:new AbortController()};box.issueScreen(view,1);await view.read();
  const text=JSON.stringify(box.main);assert.match(text,/lane-2@builder/);
  if(live){assert.match(text,/22222222abcdef/);assert.match(text,/held/);assert.match(text,/live run/);}else assert.match(text,/was lane-2@builder, 2m/);
 }
});

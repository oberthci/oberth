import {uiSource} from '../test-support/ui-source.mjs';
import vm from 'node:vm';
import assert from 'node:assert/strict';
import {test} from 'node:test';
const source=uiSource;
const node=(tag,attrs={},...children)=>({tag,attrs,children:children.flat().filter(x=>x!=null),style:{setProperty(k,v){this[k]=v;}},append(...nodes){this.children.push(...nodes);},replaceChildren(...nodes){this.children=nodes;}});
const textContent=n=>n&&typeof n==='object'?(n.children||[]).map(textContent).join(''):String(n??'');
async function context(){const box={URLSearchParams,performance,document:{addEventListener(){},createDocumentFragment:()=>node("fragment")},location:{search:'',pathname:'/issues'},h:node,main:node('main'),number:String,params:v=>new URLSearchParams(Object.entries(v).filter(([,v])=>v!=null&&v!=='')).toString(),vendorName:{other:'Other'},fullTime:String,time:String,empty:words=>node("p",{},...words),visibleIssue:()=>true};box.refName=String;box.statusGlossary={};box.statusInfo=()=>null;box.tabGlossary=()=>null;vm.createContext(box);for(const file of ['list-filter.js','page-read.js','issue-data.js','issue-views.js','milestones.js','issues.js'])vm.runInContext(await source(file),box);return box;}
test('detail uses milestone context from the issue without an aggregate read',async()=>{
 for(const milestone of [undefined,7]) {
  const box=await context();let calls=0;
  box.readWorkspaceIssue=async()=>({id:1,title:'Ready issue',kind:'manual',state:'open',view:'todo',code:{},milestones:milestone?[milestone]:[],milestone_summary:milestone?{id:7,title:'Plan',counts:{views:{open:1,closed:0,todo:1}}}:null,activityRows:[],occurrences:1});
  box.readIssuePage=async()=>{calls++;throw Error('aggregate must not be read');};
  const view={controller:new AbortController()};box.issueScreen(view,1);await view.read();
  assert.equal(calls,0);assert.match(JSON.stringify(box.main),/Ready issue/);if(milestone){assert.match(JSON.stringify(box.main),/Plan/);assert.match(JSON.stringify(box.main),/0\/1/,'detail fraction reads the server views');}
 }
});
test('unused upstream helper functions have no surviving definitions',async()=>{
 const text=await source('upstreams.js');assert.doesNotMatch(text,/function (hasViewFilters|upstreamCounts)\(/);
});

test('unlinked detail preserves released zero-aggregate first paint',async()=>{
 const box=await context();let reads=0;
 box.readWorkspaceIssue=async()=>({id:1,title:'Ready issue',kind:'manual',state:'open',view:'todo',code:{},activityRows:[],occurrences:1});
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
  box.readWorkspaceIssue=async()=>({id:1,title:'Ready issue',kind:'manual',state:'open',view:'todo',code:{},activityRows:[],occurrences:1,...(live?{lock}:{last_worker:lock})});
  const view={controller:new AbortController()};box.issueScreen(view,1);await view.read();
  const text=JSON.stringify(box.main);assert.match(text,/lane-2@builder/);
  if(live){assert.match(text,/22222222abcdef/);assert.match(text,/held/);assert.match(text,/live run/);}else assert.match(text,/was lane-2@builder, 2m/);
 }
});

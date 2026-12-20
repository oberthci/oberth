import {uiSource} from '../test-support/ui-source.mjs';
import vm from 'node:vm';
import assert from 'node:assert/strict';
import {test} from 'node:test';
const source=uiSource;
function node(tag,attrs={},...children) {
 return {tag,attrs,children:children.flat(Infinity).filter(x=>x!=null),append(...nodes){this.children.push(...nodes.flat(Infinity));},replaceChildren(...nodes){this.children=nodes.flat(Infinity);},isEqualNode(other){return JSON.stringify(this)===JSON.stringify(other);},get textContent(){return this.children.map(x=>typeof x==='object'?x.textContent:String(x)).join(' ');}};
}
async function context() {
 const errors=[],box={URLSearchParams,AbortController,Date,window:{scrollX:0,scrollY:0},document:{hidden:false,getSelection:()=>null,createDocumentFragment:()=>node("fragment"),addEventListener(){},querySelectorAll(){return [];}},location:{search:''},history:{replaceState(){}},h:node,main:node('main'),number:String,params:v=>new URLSearchParams(Object.entries(v).filter(([,v])=>v!=null)).toString(),fullTime:String,time:String,refName:String,visibleIssue:()=>true,visibleRepo:()=>true,empty:words=>node('p',{},words),replace:(region,nodes)=>region.replaceChildren(...nodes),shortNames:repos=>new Map(repos.map(r=>[r,r])),recentRuns:()=>node('span'),copy:{filteredRuns:['No runs match this filter.']},trouble:error=>!error.reason||[502,503,504].includes(error.status),showError:error=>{if(error.name==='AbortError'||error.signin)return;const shown={error,removed:false,remove(){this.removed=true;}};errors.push(shown);return shown;},errors,reconnects:[],connection:{notice:null}};
 // app.js reconnecting(): one Reconnecting notice per outage; the network layer (reached) removes it on the next answer.
 box.reconnecting=()=>{if(box.connection.notice?.isConnected)return;box.connection.notice={isConnected:true,remove(){this.isConnected=false;}};box.reconnects.push(box.connection.notice);};
 box.statusGlossary={};box.statusInfo=()=>null;box.tabGlossary=()=>null;box.listFilterBar=(_view,tabs)=>tabs;vm.createContext(box);
 const app=await source('app.js');
 vm.runInContext(app.slice(app.indexOf('const unavailable ='),app.indexOf('async function get(')),box);
 vm.runInContext(await source('page-read.js'),box);
 vm.runInContext(app.slice(app.indexOf('function updateReloadLinks('),app.indexOf('function chooseStep(')),box);
 box.AbortSignal=AbortSignal;
 box.notice=node('notice');box.button=(text,onclick)=>node('button',{onclick},text);box.copy.initialTimeout=['Page load timed out.'];
 vm.runInContext(app.slice(app.indexOf('function pager('),app.indexOf('function params(')),box);
 for(const name of ['list-filter.js','issue-data.js','issue-views.js','issues.js','run-views.js'])vm.runInContext(await source(name),box);
 box.fitTabs=()=>{};
 return box;
}
const view=()=>({controller:new AbortController()});
const refused=()=>Object.assign(Error(),{reason:'Read refused',remedy:'Reload.',status:500});
const unreachable=[()=>Error('network'),...[502,503].map(status=>()=>Object.assign(Error(),{reason:'Unavailable',status}))];
test('a first read deadline cancels the view and leaves a manual retry',async()=>{
 const box=await context(),v=view(),clock=new AbortController();
 let reads=0,reloads=0;
 box.AbortSignal={any:AbortSignal.any,timeout:()=>clock.signal};
 box.location.reload=()=>reloads++;
 v.read=async()=>{reads++;await new Promise(()=>{});};
 const pending=box.refresh(v);
 clock.abort(new DOMException('Deadline','TimeoutError'));
 assert.equal(await Promise.race([pending,new Promise(resolve=>setImmediate(()=>resolve("pending")))]),false);
 assert.equal(v.controller.signal.aborted,true);
 assert.match(box.notice.textContent,/Page load timed out.*Try again/);
 assert.equal(await box.refresh(v),false);
 assert.equal(reads,1);
 assert.equal(reloads,0);
 box.notice.children[0].children.at(-1).attrs.onclick();
 assert.equal(reloads,1);
});
test('a server timeout shows manual retry only before the first successful read',async()=>{
 for(const error of [Object.assign(Error(),{status:504}),Object.assign(Error(),{status:503,reason:'Observation timed out.'})]){
  const box=await context(),v=view();v.read=async()=>{throw error;};
  assert.equal(await box.refresh(v),false);
  assert.match(box.notice.textContent,/Page load timed out/);
  const loaded=view();loaded.read=async()=>{};await box.refresh(loaded);
  loaded.read=v.read;
  assert.equal(await box.refresh(loaded),false);
  assert.equal(loaded.controller.signal.aborted,false);
  assert.equal(box.reconnects.length,0);
 }
});
test('a repository picker timeout after a run renders does not stop live events or retry the route',async()=>{
 const box=await context(),calls=[];
 box.location.pathname='/runs/22222222';
 box.releasePointer=box.readUpstreamURL=box.closeUpstreams=()=>{};
 box.screen=null;box.upstreamNames=null;
 box.runScreen=v=>{v.read=async()=>calls.push('dashboard');};
 box.get=async path=>{calls.push(path);throw Object.assign(Error(),{status:504});};
 box.live=v=>{calls.push('live');assert.equal(v.readSucceeded,true);};
 box.waitRetry=async()=>assert.fail('must not retry the route');
 await box.route();
 assert.deepEqual(calls.sort(),['/api/repos?names_only=true','dashboard','live']);
 assert.equal(box.screen.controller.signal.aborted,false);
 assert.equal(box.notice.textContent,'');
});
test('first read failures show the existing notice; successful refreshes clear it; later connection failures stay quiet',async()=>{
 for(const error of [refused(),Object.assign(Error(),{reason:'Read refused',remedy:'Reload.'})]) {
  const box=await context(),v=view();v.read=async()=>{throw error;};assert.equal(await box.refresh(v),false);
  assert.equal(box.errors.length,1,'first read must show a notice');assert.equal(box.errors[0].error,error);assert.equal(box.reconnects.length,0);
  v.read=async()=>{};await box.refresh(v);assert.equal(box.errors[0].removed,true);
  v.read=async()=>{throw Error('network');};await box.refresh(v);assert.equal(box.errors.length,1,'refresh connection trouble uses Reconnecting');assert.equal(box.reconnects.length,0);
  v.read=async()=>{throw Object.assign(Error(),{reason:'Read refused'});};await box.refresh(v);assert.equal(box.errors.length,2,'refresh refusals still show');
 }
 const box=await context(),v=view();v.read=async()=>{v.controller.abort();throw Error('network');};await box.refresh(v);assert.equal(box.errors.length,0);assert.equal(box.reconnects.length,0);
});
test('an unreachable first read shows only one Reconnecting notice, never a read error, until a read succeeds',async()=>{
 for(const make of unreachable) {
  const box=await context(),v=view();v.read=async()=>{throw make();};assert.equal(await box.refresh(v),false);
  assert.equal(box.errors.length,0,'connection trouble must not show a read error');assert.equal(box.reconnects.length,1,'first read must show Reconnecting');
  await box.refresh(v);assert.equal(box.reconnects.length,1,'repeated trouble must not add a second notice');
  v.read=async()=>{throw refused();};await box.refresh(v);assert.equal(box.errors.length,0,'a read error must not replace Reconnecting');assert.equal(box.reconnects.length,1);
  let painted=false;v.read=async()=>{painted=true;};assert.equal(await box.refresh(v),true);assert.equal(painted,true,'the first successful read renders the page');
  box.connection.notice.remove();v.read=async()=>{throw make();};await box.refresh(v);assert.equal(box.reconnects.length,1,'refresh trouble stays quiet');assert.equal(box.errors.length,0);
 }
});
test('issue Activity read failure keeps the previous issue paint and reports the existing notice',async()=>{
 for(const [make,errors,reconnects] of [[refused,1,0],[()=>Error('network'),0,1]]) {
  const box=await context(),v=view();box.location.search='?tab=activity';
  let fail=make;
  box.readWorkspaceIssue=async()=>{if(fail)throw fail();return {id:42,title:'Task identity',repo:'origin/team/api',branch:'fix/42',state:'open',status:'backlog',kind:'manual',activityRows:[],occurrences:1};};
  box.issueScreen(v,42);await box.refresh(v);
  assert.equal(box.errors.length,errors);assert.equal(box.reconnects.length,reconnects);
  fail=null;await box.refresh(v);assert.match(box.main.textContent,/Task identity/);assert.match(box.main.textContent,/Description.*Activity/);assert.match(box.main.textContent,/No activity recorded yet/);
  const prior=box.main.textContent;fail=()=>Error('network');await box.refresh(v);
  assert.equal(box.main.textContent,prior,'refresh must retain the whole issue paint');assert.equal(box.errors.length,errors);assert.equal(box.reconnects.length,reconnects);
 }
});
test('a successful live response cannot clear a failed page read notice',async()=>{
 const box=await context(),v=view();v.filter={};v.read=async()=>{};await box.refresh(v);
 v.read=async()=>{throw refused();};await box.refresh(v);
 box.call=async()=>{v.controller.abort();return {events:[{kind:'noop'}],next_after_id:1};};await box.live(v);
 assert.equal(box.errors.length,1);assert.equal(box.errors[0].removed,false,'only a successful page read clears its error');
});

test('issue detail refresh uses one issue request including milestone summary',async()=>{
 const box=await context(),v=view(),calls=[];
 box.document.createDocumentFragment=()=>node('fragment');box.refName=String;box.milestoneBar=()=>null;
 box.get=async path=>{calls.push(path);return {id:42,title:'Task identity',body:'Only the body',repo:'origin/team/api',branch:'refs/heads/fix/42',state:'open',kind:'manual',milestone:7,milestone_summary:{id:7,title:'Release plan',counts:{open:3,closed:2,merged:1,released:0,views:{closed:2,merged:1,backlog:2}}},labels:['regression'],occurrences:1};};
 box.readIssuePage=async()=>{calls.push('/api/issues?workspace=true');return {milestones:[{id:7,title:'Release plan'}]};};
 vm.runInContext(await source('milestones.js'),box);
 box.issueScreen(v,42);
 for(let refresh=0;refresh<2;refresh++){
  calls.length=0;await v.read();
  assert.deepEqual(calls,['/api/issues/42?activity=all']);
  assert.match(box.main.textContent,/Release plan/);assert.match(box.main.textContent,/2\/5/);
  assert.doesNotMatch(JSON.stringify(box.main),/issue-fields/);
 }
});

test('issue Activity is the only event list, pages events and never reads branch runs',async()=>{
 const walk=n=>n&&typeof n==='object'?[n,...(n.children||[]).flatMap(walk)]:[];
 for(const page of [1,2,999,-1]) {
  const box=await context(),v=view(),reads=[];
  box.document.createDocumentFragment=()=>node('fragment');box.refName=String;
   box.location.search='?tab=activity&activity_page='+page+'&milestone=7';
  box.get=async path=>{reads.push(path);return {id:42,title:'Task identity',body:'Body stays in Description',repo:'origin/team/api',branch:'fix/42',state:'open',kind:'manual',occurrences:1,
   activity:Array.from({length:25},(_,i)=>({time:'2026-12-11T12:00:00Z',kind:'run',summary:'Branch run '+i,status:'passed',run_id:'run-'+i}))};};
  box.issueScreen(v,42);await v.read();
  assert.deepEqual(reads,['/api/issues/42?activity=all']);
  const nodes=walk(box.main),events=nodes.filter(n=>n.attrs.class==='row issue-event'),links=nodes.filter(n=>n.tag==='a');
  const last=page===2||page===999;
  assert.equal(events.length,last?5:20,'Activity renders a bounded page of events');
  assert.deepEqual(events.map(n=>n.attrs.href),Array.from({length:last?5:20},(_,i)=>'/runs/run-'+(i+(last?20:0))));
  assert.equal(nodes.filter(n=>n.attrs.class==='issue-history').length,1);
  assert.doesNotMatch(JSON.stringify(box.main),/issue-runs|issue-body|Activity: status/);
  assert.match(box.main.textContent,/Description.*Activity/);
  const pager=nodes.find(n=>n.attrs.class==='pages');assert.ok(pager,'shared pager');assert.match(pager.textContent,last?/21-25 of 25/:/1-20 of 25/);
  const next=links.find(n=>n.attrs['aria-keyshortcuts']===(last?'ArrowLeft':'ArrowRight'));
  assert.ok(next);const url=new URL(next.attrs.href,'http://test');assert.equal(url.searchParams.get('tab'),'activity');assert.equal(url.searchParams.get('milestone'),'7');assert.equal(url.searchParams.get('activity_page'),last?'1':'2');
 }
});

test('issue detail bounds membership reads and keeps every link including unread memberships',async()=>{
 const box=await context(),v=view(),reads=[],ids=Array.from({length:4096},(_,i)=>100+i);
 box.document.createDocumentFragment=()=>node('fragment');box.refName=String;
 box.readWorkspaceIssue=async(id,signal)=>{
  assert.equal(signal,v.controller.signal);reads.push(id);
  if(id===42)return {id:42,title:'Task identity',body:'Body',state:'open',kind:'manual',activityRows:[],milestones:ids,milestone_summary:{id:100,title:'Already read'},occurrences:1};
  if(id===101)throw Error('refused');
  return {id,title:'Stage '+id};
 };
 box.issueScreen(v,42);await v.read();
 assert.ok(reads.length<=21,'membership reads must be bounded');
 assert.equal(reads.filter(id=>id===100).length,0,'reuse the supplied milestone summary');
 const walk=n=>n&&typeof n==='object'?[n,...(n.children||[]).flatMap(walk)]:[];
 const links=walk(box.main).filter(n=>n.tag==='a'&&n.attrs.href?.startsWith('/issues?q=milestone%3A%23'));
 assert.equal(links.length,ids.length,'unread and refused memberships must retain their links');
 assert.deepEqual(links.map(n=>Number(new URL(n.attrs.href,'http://fixture.invalid').searchParams.get('q').split('#').at(-1))),ids);
 assert.match(box.main.textContent,/Already read/);
 assert.match(box.main.textContent,/Milestone #101/);
 assert.match(box.main.textContent,/Milestone #4195/);
});

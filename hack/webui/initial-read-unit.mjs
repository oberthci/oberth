import {readFile} from 'node:fs/promises';
import vm from 'node:vm';
import assert from 'node:assert/strict';
import {test} from 'node:test';
const source=name=>readFile(new URL('../../internal/api/ui/'+name,import.meta.url),'utf8');
function node(tag,attrs={},...children) {
 return {tag,attrs,children:children.flat(Infinity).filter(x=>x!=null),append(...nodes){this.children.push(...nodes.flat(Infinity));},replaceChildren(...nodes){this.children=nodes.flat(Infinity);},get textContent(){return this.children.map(x=>typeof x==='object'?x.textContent:String(x)).join(' ');}};
}
async function context() {
 const errors=[],box={URLSearchParams,AbortController,Date,document:{hidden:false,addEventListener(){}},location:{search:''},h:node,main:node('main'),number:String,params:v=>new URLSearchParams(Object.entries(v).filter(([,v])=>v!=null)).toString(),fullTime:String,time:String,visibleIssue:()=>true,visibleRepo:()=>true,empty:words=>node('p',{},words),replace:(region,nodes)=>region.replaceChildren(...nodes),shortNames:repos=>new Map(repos.map(r=>[r,r])),recentRuns:()=>node('span'),copy:{filteredRuns:['No runs match this filter.']},trouble:error=>!error.reason||[502,503,504].includes(error.status),showError:error=>{if(error.name==='AbortError'||error.signin)return;const shown={error,removed:false,remove(){this.removed=true;}};errors.push(shown);return shown;},errors};
 vm.createContext(box);
 const app=await source('app.js');vm.runInContext(app.slice(app.indexOf('function refresh('),app.indexOf('function chooseStep(')),box);
 for(const name of ['issue-views.js','issues.js','run-views.js'])vm.runInContext(await source(name),box);
 return box;
}
const view=()=>({controller:new AbortController()});
test('first read failures show the existing notice; successful refreshes clear it; later connection failures stay quiet',async()=>{
 for(const error of [Error('network'),Object.assign(Error(),{reason:'Read refused',remedy:'Reload.'}),Object.assign(Error(),{reason:'Unavailable',status:503})]) {
  const box=await context(),v=view();v.read=async()=>{throw error;};assert.equal(await box.refresh(v),false);
  assert.equal(box.errors.length,1,'first read must show a notice');assert.equal(box.errors[0].error,error);
  v.read=async()=>{};await box.refresh(v);assert.equal(box.errors[0].removed,true);
  v.read=async()=>{throw Error('network');};await box.refresh(v);assert.equal(box.errors.length,1,'refresh connection trouble uses Reconnecting');
  v.read=async()=>{throw Object.assign(Error(),{reason:'Read refused'});};await box.refresh(v);assert.equal(box.errors.length,2,'refresh refusals still show');
 }
 const box=await context(),v=view();v.read=async()=>{v.controller.abort();throw Error('network');};await box.refresh(v);assert.equal(box.errors.length,0);
});
test('issue branch runs failure preserves identity, tabs and facts on first read and the previous rows on refresh',async()=>{
 const box=await context(),v=view();box.location.search='?tab=runs';
 box.readWorkspaceIssue=async()=>({id:42,title:'Task identity',repo:'origin/team/api',branch:'fix/42',state:'open',status:'todo',kind:'manual',activityRows:[],occurrences:1});
 let fail=true;box.get=async()=>{if(fail)throw Error('network');return {runs:[]};};box.issueScreen(v,42);
 await box.refresh(v);assert.match(box.main.textContent,/Task identity/,'issue must paint when its runs read fails');assert.match(box.main.textContent,/This issue/);assert.match(box.main.textContent,/Activity.*Description.*Runs/);assert.doesNotMatch(box.main.textContent,/No repository branch/);assert.equal(box.errors.length,1);
 fail=false;await box.refresh(v);assert.match(box.main.textContent,/No runs for this issue's branch/);const prior=box.main.textContent;
 fail=true;await box.refresh(v);assert.equal(box.main.textContent,prior,'refresh must retain the whole issue paint');assert.equal(box.errors.length,1);
});
test('runs list failure keeps tabs and repositories on first read and the previous paint on refresh',async()=>{
 const box=await context(),v=view(),counts={server_time:'2026-12-09T12:00:00Z',running:1,repositories:[{repo:'origin/team/api',counts:{running:1}}]};
 box.upstreamParams=box.params;box.get=async path=>path.startsWith('/api/runs/counts')?{...counts,held:0}: {repositories:[{repo:'origin/team/api'}]};
 let fail=true;box.upstreamRuns=async()=>{if(fail)throw Error('network');return {runs:[]};};await box.runsScreen(v);
 await box.refresh(v);assert.match(box.main.textContent,/All runs/,'run tabs must paint when the list read fails');assert.match(box.main.textContent,/Repositories.*origin\/team\/api/);assert.doesNotMatch(box.main.textContent,/No runs match/);assert.equal(box.errors.length,1);
 fail=false;await box.refresh(v);assert.match(box.main.textContent,/No runs match/);const prior=box.main.textContent;
 fail=true;await box.refresh(v);assert.equal(box.main.textContent,prior);assert.equal(box.errors.length,1);
});
test('a successful live response cannot clear a failed page read notice',async()=>{
 const box=await context(),v=view();v.filter={};v.read=async()=>{throw Error('network');};await box.refresh(v);
 box.call=async()=>{v.controller.abort();return {events:[{kind:'noop'}],next_after_id:1};};await box.live(v);
 assert.equal(box.errors.length,1);assert.equal(box.errors[0].removed,false,'only a successful page read clears its error');
});

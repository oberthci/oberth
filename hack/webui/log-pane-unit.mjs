import {readFile} from 'node:fs/promises';
import vm from 'node:vm';
import assert from 'node:assert/strict';
import {test} from 'node:test';

const log=await readFile(new URL('../../internal/api/ui/log.js',import.meta.url),'utf8');
const app=await readFile(new URL('../../internal/api/ui/app.js',import.meta.url),'utf8');
function context() {
 const box={};vm.createContext(box);const start=app.indexOf("function plainReason(");assert.ok(start>=0);vm.runInContext(app.slice(start,app.indexOf("\n",start)),box);vm.runInContext(log,box);return box;
}
test('command log source prefers main and excludes hold helpers within each attempt',()=>{
 const box=context();
 const entry=(node_id,container)=>({node_id,container});
 for(const name of ['main','init-artifact-oberth','source','sidecar','build','oberth-hold-check']) {
  const logs=[entry('other','main'),entry('chosen','oberth-hold-install'),entry('chosen',name),entry('chosen','oberth-pod-evidence')];
  box.logs=logs;assert.equal(vm.runInContext('commandLogSource(logs,"chosen").container',box),name);
  if(name!=='main') {logs.push(entry('chosen','main'));assert.equal(vm.runInContext('commandLogSource(logs,"chosen").container',box),'main');}
 }
 box.logs=[entry('chosen','oberth-hold-install'),entry('chosen','oberth-pod-evidence')];
 assert.equal(vm.runInContext('commandLogSource(logs,"chosen")',box),undefined);
 box.logs=[entry('old','main'),entry('latest','custom'),entry('latest','oberth-pod-evidence')];
 assert.equal(vm.runInContext('commandLogSource(logs.filter(item=>item.node_id===logs.at(-1).node_id)).container',box),'custom');
 assert.equal(vm.runInContext('commandLogSource(undefined)',box),undefined);
});

test('attempt args retain the node and step without choosing a container',()=>{
 const box=context();box.view={logStep:{attempts:[{node_id:'chosen'},{node_id:'latest'}],logs:[{node_id:'chosen',container:'oberth-hold-install'},{step:'build',node_id:'chosen',tail:true,limit:500}]}};box.step={plan_path:'build'};
 vm.runInContext(app.slice(app.indexOf(' const attemptArgs ='),app.indexOf(' regions.reload ='))+'\nthis.args=attemptArgs;',box);
 assert.deepEqual(JSON.parse(JSON.stringify(box.args(0))),{step:'build',node_id:'chosen',tail:true,limit:500});
 assert.deepEqual(JSON.parse(JSON.stringify(box.args(2))),{step:'build',tail:true,limit:500});
});

test('combined logs follow the newest command, excluding helper sidecars',async()=>{
 for(const name of ['main','source','sidecar','build','oberth-hold-check']) {
  const box=context(),reads=[],streams=[];
  const output={textContent:'',querySelector:()=>null},status={childNodes:[],replaceChildren(...nodes){this.childNodes=nodes;}},controls={querySelector:()=>null};
  box.view={logs:new AbortController(),logStep:{status:'running'}};box.regions={output,status,controls};
  Object.assign(box,{AbortController,document:{hidden:false},readSpacing:0,params:args=>new URLSearchParams(args).toString(),waitRetry:async()=>{},resetLog:(r,text)=>{r.output.textContent=text;},appendLive:(r,text)=>{r.output.textContent+=text;},streamLog:async(path,target)=>{streams.push({...target});},get:async path=>{
   reads.push(path);return {content:'output',meta:{follow:reads.length===1},containers:[{node_id:'old',container:'main'},{node_id:'new',container:'oberth-hold-install'},{node_id:'new',container:name},{node_id:'new',container:'oberth-pod-evidence'}]};
  }});
  await vm.runInContext('loadLog(view,"/logs",{step:"build"},regions,false)',box);
  assert.deepEqual(streams,[{node_id:'new',container:name}]);assert.equal(reads.length,2);
  assert.equal(box.view.logBusy,false);
 }
});

test('all selected attempts use a node-scoped step read',()=>{
 const box=context();box.view={logStep:{attempts:[{node_id:'old'},{node_id:'new'}],logs:[{node_id:'old',container:'oberth-hold-install'},{step:'build',node_id:'old',tail:true,limit:500},{node_id:'new',container:'main'}]}};box.step={plan_path:'build'};
 const start=app.indexOf(' const attemptArgs ='),end=app.indexOf(' regions.reload =');
 vm.runInContext(app.slice(start,end)+'\nthis.args=attemptArgs;',box);
 assert.deepEqual(JSON.parse(JSON.stringify(box.args(1))),{step:'build',node_id:'new',tail:true,limit:500});
 assert.deepEqual(JSON.parse(JSON.stringify(box.args(0))),{step:'build',node_id:'old',tail:true,limit:500});
});

test('pane reload delegates attempt choice and retains the pagination cursor',async()=>{
 const box=context(),calls=[];
 const output={textContent:'output',querySelector:()=>null},status={childNodes:[],replaceChildren(...nodes){this.childNodes=nodes;}},controls={querySelector:()=>null};
 Object.assign(box,{AbortController,document:{hidden:false},params:args=>new URLSearchParams(args).toString(),get:async()=>({content:'output',meta:{}})});
 box.view={logs:new AbortController()};box.regions={output,status,controls,reload:(restart,offset)=>{calls.push([restart,offset]);}};
 await vm.runInContext('loadLog(view,"/logs",{node_id:"old",container:"main",byte_offset:512},regions,false)',box);
 await box.view.logReload();assert.deepEqual(calls,[[false,512]]);
});

test('a node-scoped step read uses logs and an explicit container read uses containerlog',async()=>{
 for(const args of [{step:'build',node_id:'chosen'},{node_id:'chosen',container:'main'}]) {
  const box=context(),paths=[];
  Object.assign(box,{AbortController,document:{hidden:false},params:args=>new URLSearchParams(args).toString(),get:async path=>{paths.push(path);return {content:'output',meta:{}};}});
  box.view={logs:new AbortController()};box.args=args;box.regions={output:{textContent:'output',querySelector:()=>null},status:{childNodes:[]},controls:{querySelector:()=>null}};
  await vm.runInContext('loadLog(view,"/api/run",args,regions,false)',box);
  assert.ok(paths[0].startsWith('/api/run/'+(args.container?'containerlog?':'logs?')),paths[0]);
 }
});


test('missing attempt logs explain the wait, wake on changes, and stop only without a Pod after completion',async()=>{
 for(const [status,pod,retries,runStatus] of [['running',false,true],['held',false,true],['failed',false,false],['passed',false,false],['cancelled',false,false],['failed',true,true],['failed','selector',true],['failed',true,true,'failed'],['passed','selector',true,'passed'],['failed',false,false,'failed']]) {
  const box=context(),waits=[],updates=[];
  const controller=new AbortController(),step={status,logs:pod==='selector'?[{node_id:'chosen',container:'main'}]:[],attempts:[{node_id:'chosen',status,...(pod===true?{pod_name:'pod'}:{})}]};
  box.view={logs:controller,logStep:step,logAttempt:0,runStatus,logNotice:'step is running'};
  box.regions={output:{textContent:''},status:{replaceChildren(node){this.text=node;}},controls:{}};
  Object.assign(box,{AbortController,document:{hidden:false},copy:{waitingAttemptLog:['Waiting for this attempt\'s log.'],absentAttemptLog:['No log was created for this attempt.'],unstoredAttemptLog:['Stored log is not available yet.']},empty:words=>words[0],trouble:()=>false,params:()=>'',get:async()=>{throw {code:'not_found'};},showError:()=>assert.fail('step log 404 used generic error'),waitRetry:async()=>assert.fail('step log wait must wake on a step change'),waitLogRetry:async(view,ms)=>{waits.push(ms);controller.abort();}});
  box.regions.update=result=>{updates.push(result.meta.reason);box.view.logNotice=result.meta.reason;};
  await vm.runInContext('loadLog(view,"/api/run",{step:"build",node_id:"chosen"},regions,false)',box);
  assert.equal(box.regions.status.text,retries?(["passed","failed","cancelled"].includes(runStatus)?"Stored log is not available yet.":"Waiting for this attempt's log."):'No log was created for this attempt.',status+' pod='+pod);
  assert.equal(waits.length,retries?1:0,status+' pod='+pod);
  assert.equal(box.view.logBusy,false);
  assert.equal(box.view.logNotice,box.regions.status.text);
 }
});


test('held follow notice yields to the hold while failure and empty running notices remain',()=>{
 const box=context();box.copy={emptyLog:['This step wrote no output.']};
 for(const [status,result,want] of [
  ['held',{meta:{follow:true,reason:'step is running'}},''],
  ['running',{meta:{follow:true,reason:'step is running'}},'step is running'],
  ['held',{display_reason:'exited with code 2',meta:{follow:true,reason:'step is running'}},'exited with code 2'],
  ['held',{meta:{reason:'out of memory'}},'out of memory'],
  ['failed',{meta:{reason:'step timed out'}},'step timed out'],
  ['running',{meta:{reason:'waiting for a node'}},'waiting for a node'],
  ['passed',{display_reason:'passed before patch; not predictive',meta:{}},'assisted; not checked by every step'],
  ['passed',{content:'output',meta:{}},''],
  ['passed',{meta:{}},'This step wrote no output.'],
 ]) {
  box.view={logStep:{status}};box.result=result;
  assert.equal(vm.runInContext('logMessage(view,result)',box),want,status+' '+JSON.stringify(result));
 }
});


test('empty event replies refresh active run detail only without a second timer',async()=>{
 for(const runStatus of [undefined,'queued','running','passed','failed','cancelled']) {
  const box=context(),reads=[],waits=[],controller=new AbortController();
  box.view={controller,filter:{},runStatus};
  Object.assign(box,{AbortController,document:{hidden:false},readSpacing:1000,call:async()=>({events:[],next_after_id:7}),refresh:(view,spaced)=>reads.push({view,spaced}),waitRetry:async ms=>{waits.push(ms);controller.abort();}});
  vm.runInContext(app.slice(app.indexOf('async function live(view)'),app.indexOf('document.addEventListener("visibilitychange", async')),box);
  await vm.runInContext('live(view)',box);
  assert.equal(reads.length,runStatus==='running'?1:0,String(runStatus));
  assert.equal(box.view.cursor,7);assert.equal(box.view.waiting,null);assert.deepEqual(waits,[1000]);
 }
});

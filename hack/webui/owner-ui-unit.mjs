import test from 'node:test';
import assert from 'node:assert/strict';
import vm from 'node:vm';
import {readFileSync} from 'node:fs';
const source=readFileSync(new URL('../../internal/api/ui/run.js',import.meta.url),'utf8');
function context(){const box={summaryLine:(text,kind)=>({textContent:text,kind})};vm.createContext(box);vm.runInContext(source,box);box.summaryLine=(text,kind)=>({textContent:text,kind});return box;}
test('run notice leaves failure and assistance at their step and omits CPU advice',()=>{
 const box=context();
 for(const status of ['failed','running','passed'])for(const held of [false,true]) {
  const run={status,held,failed:1,failure:{failed_step:'test'},display_reason:'test exited with code 1',detail:'Failure evidence: useful diagnosis',next:{name:'run_resume',arguments:{id:'invented'}},advisory:'rerun hint',findings:[{advisory:true,reason:'CPU warning'}],steps:[{status:'failed'}]};
  assert.equal(box.runNotice(run),null);
 }
 for(const [status,reason] of [['failed','refused'],['failed','timed out waiting for CPU'],['cancelled','cancelled by operator'],['failed','lost']]) {
  assert.equal(box.runNotice({status,display_reason:reason,detail:'private detail',next:{name:'run_get',arguments:{id:'invented'}},advisory:'CPU warning',steps:[]}).textContent,reason);
 }
 // A cancellation names who stopped the run, also after it killed a step and when the name exceeds the reason.
 const detail='Cancelled by a-coordinator-with-a-long-name-here.\nPush a new commit or request a rerun to run again.';
 assert.equal(box.runNotice({status:'cancelled',failed:1,display_reason:'cancelled by operator',detail,steps:[{status:'failed',display_reason:'stopped'}]}).textContent,'cancelled by operator');
 assert.equal(box.runNotice({status:'cancelled',display_reason:'run cancelled',detail,steps:[]}).textContent,'Cancelled by a-coordinator-with-a-long-name-here.');
 assert.equal(box.runNotice({status:'cancelled',display_reason:'run cancelled',detail:'Push a new commit.',steps:[]}).textContent,'run cancelled');
 // Without a failed step and a reason, the first line of the evidence is the only cause.
 assert.equal(box.runNotice({status:'failed',display_reason:'',detail:'Failure evidence:\nWorkflow: volume claim refused\nmore',steps:[]}).textContent,'Workflow: volume claim refused');
 assert.equal(box.runNotice({status:'failed',display_reason:'',detail:'',steps:[]}).textContent,undefined);
 assert.equal(box.runNotice({status:'running',display_reason:'waiting for CPU'}),null);
 assert.equal(box.runNotice({status:'passed',display_reason:'resumed; not evidence'}),null);
 assert.equal(box.runNotice({status:'failed',failure:{failed_step:'outside-page'},display_reason:'failed',steps:[]}),null);
 assert.equal(box.runNotice({status:'failed',failed:1,display_reason:'failed outside the first page',steps:[{status:'passed'}]}),null);
 assert.equal(box.runNotice({status:'failed',held:true,display_reason:'held for a fix',steps:[]}),null);
});
test('failed step retains the diagnosis previously suppressed by the run header',()=>{
 const box=context(),step={status:'failed',display_reason:'exit 1',detail:'Failure evidence: useful diagnosis'};
 assert.equal(box.stepDiagnosis(step,{run:{failure:{failed_step:'test'},detail:step.detail}},null),step.detail);
 assert.equal(box.stepDiagnosis({...step,detail:'exit 1'},{},null),'');
 assert.equal(box.stepDiagnosis({...step,detail:'Useful fact\nNative timing (observation coverage may be incomplete): raw timing'},{},null),'Useful fact');
});

test('in-place repository choices keep view, upstream, search and agent routes distinct',()=>{
 const app=readFileSync(new URL('../../internal/api/ui/app.js',import.meta.url),'utf8'),box={URLSearchParams};
 vm.createContext(box);vm.runInContext(app.slice(app.indexOf('function listScope('),app.indexOf('async function route(')),box);
 const original='?view=all&upstreams=origin&repo=origin/team/api&before=old';
 assert.equal(box.listScope(original),box.listScope('?upstreams=origin&view=all&repo=origin/team/web'));
 assert.equal(box.listScope(original),box.listScope('?upstreams=origin&view=all&query=text'));
 for(const changed of ['?view=working&upstreams=origin','?view=all&upstreams=mirror','?view=all&upstreams=origin&agents=online'])assert.notEqual(box.listScope(original),box.listScope(changed));
});

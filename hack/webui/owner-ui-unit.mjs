import test from 'node:test';
import assert from 'node:assert/strict';
import vm from 'node:vm';
import {readFileSync} from 'node:fs';
const source=readFileSync(new URL('../../internal/api/ui/run.js',import.meta.url),'utf8');
function context(){const box={summaryLine:(text,kind)=>({textContent:text,kind})};vm.createContext(box);vm.runInContext(source,box);box.summaryLine=(text,kind)=>({textContent:text,kind});return box;}
test('run notice leaves failure and assistance at their step and omits CPU advice',()=>{
 const box=context();
 for(const status of ['failed','running','passed'])for(const held of [false,true]) {
  const run={status,held,failed:1,failure:{failed_step:'test'},display_reason:'test exited with code 1',detail:'Failure evidence: useful diagnosis',next:'run_resume command',advisory:'rerun hint',findings:[{advisory:true,reason:'CPU warning'}],steps:[{status:'failed'}]};
  assert.equal(box.runNotice(run),null);
 }
 for(const [status,reason] of [['failed','refused'],['failed','timed out waiting for CPU'],['cancelled','cancelled by operator'],['failed','lost']]) {
  assert.equal(box.runNotice({status,display_reason:reason,detail:'private detail',next:'command',advisory:'CPU warning',steps:[]}).textContent,reason);
 }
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
 for(const changed of ['?view=working&upstreams=origin','?view=all&upstreams=mirror','?view=all&upstreams=origin&query=text','?view=all&upstreams=origin&agents=online'])assert.notEqual(box.listScope(original),box.listScope(changed));
});

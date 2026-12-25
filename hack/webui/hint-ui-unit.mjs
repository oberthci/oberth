import {test} from 'node:test';
import assert from 'node:assert/strict';
import vm from 'node:vm';
import {uiSource} from '../test-support/ui-source.mjs';
const h=(tag,attrs={},...children)=>({tag,attrs,children:children.flat().filter(n=>n!=null),append(...nodes){this.children.push(...nodes);}});
const text=n=>typeof n==='object'?n.children.map(text).join(''):String(n);
const box={h,action:label=>h('button',{},label),refName:ref=>ref.replace(/^refs\/heads\//,''),copy:{cancel:['Cancel?']}};
vm.createContext(box);vm.runInContext(await uiSource('run.js'),box);
const base={id:'invented',repo:'origin/team/sample',ref:'refs/heads/topic',commit_sha:'a'.repeat(40),next:{name:'promote',arguments:{repo:'origin/team/sample',sha:'a'.repeat(40)}},status:'passed'};
function buttons(run){return box.runActions({controller:new AbortController()},run).children.map(text);}
test('passed repair cannot offer Promote and explains the required unassisted pass',()=>{
 for(const assistance_exclusion of [undefined,{},...['held','hold expired','pod replaced','hold state unknown','resumed'].map(reason=>({reason,step:'build'}))])for(const assist_count of [0,1,3]){
  const run={...base,assistance_exclusion,assist_count};
  if(!assistance_exclusion?.reason&&!assist_count)continue;
  assert.deepEqual(buttons(run),['Rerun']);
  const notice=box.runNotice(run);assert.equal(text(notice),'Cannot promote: needs an unassisted pass');
  assert.ok(text(notice).length<=40);
 }
});
test('ordinary passed run and all existing action scopes remain unchanged',()=>{
 for(const extra of [{},{assist_requested:true,assist_count:0},{assistance_exclusion:{},assist_count:0}]){
  const run={...base,...extra};assert.deepEqual(buttons(run),['Rerun','Promote']);assert.equal(box.runNotice(run),null);
 }
 assert.deepEqual(buttons({...base,next:{name:'run_logs',arguments:{id:base.id}}}),['Rerun']);
 for(const [status,want] of [['queued',['Cancel']],['running',['Cancel']],['failed',['Rerun']],['cancelled',['Rerun']]]){
  assert.deepEqual(buttons({...base,status,assist_count:2}),want);
 }
});
test('a stored eviction stays on the notice line beside the replaced step',()=>{
 const header={reason:'pod replaced',step:'build',cause:'evicted: disk pressure; restarted before main started'};
 const run={...base,assistance_exclusion:{reason:'pod replaced',step:'build'},assistance_header:header,assist_count:0};
 assert.equal(text(box.runNotice(run)),'Cannot promote: needs an unassisted pass · pod replaced · build (evicted: disk pressure; restarted before main started)');
 assert.equal(text(box.runNotice({...run,assistance_header:{...header,cause:undefined}})),'Cannot promote: needs an unassisted pass');
});
test('failed and cancelled notices keep their explanation beside a recorded eviction',()=>{
 const assistance_header={reason:'pod replaced',step:'build',cause:'evicted: memory pressure'};
 const cause='pod replaced · build (evicted: memory pressure)';
 for(const [run,reason] of [
  [{status:'failed',failed:1,display_reason:'build failed'},'build failed'],
  [{status:'failed',failed:1},''],
  [{status:'failed',display_reason:'hold released'},'hold released'],
  [{status:'cancelled',display_reason:'run cancelled',detail:'Cancelled by operator'},'Cancelled by operator']
 ]){
  assert.equal(text(box.runNotice({...run,assistance_header})),[reason,cause].filter(Boolean).join(' · '));
  const ordinary=box.runNotice({...run,assistance_header:{...assistance_header,cause:''}});
  if(run.failed)assert.equal(ordinary,null);
  else assert.equal(text(ordinary),reason);
 }
});

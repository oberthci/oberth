import {readFile} from 'node:fs/promises';
import vm from 'node:vm';
import assert from 'node:assert/strict';
import {test} from 'node:test';
const source=await readFile(new URL('../../internal/api/ui/run.js',import.meta.url),'utf8');
function context(){const box={};vm.createContext(box);vm.runInContext(source,box);return box;}
test('step retry only invites the server-approved dependency of a live hold',()=>{
 const box=context(),hold={step:'held',actionable:true,pod_uid:'uid',hold_generation:7};
 box.view={run:{steps:[{plan_path:'upstream',status:'passed',rerun_from:true},{plan_path:'held',status:'held'},{plan_path:'downstream',status:'passed'}],unarmed_steps:[]},holds:[hold]};
 const retry=(step,own)=>{box.step=step;box.own=own;return vm.runInContext('stepRetry(view,step,own)',box);};
 assert.equal(retry(box.view.run.steps[0]).refusal,'');
 assert.equal(retry(box.view.run.steps[1],hold).refusal,'');
 assert.equal(retry(box.view.run.steps[0]).offered,true);
 assert.equal(retry(box.view.run.steps[2]).offered,false,'only the server offers a step');
 const sibling={plan_path:'sibling',status:'passed'};box.view.run.steps.splice(1,0,sibling);assert.equal(retry(sibling).offered,false);box.view.run.steps.splice(1,1);
 const all=box.view.run.steps;box.view.run.steps=[all[0]];assert.equal(retry(all[0]).refusal,'','passed producer stays reachable when its hold is on another page');box.view.run.steps=all;
 delete box.view.run.steps[0].rerun_from;assert.equal(retry(box.view.run.steps[0]).offered,false,'old server never grants a dependency');
 hold.availability_unknown=true;assert.match(retry(box.view.run.steps[1],hold).refusal,/hold availability unknown/);
 assert.equal(retry(box.view.run.steps[1],hold).offered,false,'unknown selected hold has no resume offer');
 hold.availability_unknown=false;hold.actionable=false;assert.match(retry(box.view.run.steps[1],hold).refusal,/cannot resume/);assert.equal(retry({plan_path:'upstream',status:'passed',rerun_from:true}).offered,false,'a closed hold takes the offer away');
 box.view.holds=[];assert.match(retry(box.view.run.steps[0]).refusal,/actionable live hold/);
 box.view.holdsUnknown=true;assert.equal(retry(box.view.run.steps[0]).refusal,'hold availability unknown. List holds or retry.');
 box.view.holds=[hold];hold.actionable=true;assert.equal(retry(box.view.run.steps[1],hold).offered,false,'unknown list suppresses a cached selected hold');
});
test('run title marks only a currently projected hold that the list also marks',()=>{
 const box=context();for(const [run,expected] of [[{held:false,steps:[{status:'held'}]},false],[{held:true,steps:[{status:'running'}]},false],[{held:true,steps:[{status:'held'}]},true]]){box.run=run;assert.equal(vm.runInContext('runHeld(run)',box),expected);}
});

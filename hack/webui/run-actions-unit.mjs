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
test('resume, release and rerun send the step name the page shows',()=>{
 const node=(tag,attrs,...children)=>({tag,attrs,children:children.flat(Infinity),classList:{add(){}},append(...items){this.children.push(...items);}});
 const calls=[],box={h:node,clock:()=>'',plainReason:value=>value||'',notEvidence:()=>false,call:(tool,args)=>calls.push({tool,args})};
 box.action=box.button=(label,invoke)=>({...node('button',{},label),label,invoke});
 vm.createContext(box);vm.runInContext(source,box);
 const flatten=value=>Array.isArray(value)?value.flatMap(flatten):value&&typeof value==='object'?[value,...flatten(value.children||[])]:[value];
 for(const path of ['', '[0].entry']) {
  const selector=path||'entry';
  box.step={plan_path:path,name:'entry',status:'held',display_reason:'held for a fix'};
  box.view={run:{id:'run',held:true,display_reason:'held for a fix',steps:[box.step]},holds:[{step:selector,actionable:true,pod_uid:'uid',hold_generation:7,remaining_seconds:60}],controller:{signal:undefined}};
  let rendered=flatten(vm.runInContext('stepHeader(step,view)',box));
  const resume=rendered.find(item=>item?.label==='Resume from here'),release=rendered.find(item=>item?.label==='Release');
  assert.ok(resume&&release,'one-step hold keeps resume and release buttons');
  assert.ok(rendered.includes('Push the fix with -o oberth.resume=1, or resume from here.')&&!rendered.includes('60s left'),'one-step hold keeps its remedy without a countdown');
  resume.invoke();assert.equal(calls.at(-1).args.step,selector,'resume sends the shown name');
  release.invoke({category:'infra'});assert.equal(calls.at(-1).args.step,selector,'release sends the shown name');
  box.view.holds=[];box.view.run.unarmed_steps=[{step:selector,reason:'not armed: input unavailable'}];box.step.status='running';box.step.display_reason='';
  rendered=flatten(vm.runInContext('stepHeader(step,view)',box));
  assert.ok(rendered.includes('not armed: input unavailable'),'one-step unarmed reason uses the shown name');
  box.step.status='passed';box.step.rerun_from=true;box.view.holds=[{step:'cleanup',actionable:true,pod_uid:'uid',hold_generation:7}];
  rendered=flatten(vm.runInContext('stepHeader(step,view)',box));
  const upstream=rendered.find(item=>item?.label==='Rerun from here');assert.ok(upstream,'root upstream keeps its rerun button');
  upstream.invoke();assert.equal(calls.at(-1).args.from_step,selector,'upstream retry sends the shown name');
 }
});

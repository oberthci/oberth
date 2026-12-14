import {writableCopy} from './writable-copy-unit.mjs';
import {cp,mkdir,readFile,writeFile,mkdtemp} from 'node:fs/promises';
import {spawnSync} from 'node:child_process';
import {resolve} from 'node:path';
import assert from 'node:assert/strict';
import vm from 'node:vm';
import {runControls} from './removal-controls.mjs';
function oneStepActions(source) {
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
  assert.ok(rendered.includes('60s left. Push the fix with -o oberth.resume=1, or resume from here.'),'one-step hold keeps its held countdown');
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
}
const actionSource=await readFile('internal/api/ui/run.js','utf8');oneStepActions(actionSource);
const root=resolve(process.env.OBERTH_UI_ARTIFACTS||'.cache/webui','run-actions-controls');await mkdir(root,{recursive:true});
for(const c of [
 {name:'server-offer',from:'!refusal && step.rerun_from',to:'!refusal',failure:'only the server offers a step'},
 {name:'offer-needs-live-hold',from:'!refusal && step.rerun_from',to:'step.rerun_from',failure:'a closed hold takes the offer away'},
 {name:'failed-hold-lookup',from:'view.holdsUnknown ? "hold availability unknown. List holds or retry." : ',to:'',failure:'hold availability unknown'},
 {name:'list-title-agreement',from:'return run.held && (',to:'return true && (',failure:'true !== false'},
]) {
 const dir=await mkdtemp(root+'/'+c.name+'-');await mkdir(dir+'/hack/webui',{recursive:true});await mkdir(dir+'/internal/api',{recursive:true});
 await writableCopy('internal/api/ui',dir+'/internal/api/ui');await cp('hack/webui/run-actions-unit.mjs',dir+'/hack/webui/run-actions-unit.mjs');
 const path=dir+'/internal/api/ui/run.js',source=await readFile(path,'utf8');assert.equal(source.split(c.from).length,2,c.name+' target');await writeFile(path,source.replace(c.from,c.to));
 const result=spawnSync('node',['--test',dir+'/hack/webui/run-actions-unit.mjs'],{encoding:'utf8'}),output=result.stdout+result.stderr;await writeFile(dir+'/test.log',output);
 assert.equal(result.status,1,c.name+' must fail');assert.ok(output.includes(c.failure),c.name+' deciding assertion: '+output);console.log('Removal control passed: '+c.name);
}
await runControls('run-review',[
 {name:'disabled-resume-invitation',file:'run.js',from:'unavailable || hold.remedy ||',to:'hold.remedy ||',failure:'held action invitation or single fact home is wrong'},
 {name:'resume-label-from-hold',file:'run.js',from:'action(hold ? "Resume from here"',to:'action(step.status === "held" ? "Resume from here"',failure:'held action invitation or single fact home is wrong'},
 {name:'held-one-home',file:'run.js',from:'step.display_reason === "held for a fix" && runHeld(view.run || {})',to:'false',failure:'held action invitation or single fact home is wrong'},
]);

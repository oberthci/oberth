import {writableCopy} from './writable-copy-unit.mjs';
import {cp,mkdir,readFile,writeFile,mkdtemp} from 'node:fs/promises';
import {resolve} from 'node:path';
import assert from 'node:assert/strict';
import vm from 'node:vm';
import {inLane,runSelectedControls,applyTarget,nodeTest,runsDirectly,testFailed} from './removal-controls.mjs';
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
}
const retry='step retry only invites the server-approved dependency of a live hold';
const unitControls=[
 {name:'server-offer',file:'run.js',from:'!refusal && step.rerun_from',to:'!refusal',test:retry,failure:'only the server offers a step'},
 {name:'offer-needs-live-hold',file:'run.js',from:'!refusal && step.rerun_from',to:'step.rerun_from',test:retry,failure:'a closed hold takes the offer away'},
 {name:'failed-hold-lookup',file:'run.js',from:'view.holdsUnknown ? "hold availability unknown. List holds or retry." : ',to:'',test:retry,failure:'hold availability unknown'},
 {name:'list-title-agreement',file:'run.js',from:'return run.held && (',to:'return true && (',test:'run title marks only a currently projected hold that the list also marks',failure:'true !== false'},
];
const browserControls=inLane('run-review',[
 {name:'disabled-resume-invitation',file:'run.js',from:'unavailable || hold.remedy ||',to:'hold.remedy ||',failure:'held action invitation or single fact home is wrong'},
 {name:'resume-label-from-hold',file:'run.js',from:'action(hold ? "Resume from here"',to:'action(step.status === "held" ? "Resume from here"',failure:'held action invitation or single fact home is wrong'},
 {name:'held-one-home',file:'run.js',from:'displayReason === "held for a fix" && (timeline || runHeld(view.run || {}))',to:'false',failure:'held action invitation or single fact home is wrong'},
]);
export const controls=[...unitControls,...browserControls];
if(runsDirectly(import.meta.url)){
const actionSource=await readFile('internal/api/ui/run.js','utf8');oneStepActions(actionSource);
const root=resolve(process.env.OBERTH_UI_ARTIFACTS||'.cache/webui','run-actions-controls');await mkdir(root,{recursive:true});
for(const c of unitControls.filter(control=>!process.argv[2]||process.argv.slice(2).includes(control.name))) {
 const dir=await mkdtemp(root+'/'+c.name+'-');await mkdir(dir+'/hack/webui',{recursive:true});await mkdir(dir+'/internal/api',{recursive:true});
 await writableCopy('internal/api/ui',dir+'/internal/api/ui');await cp('hack/webui/run-actions-unit.mjs',dir+'/hack/webui/run-actions-unit.mjs');
 const path=dir+'/internal/api/ui/'+c.file;await writeFile(path,applyTarget(await readFile(path,'utf8'),c,c.name));
 const result=nodeTest(dir+'/hack/webui/run-actions-unit.mjs');await writeFile(dir+'/test.log',result.output);
 assert.equal(result.status,1,c.name+' must fail');assert.ok(testFailed(result.output,c.test)&&result.output.includes(c.failure),c.name+' deciding assertion: '+result.output);console.log('Removal control passed: '+c.name);
}
await runSelectedControls(browserControls);
}

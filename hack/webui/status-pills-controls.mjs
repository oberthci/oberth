import {readFile,writeFile,mkdir} from 'node:fs/promises';
import {spawnSync} from 'node:child_process';
import {resolve} from 'node:path';
import {check} from './cdp.mjs';

// Each control removes one production behaviour, requires its browser assertion
// to fail, and restores the source even when the gate fails unexpectedly.
const root=resolve(process.env.OBERTH_UI_ARTIFACTS||'.cache/webui','removal-controls');
await mkdir(root,{recursive:true});
const controls=[
 {name:'width',file:'app.css',from:'inline-size: 13ch; ',to:'',failure:'run pills have unequal widths'},
 {name:'date-room',file:'app.css',from:'minmax(calc(7ch + 6px), 1fr) max-content;',to:'minmax(calc(7ch + 6px), 1fr) auto;',failure:'status pills clip content or change row height'},
 {name:'wrench',file:'app.js',from:'kind === "other" && reason === "assisted; not evidence"',to:'false',failure:'assisted pass lacks its wrench'},
 {name:'accessible-reason',file:'run.js',from:'"aria-label": label',to:'"aria-label": "assisted"',failure:'assisted wrench lacks its accessible reason'},
 {name:'tooltip',file:'app.js',from:', title: kind === "other" ? reason : null',to:'',failure:'qualified pass lost its bounded reason tooltip'},
];
const results=[];
for(const control of controls) {
 const file='internal/api/ui/'+control.file,source=await readFile(file,'utf8');
 check(source.includes(control.from),'control target missing: '+control.name);
 try {
  await writeFile(file,source.replace(control.from,control.to));
  const artifacts=resolve(root,control.name);
  const result=spawnSync('bash',['hack/ui-check.sh','--only=status-pills'],{env:{...process.env,OBERTH_UI_ARTIFACTS:artifacts},encoding:'utf8'});
  const output=result.stdout+result.stderr;
  await writeFile(resolve(root,control.name+'.log'),output);
  check(result.status===1&&output.includes(control.failure),'removal control did not reach its deciding assertion: '+control.name+'\n'+output);
  results.push({name:control.name,exit:result.status,assertion:control.failure});
  console.log('Removal control passed: '+control.name);
 } finally {await writeFile(file,source);}
}
await writeFile(resolve(root,'results.json'),JSON.stringify(results,null,2)+'\n');

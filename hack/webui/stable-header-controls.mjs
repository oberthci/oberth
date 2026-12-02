import {readFile,writeFile,mkdir} from 'node:fs/promises';
import {spawnSync} from 'node:child_process';
import {resolve} from 'node:path';
import {check} from './cdp.mjs';

const root=resolve(process.env.OBERTH_UI_ARTIFACTS||'.cache/webui','removal-controls');
await mkdir(root,{recursive:true});
const controls=[
 {name:'reserved-reason',file:'app.css',from:'.run-reason { min-height: 22px; }',to:'',failure:'reason line is not reserved'},
 {name:'stable-counts',file:'run.js',from:'matchMedia("(max-width: 759px)").matches || width > row.clientWidth',to:'width > row.clientWidth',failure:'run header height changes across lifecycle'},
 {name:'single-line',file:'app.css',from:'text-align: left; white-space: nowrap; overflow: hidden;',to:'text-align: left; overflow: hidden;',failure:'reason line is not reserved'},
 {name:'ellipsis',file:'app.css',from:'text-overflow: ellipsis; }\n.summary-text:hover',to:'}\n.summary-text:hover',failure:'summary is not one truncated line'},
 {name:'accessible-text',file:'run.js',from:'class: "summary-text", "data-key": kind, "aria-label": text',to:'class: "summary-text", "data-key": kind, "aria-label": kind',failure:'summary lost full accessible text'},
 {name:'hover',file:'run.js',from:'tip.showPopover(); placeSummary(tip, trigger);',to:'',failure:'summary disclosure .run-reason .summary-tip true'},
 {name:'click',file:'run.js',from:'popup.showPopover(); placeSummary(popup, trigger);',to:'',failure:'summary disclosure .run-reason .summary-popup true mouse'},
 {name:'close',file:'run.js',from:'onclick: () => popup.hidePopover()',to:'onclick: () => {}',failure:'summary disclosure .run-reason .summary-popup false close'},
 {name:'Escape',file:'app.js',from:'if (event.key === "Escape" && popup) { event.preventDefault(); popup.hidePopover(); return; }\n if (event.target.closest(".summary-popup")) return;',to:'',failure:'summary disclosure .run-reason .summary-popup false Escape'},
 {name:'viewport',file:'app.css',from:'max-width: min(36rem, calc(100vw - 16px));',to:'',failure:'hover lost full summary tooltip'},
 {name:'live-popover',file:'app.js',from:'const expanded = region.querySelector(".summary-popup:popover-open")?.parentElement.dataset.key;',to:'const expanded = null;',failure:'summary disclosure .run-reason .summary-popup true refresh'},
 {name:'cleared-reason',file:'app.js',from:'retained?.querySelector(".summary-text")?.click();',to:'retained?.querySelector(".summary-text").click();',failure:'clearing an open reason broke the run refresh'},
];
const results=[];
for(const control of controls) {
 const file='internal/api/ui/'+control.file,source=await readFile(file,'utf8');
 check(source.split(control.from).length===2,'control target missing or ambiguous: '+control.name);
 try {
  await writeFile(file,source.replace(control.from,control.to));
  const artifacts=resolve(root,control.name);
  const result=spawnSync('bash',['hack/ui-check.sh','--only=stable-header'],{env:{...process.env,OBERTH_UI_ARTIFACTS:artifacts},encoding:'utf8'});
  const output=result.stdout+result.stderr;
  await writeFile(resolve(root,control.name+'.log'),output);
  check(result.status===1&&output.includes(control.failure),'removal did not reach its deciding assertion: '+control.name+'\n'+output);
  results.push({name:control.name,exit:result.status,assertion:control.failure});
  console.log('Removal control passed: '+control.name);
 } finally {await writeFile(file,source);}
}
await writeFile(resolve(root,'results.json'),JSON.stringify(results,null,2)+'\n');

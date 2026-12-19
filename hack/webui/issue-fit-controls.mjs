import {inLane,runSelectedControls,applyTarget,nodeTest,runsDirectly,testFailed} from './removal-controls.mjs';
import {readFile,writeFile,mkdir} from 'node:fs/promises';
import {writableCopy} from './writable-copy-unit.mjs';
import {resolve} from 'node:path';
import assert from 'node:assert/strict';

const browserControls=[
 ...inLane('issue-holder',[
 {name:'activity-yields-before-agent',file:'issues.css',from:'.issues.agent-hidden .agent { display: none; }',to:`.issues.agent-hidden .agent { display: none; }
@media (min-width: 1100px) {
 .issues.agent-room { grid-template-columns: max-content minmax(0, 1fr) repeat(2, max-content); }
 .issues.agent-room.lens-all { grid-template-columns: max-content minmax(0, 1fr) repeat(3, max-content); }
 .issues.agent-room .touched { display: block; }
 .issues.agent-room.agent-hidden { grid-template-columns: max-content minmax(0, 1fr) max-content; }
 .issues.agent-room.agent-hidden.lens-all { grid-template-columns: max-content minmax(0, 1fr) repeat(2, max-content); }
}`,failure:'Agent must be whole or its column hidden'},
 ]),
];
const compact={name:'compact-activity-age',file:'issues.js',from:'return time(issue.updated_at, {class: "touched", "data-compact": "true"}, now);',to:'return h("span", {class:"touched"}, "Updated ", time(issue.updated_at, {"data-compact":"true"}, now));',failure:'last activity is neutral, compact and local with an offset for every issue'};
export const controls=[...browserControls,compact];

if(runsDirectly(import.meta.url)){
await runSelectedControls(browserControls);
if(!process.argv[2]||process.argv.slice(2).includes(compact.name)){
 const source=resolve('internal/api/ui'),root=resolve(process.env.OBERTH_UI_ARTIFACTS||'.cache/webui','compact-activity-control');
 await mkdir(root,{recursive:true});await writableCopy(source,root+'/ui');
 const file=root+'/ui/'+compact.file,original=await readFile(file,'utf8');
 await writeFile(file,applyTarget(original,compact,compact.name));
 const result=nodeTest('hack/webui/polish-unit.mjs',{env:{...process.env,POLISH_UI_DIR:root+'/ui'}});
 await writeFile(root+'/check.log',result.output);
 assert.equal(result.status,1,'compact timestamp mutation survived');
 assert.ok(testFailed(result.output,compact.failure),'compact timestamp deciding test');
 assert.equal(await readFile(source+'/'+compact.file,'utf8'),original,'control changed source');
 console.log('Removal control passed: '+compact.name);
}
}

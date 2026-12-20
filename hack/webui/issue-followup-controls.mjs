import {writableCopy} from './writable-copy-unit.mjs';
import {mkdir,readFile,writeFile,mkdtemp} from 'node:fs/promises';
import {resolve} from 'node:path';
import assert from 'node:assert/strict';
import {inLane,runSelectedControls,applyTarget,nodeTest,runsDirectly,testFailed} from './removal-controls.mjs';

// Unit controls name the issue-followup-unit test they must fail; browser
// controls name their lane and its deciding assertion.
const unitControls=[
 {name:'detail-aggregate-read',file:'issues.js',from:'  const issue = await readWorkspaceIssue(id, signal);',to:'  const issue = await readWorkspaceIssue(id, signal); await readIssuePage({limit: 1}, signal, true);',test:'detail uses milestone context from the issue without an aggregate read'},
 {name:'dead-helper',file:'upstreams.js',from:'"use strict";',to:'"use strict"; function hasViewFilters() {}',test:'unused upstream helper functions have no surviving definitions'},
];
const browserControls=inLane('issue-followup',[
]);
export const controls=[...unitControls,...browserControls];

if(runsDirectly(import.meta.url)){
const artifacts=resolve(process.env.OBERTH_UI_ARTIFACTS||'.cache/webui','unit-controls');await mkdir(artifacts,{recursive:true});
for(const c of unitControls.filter(control=>!process.argv[2]||process.argv.slice(2).includes(control.name))) {
 const dir=await mkdtemp(artifacts+'/'+c.name+'-');
 await writableCopy('internal/api/ui',dir+'/ui');
 const path=dir+'/ui/'+c.file;await writeFile(path,applyTarget(await readFile(path,'utf8'),c,c.name));
 const result=nodeTest('hack/webui/issue-followup-unit.mjs',{env:{...process.env,OBERTH_UNIT_UI_DIR:dir+'/ui'}});await writeFile(dir+'/test.log',result.output);
 assert.equal(result.status,1,c.name+' must fail');assert.ok(testFailed(result.output,c.test),c.name+' deciding test: '+result.output);console.log('Removal control passed: '+c.name);
}
await runSelectedControls(browserControls);
}

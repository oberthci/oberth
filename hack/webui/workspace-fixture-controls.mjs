import {readFile,writeFile,mkdir} from 'node:fs/promises';
import {resolve} from 'node:path';
import assert from 'node:assert/strict';
import {writableCopy} from './writable-copy-unit.mjs';
import {applyTarget,nodeTest,runsDirectly,testFailed} from './removal-controls.mjs';
export const controlRoot=new URL('./',import.meta.url);
export const controls=[
 {name:'disjoint-views',file:'workspace-fixture.mjs',from:'const view=classify(issue);',to:"const view='backlog';",failure:'workspace and title fixtures derive disjoint view counts from their evidence'},
 {name:'released-subset',file:'workspace-fixture.mjs',from:"if(view==='merged'&&issue.delivery==='released')counts.released++;",to:'',failure:'fixture counts retain every view, released subset and distinct live claimant'},
 {name:'summary-refresh',file:'workspace-fixture.mjs',from:'  refreshFixtureCounts(data);',to:'',failure:'fixture API recomputes page, parent, detail and unassigned counts after evidence changes'},
];
if(runsDirectly(import.meta.url)){
const root=resolve(process.env.OBERTH_UI_ARTIFACTS||'.cache/webui','workspace-fixture-controls');
const source=await readFile(new URL('./workspace-fixture.mjs',import.meta.url),'utf8');
for(const control of controls){
 const {name,failure}=control;
 const directory=resolve(root,name);await mkdir(directory,{recursive:true});await writableCopy(new URL('.',import.meta.url),directory);
 await writeFile(directory+'/workspace-fixture.mjs',applyTarget(source,control,name));
 const result=nodeTest(directory+'/workspace-fixture-unit.mjs',{pattern:'^'+failure+'$'});
 await writeFile(directory+'/check.log',result.output);
 assert.equal(result.status,1,name+' removal must fail');assert.ok(testFailed(result.output,failure),name+' deciding assertion');
 assert.equal(await readFile(new URL('./workspace-fixture.mjs',import.meta.url),'utf8'),source,'control changed source');console.log('Removal control passed: '+name);
}
}

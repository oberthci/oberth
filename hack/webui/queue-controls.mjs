import {writableCopy} from './writable-copy-unit.mjs';
import {readFile,writeFile,mkdir} from 'node:fs/promises';
import {resolve} from 'node:path';
import assert from 'node:assert/strict';
import {applyTarget,eachControl,nodeTest,runsDirectly,testFailed} from './removal-controls.mjs';

export const controlRoot=new URL('./',import.meta.url);
export const controls=[
 {name:'swallowed-failure',file:'check.mjs',from:'failures.push({name,message:error?.message||String(error),stack:error?.stack});',to:'',test:'all failed lanes are printed once even when the main lane fails',failure:'a failing lane must keep the exit nonzero'},
 {name:'audit-union',file:'check.mjs',from:'requests.push(...owned.requests);',to:'',test:'isolated lanes retain the existing cumulative read-only audit',failure:'late mutations from issueTabs reach the audit'},
];
if(runsDirectly(import.meta.url)){
const root=resolve(process.env.OBERTH_UI_ARTIFACTS||'.cache/webui','queue-controls');
const source=await readFile(new URL('./check.mjs',import.meta.url),'utf8');
await eachControl(controls,async control=>{
 const directory=resolve(root,control.name);await mkdir(directory,{recursive:true});
 await writableCopy(new URL('.',import.meta.url),directory);
 await writeFile(directory+'/check.mjs',applyTarget(source,control,control.name));
 const result=nodeTest(directory+'/check-unit.mjs',{pattern:'^'+control.test+'$'});
 await writeFile(directory+'/check.log',result.output);
 assert.equal(result.status,1,'control survived '+control.name);
 assert.ok(testFailed(result.output,control.test)&&result.output.includes(control.failure),result.output);
 assert.equal(await readFile(new URL('./check.mjs',import.meta.url),'utf8'),source,'control changed source');
 console.log('Removal control passed: '+control.name);
});
}

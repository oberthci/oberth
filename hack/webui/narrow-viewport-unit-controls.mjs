import {readFile,writeFile,mkdir,copyFile} from 'node:fs/promises';
import {resolve} from 'node:path';
import assert from 'node:assert/strict';
import {applyTarget,nodeTest,runsDirectly,testFailed} from './removal-controls.mjs';

export const controlRoot=new URL('./',import.meta.url);
export const controls=[
 {name:'header-widths',file:'narrow-viewport.mjs',from:'const releaseWidths=[1000,1001,1039,1040,1066,1067,1099];',to:'const releaseWidths=[];',failure:'header measurements cover 1000-1099 with both classic scrollbars'},
 {name:'full-header-widths',file:'narrow-viewport.mjs',from:'1220,1299,1300,1301]);',to:'1220,1300]);',failure:'full header edge covers adjacent widths in every theme and gutter'},
 {name:'release-label',file:'narrow-viewport.mjs',from:"document.querySelector('#server .ver').textContent='v0.30.100-rc.12';",to:'',failure:'each header measurement restores the release label after a status poll',occurrences:3},
];
if(runsDirectly(import.meta.url)){
const source=new URL('./narrow-viewport.mjs',import.meta.url),original=await readFile(source,'utf8');
const root=resolve(process.env.OBERTH_UI_ARTIFACTS||'.cache/webui','narrow-viewport-unit-controls'),results=[];
for(const control of controls) {
 const {name,failure}=control,changed=applyTarget(original,control,name);
 const artifacts=resolve(root,name);await mkdir(artifacts,{recursive:true});
 await copyFile(new URL('./narrow-viewport-unit.mjs',import.meta.url),resolve(artifacts,'narrow-viewport-unit.mjs'));
 await copyFile(new URL('./header-labels.mjs',import.meta.url),resolve(artifacts,'header-labels.mjs'));
 await copyFile(new URL('./page-overflow.mjs',import.meta.url),resolve(artifacts,'page-overflow.mjs'));
 await writeFile(resolve(artifacts,'narrow-viewport.mjs'),changed);
 const result=nodeTest(resolve(artifacts,'narrow-viewport-unit.mjs'),{pattern:failure});
 await writeFile(resolve(artifacts,'check.log'),result.output);
 assert.equal(result.status,1,name+' removal must fail');
 assert.ok(testFailed(result.output,failure),name+' deciding assertion');
 assert.equal(await readFile(source,'utf8'),original,name+' source unchanged');
 results.push({name,exit:result.status,assertion:failure,sourceUnchanged:true});
 console.log('Removal control passed: '+name);
}
await writeFile(resolve(root,'results.json'),JSON.stringify(results,null,2)+'\n');
}

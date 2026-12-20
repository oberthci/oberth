import {readFile,writeFile,mkdir,copyFile} from 'node:fs/promises';
import {resolve} from 'node:path';
import assert from 'node:assert/strict';
import {applyTarget,eachControl,nodeTest,runsDirectly,testFailed} from './removal-controls.mjs';

export const controlRoot=new URL('./',import.meta.url);
export const controls=[
 {name:'generic-scrollers',file:'page-overflow.mjs',from:"||['auto','scroll'].includes(document.defaultView.getComputedStyle(node).overflowX)",to:'',failure:'page overflow catches arbitrary visible scrollers inside main'},
];
if(runsDirectly(import.meta.url))await eachControl(controls,async control=>{
 const source=new URL(control.file,controlRoot),original=await readFile(source,'utf8');
 const root=resolve(process.env.OBERTH_UI_ARTIFACTS||'.cache/webui','page-overflow-unit-control');
 await mkdir(root,{recursive:true});
 await copyFile(new URL('./page-overflow-unit.mjs',import.meta.url),resolve(root,'page-overflow-unit.mjs'));
 await writeFile(resolve(root,control.file),applyTarget(original,control,control.name));
 const result=nodeTest(resolve(root,'page-overflow-unit.mjs'),{pattern:control.failure});
 await writeFile(resolve(root,'check.log'),result.output);
 assert.equal(result.status,1,'removing generic detection must fail');
 assert.ok(testFailed(result.output,control.failure),'deciding assertion');
 assert.equal(await readFile(source,'utf8'),original,'source unchanged');
 await writeFile(resolve(root,'results.json'),JSON.stringify({name:control.name,exit:result.status,assertion:control.failure,sourceUnchanged:true},null,2)+'\n');
 console.log('Removal control passed: '+control.name);
});

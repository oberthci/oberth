import {mkdtemp,readFile,writeFile,mkdir} from 'node:fs/promises';
import {writableCopy} from './writable-copy-unit.mjs';
import {resolve,join} from 'node:path';
import {tmpdir} from 'node:os';
import assert from 'node:assert/strict';
import {applyTarget,eachControl,nodeTest,runsDirectly,testFailed} from './removal-controls.mjs';
export const controls=[
 {name:'activity-tick',file:'app.js',from:'relativeAge(node.dateTime, now, node.dataset.compact)',to:'relativeAge(node.dateTime, now)',failure:'a compact age stays compact on the display clock'},
 {name:'digits',file:'issues.js',from:'useGrouping: false',to:'useGrouping: true',failure:'page positions use plain digits'},
];
if(runsDirectly(import.meta.url)){
const root=await mkdtemp(join(tmpdir(),'polish-controls-'));
const results=[];
await eachControl(controls,async control=>{
 const {name,file,failure}=control;
 const dir=join(root,name);await writableCopy('internal/api/ui',dir);
 const path=join(dir,file),text=await readFile(path,'utf8');await writeFile(path,applyTarget(text,control,name));
 const result=nodeTest('hack/webui/polish-unit.mjs',{env:{...process.env,POLISH_UI_DIR:dir}});
 assert.equal(result.status,1,name+' removal must fail');assert.ok(testFailed(result.output,failure),name+' assertion');
 assert.equal(await readFile(join('internal/api/ui',file),'utf8'),text,name+' source unchanged');
 const artifacts=resolve(process.env.OBERTH_UI_ARTIFACTS||'.cache/webui','polish-unit-controls');await mkdir(artifacts,{recursive:true});await writeFile(join(artifacts,name+'.log'),result.output);
 results.push({name,failed:true,sourceUnchanged:true});
});
console.log(JSON.stringify(results,null,2));
}

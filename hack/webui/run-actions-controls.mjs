import {writableCopy} from './writable-copy-unit.mjs';
import {cp,mkdir,readFile,writeFile,mkdtemp} from 'node:fs/promises';
import {spawnSync} from 'node:child_process';
import {resolve} from 'node:path';
import assert from 'node:assert/strict';
import {runControls} from './removal-controls.mjs';
const root=resolve(process.env.OBERTH_UI_ARTIFACTS||'.cache/webui','run-actions-controls');await mkdir(root,{recursive:true});
for(const c of [
 {name:'unarmed-retry',from:'if (unarmed) refusal = unarmed.reason;',to:'if (false) refusal = unarmed.reason;',failure:'credential route'},
 {name:'downstream-retry',from:'from >= held',to:'false',failure:'before the held step'},
 {name:'off-page-upstream-availability',from:'held >= 0 && from >= held',to:'held < 0 || from >= held',failure:'passed producer stays reachable'},
 {name:'failed-hold-lookup',from:'view.holdsUnknown ? "hold availability unknown. List holds or retry." : ',to:'',failure:'hold availability unknown'},
 {name:'list-title-agreement',from:'return run.held && (',to:'return true && (',failure:'true !== false'},
]) {
 const dir=await mkdtemp(root+'/'+c.name+'-');await mkdir(dir+'/hack/webui',{recursive:true});await mkdir(dir+'/internal/api',{recursive:true});
 await writableCopy('internal/api/ui',dir+'/internal/api/ui');await cp('hack/webui/run-actions-unit.mjs',dir+'/hack/webui/run-actions-unit.mjs');
 const path=dir+'/internal/api/ui/run.js',source=await readFile(path,'utf8');assert.equal(source.split(c.from).length,2,c.name+' target');await writeFile(path,source.replace(c.from,c.to));
 const result=spawnSync('node',['--test',dir+'/hack/webui/run-actions-unit.mjs'],{encoding:'utf8'}),output=result.stdout+result.stderr;await writeFile(dir+'/test.log',output);
 assert.equal(result.status,1,c.name+' must fail');assert.ok(output.includes(c.failure),c.name+' deciding assertion: '+output);console.log('Removal control passed: '+c.name);
}
await runControls('run-review',[
 {name:'disabled-resume-invitation',file:'run.js',from:'unavailable || hold.remedy ||',to:'hold.remedy ||',failure:'held action invitation or single fact home is wrong'},
 {name:'resume-label-from-hold',file:'run.js',from:'action(hold ? "Resume from here"',to:'action(step.status === "held" ? "Resume from here"',failure:'held action invitation or single fact home is wrong'},
 {name:'held-one-home',file:'run.js',from:'step.display_reason === "held for a fix" && runHeld(view.run || {})',to:'false',failure:'held action invitation or single fact home is wrong'},
]);

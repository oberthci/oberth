import {mkdir,readFile,writeFile} from 'node:fs/promises';
import {spawnSync} from 'node:child_process';
import {resolve} from 'node:path';
import assert from 'node:assert/strict';
import {applyTarget,eachControl,goTestFailed,runsDirectly} from './removal-controls.mjs';
export const controlRoot=new URL('../../internal/service/',import.meta.url);
export const controls=[
 {name:'canonical-unknown-hold-detail',file:'held_steps.go',from:'Live holds for a fix could not be verified. List holds or retry.',to:'Live debugging holds could not be verified. List holds or retry.',goTest:'TestUnknownHoldDetailUsesCanonicalVocabulary'},
];
if(runsDirectly(import.meta.url)){
 const root=resolve(process.env.OBERTH_UI_ARTIFACTS||'.cache/webui','hold-words-control');await mkdir(root,{recursive:true});
 await eachControl(controls,async control=>{
  const source=resolve('internal/service',control.file),text=await readFile(source,'utf8'),copy=root+'/'+control.file;
  await writeFile(copy,applyTarget(text,control,control.name));
  const overlay=root+'/overlay.json';await writeFile(overlay,JSON.stringify({Replace:{[source]:copy}}));
  const result=spawnSync('go',['test','-race','-count=1','-overlay='+overlay,'-run','^'+control.goTest+'$','./internal/service'],{encoding:'utf8'}),output=result.stdout+result.stderr;await writeFile(root+'/test.log',output);
  assert.equal(result.status,1);assert.ok(goTestFailed(output,control.goTest),output);assert.equal(await readFile(source,'utf8'),text);console.log('Removal control passed: '+control.name);
 });
}

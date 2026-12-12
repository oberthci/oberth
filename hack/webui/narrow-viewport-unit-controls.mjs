import {readFile,writeFile,mkdir,copyFile} from 'node:fs/promises';
import {resolve} from 'node:path';
import {spawnSync} from 'node:child_process';
import assert from 'node:assert/strict';

const source=new URL('./narrow-viewport.mjs',import.meta.url),original=await readFile(source,'utf8');
const root=resolve(process.env.OBERTH_UI_ARTIFACTS||'.cache/webui','narrow-viewport-unit-controls'),results=[];
for(const [name,from,to,failure,occurrences=1] of [
 ['header-widths','const releaseWidths=[1000,1001,1039,1040,1066,1067,1099];','const releaseWidths=[];','header measurements cover 1000-1099 with both classic scrollbars'],
 ['full-header-widths','1220,1299,1300,1301]);','1220,1300]);','full header edge covers adjacent widths in every theme and gutter'],
 ['release-label',"document.querySelector('#server .ver').textContent='v0.30.100-rc.12';",'','each header measurement restores the release label after a status poll',2],
]) {
 assert.equal(original.split(from).length,occurrences+1,name+' target');
 const artifacts=resolve(root,name);await mkdir(artifacts,{recursive:true});
 await copyFile(new URL('./narrow-viewport-unit.mjs',import.meta.url),resolve(artifacts,'narrow-viewport-unit.mjs'));
 await copyFile(new URL('./header-labels.mjs',import.meta.url),resolve(artifacts,'header-labels.mjs'));
 await copyFile(new URL('./page-overflow.mjs',import.meta.url),resolve(artifacts,'page-overflow.mjs'));
 await writeFile(resolve(artifacts,'narrow-viewport.mjs'),original.replaceAll(from,to));
 const result=spawnSync(process.execPath,['--test','--test-name-pattern='+failure,resolve(artifacts,'narrow-viewport-unit.mjs')],{encoding:'utf8'});
 await writeFile(resolve(artifacts,'check.log'),result.stdout+result.stderr);
 assert.equal(result.status,1,name+' removal must fail');
 assert.ok(result.stdout.split('\n').some(line=>line.startsWith('not ok')&&line.includes(failure)),name+' deciding assertion');
 assert.equal(await readFile(source,'utf8'),original,name+' source unchanged');
 results.push({name,exit:result.status,assertion:failure,sourceUnchanged:true});
 console.log('Removal control passed: '+name);
}
await writeFile(resolve(root,'results.json'),JSON.stringify(results,null,2)+'\n');

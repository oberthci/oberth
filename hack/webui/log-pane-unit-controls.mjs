import {readFile,writeFile,mkdir,copyFile} from 'node:fs/promises';
import {resolve} from 'node:path';
import {spawnSync} from 'node:child_process';
import assert from 'node:assert/strict';

const source=new URL('../../internal/api/ui/log.js',import.meta.url),original=await readFile(source,'utf8');
const root=resolve(process.env.OBERTH_UI_ARTIFACTS||'.cache/webui','log-pane-unit-controls');
for(const [name,from,to] of [
 ['missing-explanation','regions.status.replaceChildren(empty(message)); regions.update?.({meta: {reason: message[0]}});',''],
 ['terminal-no-pod-stop','if (absent) return;',''],
 ['missing-log-wake','await waitLogRetry(view, error.retry || 5000, signal); continue;','await waitRetry(error.retry || 5000, signal); continue;'],
]) {
 const lane=resolve(root,name),tests=resolve(lane,'hack/webui'),ui=resolve(lane,'internal/api/ui');
 await mkdir(tests,{recursive:true});await mkdir(ui,{recursive:true});
 await copyFile(new URL('./log-pane-unit.mjs',import.meta.url),resolve(tests,'log-pane-unit.mjs'));
 await copyFile(new URL('../../internal/api/ui/app.js',import.meta.url),resolve(ui,'app.js'));
 assert.equal(original.split(from).length,2,'control target '+name);
 await writeFile(resolve(ui,'log.js'),original.replace(from,to));
 const result=spawnSync(process.execPath,['--test',resolve(tests,'log-pane-unit.mjs')],{encoding:'utf8'});
 await writeFile(resolve(lane,'check.log'),result.stdout+result.stderr);
 assert.equal(result.status,1,'control survived '+name);
 assert.ok(result.stdout.includes('not ok 7 - missing attempt logs'),'deciding test '+name);
 assert.equal(await readFile(source,'utf8'),original,'source unchanged');
 console.log('Removal control passed: '+name);
}

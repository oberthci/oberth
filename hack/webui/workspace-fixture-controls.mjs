import {readFile,writeFile,mkdir} from 'node:fs/promises';
import {resolve} from 'node:path';
import {spawnSync} from 'node:child_process';
import assert from 'node:assert/strict';
import {writableCopy} from './writable-copy-unit.mjs';
const root=resolve(process.env.OBERTH_UI_ARTIFACTS||'.cache/webui','workspace-fixture-controls');
const source=await readFile(new URL('./workspace-fixture.mjs',import.meta.url),'utf8');
for(const [name,from,to,test] of [
 ['disjoint-views','const view=classify(issue);',"const view='backlog';",'workspace and title fixtures derive disjoint view counts from their evidence'],
 ['released-subset',"if(view==='merged'&&issue.delivery==='released')counts.released++;",'','fixture counts retain every view, released subset and distinct live claimant'],
 ['summary-refresh','  refreshFixtureCounts(data);','','fixture API recomputes page, parent, detail and unassigned counts after evidence changes'],
]){
 const directory=resolve(root,name);await mkdir(directory,{recursive:true});await writableCopy(new URL('.',import.meta.url),directory);
 assert.equal(source.split(from).length,2,name+' target');await writeFile(directory+'/workspace-fixture.mjs',source.replace(from,to));
 const result=spawnSync(process.execPath,['--test','--test-reporter=tap','--test-name-pattern=^'+test+'$',directory+'/workspace-fixture-unit.mjs'],{encoding:'utf8'});
 await writeFile(directory+'/check.log',result.stdout+result.stderr);
 assert.equal(result.status,1,name+' removal must fail');assert.ok(result.stdout.split('\n').some(line=>line.startsWith('not ok')&&line.includes(test)),name+' deciding assertion');
 assert.equal(await readFile(new URL('./workspace-fixture.mjs',import.meta.url),'utf8'),source,'control changed source');console.log('Removal control passed: '+name);
}

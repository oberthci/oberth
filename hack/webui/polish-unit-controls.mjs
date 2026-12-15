import {mkdtemp,readFile,writeFile,mkdir} from 'node:fs/promises';
import {writableCopy} from './writable-copy-unit.mjs';
import {resolve,join} from 'node:path';
import {tmpdir} from 'node:os';
import {spawnSync} from 'node:child_process';
import assert from 'node:assert/strict';
const root=await mkdtemp(join(tmpdir(),'polish-controls-'));
const controls=[
 ['done','milestones.js','(views.closed || 0) + (views.merged || 0)','(views.closed || 0)','done and breakdown use disjoint workspace counts'],
 ['breakdown','milestones.js','.filter(key => counts.views?.[key] > 0)','','done and breakdown use disjoint workspace counts'],
 ['activity','issues.js','return time(issue.updated_at, {class: "touched", "data-compact": "true"}, now);','return time(issue.updated_at, {class: "touched", "data-compact": null}, now);','last activity is neutral'],
 ['row-icons','issues.js','h("span", {class: "mark " + word, "aria-hidden": "true"})','statusInfo(word)','status descriptions are short'],
 ['run-row-icons','app.js','}, mark, status + \" \");','}, statusInfo(status) || mark, status + \" \");','status descriptions are short'],
 ['activity-tick','app.js','relativeAge(node.dateTime, now, node.dataset.compact)','relativeAge(node.dateTime, now)','last activity is neutral'],
 ['plain-copy','status-glossary.js','The last worker left. Someone needs to take over.','A stale lease has no work status.','status descriptions are short'],
 ['digits','issues.js','useGrouping: false','useGrouping: true','all shared counts use plain digits'],
 ['multi-select','milestones.js','selected.length > 1 ? selected.join(",") : null','null','milestone selections toggle independently'],
 ['paging','issue-data.js','delete query.hideIdle;','delete query.before; delete query.after; delete query.hideIdle;','multiple disjoint milestone pages'],
];
const results=[];
for(const [name,file,from,to,failure] of controls){
 const dir=join(root,name);await writableCopy('internal/api/ui',dir);
 const path=join(dir,file),text=await readFile(path,'utf8');assert.equal(text.split(from).length,2,name+' target');await writeFile(path,text.replace(from,to));
 const result=spawnSync('node',['--test','--test-reporter=tap','hack/webui/polish-unit.mjs'],{env:{...process.env,POLISH_UI_DIR:dir},encoding:'utf8'});
 assert.equal(result.status,1,name+' removal must fail');assert.ok(result.stdout.split('\n').some(line=>line.startsWith('not ok')&&line.includes(failure)),name+' assertion');
 assert.equal(await readFile(join('internal/api/ui',file),'utf8'),text,name+' source unchanged');
 const artifacts=resolve(process.env.OBERTH_UI_ARTIFACTS||'.cache/webui','polish-unit-controls');await mkdir(artifacts,{recursive:true});await writeFile(join(artifacts,name+'.log'),result.stdout+result.stderr);
 results.push({name,failed:true,sourceUnchanged:true});
}
console.log(JSON.stringify(results,null,2));

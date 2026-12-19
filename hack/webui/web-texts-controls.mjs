import {readFile,writeFile,mkdir,readdir} from 'node:fs/promises';
import {resolve} from 'node:path';
import {spawnSync} from 'node:child_process';
import assert from 'node:assert/strict';
import {writableCopy} from './writable-copy-unit.mjs';
const controls=[
 {name:'upstream',file:'status.js',from:'countText((repositories.upstreams || []).length, "upstream")',to:'number((repositories.upstreams || []).length) + " upstreams"'},
 {name:'summary-runs',file:'status.js',from:'countText(totals.window_run_count, "run")',to:'number(totals.window_run_count) + " runs"'},
 {name:'summary-resumes',file:'status.js',from:'countText(totals.resumes, "resume")',to:'number(totals.resumes) + " resumes"'},
 {name:'summary-reruns',file:'status.js',from:'countText(totals.steps_continued, "step")',to:'number(totals.steps_continued) + " steps"'},
 {name:'total-runs',file:'status.js',from:'countText(c.window_run_count, "run")',to:'c.window_run_count + " runs"'},
 {name:'repository-runs',file:'status.js',from:'countText(repo.window_run_count, "run")',to:'repo.window_run_count + " runs"'},
 {name:'activity-calls',file:'issues.js',from:'countText(row.calls, "call")',to:'number(row.calls) + " calls"'},
 {name:'key-meaning',file:'lists.js',from:'"SSH key: " + identity.source',to:'identity.source'},
 {name:'key-mark-title',file:'lists.js',from:'h("span", {title: key}',to:'h("span", {title: identity.source}'},
];
const source=resolve('internal/api/ui'),root=resolve(process.env.OBERTH_UI_ARTIFACTS||'.cache/webui','web-texts-controls');
await mkdir(root,{recursive:true});
const originals=new Map(await Promise.all((await readdir(source)).map(async file=>[file,await readFile(resolve(source,file),'utf8')]))),results=[];
for(const control of controls){
 const directory=resolve(root,control.name),copy=resolve(directory,'ui');await mkdir(directory,{recursive:true});await writableCopy(source,copy);
 const text=originals.get(control.file);assert.equal(text.split(control.from).length,2,'control target missing or ambiguous: '+control.name);
 await writeFile(resolve(copy,control.file),text.replace(control.from,control.to));
 const result=spawnSync('node',['--test','hack/webui/web-texts-unit.mjs'],{env:{...process.env,OBERTH_UNIT_UI_DIR:copy},encoding:'utf8'}),output=result.stdout+result.stderr;
 await writeFile(resolve(directory,'unit.log'),output);
 assert.equal(result.status,1,'control survived: '+control.name);assert.ok(output.includes('ERR_ASSERTION'),'control must reach an assertion: '+control.name);
 results.push({name:control.name,exit:result.status,sourceUnchanged:true});console.log('Removal control passed: '+control.name);
}
for(const [file,text] of originals)assert.equal(await readFile(resolve(source,file),'utf8'),text,'source changed: '+file);
await writeFile(resolve(root,'results.json'),JSON.stringify(results,null,2)+'\n');

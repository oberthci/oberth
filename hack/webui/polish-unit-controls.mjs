import {mkdtemp,readFile,writeFile,mkdir} from 'node:fs/promises';
import {writableCopy} from './writable-copy-unit.mjs';
import {resolve,join} from 'node:path';
import {tmpdir} from 'node:os';
import assert from 'node:assert/strict';
import {applyTarget,nodeTest,runsDirectly,testFailed} from './removal-controls.mjs';
export const controls=[
 {name:'done',file:'milestones.js',from:'number(views.closed) + "/"',to:'number((views.closed || 0) + (views.merged || 0)) + "/"',failure:'closed fraction and breakdown use disjoint workspace counts'},
 {name:'breakdown',file:'milestones.js',from:'.filter(key => counts.views?.[key] > 0)',to:'',failure:'closed fraction and breakdown use disjoint workspace counts'},
 {name:'activity',file:'issues.js',from:'return time(issue.updated_at, {class: "touched", "data-compact": "true"}, now);',to:'return time(issue.updated_at, {class: "touched", "data-compact": null}, now);',failure:'last activity is neutral, compact and local with an offset for every issue'},
 {name:'row-icons',file:'issues.js',from:'h("span", {class: "mark " + word, "aria-hidden": "true"})',to:'statusInfo(word)',failure:'status descriptions are short, plain and row pills contain no info buttons'},
 {name:'run-row-icons',file:'app.js',from:'}, mark, status + " ");',to:'}, statusInfo(status) || mark, status + " ");',failure:'status descriptions are short, plain and row pills contain no info buttons'},
 {name:'activity-tick',file:'app.js',from:'relativeAge(node.dateTime, now, node.dataset.compact)',to:'relativeAge(node.dateTime, now)',failure:'last activity is neutral, compact and local with an offset for every issue'},
 {name:'plain-copy',file:'status-glossary.js',from:'The last worker left. Someone needs to take over.',to:'A stale lease has no work status.',failure:'status descriptions are short, plain and row pills contain no info buttons'},
 {name:'digits',file:'issues.js',from:'useGrouping: false',to:'useGrouping: true',failure:'all shared counts use plain digits, including fractions and tab badges'},
 {name:'multi-select',file:'milestones.js',from:'selected.length > 1 ? selected.join(",") : null',to:'null',failure:'milestone selections toggle independently, clear cursors and exclude overlapping parent scopes'},
 {name:'paging',file:'issue-data.js',from:'delete query.hideIdle;',to:'delete query.before; delete query.after; delete query.hideIdle;',failure:'multiple disjoint milestone pages keep totals, view counts and both paging directions'},
];
if(runsDirectly(import.meta.url)){
const root=await mkdtemp(join(tmpdir(),'polish-controls-'));
const results=[];
for(const control of controls){
 const {name,file,failure}=control;
 const dir=join(root,name);await writableCopy('internal/api/ui',dir);
 const path=join(dir,file),text=await readFile(path,'utf8');await writeFile(path,applyTarget(text,control,name));
 const result=nodeTest('hack/webui/polish-unit.mjs',{env:{...process.env,POLISH_UI_DIR:dir}});
 assert.equal(result.status,1,name+' removal must fail');assert.ok(testFailed(result.output,failure),name+' assertion');
 assert.equal(await readFile(join('internal/api/ui',file),'utf8'),text,name+' source unchanged');
 const artifacts=resolve(process.env.OBERTH_UI_ARTIFACTS||'.cache/webui','polish-unit-controls');await mkdir(artifacts,{recursive:true});await writeFile(join(artifacts,name+'.log'),result.output);
 results.push({name,failed:true,sourceUnchanged:true});
}
console.log(JSON.stringify(results,null,2));
}

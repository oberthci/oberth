import {runControls} from './removal-controls.mjs';
import {readFile,writeFile,mkdir} from 'node:fs/promises';
import {writableCopy} from './writable-copy-unit.mjs';
import {resolve} from 'node:path';
import {spawnSync} from 'node:child_process';
import assert from 'node:assert/strict';

await runControls('issue-holder',[
 {name:'activity-yields-before-agent',file:'issues.css',from:'.issues.agent-hidden .agent { display: none; }',to:`.issues.agent-hidden .agent { display: none; }
@media (min-width: 1100px) {
 .issues.agent-room { grid-template-columns: max-content minmax(0, 1fr) repeat(2, max-content); }
 .issues.agent-room.lens-all { grid-template-columns: max-content minmax(0, 1fr) repeat(3, max-content); }
 .issues.agent-room .touched { display: block; }
 .issues.agent-room.agent-hidden { grid-template-columns: max-content minmax(0, 1fr) max-content; }
 .issues.agent-room.agent-hidden.lens-all { grid-template-columns: max-content minmax(0, 1fr) repeat(2, max-content); }
}`,failure:'Agent must be whole or its column hidden'},
]);

const source=resolve('internal/api/ui'),root=resolve(process.env.OBERTH_UI_ARTIFACTS||'.cache/webui','compact-activity-control');
await mkdir(root,{recursive:true});await writableCopy(source,root+'/ui');
const file=root+'/ui/issues.js',original=await readFile(file,'utf8');
const from='return time(issue.updated_at, {class: "touched", "data-compact": "true"}, now);';
assert.equal(original.split(from).length,2,'compact timestamp control target');
await writeFile(file,original.replace(from,'return h("span", {class:"touched"}, "Updated ", time(issue.updated_at, {"data-compact":"true"}, now));'));
const result=spawnSync(process.execPath,['--test','--test-reporter=tap','hack/webui/polish-unit.mjs'],{env:{...process.env,POLISH_UI_DIR:root+'/ui'},encoding:'utf8'});
await writeFile(root+'/check.log',result.stdout+result.stderr);
assert.equal(result.status,1,'compact timestamp mutation survived');
assert.match(result.stdout+result.stderr,/not ok.*last activity is neutral, compact and local/);
assert.equal(await readFile(source+'/issues.js','utf8'),original,'control changed source');
console.log('Removal control passed: compact-activity-age');

const priorFont=process.env.OBERTH_UI_FONT_SET;
try {
 process.env.OBERTH_UI_FONT_SET='nimbus';
 await runControls('narrow-viewport',[
  {name:'fractional-phone-header-room',file:'app.css',from:'@media (max-width: 359px) {',to:'@media (max-width: 399px) { #theme, #signout, #upstream-toggle { padding-inline: 3px; } }\n@media (max-width: 359px) {',failure:'phone header fractional edges must fit its padding'},
 ]);
}finally{
 if(priorFont===undefined)delete process.env.OBERTH_UI_FONT_SET;else process.env.OBERTH_UI_FONT_SET=priorFont;
}

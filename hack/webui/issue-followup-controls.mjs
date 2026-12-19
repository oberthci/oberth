import {writableCopy} from './writable-copy-unit.mjs';
import {mkdir,readFile,writeFile,mkdtemp} from 'node:fs/promises';
import {resolve} from 'node:path';
import assert from 'node:assert/strict';
import {inLane,runSelectedControls,applyTarget,nodeTest,runsDirectly,testFailed} from './removal-controls.mjs';

// Unit controls name the issue-followup-unit test they must fail; browser
// controls name their lane and its deciding assertion.
const unitControls=[
 {name:'detail-aggregate-read',file:'issues.js',from:'  const issue = await readWorkspaceIssue(id, signal);',to:'  const issue = await readWorkspaceIssue(id, signal); await readIssuePage({limit: 1}, signal, true);',test:'detail uses milestone context from the issue without an aggregate read'},
 {name:'working-count',file:'issue-views.js',from:'return counts.views?.[view] || 0;',to:'return counts.open || 0;',test:'workspace lease counts select working independently of stale and active counts'},
 {name:'working-selector',file:'issue-views.js',from:'readIssuePage({...choice, view, state: issueViewState(view), limit: 50}',to:'readIssuePage({...choice, view: "all", state: issueViewState(view), limit: 50}',test:'working rows use one server selection for arbitrary stale stretches and cursors'},
 {name:'return-view',file:'issue-views.js',from:'const next = {...choice, before: null, after: null, ...patch};',to:'const next = {...choice, before: null, after: null, ...patch}; if (next.query) next.view = "all";',test:'text filter preserves the chosen view across explicit navigation'},
 {name:'agent-singular',file:'milestones.js',from:'agents.online === 1 ? " agent" : " agents"',to:'" agents"',test:'agent presence is singular'},
 {name:'dead-helper',file:'upstreams.js',from:'"use strict";',to:'"use strict"; function hasViewFilters() {}',test:'unused upstream helper functions have no surviving definitions'},
];
const browserControls=inLane('issue-followup',[
 {name:'progress-colour',file:'issues.css',from:'.segment-progress { background: var(--running); }',to:'.segment-progress { background: var(--review); }',failure:'review work fills the in-progress segment'},
 {name:'desktop-header',file:'app.css',from:'header { gap: var(--space-2); padding-inline: max(12px,',to:'header { flex-wrap: wrap; padding-block: 8px; } header nav { order: 3; flex-basis: 100%; } header { gap: var(--space-2); padding-inline: max(12px,',failure:'header must be one row at 1100'},
 {name:'phone-header',file:'app.css',from:'header { flex-wrap: nowrap; gap: 3px;',to:'header { flex-direction: column; flex-wrap: nowrap; gap: 3px;',failure:'phone header must stay within 100px'},
]);
export const controls=[...unitControls,...browserControls];

if(runsDirectly(import.meta.url)){
const artifacts=resolve(process.env.OBERTH_UI_ARTIFACTS||'.cache/webui','unit-controls');await mkdir(artifacts,{recursive:true});
for(const c of unitControls.filter(control=>!process.argv[2]||process.argv.slice(2).includes(control.name))) {
 const dir=await mkdtemp(artifacts+'/'+c.name+'-');
 await writableCopy('internal/api/ui',dir+'/ui');
 const path=dir+'/ui/'+c.file;await writeFile(path,applyTarget(await readFile(path,'utf8'),c,c.name));
 const result=nodeTest('hack/webui/issue-followup-unit.mjs',{env:{...process.env,OBERTH_UNIT_UI_DIR:dir+'/ui'}});await writeFile(dir+'/test.log',result.output);
 assert.equal(result.status,1,c.name+' must fail');assert.ok(testFailed(result.output,c.test),c.name+' deciding test: '+result.output);console.log('Removal control passed: '+c.name);
}
await runSelectedControls(browserControls);
}

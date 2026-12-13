import {writableCopy} from './writable-copy-unit.mjs';
import {mkdir,readFile,writeFile,mkdtemp} from 'node:fs/promises';
import {spawnSync} from 'node:child_process';
import {resolve} from 'node:path';
import assert from 'node:assert/strict';
import {runControls} from './removal-controls.mjs';

const artifacts=resolve(process.env.OBERTH_UI_ARTIFACTS||'.cache/webui','unit-controls');await mkdir(artifacts,{recursive:true});
for(const c of [
 {name:'detail-aggregate-read',file:'issues.js',from:'  const issue = await readWorkspaceIssue(id, signal);',to:'  const issue = await readWorkspaceIssue(id, signal); await readIssuePage({limit: 1}, signal, true);',failure:'aggregate must not be read'},
 {name:'working-count',file:'issue-views.js',from:'return counts.views?.[view] || 0;',to:'return counts.active || 0;',failure:'400 !== 60'},
 {name:'working-selector',file:'issue-views.js',from:'readIssuePage({...choice, view, state: issueViewState(view), limit: 50}',to:'readIssuePage({...choice, view: "all", state: issueViewState(view), limit: 50}',failure:"'working'"},
 {name:'return-view',file:'issue-views.js',from:'else if (patch.view && !Object.hasOwn(patch, "query")) next.returnView = patch.view;',to:'',failure:"'working'"},
 {name:'orphan-return-view',file:'issue-views.js',from:'if (!next.query) next.returnView = null;',to:'if (!next.query) next.returnView = choice.returnView;',failure:'true !== false'},
 {name:'group-page-count',file:'milestones.js',from:'h("b", {}, number(rows.length))',to:'h("b", {}, number(scope ? page.total : rows.length))',failure:"'400' !== '1'"},
 {name:'group-count-label',file:'milestones.js',from:'" on this page"',to:'""',failure:'/on this page/'},
 {name:'agent-singular',file:'milestones.js',from:'agents.online === 1 ? " agent" : " agents"',to:'" agents"',failure:'/1 agent online/'},
 {name:'dead-helper',file:'upstreams.js',from:'"use strict";',to:'"use strict"; function hasViewFilters() {}',failure:'doesNotMatch'},
]) {
 const dir=await mkdtemp(artifacts+'/'+c.name+'-');
 await writableCopy('internal/api/ui',dir+'/ui');
 const path=dir+'/ui/'+c.file,text=await readFile(path,'utf8');assert.equal(text.split(c.from).length,2,c.name+' target');await writeFile(path,text.replace(c.from,c.to));
 const result=spawnSync('node',['--test','hack/webui/issue-followup-unit.mjs'],{env:{...process.env,OBERTH_UNIT_UI_DIR:dir+'/ui'},encoding:'utf8'}),output=result.stdout+result.stderr;await writeFile(dir+'/test.log',output);
 assert.equal(result.status,1,c.name+' must fail');assert.ok(output.includes(c.failure),c.name+' deciding assertion: '+output);console.log('Removal control passed: '+c.name);
}
await runControls('issue-followup',[
 {name:'review-colour',file:'issues.css',from:'.segment-review { background: var(--review); }',to:'.segment-review { background: var(--running); }',failure:'review segment has its own token colour'},
 {name:'compact-agents',file:'issues.css',from:' .lens-tabs[aria-label="Issue views"] .agent-noun { display: none; }',to:'',failure:'online agent count placement'},
 {name:'jump-label',file:'jump.js',from:'Jump to a view, milestone, repository, label or issue',to:'Jump to a view, milestone, repo, label or issue',failure:'jump label matches available destinations'},
 {name:'desktop-header',file:'app.css',from:'header { gap: 8px; padding-inline: 12px; }',to:'header { flex-wrap: wrap; padding-block: 8px; } nav { order: 3; flex-basis: 100%; }',failure:'header must be one row at 1100'},
 {name:'phone-header',file:'app.css',from:'header { display: grid; grid-template-columns:',to:'header { display: flex; flex-wrap: wrap; grid-template-columns:',failure:'phone header must stay within 100px'},
].filter(control=>!process.argv[2]||process.argv[2]===control.name));

import {cp,mkdir,readFile,writeFile,mkdtemp} from 'node:fs/promises';
import {spawnSync} from 'node:child_process';
import {resolve} from 'node:path';
import assert from 'node:assert/strict';
import {runControls} from './removal-controls.mjs';

const artifacts=resolve(process.env.OBERTH_UI_ARTIFACTS||'.cache/webui','unit-controls');await mkdir(artifacts,{recursive:true});
for(const c of [
 {name:'unlinked-context',file:'issues.js',from:'const metadata = issue.milestone ?',to:'const metadata = true ?',failure:'only linked issues load milestone context'},
 {name:'context-first-paint',file:'issues.js',from:'const now = Date.now(), query = new URLSearchParams(location.search), tab =',to:'if (issue.milestone) await readIssuePage({limit: 1}, signal, true); const now = Date.now(), query = new URLSearchParams(location.search), tab =',failure:'issue must paint before aggregate settles'},
 {name:'failed-context',file:'issues.js',from:'.catch(() => {}) : null;',to:': null;',failure:'aggregate unavailable'},
 {name:'working-count',file:'issue-views.js',from:'return counts.views?.[view] || 0;',to:'return counts.active || 0;',failure:'400 !== 60'},
 {name:'working-selector',file:'issue-views.js',from:'readIssuePage({...choice, view, state: issueViewState(view), limit: 50}',to:'readIssuePage({...choice, view: "all", state: issueViewState(view), limit: 50}',failure:"'all' !== 'working'"},
 {name:'return-view',file:'issue-views.js',from:'else if (patch.view && !Object.hasOwn(patch, "query")) next.returnView = patch.view;',to:'',failure:"'working'"},
 {name:'orphan-return-view',file:'issue-views.js',from:'if (!next.query) next.returnView = null;',to:'if (!next.query) next.returnView = choice.returnView;',failure:'true !== false'},
 {name:'group-page-count',file:'milestones.js',from:'number(rows.length) + " " + issueViewTitle(choice.view)',to:'number(scope ? page.total : rows.length) + " " + issueViewTitle(choice.view)',failure:'/1 working/'},
 {name:'group-count-label',file:'milestones.js',from:'" on this page"',to:'""',failure:'/on this page/'},
 {name:'agent-singular',file:'milestones.js',from:'agents.online === 1 ? " agent" : " agents"',to:'" agents"',failure:'/1 agent online/'},
 {name:'dead-helper',file:'upstreams.js',from:'"use strict";',to:'"use strict"; function hasViewFilters() {}',failure:'doesNotMatch'},
]) {
 const dir=await mkdtemp(artifacts+'/'+c.name+'-');await mkdir(dir+'/hack/webui',{recursive:true});await mkdir(dir+'/internal/api',{recursive:true});
 await cp('internal/api/ui',dir+'/internal/api/ui',{recursive:true});await cp('hack/webui/issue-followup-unit.mjs',dir+'/hack/webui/issue-followup-unit.mjs');
 const path=dir+'/internal/api/ui/'+c.file,text=await readFile(path,'utf8');assert.equal(text.split(c.from).length,2,c.name+' target');await writeFile(path,text.replace(c.from,c.to));
 const result=spawnSync('node',['--test',dir+'/hack/webui/issue-followup-unit.mjs'],{encoding:'utf8'}),output=result.stdout+result.stderr;await writeFile(dir+'/test.log',output);
 assert.equal(result.status,1,c.name+' must fail');assert.ok(output.includes(c.failure),c.name+' deciding assertion: '+output);console.log('Removal control passed: '+c.name);
}
await runControls('issue-followup',[
 {name:'issue-runs-fixed-minimums',file:'status.css',from:'.issue-runs { display: grid; grid-template-columns: max-content minmax(0, 1fr) max-content minmax(min-content, 1.4fr);',to:'.issue-runs { display: grid; grid-template-columns: max-content minmax(120px, 1fr) max-content minmax(40ch, 1.4fr);',failure:'Issue Runs tab scrolls sideways or cuts its reason with wider font metrics'},
 {name:'issue-runs-started',file:'status.css',from:' .issue-runs { grid-template-columns: max-content minmax(0, 1fr) minmax(min-content, 1.4fr); }\n .issue-runs .row > :nth-child(3) { display: none; }',to:'',failure:'Issue Runs tab scrolls sideways or cuts its reason with wider font metrics'},
 {name:'review-colour',file:'issues.css',from:'.segment-review { background: var(--review); }',to:'.segment-review { background: var(--running); }',failure:'review segment has its own token colour'},
 {name:'closed-column',file:'issues.css',from:'.ms-progress { display: none; }',to:'.ms-progress { display: inline; }',failure:'delivery figure hides before squeezing milestone names'},
 {name:'compact-agents',file:'issues.css',from:' .lens-tabs[aria-label="Issue views"] .agent-noun { display: none; }',to:'',failure:'online agent count placement'},
 {name:'repo-enter',file:'jump.js',from:'add(repo.repo, "repo", "/runs?" + params({repos: repo.repo}), 2)',to:'add(repo.repo, "repo", pageName === "issues" ? issueViewURL(choice, {repo: repo.repo}) : "/runs?" + params({repos: repo.repo}), 2)',failure:'repository Enter opens runs'},
 {name:'jump-label',file:'jump.js',from:'Jump to a view, milestone, repository, label or issue',to:'Jump to a view, milestone, repo, label or issue',failure:'jump label matches available destinations'},
 {name:'desktop-header',file:'app.css',from:'header { gap: 8px; padding-inline: 12px; }',to:'header { flex-wrap: wrap; padding-block: 8px; } nav { order: 3; flex-basis: 100%; }',failure:'header must be one row at 1100'},
 {name:'phone-header',file:'app.css',from:'header { display: grid; grid-template-columns:',to:'header { display: flex; flex-wrap: wrap; grid-template-columns:',failure:'phone header must stay within 100px'},
].filter(control=>!process.argv[2]||process.argv[2]===control.name));

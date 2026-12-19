import {inLane,runSelectedControls,runsDirectly} from './removal-controls.mjs';
export const controls=[
 ...inLane('issue-all',[
 {name:'obsolete-issue-filter',file:'issues.js',from:'choice.view : null, initialState',to:'choice.view : (query.get("work_status") === "waiting" ? "blocked" : null), initialState',failure:'deleted issue URL filters must be ignored'},
 ]),
 ...inLane('run-header',[
 {name:'canonical-run-link',file:'run.js',from:'params({repos: run.repo, ref: run.ref})',to:'params({repo: run.repo, ref: run.ref})',failure:'run header links lost scope'},
 {name:'canonical-run-reader',file:'run-views.js',from:'(query.get("repos") || "").split',to:'"".split',failure:'run branch link did not select branch runs'},
 ]),
 ...inLane('upstreams',[
 {name:'canonical-upstream-repositories',file:'upstreams.js',from:'selectedRunRepos(url.searchParams).filter(visibleRepo)',to:'selectedRunRepos(url.searchParams)',failure:'upstream change retained a hidden canonical repository'},
 ]),
];
if(runsDirectly(import.meta.url))await runSelectedControls(controls);

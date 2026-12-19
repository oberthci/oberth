import {inLane,runSelectedControls,runsDirectly} from './removal-controls.mjs';
export const controls=[
 ...inLane('run-header',[
 {name:'run-header-links',file:'run.js',from:'href: "/runs?" + params({repos: run.repo, ref: run.ref})',to:'href: "/runs"',failure:'run header links lost scope'},
 {name:'run-facts-commit',file:'run-views.js',from:'run.commit_sha?.slice(0, 12)',to:'run.commit_sha',failure:'run facts lost their one home'},
 ]),
 ...inLane('run-views',[
 {name:'bare-held-default',file:'run-views.js',from:'const key = query.get("view") || "all";',to:'const key = query.get("view") || (!query.has("repos") && scopedHeld.held && !executing ? "held" : "all");',failure:'runs landing tab moved during live refresh'},
 {name:'landing-tab-stays',file:'run-views.js',from:'const key = query.get("view") || "all";',to:'const key = query.get("view") || (painted && !query.has("repos") ? "running" : "all");',failure:'runs landing tab moved during live refresh'},
 ]),
 ...inLane('run-messages',[
 {name:'held-message-prefix',file:'run.js',from:'run.held && cause !== "held for a fix" ? "held for a fix" : ""',to:'""',failure:'run message repeats state or assistance'},
 ]),
 ...inLane('run-messages',[
 {name:'uniform-held-rows',file:'runs.css',from:'/* Runs reuse',to:'.runs-workspace .runs .row:has(.held-message) {font-size:11px;} /* Runs reuse',failure:'held row changes uniform typography'},
 {name:'held-message-fit',file:'lists.js',from:'if (width > room + .5)',to:'if (false)',failure:'held reason must show exactly when the full message fits at 11px'},
 ]),
];
if(runsDirectly(import.meta.url))await runSelectedControls(controls);

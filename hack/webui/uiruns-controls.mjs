import {runControls} from './removal-controls.mjs';
await runControls('run-header',[
 {name:'run-header-links',file:'run.js',from:'href: "/runs?" + params({repos: run.repo, ref: run.ref})',to:'href: "/runs"',failure:'run header links lost scope'},
 {name:'run-header-number',file:'run-views.js',from:'  h("span", {class: "run-number", title: run.id}, "run ", run.id.slice(0, 8)),',to:'',failure:'run header identity text differs'},
 {name:'run-header-whole-issue-links',file:'runs.css',from:'.run-issues > a { flex: none; }',to:'.run-issues > a { min-width: 0; overflow: hidden; text-overflow: ellipsis; }',failure:'run header clips an issue link'},
 {name:'run-header-middle-ellipsis',file:'runs.css',from:'.run-branch-start { overflow: hidden; text-overflow: ellipsis; }',to:'.run-branch-start { overflow: hidden; }',failure:'run branch must show both ends'},
 {name:'run-facts-commit',file:'run-views.js',from:'run.commit_sha?.slice(0, 12)',to:'run.commit_sha',failure:'run facts lost their one home'},
]);
await runControls('run-views',[
 {name:'bare-held-default',file:'run-views.js',from:'const key = query.get("view") || "all";',to:'const key = query.get("view") || (!query.has("repos") && scopedHeld.held && !executing ? "held" : "all");',failure:'runs landing tab moved during live refresh'},
 {name:'landing-tab-stays',file:'run-views.js',from:'const key = query.get("view") || "all";',to:'const key = query.get("view") || (painted && !query.has("repos") ? "running" : "all");',failure:'runs landing tab moved during live refresh'},
]);
await runControls('run-messages',[
 {name:'held-message-prefix',file:'run.js',from:'run.held && cause !== "held for a fix" ? "held for a fix" : ""',to:'""',failure:'run message repeats state or assistance'},
]);
await runControls('run-messages',[
 {name:'uniform-held-rows',file:'runs.css',from:'/* Runs reuse',to:'.runs-workspace .runs .row:has(.held-message) {font-size:11px;} /* Runs reuse',failure:'held row changes uniform typography'},
 {name:'held-message-fit',file:'lists.js',from:'if (width > room + .5)',to:'if (false)',failure:'held reason must show exactly when the full message fits at 11px'},
]);

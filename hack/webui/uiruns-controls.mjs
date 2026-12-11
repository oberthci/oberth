import {runControls} from './removal-controls.mjs';
await runControls('run-header',[
 {name:'run-header-links',file:'run.js',from:'href: "/runs?" + params({repos: run.repo, ref: run.ref})',to:'href: "/runs"',failure:'run header links lost scope'},
 {name:'run-facts-commit',file:'run-views.js',from:'run.commit_sha?.slice(0, 12)',to:'run.commit_sha',failure:'run facts lost their one home'},
]);
await runControls('run-views',[
 {name:'landing-tab-stays',file:'run-views.js',from:'if (!query.has("view")) { query.set("view", current); history.replaceState(null, "", "/runs?" + query); }',to:'',failure:'runs landing tab moved during live refresh'},
]);
await runControls('run-messages',[
 {name:'held-message-prefix',file:'run.js',from:'run.held && cause !== "held for a fix" ? "held for a fix" : ""',to:'""',failure:'run message repeats state or assistance'},
]);
await runControls('list-rows',[
 {name:'held-message-room',file:'runs.css',from:'.runs-workspace .runs .row:has(.held-message) { font-size: 11px; }',to:'',failure:'list scrolls sideways or cuts a reason with wider font metrics'},
]);

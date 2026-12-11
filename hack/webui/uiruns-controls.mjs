import {runControls} from './removal-controls.mjs';
await runControls('run-header',[
 {name:'run-header-links',file:'run.js',from:'href: "/runs?" + params({repo: run.repo, ref: run.ref})',to:'href: "/runs"',failure:'run branch link did not select branch runs'},
 {name:'run-header-reason',file:'run.js',from:'failed && run.display_reason?.startsWith(failed)',to:'false',failure:'run header facts are repeated or not linked'},
 {name:'run-facts-commit',file:'run-views.js',from:'run.commit_sha.slice(0, 12)',to:'run.commit_sha',failure:'run header facts are repeated or not linked'},
]);
await runControls('run-views',[
 {name:'landing-tab-stays',file:'run-views.js',from:'if (!query.has("view")) { query.set("view", current); history.replaceState(null, "", "/runs?" + query); }',to:'',failure:'runs landing tab moved during live refresh'},
]);
await runControls('run-messages',[
 {name:'held-message-prefix',file:'run.js',from:'run.held ? "held for a fix" : ""',to:'""',failure:'run message repeats state or assistance'},
]);
await runControls('list-rows',[
 {name:'held-message-room',file:'runs.css',from:'.runs-workspace .runs .row:has(.held-message) { font-size: 11px; }',to:'',failure:'list scrolls sideways or cuts a reason with wider font metrics'},
]);

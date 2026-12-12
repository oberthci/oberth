import {runControls} from './removal-controls.mjs';

await runControls('run-messages',[
 {name:'message-font-floor',file:'runs.css',from:'.runs-workspace .held-message { contain: inline-size; }',to:'.runs-workspace .held-message { contain: inline-size; font-size: 10px; }',failure:'rendered run message must be at least 11px'},
 {name:'before-patch-detail',file:'run.js',from:'["passed before patch", "passed before patch; not predictive"].includes(reason)',to:'false',failure:'run message repeats state or assistance'},
 {name:'duplicate-assistance',file:'run.js',from:'(run.assist_count > 0 && reason === "assisted; not evidence")',to:'false',failure:'run message repeats state or assistance'},
 {name:'whole-assistance',file:'app.css',from:'.message-reason { flex: none; white-space: pre; }',to:'.message-reason { flex: 1; overflow: hidden; text-overflow: ellipsis; white-space: pre; }',failure:'workflow separator spaces collapsed'},
 {name:'separator-spaces',file:'app.css',from:'.message-reason { flex: none; white-space: pre; }',to:'.message-reason { flex: none; }',failure:'workflow separator spaces collapsed'},
]);
await runControls('list-rows',[
 {name:'assisted-reason-room',file:'runs.css',from:'minmax(min-content, max-content);',to:'minmax(calc(40ch + 25px), max-content);',failure:'status or reason truncated'},
]);

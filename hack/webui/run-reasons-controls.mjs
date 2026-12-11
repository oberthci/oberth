import {runControls} from './removal-controls.mjs';
await runControls('run-reasons',[
 {name:'exact-step-prefix',file:'run.js',from:'![failed + " ", failed + ":"].some(prefix => run.display_reason?.startsWith(prefix))',to:'!run.display_reason?.startsWith(failed)',failure:'run reason treats a partial step name as an exact prefix'},
 {name:'whole-reason',file:'app.css',from:'.summary-line { min-width: 0; margin: 6px 0 0; white-space: normal;',to:'.summary-line { min-width: 0; margin: 6px 0 0; white-space: nowrap;',failure:'run reason is cut or hidden behind a popover'},
]);
await runControls('run-design-a',[
 {name:'raw-escape',file:'app.js',from:'if (raw) { if (event.key === "Escape")',to:'if (false && raw) { if (event.key === "Escape")',failure:'Raw Escape left the run'},
]);

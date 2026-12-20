import {runSelectedControls,runsDirectly} from './removal-controls.mjs';
export const controls=[
 {only:'run-messages',name:'recorded-list-assistance',file:'run.js',from:'run.assist_detail || (run.assist_count > 0 ? assistSummary(run) : "")',to:'run.assist_count > 0 ? assistSummary(run) : ""',failure:'run list lost the assistance description'},
 {only:'run-messages',name:'recorded-wrench-text',file:'run.js',from:'step.assist_detail || "assist: "',to:'"assist: "',failure:'step header or assist mark lost the recorded outcome'},
 {only:'run-messages',name:'recorded-step-header',file:'run.js',from:'timeline ? "" : step.assist_detail',to:'""',failure:'step header or assist mark lost the recorded outcome'},
 {only:'run-messages',name:'current-failed-total',file:'run-views.js',from:'" passed", failed)',to:'" passed")',failure:'running header shows the wrong current failed count'},
 {"only":"run-messages","name":"before-patch-detail","file":"run.js","from":"[\"passed before patch\", \"passed before patch; not predictive\"].includes(reason)","to":"false","failure":"run message repeats state or assistance"},
 {"only":"run-messages","name":"duplicate-assistance","file":"run.js","from":"(run.assist_count > 0 && reason === \"assisted; not evidence\")","to":"false","failure":"run message repeats state or assistance"},
];
if(runsDirectly(import.meta.url))await runSelectedControls(controls);

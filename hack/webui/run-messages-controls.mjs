import {runUnitControls,runsDirectly} from './removal-controls.mjs';
const list='run list names the recorded assistance once and keeps the cause';
const step='step header and assist mark show the recorded outcome';
export const controls=[
 {test:'run-messages',name:'recorded-list-assistance',file:'run.js',from:'run.assist_detail || (run.assist_count > 0 ? assistSummary(run) : "")',to:'run.assist_count > 0 ? assistSummary(run) : ""',failure:list},
 {test:'run-messages',name:'recorded-wrench-text',file:'run.js',from:'step.assist_detail || "assist: "',to:'"assist: "',failure:step},
 {test:'run-messages',name:'recorded-step-header',file:'run.js',from:'timeline ? "" : step.assist_detail',to:'""',failure:step},
 {test:'run-messages',name:'current-failed-total',file:'run-views.js',from:'" passed", failed)',to:'" passed")',failure:'a running header counts the steps that have failed so far'},
 {test:'run-messages',name:'before-patch-detail',file:'run.js',from:'["passed before patch", "passed before patch; not predictive"].includes(reason)',to:'false',failure:list},
 {test:'run-messages',name:'duplicate-assistance',file:'run.js',from:'(run.assist_count > 0 && reason === "assisted; not evidence")',to:'false',failure:list},
];
if(runsDirectly(import.meta.url))await runUnitControls('run-messages',controls);

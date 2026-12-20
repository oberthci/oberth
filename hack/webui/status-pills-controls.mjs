import {runSelectedControls,runsDirectly} from './removal-controls.mjs';
export const controls=[
 {"only":"status-pills","name":"wrench","file":"app.js","from":"kind === \"other\" && reason === \"assisted; not evidence\"","to":"false","failure":"assisted pass lacks its wrench"},
 {"only":"status-pills","name":"accessible-reason","file":"run.js","from":"\"aria-label\": label","to":"\"aria-label\": \"assisted\"","failure":"assisted wrench lacks its accessible reason"},
 {"only":"status-pills","name":"tooltip","file":"app.js","from":", title: kind === \"other\" ? statusGlossary[qualifiedPassMeanings[reason]] || plainReason(reason) : statusGlossary[reason === \"held for a fix\" ? \"held\" : status] || status","to":"","failure":"pill lost its plain explanation or reason exceeds its bound"},
];
if(runsDirectly(import.meta.url))await runSelectedControls(controls);

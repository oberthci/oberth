import {runSelectedControls,runsDirectly} from './removal-controls.mjs';
export const controls=[
 {"only":"status-pills","name":"width","file":"app.css","from":"inline-size: 13ch; ","to":"","failure":"run pills have unequal widths"},
 {"only":"status-pills","name":"reason-room","file":"runs.css","from":"grid-template-columns: 11px fit-content(40%) minmax(3ch, 1fr) max-content;","to":"grid-template-columns: 11px fit-content(40%) minmax(3ch, 1fr) minmax(0, 1fr);","failure":"status pills clip content or change row height"},
 {"only":"status-pills","name":"wrench","file":"app.js","from":"kind === \"other\" && reason === \"assisted; not evidence\"","to":"false","failure":"assisted pass lacks its wrench"},
 {"only":"status-pills","name":"accessible-reason","file":"run.js","from":"\"aria-label\": label","to":"\"aria-label\": \"assisted\"","failure":"assisted wrench lacks its accessible reason"},
 {"only":"status-pills","name":"tooltip","file":"app.js","from":", title: kind === \"other\" ? statusGlossary[qualifiedPassMeanings[reason]] || plainReason(reason) : statusGlossary[reason === \"held for a fix\" ? \"held\" : status] || status","to":"","failure":"pill lost its plain explanation or reason exceeds its bound"},
];
if(runsDirectly(import.meta.url))await runSelectedControls(controls);

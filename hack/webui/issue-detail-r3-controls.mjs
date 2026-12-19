import {inLane,runSelectedControls,runsDirectly} from './removal-controls.mjs';
export const controls=[
 ...inLane('issue-tabs',[
 {name:'facts-ellipsis',file:'status.css',from:'.issue-detail-workspace .page-fact .fact-value * { text-overflow: clip; }',to:'.issue-detail-workspace .page-fact .fact-value * { text-overflow: ellipsis; }',failure:'every detail fact value is whole'},
 {name:'code-wrap',file:'status.css',from:'.issue-code { display: block; min-width: 0; max-width: 100%; white-space: normal; overflow-wrap: anywhere; }',to:'.issue-code { display: block; min-width: 0; max-width: 100%; white-space: normal; overflow-wrap: normal; }',failure:'every detail fact value is whole'},
 {name:'holder-wrap',file:'status.css',from:'.issue-detail-workspace .page-fact .holder-name { min-width: 0; flex: 1 1 0; white-space: normal; overflow-wrap: anywhere; }',to:'.issue-detail-workspace .page-fact .holder-name { flex: none; white-space: nowrap; }',failure:'every detail fact value is whole'},
 {name:'short-repo',file:'issues.js',from:'shortIssueRepo(code.repo || issuePlace(issue))',to:'code.repo || issuePlace(issue)',failure:'detail uses the list repo name'},
 {name:'delivery-home',file:'issues.js',from:'code.delivery ? pageFact("Delivery", h("span", {class: releasedText(issue) ? "release-version" : "delivery"}, code.delivery)) : null,',to:'null,',failure:'detail fact keys'},
 ]),
];
if(runsDirectly(import.meta.url))await runSelectedControls(controls);

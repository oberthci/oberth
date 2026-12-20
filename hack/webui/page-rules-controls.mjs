import {inLane,runSelectedControls,runsDirectly} from './removal-controls.mjs';

// One change per page rule; the rule must turn the page red.
export const controls=[
 ...inLane('narrow-viewport',[
  {name:'session-credential',file:'status.js',from:'["Version", status.version]',to:'["Version", h("span", {"data-session": localStorage.getItem("oberth.token")}, status.version)]',failure:'"rule":"G8","selector":"body","attribute":"DOM","kind":"session"'},
  {name:'key-fingerprint',file:'status.js',from:'h("div", {class: "kv page-fact"}',to:'h("div", {class: "kv page-fact", title: "SHA256:example"}',failure:'"rule":"G8"'},
  {name:'step-word',file:'run.js',from:'"not run" : status, " "',to:'"not run" : "done", " "',failure:'"rule":"G3"'},
  {name:'agent-name',file:'issues.js',from:'pageFact("Agent", issueAgentFact(issue, now))',to:'pageFact("Holder", issueAgentFact(issue, now))',failure:'"rule":"G5"'},
  {name:'cut-reason',file:'runs.css',from:'.step-reason { margin: 0 0 10px;',to:'.step-reason { max-height: 12px; overflow: hidden; margin: 0 0 10px;',failure:'"rule":"G4"'},
  {name:'event-row-one-line',file:'status.css',from:'.issue-event .activity-name { white-space: nowrap; }',to:'.issue-event .activity-name { white-space: normal; max-width: 6ch; }',failure:'"rule":"G1"'},
  {name:'status-fact-one-line',file:'status.css',from:'@media (max-width: 399px) { .server-facts .kv { grid-template-columns: 96px minmax(0,1fr); gap: 4px; padding-inline: 6px; } }',to:'',failure:'"rule":"G1"'},
 ]),
 ...inLane('list-rows',[
  {name:'list-name-one-line',file:'issues.css',from:'.ell { display: block; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }',to:'.ell { display: block; min-width: 0; white-space: normal; }',failure:'"rule":"G1"'},
  {name:'phone-priority-button',file:'issues.css',from:' .combo { gap: 4px; padding-inline: 6px; }',to:'',failure:'"rule":"G2"'},
 ]),
];
if(runsDirectly(import.meta.url))await runSelectedControls(controls);

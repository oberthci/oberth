import {inLane,runSelectedControls,runsDirectly} from './removal-controls.mjs';
export const controls=[
 ...inLane('issue-holder',[
 {name:'phone-issue-status-mark',file:'issues.css',from:'.issues.agent-room :is(.place, .touched, .labels) { display: none; }',to:'.issues.agent-room :is(.place, .touched, .labels, .state, .state-heading) { display: none; }',failure:'status marks must stay visible on every Issue row'},
 {name:'phone-reason-mark-room',file:'issues.css',from:' .issues .blocked-reason { margin-left: 0; letter-spacing: -.5px; }',to:' .issues .blocked-reason { margin-left: 0; letter-spacing: -.25px; }',failure:'Issue titles and reasons must stay visible and whole'},
 ]),
];
if(runsDirectly(import.meta.url))await runSelectedControls(controls);

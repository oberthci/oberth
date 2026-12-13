import {runControls} from './removal-controls.mjs';
await runControls('captures',[
 {name:'phone-issue-status-mark',file:'issues.css',from:'.issues.agent-room :is(.place, .touched, .labels) { display: none; }',to:'.issues.agent-room :is(.place, .touched, .labels, .state, .state-heading) { display: none; }',failure:'status marks/help controls missing'},
]);

await runControls('issue-holder',[
 {name:'phone-reason-mark-room',file:'issues.css',from:' .issues .blocked-reason { margin-left: 0; letter-spacing: -.5px; }',to:' .issues .blocked-reason { margin-left: 0; letter-spacing: -.25px; }',failure:'Issue titles and reasons must stay visible and whole'},
]);

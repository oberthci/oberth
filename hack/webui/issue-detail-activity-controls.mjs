import {runControls} from './removal-controls.mjs';
await runControls('issue-tabs',[
 {name:'activity-time',file:'status.css',from:' .issue-event > time { display: none; }',to:'',failure:'Activity names remain whole with narrow time hidden'},
 {name:'activity-spacing',file:'status.css',from:' .issue-events .issue-event { padding-inline: 6px; column-gap: 4px; font-size: 10px; }',to:'',failure:'Activity names remain whole with narrow time hidden'},
]);

import {runSelectedControls,runsDirectly} from './removal-controls.mjs';
export const controls=[
 {"only":"issue-tabs","name":"activity-time","file":"status.css","from":" .issue-event > time { display: none; }","to":"","failure":"Activity names remain whole with narrow time hidden"},
 {"only":"issue-tabs","name":"activity-spacing","file":"status.css","from":" .issue-events .issue-event { padding-inline: 4px; column-gap: 4px; font-size: var(--text-xs); }","to":"","failure":"Activity names remain whole with narrow time hidden"},
 {only:'issue-tabs',name:'activity-status-mark',file:'status.css',from:' .issue-event .state { gap: 3px; padding-inline: 0; }',to:' .issue-event .state { gap: 3px; padding-inline: 0; } .issue-event .mark { display: none; }',failure:'Activity status marks must stay visible at every width'},
];
if(runsDirectly(import.meta.url))await runSelectedControls(controls);

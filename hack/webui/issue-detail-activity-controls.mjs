import {runSelectedControls} from './removal-controls.mjs';
const controls=[
 {"only":"issue-tabs","name":"activity-time","file":"status.css","from":" .issue-event > time { display: none; }","to":"","failure":"Activity names remain whole with narrow time hidden"},
 {"only":"issue-tabs","name":"activity-spacing","file":"status.css","from":" .issue-events .issue-event { padding-inline: 6px; column-gap: 4px; font-size: 11px; }","to":"","failure":"Activity names remain whole with narrow time hidden"},
];
await runSelectedControls(controls);

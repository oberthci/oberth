import {runSelectedControls} from './removal-controls.mjs';
const controls=[
 {"only":"issue-tabs","name":"short-agent-presence","file":"issues.css","from":" .lens-tabs[aria-label=\"Issue views\"] .agent-noun { display: none; }","to":"","failure":"issue tabs scroll, wrap or overlap"},
];
await runSelectedControls(controls);

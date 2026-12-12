import {runSelectedControls} from './removal-controls.mjs';
const controls=[
 {"only":"milestone-view","name":"1-finished-selection","file":"issue-views.js","from":"milestone.state === \"closed\" || milestone.counts?.open === 0","to":"milestone.state === \"closed\"","failure":"selected finished milestone lost its identity"},
];
await runSelectedControls(controls);

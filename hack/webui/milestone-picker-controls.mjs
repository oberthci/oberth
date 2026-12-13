import {runSelectedControls} from './removal-controls.mjs';
const controls=[
 {"only":"milestone-picker","name":"current-closed-option","file":"milestones.js","from":"const selectedClosed = page.milestones.find(item => item.state === \"closed\" && String(item.id) === current);","to":"const selectedClosed = null;","failure":"closed picker selection changed"},
 {"only":"milestone-picker","name":"closed-count-fallback","file":"milestones.js","from":"selectedClosed.counts || page.counts","to":"selectedClosed.counts","failure":"closed picker selection changed"},
];
await runSelectedControls(controls);

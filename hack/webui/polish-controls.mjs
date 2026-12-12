import {runSelectedControls} from './removal-controls.mjs';
const controls=[
 {"only":"polish","name":"heading-tracks","file":"milestones.js","from":"sidebar.style.setProperty(\"--ms-fraction-width\", Math.max(4, ...entries.map(item => milestoneCount(item.counts).length)) + \"ch\");","to":"sidebar.style.setProperty(\"--ms-fraction-width\", \"1ch\");","failure":"fractions or counts do not align"},
];
await runSelectedControls(controls);

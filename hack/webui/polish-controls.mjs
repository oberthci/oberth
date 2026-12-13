import {runSelectedControls} from './removal-controls.mjs';
const controls=[
 {"only":"polish","name":"heading-tracks","file":"milestones.js","from":"sidebar.style.setProperty(\"--ms-fraction-width\", Math.max(4, ...entries.map(item => milestoneCount(item.counts).length)) + \"ch\");","to":"sidebar.style.setProperty(\"--ms-fraction-width\", \"1ch\");","failure":"fractions or counts do not align"},
 {"only":"polish","name":"count-column-room","file":"issues.css","from":"grid-template-columns: minmax(0, 1fr) max-content 36px calc(","to":"grid-template-columns: minmax(0, 1fr) 3ch 36px calc(","failure":"fractions or counts do not align"},
];
await runSelectedControls(controls);

import {runSelectedControls,runsDirectly} from './removal-controls.mjs';
export const controls=[
 {"only":"polish","name":"heading-tracks","file":"milestones.js","from":"sidebar.style.setProperty(\"--ms-fraction-width\", Math.max(4, ...entries.map(item => count(item).length)) + \"ch\");","to":"sidebar.style.setProperty(\"--ms-fraction-width\", \"1ch\");","failure":"fractions or counts do not align"},
 {"only":"polish","name":"count-column-room","file":"issues.css","from":".ms-done > .ms-fraction { min-width: var(--ms-fraction-width, 4ch); }","to":".ms-done > .ms-fraction { min-width: 0; }","failure":"milestone bars do not align"},
];
if(runsDirectly(import.meta.url))await runSelectedControls(controls);

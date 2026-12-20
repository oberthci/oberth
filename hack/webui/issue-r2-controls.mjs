import {pathToFileURL} from 'node:url';
import {runSelectedControls} from './removal-controls.mjs';
export const controls=[
 {"only":"issue-views","name":"milestone-title-size","file":"issues.css","from":"border-bottom-color: var(--strip-line); font-size: var(--text-sm); font-weight: var(--weight-heading); }","to":"border-bottom-color: var(--strip-line); font-size: 13px; font-weight: var(--weight-heading); }","failure":"P3 emphasis"},
 {"only":"issue-views","name":"milestone-title-surface","file":"issues.css","from":".milestones .ms-title { display: flex; align-items: center; gap: var(--space-2); background: var(--strip);","to":".milestones .ms-title { display: flex; align-items: center; gap: var(--space-2); background: var(--panel);","failure":"P3 emphasis"},
];
if(import.meta.url===pathToFileURL(process.argv[1]).href)await runSelectedControls(controls);

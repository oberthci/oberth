import {runSelectedControls,runsDirectly} from './removal-controls.mjs';
export const controls=[
 {"only":"issue-tabs","name":"detail-wrap","file":"status.css","from":".issue-detail-workspace .page-fact .holder-name { min-width: 0; flex: 1 1 0; white-space: normal; overflow-wrap: anywhere; }","to":".issue-detail-workspace .page-fact .holder-name { min-width: 0; flex: 1 1 0; white-space: nowrap; overflow-wrap: normal; }","failure":"every detail fact value is whole","case":"facts"},
];
if(runsDirectly(import.meta.url))await runSelectedControls(controls);

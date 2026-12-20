import {runSelectedControls,runsDirectly} from './removal-controls.mjs';
export const controls=[
 {"only":"issue-lease","name":"name-ellipsis","file":"issues.css","from":".holder-name { flex: none; }","to":".holder-name { flex: none; text-overflow: ellipsis; }","failure":"Agent must be whole or its column hidden"},
 {"only":"issue-tabs","name":"detail-wrap","file":"status.css","from":".issue-detail-workspace .page-fact .holder-name { min-width: 0; flex: 1 1 0; white-space: normal; overflow-wrap: anywhere; }","to":".issue-detail-workspace .page-fact .holder-name { min-width: 0; flex: 1 1 0; white-space: nowrap; overflow-wrap: normal; }","failure":"every detail fact value is whole","case":"facts"},
 {"only":"issue-lease","name":"detail-height","file":"issues.css","from":".issue .row:has(.holder) { block-size: auto;","to":".issue .row:has(.holder) { block-size: var(--row);","failure":"readable Agent facts must fit the detail page"},
 {"only":"issue-lease","name":"name-cap","file":"issues.css","from":".holder-name { flex: none; }","to":".holder-name { flex: none; max-width: 5ch; overflow: hidden; }","failure":"Agent must be whole or its column hidden"},
 {"only":"issue-lease","name":"age-spaces","file":"issues.css","from":".holder-age { flex: none; white-space: pre; }","to":".holder-age { flex: none; white-space: nowrap; }","failure":"Agent and group separator spaces must survive layout"},
 {"only":"issue-lease","name":"previous-space","file":"issues.js","from":"h(\"span\", {class: \"holder-name\"}, (live ? \"\" : \"was \") + name,","to":"live ? null : \"was \", h(\"span\", {class: \"holder-name\"}, name,","failure":"Agent must be whole or its column hidden"},
];
if(runsDirectly(import.meta.url))await runSelectedControls(controls);

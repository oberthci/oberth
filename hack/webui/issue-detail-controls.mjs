import {inLane,runSelectedControls,runsDirectly} from './removal-controls.mjs';
export const controls=[
 ...inLane('issue-tabs',[
 {name:'detail-facts-below-body',file:'status.css',from:' .pages-workspace .page-side { position: static; }',to:' .pages-workspace .page-side { position: static; order: -1; }',failure:'issue facts are beside the content above 1000px and below it on narrow screens'},
 {name:'detail-activity-unpaged',file:'issues.js',from:'const total = issue.activityRows.length, size = 20;',to:'const total = issue.activityRows.length, size = 50;',failure:'Activity describes the capped window'},
 ]),
];
if(runsDirectly(import.meta.url))await runSelectedControls(controls);

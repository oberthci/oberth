import {inLane,runSelectedControls,runsDirectly} from './removal-controls.mjs';
export const controls=[
 ...inLane('issue-tabs',[
 {name:'detail-facts-below-body',file:'status.css',from:' .issue-detail-workspace .page-side { order: -1; }',to:'',failure:'stacked facts precede the tab panel'},
 {name:'detail-activity-unpaged',file:'issues.js',from:'const total = issue.activityRows.length, size = 20;',to:'const total = issue.activityRows.length, size = 50;',failure:'Activity describes the capped window'},
 {name:'detail-glossary-restored',file:'issues.js',from:'"Issue detail views", false, [], false);',to:'"Issue detail views", false, [], true);',failure:'Activity replaces both old run lists'},
 ]),
];
if(runsDirectly(import.meta.url))await runSelectedControls(controls);

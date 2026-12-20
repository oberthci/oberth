import {inLane,runSelectedControls,runsDirectly} from './removal-controls.mjs';
export const controls=[
 ...inLane('pages',[
 {name:'pager-outside-rows',file:'run-views.js',from:'filterWorkspace(bar, [rows, pages], side,',to:'filterWorkspace(bar, rows, side,',failure:'shared list pager missing'},
 {name:'pager-single-line',file:'app.css',from:'white-space: nowrap; flex-wrap: nowrap; align-items: center; justify-content: flex-end',to:'white-space: nowrap; flex-wrap: wrap; align-items: center; justify-content: flex-end',failure:'shared pager is clipped or wraps'},
 {name:'shared-pager',file:'app.js',from:'class: "pages", role: "group"',to:'class: "pager", role: "group"',failure:'shared list pager missing'},
 {name:'pager-arrow-keys',file:'app.js',from:'"aria-keyshortcuts": key',to:'"data-keyshortcuts": key',failure:'pager 51-100 of 120 timed out'},
 {name:'step-page-url',file:'run-views.js',from:'view.offset = Math.max(0, Number(query.get("step_offset")) || 0);',to:'view.offset = 0;',failure:'pager Steps 101-200 of 340 timed out'},
 ]),
 ...inLane('run-views',[
 {name:'run-issue-link',file:'run-views.js',from:'...issues.map(issue => h("a", {class: "run-issue-chip",',to:'...[].map(issue => h("a", {class: "run-issue-chip",',failure:'run has no link to its issue'},
 ]),
];
if(runsDirectly(import.meta.url))await runSelectedControls(controls);

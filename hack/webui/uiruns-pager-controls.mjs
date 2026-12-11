import {runControls} from './removal-controls.mjs';
await runControls('pages',[
 {name:'pager-list-width',file:'runs.css',from:'.runs-workspace .runs > .pages { grid-column: 1 / -1; }',to:'',failure:'shared pager does not span the list'},
 {name:'shared-pager',file:'issue-views.js',from:'class: "pages", role: "group"',to:'class: "pager", role: "group"',failure:'shared list pager missing'},
 {name:'pager-arrow-keys',file:'issue-views.js',from:'"aria-keyshortcuts": key',to:'"data-keyshortcuts": key',failure:'pager 51-100 of 120 timed out'},
 {name:'step-page-url',file:'run-views.js',from:'view.offset = Math.max(0, Number(query.get("step_offset")) || 0);',to:'view.offset = 0;',failure:'pager Steps 101-200 of 340 timed out'},
]);
await runControls('run-views',[
 {name:'run-issue-link',file:'run-views.js',from:'...(run.issues || []).map',to:'...[].map',failure:'run has no link to its issue'},
]);

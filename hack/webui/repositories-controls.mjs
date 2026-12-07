import {runControls} from './removal-controls.mjs';

await runControls('repositories',[
 {name:'branch-count-cell',file:'lists.js',from:'String(repo.branch_count)',to:'"0"',failure:'repository branch count cell wrong'},
 {name:'zero-warning',file:'lists.js',from:'class: repo.branch_count === 0 ? "running" : null',to:'class: null',failure:'zero branch count lacks existing warning style'},
 {name:'fault-wording',file:'lists.js',from:'"fault: no branches synced"',to:'"no branches synced"',failure:'zero branch count lacks short hover reason'},
 {name:'zero-reason',file:'lists.js',from:'title: repo.branch_count === 0 ? "fault: no branches synced" : null',to:'title: null',failure:'zero branch count lacks short hover reason'},
]);

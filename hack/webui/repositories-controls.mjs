import {runControls} from './removal-controls.mjs';

await runControls('repositories',[
 {name:'branch-count-cell',file:'lists.js',from:'String(repo.branch_count)',to:'"0"',failure:'repository branch count cell wrong'},
 {name:'zero-warning',file:'lists.js',from:'class: repo.branch_count === 0 ? "running" : null',to:'class: null',failure:'zero branch count lacks existing warning style'},
 {name:'zero-reason',file:'lists.js',from:'title: repo.branch_count === 0 ? "no branches synced" : null',to:'title: null',failure:'zero branch count lacks short hover reason'},
]);

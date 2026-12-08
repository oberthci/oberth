import {runControls} from './removal-controls.mjs';

await runControls('hold-stats',[
 {name:'stats-columns',file:'status.css',from:'.hold-stats-table { grid-template-columns: minmax(12rem, max-content) minmax(16rem, 1fr); }',to:'',failure:'stats rows overlap, wrap or clip'},
 {name:'joined-stats-values',file:'status.js',from:'h("span", {}, value, extra ? " | " + extra : null)',to:'h("span", {}, value), h("span", {}, extra)',failure:'stats rows overlap, wrap or clip'},
 {name:'full-stats-id-title',file:'status.js',from:', title: run.id}, run.id.slice(0, 12)',to:'}, run.id.slice(0, 12)',failure:'short stats IDs lack full hover or link targets'},
 {name:'short-stats-id',file:'status.js',from:'run.id.slice(0, 12)',to:'run.id',failure:'short stats IDs lack full hover or link targets'},
]);

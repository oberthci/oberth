import {runControls} from './removal-controls.mjs';
await runControls('one-line-rows',[
 {name:'sidebar-room',file:'issues.js',from:'if (reserve) list.style.width = Math.max(0, list.getBoundingClientRect().width - reserve) + "px";',to:'',failure:'wider issue list must retain its visible columns'},
 {name:'repository-column-cap',file:'issues.css',from:'@media (min-width: 1200px) { .issues .row:not(.head) > .place { max-width: 5ch; } }',to:'@media (min-width: 1340px) and (max-width: 1439px) { .issues .row:not(.head) > .place { max-width: 5ch; } }',failure:'wider issue list must retain its visible columns'},
]);

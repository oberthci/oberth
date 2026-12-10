import {runControls} from './removal-controls.mjs';
await runControls('polish',[
 {name:'sidebar-tracks',file:'issues.css',from:'.ms-done { display: contents; }',to:'.ms-done { display: flex; grid-column: 3 / -1; align-items: center; justify-content: flex-end; gap: 7px; }',failure:'milestone bars do not align'},
 {name:'heading-tracks',file:'milestones.js',from:'row.style.setProperty("--ms-fraction-width", fractionWidth);',to:'row.style.setProperty("--ms-fraction-width", milestoneCount(counts).length + "ch");',failure:'milestone bars do not align'},
]);

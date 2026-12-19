import {inLane,runSelectedControls,runsDirectly} from './removal-controls.mjs';
export const controls=[
 ...inLane('parallel',[
 {name:'line-left',file:'runs.css',from:'.parallel-rail { position: absolute; left: 0;',to:'.parallel-rail { position: absolute; left: 5px;',failure:'group line must stand at x = 0'},
 {name:'same-indent',file:'runs.css',from:'.parallel-steps { position: relative; }',to:'.parallel-steps { position: relative; padding-left: 6px; }',failure:'grouped and single rows must have equal indent'},
 {name:'full-dividers',file:'runs.css',from:'position: relative; border: 0; border-top: 1px solid var(--inner-line); border-radius: 0;',to:'position: relative; border: 0; border-radius: 0;',failure:'step dividers must cross the full list between groups'},
 {name:'no-inner-radius',file:'runs.css',from:'border-top: 1px solid var(--inner-line); border-radius: 0; font:',to:'border-top: 1px solid var(--inner-line); font:',failure:'only the last row in the box may round its corner'},
 {name:'group-ends',file:'runs.css',from:'left: 0; top: 4px; bottom: 4px; width: 1px;',to:'left: 0; top: 0; bottom: 0; width: 1px;',failure:'neighbouring groups must retain visible line ends'},
 {name:'accent-over-line',file:'runs.css',from:'background: var(--accent); z-index: 2;',to:'background: var(--accent); z-index: 0;',failure:'selected accent must replace the white line with a straight bar'},
 ]),
];
if(runsDirectly(import.meta.url))await runSelectedControls(controls);

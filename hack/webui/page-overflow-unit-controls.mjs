import {runUnitControls,runsDirectly} from './removal-controls.mjs';

export const controlRoot=new URL('./',import.meta.url);
export const controls=[
 {test:'page-overflow',name:'generic-scrollers',file:'page-overflow.mjs',from:"||['auto','scroll'].includes(document.defaultView.getComputedStyle(node).overflowX)",to:'',failure:'page overflow catches arbitrary visible scrollers inside main'},
];
if(runsDirectly(import.meta.url))await runUnitControls(controls,controlRoot);

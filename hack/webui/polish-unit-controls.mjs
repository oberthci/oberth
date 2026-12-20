import {runUnitControls,runsDirectly} from './removal-controls.mjs';

export const controls=[
 {test:'polish',name:'activity-tick',file:'app.js',from:'relativeAge(node.dateTime, now, node.dataset.compact)',to:'relativeAge(node.dateTime, now)',failure:'a compact age stays compact on the display clock'},
 {test:'polish',name:'digits',file:'issues.js',from:'useGrouping: false',to:'useGrouping: true',failure:'page positions use plain digits'},
];
if(runsDirectly(import.meta.url))await runUnitControls(controls);

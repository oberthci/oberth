import {runSelectedControls,runsDirectly} from './removal-controls.mjs';
export const controls=[
 {"only":"milestone-view","name":"1-finished-selection","file":"issue-views.js","from":"return milestone?.state === \"closed\" ? \"closed\" : \"all\";","to":"return milestone && (milestone.state === \"closed\" || milestone.counts?.open === 0) ? \"closed\" : \"all\";","failure":"selected finished milestone lost its identity"},
 {only:'milestone-view',name:'2-focus-restore',file:'app.js',from:'  if (document.activeElement === document.body && focus) main.querySelector(focus)?.focus({preventScroll: true});',to:'',failure:'milestone keyboard focus lost'},
 {only:'milestone-view',name:'3-row-key',file:'milestones.js',from:'"data-key": id, ',to:'',failure:'milestone keyboard focus lost'},
 {only:'milestone-view',name:'4-moved-focus',file:'app.js',from:'document.activeElement === document.body && focus',to:'focus',failure:'first paint stole moved focus'},
 {only:'milestone-view',name:'5-closed-fraction',file:'milestones.js',from:'h("span", {class: "ms-fraction"}, fractions[index])',to:'h("span", {class: "ms-fraction"}, count(item))',failure:'complete progress fractions'},
];
if(runsDirectly(import.meta.url))await runSelectedControls(controls);

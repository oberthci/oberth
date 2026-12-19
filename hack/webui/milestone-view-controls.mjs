import {runSelectedControls} from './removal-controls.mjs';
const controls=[
 {"only":"milestone-view","name":"1-finished-selection","file":"issue-views.js","from":"milestone.state === \"closed\" || milestone.counts?.open === 0","to":"milestone.state === \"closed\"","failure":"selected finished milestone lost its identity"},
 {only:'milestone-view',name:'2-focus-restore',file:'app.js',from:'  if (!view.controller.signal.aborted && document.activeElement === document.body && focus) main.querySelector(focus)?.focus({preventScroll: true});',to:'',failure:'milestone keyboard focus lost'},
 {only:'milestone-view',name:'3-row-key',file:'milestones.js',from:'"data-key": id, ',to:'',failure:'milestone keyboard focus lost'},
 {only:'milestone-view',name:'4-moved-focus',file:'app.js',from:'document.activeElement === document.body && focus',to:'focus',failure:'first paint stole moved focus'},
 {only:'milestone-view',name:'5-closed-fraction',file:'milestones.js',from:'h("span", {class: "ms-fraction"}, fractions[index])',to:'h("span", {class: "ms-fraction"}, count(item))',failure:'complete progress fractions'},
];
await runSelectedControls(controls);

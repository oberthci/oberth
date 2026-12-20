import {runSelectedControls,runUnitControls,runsDirectly} from './removal-controls.mjs';
const unit=(name,from,to,failure)=>({test:'hold-participation',name,file:'run.js',from,to,failure});
const who='a resume says who resumed and leaves the result to its own time',header='hold header measures run time and the current hold from held_since';
const units=[
 unit('resume-result-apart','(goesOn ? "resumed" :','(goesOn ? end.outcome :',who),
 unit('sure-closer','people.length === 1 && !end.refusal_count','people.length > 0',who),
 unit('held-time-left-out','sum + until - since','sum',header),
];
const browser=[
 {only:'notice-hold',name:'second-clock',file:'app.js',from:'setInterval(() => tickHold(Date.now()), 1000);',to:'',failure:'now and the held time must move each second'},
 {only:'notice-hold',name:'whole-remedy',file:'runs.css',from:'.hold-event-text { overflow: hidden;',to:'.hold-event-text, .with-hold-timeline .step-next { overflow: hidden;',failure:'the go-on sentence must be whole'},
 {only:'issues-followup',name:'kept-list',file:'app.js',from:'if (!view.readSucceeded) return route();',to:'return route();',failure:'a refused side read must leave the list alone'},
];
export const controls=[...units,...browser];
if(runsDirectly(import.meta.url)){await runUnitControls('hold-timeline',units);await runSelectedControls(browser);}

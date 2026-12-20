import {inLane,runSelectedControls,runUnitControls,runsDirectly} from './removal-controls.mjs';

const retry='step retry only invites the server-approved dependency of a live hold';
const unitControls=[
 {test:'run-actions',name:'server-offer',file:'run.js',from:'!refusal && step.rerun_from',to:'!refusal',failure:retry,says:'only the server offers a step'},
 {test:'run-actions',name:'offer-needs-live-hold',file:'run.js',from:'!refusal && step.rerun_from',to:'step.rerun_from',failure:retry,says:'a closed hold takes the offer away'},
 {test:'run-actions',name:'failed-hold-lookup',file:'run.js',from:'view.holdsUnknown ? "hold availability unknown. List holds or retry." : ',to:'',failure:retry,says:'hold availability unknown'},
 {test:'run-actions',name:'list-title-agreement',file:'run.js',from:'return run.held && (',to:'return true && (',failure:'run title marks only a currently projected hold that the list also marks',says:'true !== false'},
];
const browserControls=inLane('run-review',[
 {name:'disabled-resume-invitation',file:'run.js',from:'unavailable || hold.remedy ||',to:'hold.remedy ||',failure:'held action invitation or single fact home is wrong'},
 {name:'resume-label-from-hold',file:'run.js',from:'action(hold ? "Resume from here"',to:'action(step.status === "held" ? "Resume from here"',failure:'held action invitation or single fact home is wrong'},
 {name:'held-one-home',file:'run.js',from:'displayReason === "held for a fix" && (timeline || runHeld(view.run || {}))',to:'false',failure:'held action invitation or single fact home is wrong'},
]);
export const controls=[...unitControls,...browserControls];
if(runsDirectly(import.meta.url)){await runUnitControls(unitControls);await runSelectedControls(browserControls);}

import {inLane,runSelectedControls,runsDirectly} from './removal-controls.mjs';
export const controls=[
 ...inLane('status-pills',[
 {name:'running-dot',file:'app.css',from:':is(.mark.running, .mark.working, .step-icon.running)::after { content: ""; position: absolute; width: 3px; height: 3px; top: 50%; left: 50%; transform: translate(-50%, -50%); border: 1.5px solid currentColor; border-radius: 50%; box-sizing: border-box; }',to:'',failure:'running circle needs an inner dot in every theme'},
 ]),
];
if(runsDirectly(import.meta.url))await runSelectedControls(controls);

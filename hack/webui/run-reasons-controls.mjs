import {inLane,runSelectedControls,runsDirectly} from './removal-controls.mjs';
export const controls=[
 ...inLane('run-reasons',[
 {name:'one-unknown-hold-message',file:'run.js',from:': step.status === "held" && !view.holdsUnknown ? (runHeld',to:': step.status === "held" ? (runHeld',failure:'unknown hold availability must have one visible home'},
 {name:'no-unknown-hold-action',file:'run.js',from:'if (offered) {',to:'if (offered || view.holdsUnknown) {',failure:'unknown hold must not offer a resume action'},
 {name:'selected-unknown-hold-action',file:'run.js',from:'hold && !view.holdsUnknown && !hold.availability_unknown',to:'hold',failure:'unknown selected hold must not offer a resume action'},
 {name:'selected-unknown-hold-message',file:'run.js',from:'hold.reason === "availability unknown" && (view.holdsUnknown || hold.availability_unknown) ? "" : hold.reason',to:'hold.reason',failure:'unknown selected hold must keep one explanation'},
 {name:'terminal-cause',file:'run.js',from:'return run.status === "failed" && !failedStep ? summaryLine(run.display_reason || detail.find(line => line && line !== "Failure evidence:"), "run-notice") : null;',to:'return null;',failure:'terminal run without a failed step lost its short cause'},
 {name:'whole-reason',file:'runs.css',from:'font: 12.5px/1.65 var(--mono); white-space: pre-wrap;',to:'font: 12.5px/1.65 var(--mono); white-space: nowrap;',failure:'run reason is cut or hidden behind a popover'},
 ]),
 ...inLane('run-design-a',[
 {name:'raw-escape',file:'app.js',from:'if (raw) { if (event.key === "Escape")',to:'if (false && raw) { if (event.key === "Escape")',failure:'Raw Escape left the run'},
 ]),
];
if(runsDirectly(import.meta.url))await runSelectedControls(controls);

import {inLane,runSelectedControls,runsDirectly} from './removal-controls.mjs';
export const controls=[
 ...inLane('waiting-pace',[
 {name:'backoff-cap',file:'log.js',from:'delay = Math.min(5000, delay * 2)',to:'delay = delay * 2',failure:'waiting log did not back off to its cap'},
 {name:'progress-reset',file:'log.js',from:'if (projection !== observedStep || result.content !== observedContent) delay = 250;',to:'if (observedStep === undefined) delay = 250;',failure:'waiting log did not reset its delay'},
 {name:'hidden-pause',file:'log.js',from:'if (document.hidden) await visibleLog(signal);',to:'',failure:'waiting log visibility pacing failed'},
 ]),
];
if(runsDirectly(import.meta.url))await runSelectedControls(controls);

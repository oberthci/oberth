import {runControls} from './removal-controls.mjs';
await runControls('log-pane',[
 {name:'attempt-command-container',file:'app.js',from:'commandLogSource(view.logStep.logs, chosen?.node_id)',to:'view.logStep.logs?.find(item => item.node_id === chosen?.node_id)',failure:'picked attempt did not survive reload or Raw/Copy'},
 {name:'attempt-pagination-source',file:'log.js',from:'regions.controls.replaceChildren(); view.logs.abort();',to:'view.logs.abort();',failure:'earlier output lost selected command'},
 {name:'pod-gives-way',file:'runs.css',from:'.log-line > :not(.log-who,.log-tools,.step-pod)',to:'.log-line > :not(.log-who,.log-tools)',failure:'log header hides name or actions'},
 {name:'phone-raw-copy',file:'runs.css',from:'.step-start, .step-attempt, .step-size, .step-pod { display: none; }',to:'.step-start, .step-attempt, .step-size, .step-pod, .log-tools button:not(:first-child) { display: none; }',failure:'log header hides name or actions'},
 {name:'picked-attempt-reload',file:'app.js',from:'args = {...attemptArgs(view.logAttempt), byte_offset: byteOffset}',to:'args = {...attemptArgs(view.logStep.attempts.length - 1), byte_offset: byteOffset}',failure:'picked attempt did not survive reload or Raw/Copy'},
 {name:'newest-step-read',file:'app.js',from:'chosen && index < view.logStep.attempts.length - 1 ?',to:'chosen ?',failure:'running command lines did not arrive'},
 {name:'queued-explanation',file:'log.js',from:'regions.status.replaceChildren(empty(copy.notStartedLog)); return;',to:'return;',failure:'queued step did not explain its absent log'},
 {name:'attempt-ordinal',file:'run.js',from:'(i + 1) + " of " + count',to:'((native.attempt ?? i) + 1) + " of " + count',failure:'attempt labels exceed the total'},
 {name:'picked-latest-becomes-older',file:'run.js',from:' || view.logAttemptPicked && wasLatest && attempt < selected.attempts.length - 1',to:'',failure:'picked newest attempt followed its successor'},
]);

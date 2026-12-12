import {runControls} from './removal-controls.mjs';
await runControls('log-pane',[
 {name:'attempt-pagination-source',file:'log.js',from:'regions.controls.replaceChildren(); view.logs.abort();',to:'view.logs.abort();',failure:'earlier output lost selected command'},
 {name:'pod-gives-way',file:'runs.css',from:'.log-line > :not(.log-who,.log-tools,.step-pod)',to:'.log-line > :not(.log-who,.log-tools)',failure:'log header hides name or actions'},
 {name:'pod-only-spare-space',file:'runs.css',from:'.step-pod { flex: 1 1 0;',to:'.step-pod { flex: 0 1 auto;',failure:'pod must disappear before shortening a step name'},
 {name:'phone-step-name-room',changes:[{file:'runs.css',from:' .log-line { gap: 1px; }',to:' .log-line { gap: 4px; }'},{file:'runs.css',from:' .log-line .log-tools { gap: 1px; }',to:''}],failure:'log header hides name or actions'},
 {name:'phone-raw-copy',file:'runs.css',from:'.step-start, .step-attempt, .step-size, .step-pod { display: none; }',to:'.step-start, .step-attempt, .step-size, .step-pod, .log-tools button:not(:first-child) { display: none; }',failure:'log header hides name or actions'},
 {name:'picked-attempt-reload',file:'app.js',from:'args = {...attemptArgs(view.logAttempt), byte_offset: byteOffset}',to:'args = {...attemptArgs(view.logStep.attempts.length - 1), byte_offset: byteOffset}',failure:'picked attempt did not survive reload or Raw/Copy'},
 {name:'live-step-read',file:'app.js',from:'{step: step.plan_path, node_id: chosen.node_id, tail: true, limit: 500}',to:'{node_id: chosen.node_id, container: "main"}',failure:'running command lines did not arrive'},
 {name:'queued-explanation',file:'log.js',from:'regions.status.replaceChildren(empty(copy.notStartedLog)); return;',to:'return;',failure:'queued step did not explain its absent log'},
 {name:'attempt-ordinal',file:'run.js',from:'(i + 1) + " of " + count',to:'((native.attempt ?? i) + 1) + " of " + count',failure:'attempt labels exceed the total'},
 {name:'attempt-node-filter',file:'app.js',from:'{step: step.plan_path, node_id: chosen.node_id, tail: true, limit: 500}',to:'{step: step.plan_path, tail: true, limit: 500}',failure:'newest attempt mixed earlier output'},
 {name:'carried-older-step-selector',file:'app.js',from:'{step: step.plan_path, node_id: chosen.node_id, tail: true, limit: 500}',to:'{step: index === view.logStep.attempts.length - 1 ? step.plan_path : undefined, node_id: chosen.node_id, tail: true, limit: 500}',failure:'carried older attempt lost its step selector'},
 {name:'manual-attempt-retention',file:'app.js',from:'if (manual) view.logAttemptPicked = true;',to:'if (false) view.logAttemptPicked = true;',failure:'picked attempt did not survive reload or Raw/Copy'},
 {name:'retried-header-start-offset',file:'runs.css',from:' .log-line:has(.step-attempt select) .step-start { display: none; }',to:'',failure:'log header hides name or actions'},
 {name:'long-held-header-tools',changes:[{file:'runs.css',from:'.log-line:has(.log-tools > :nth-child(4)) { gap: 5px; }',to:'.log-line:has(.log-tools > :nth-child(4)) { gap: 6px; }'},{file:'runs.css',from:'.log-line:has(.log-tools > :nth-child(4)) .log-tools button { padding-inline: 3px;',to:'.log-line:has(.log-tools > :nth-child(4)) .log-tools button { padding-inline: 4px;'}],failure:'log header hides name or actions'},
]);

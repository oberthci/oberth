import {runControls} from './removal-controls.mjs';
await runControls('log-pane',[
 {name:'attempt-command-container',file:'app.js',from:'commandLogSource(view.logStep.logs, chosen?.node_id)',to:'view.logStep.logs?.find(item => item.node_id === chosen?.node_id)',failure:'main command container was not displayed'},
 {name:'attempt-pagination-source',file:'log.js',from:'regions.controls.replaceChildren(); view.logs.abort();',to:'view.logs.abort();',failure:'earlier output lost selected command'},
 {name:'pod-gives-way',file:'runs.css',from:'.log-line > :not(.log-who,.log-tools,.step-pod)',to:'.log-line > :not(.log-who,.log-tools)',failure:'log header hides name or actions'},
 {name:'phone-raw-copy',file:'runs.css',from:'.step-start, .step-attempt, .step-size, .step-pod { display: none; }',to:'.step-start, .step-attempt, .step-size, .step-pod, .log-tools button:not(:first-child) { display: none; }',failure:'log header hides name or actions'},
 {name:'picked-attempt-reload',file:'log.js',from:'view.logReload = () => loadLog(view, path, args, regions, false);',to:'view.logReload = () => loadLog(view, path, {...args, node_id: view.logStep.attempts.at(-1).node_id}, regions, false);',failure:'picked attempt did not survive reload or Raw/Copy'},
]);

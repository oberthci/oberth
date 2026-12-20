import {runUnitControls,runsDirectly} from './removal-controls.mjs';

const failure='missing attempt logs explain the wait, wake on changes, and stop only without a Pod after completion';
export const controls=[
 {test:'log-pane',name:'ended-run-log-copy',file:'log.js',from:'ended ? copy.unstoredAttemptLog : copy.waitingAttemptLog',to:'copy.waitingAttemptLog',failure},
 {test:'log-pane',name:'missing-explanation',file:'log.js',from:'regions.status.replaceChildren(empty(message)); regions.update?.({meta: {reason: message[0]}});',to:'',failure},
 {test:'log-pane',name:'terminal-no-pod-stop',file:'log.js',from:'if (absent) return;',to:'',failure},
 {test:'log-pane',name:'missing-log-wake',file:'log.js',from:'await waitLogRetry(view, error.retry || 5000, signal); continue;',to:'await waitRetry(error.retry || 5000, signal); continue;',failure},
 {test:'log-pane',name:'archive-selector-retention',file:'log.js',from:'step?.logs?.some(log => args.node_id === undefined || log.node_id === args.node_id)',to:'step?.logs?.some(log => log.pod_name && (args.node_id === undefined || log.node_id === args.node_id))',failure},
];
if(runsDirectly(import.meta.url))await runUnitControls(controls);

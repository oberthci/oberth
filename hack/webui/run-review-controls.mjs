import {runSelectedControls,runsDirectly} from './removal-controls.mjs';
export const controls=[
 {only:'run-review',name:'unknown-hold-action',file:'run.js',from:'hold && !view.holdsUnknown && !hold.availability_unknown',to:'hold',failure:'held action invitation or single fact home is wrong'},
 {"only":"hold-release","name":"phone-release","file":"runs.css","from":".step-reason .hold-release { display: inline-block; }","to":".step-reason .hold-release { display: none; }","failure":"live Release is unreachable at this width"},
 {"only":"run-review","name":"truthful-attempt","file":"app.js","from":"{step: step.plan_path, node_id: chosen.node_id, tail: true, limit: 500}","to":"{node_id: chosen.node_id, container: \"main\"}","failure":"default attempt header does not describe its first log read"},
 {"only": "run-review", "name": "tablet-attempt", "file": "runs.css", "from": ".step-attempt select { height: 24px;", "to": ".step-attempt { display: none; } .step-attempt select { height: 24px;", "failure": "attempt selector hidden or header clipped"},
 {"only":"run-review","name":"neutral-log-notice","file":"log.js","from":"const status = message ?","to":"const status = !regions.update && message ?","failure":"informational log notice styled as failure"},
 {"only": "run-review", "name": "no-step-detail", "file": "run.js", "from": "run.status === \"failed\" && !failedStep ? summaryLine(", "to": "run.status === \"failed\" && false ? summaryLine(", "failure": "no-step run detail is unreachable or clipped"},
 {"only":"run-messages","name":"visible-held-message","file":"runs.css","from":".runs-workspace .held-message { contain: inline-size; }","to":".runs-workspace .held-message { contain: inline-size; } .runs-workspace .held-label { max-width: 1ch; overflow: hidden; }","failure":"run message is clipped or separator spaces collapsed"},
 {"only":"run-review","name":"manual-long-plan-selection","file":"run-views.js","from":"!visible.some(step => step.plan_path === view.selected) && ","to":"","failure":"long-plan refresh overrode a manual step selection"},
 {"only":"run-review","name":"failure-after-first-page","file":"run-views.js","from":"if (!query.has(\"step_offset\") &&","to":"if (false &&","failure":"failed step past page 100 was not selected"},
 {"only":"starting-run","name":"queued-native-binding","file":"run.js","from":"view.selectAttempt(attempt, false); return;","to":"return;","failure":"failed log read stopped live updates or became a page error"},
];
if(runsDirectly(import.meta.url))await runSelectedControls(controls);

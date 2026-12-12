import {runControls} from './removal-controls.mjs';
await runControls('hold-release',[
 {name:'phone-release',file:'runs.css',from:'.step-reason .hold-release { display: inline-block; }',to:'.step-reason .hold-release { display: none; }',failure:'live Release is unreachable at this width'},
]);
await runControls('run-review',[
 {name:'truthful-attempt',file:'app.js',from:'const args = attemptArgs(view.logAttempt);',to:'const args = {step: step.plan_path, tail: true, limit: 500};',failure:'default attempt header does not describe its first log read'},
 {name:'retained-default-attempt',changes:[{file:'app.js',from:'view.logAttempt = Math.max(0, (step.attempts?.length || 0) - 1);',to:'view.logAttempt = undefined;'},{file:'app.js',from:'const args = attemptArgs(view.logAttempt);',to:'const args = attemptArgs(Math.max(0, (step.attempts?.length || 0) - 1));'}],failure:'live refresh relabelled the log as a newer attempt'},
 {name:'tablet-attempt',file:'runs.css',from:'.step-start .fact-label, .step-attempt .fact-label { display: none; }',to:'.step-start, .step-attempt { display: none; }',failure:'attempt selector hidden or header clipped'},
 {name:'neutral-log-notice',file:'log.js',from:'const status = message ?',to:'const status = !regions.update && message ?',failure:'informational log notice styled as failure'},
 {name:'no-step-detail',file:'run.js',from:'run.detail && run.detail !== run.display_reason && !(runHeld(run) && run.detail === "An admitted Pod is held for a fix.") ? run.detail : "", ',to:'',failure:'no-step run detail is unreachable or clipped'},
 {name:'visible-held-message',file:'lists.js',from:'Math.min(cell.clientWidth, box.left + list.clientWidth - cell.getBoundingClientRect().left)',to:'cell.clientWidth',failure:'held message leaves the visible list at phone width'},
 {name:'manual-long-plan-selection',file:'run-views.js',from:'!visible.some(step => step.plan_path === view.selected) && ',to:'',failure:'long-plan refresh overrode a manual step selection'},
 {name:'failure-after-first-page',file:'run-views.js',from:'if (!query.has("step_offset") &&',to:'if (false &&',failure:'failed step past page 100 was not selected'},
]);

await runControls('starting-run',[
 {name:'queued-native-binding',file:'run.js',from:'view.selectAttempt(view.logAttempt); return;',to:'return;',failure:'failed log read stopped live updates or became a page error'},
]);

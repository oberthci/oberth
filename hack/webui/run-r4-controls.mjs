import {runControls} from './removal-controls.mjs';
await runControls('progress',[
 {name:'hold-free-header',file:'run.js',from:'return [line, !hasReason && stepRefusal ?',to:'return [line, !hold && unavailable ? h("p", {class: "step-action-status muted"}, unavailable) : null, !hasReason && stepRefusal ?',failure:'native step invented a status sentence'},
]);

await runControls('run-views',[
 {name:'mixed-plan-totals',file:'run-views.js',from:'run.passed || 0, "/", run.steps_planned_exact',to:'(run.steps || []).filter(step => step.status === "passed").length, "/", run.steps_planned_exact',failure:'plan paging lost order or complete totals'},
]);

import {inLane,runSelectedControls,runsDirectly} from './removal-controls.mjs';
export const controls=[
 ...inLane('progress',[
 {name:'hold-free-header',file:'run.js',from:'return [line, h("div", {class: "step-more"}), !hasReason && stepRefusal ?',to:'return [line, h("div", {class: "step-more"}), !hold && unavailable ? h("p", {class: "step-action-status muted"}, unavailable) : null, !hasReason && stepRefusal ?',failure:'native step invented a status sentence'},
 ]),
 ...inLane('run-views',[
 {name:'mixed-plan-totals',file:'run-views.js',from:'run.passed || 0, "/", run.steps_planned_exact',to:'(run.steps || []).filter(step => step.status === "passed").length, "/", run.steps_planned_exact',failure:'plan paging lost order or complete totals'},
 ]),
 ...inLane('run-review',[
 {name:'follow-latest-attempt',file:'run.js',from:'const attempt = view.logAttemptPicked ? view.logAttempt : Math.max(0, (selected.attempts?.length || 0) - 1);',to:'const attempt = view.logAttempt;',failure:'live attempt did not follow newest source'},
 {name:'automatic-choice-is-not-manual',file:'run.js',from:'view.selectAttempt(attempt, false); return;',to:'view.selectAttempt(attempt); return;',failure:'automatic attempt switch pinned the next retry'},
 {name:'retain-picked-attempt',file:'app.js',from:'if (manual) view.logAttemptPicked = true;',to:'if (false) view.logAttemptPicked = true;',failure:'live refresh overrode a manually picked attempt'},
 ]),
];
if(runsDirectly(import.meta.url))await runSelectedControls(controls);

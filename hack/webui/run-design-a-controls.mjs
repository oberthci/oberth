import {inLane,runSelectedControls,runsDirectly} from './removal-controls.mjs';
export const controls=[
 ...inLane('run-design-a',[
 {name:'step-action-gap',file:'runs.css',from:'.step-actions { display: flex; flex-wrap: wrap; column-gap: 1ch; }',to:'.step-actions { display: flex; flex-wrap: wrap; }',failure:'step reason actions must stay separated in stable order'},
 {name:'step-action-order',file:'run.js',from:'header.querySelector(".step-actions").prepend(release);',to:'header.querySelector(".step-actions").append(release);',failure:'step reason actions must stay separated in stable order'},
 {name:'step-retry-availability',file:'app.js',from:'node.disabled = Boolean(node.unavailable);',to:'node.disabled = false;',failure:'action refresh enabled an unavailable step retry'},
 {name:'one-log-layout',file:'run-views.js',from:'main.append(header, h("div", {class: "run-workspace"}, steps, pane));',to:'main.append(header, h("div", {class: "run-workspace"}, steps, h("aside", {}, "This run"), pane));',failure:'design A removed parts remain'},
 {name:'header-42',file:'runs.css',from:'.log-line { display: flex; align-items: baseline; height: 42px;',to:'.log-line { display: flex; align-items: baseline; height: 43px;',failure:'design A header is not one 42px baseline'},
 {name:'desktop-rail',file:'runs.css',from:'.run-workspace { display: grid; grid-template-columns: minmax(max-content, 240px) minmax(0, 1fr);',to:'.run-workspace { display: grid; grid-template-columns: minmax(0, 1fr);',failure:'design A rail/log placement wrong'},
 {name:'last-ran-default',file:'run-views.js',from:'visible.findLast(step => step.started_at || step.attempts?.length || ["running", "passed"].includes(step.status))',to:'visible[0]',failure:'design A default selection/attempt wrong'},
 {name:'single-attempt-text',file:'run.js',from:'count > 1 && step.attempts?.length ? h("select"',to:'count > 0 && step.attempts?.length ? h("select"',failure:'design A default selection/attempt wrong'},
 {name:'wrapped-gutter',file:'log.js',from:'"\\n".repeat(lines - 1)',to:'""',failure:'design A log facts, tinting or wrapped numbers wrong'},
 {name:'live-hold-selector',file:'run.js',from:'pod_uid: source.pod_uid, hold_generation: source.hold_generation',to:'pod_uid: "stale", hold_generation: 1',failure:'resume lost its live hold identity'},
 {name:'copy-log-text',file:'run.js',from:'navigator.clipboard.writeText(view.logRegions?.output.textContent || "")',to:'navigator.clipboard.writeText("")',failure:'Raw/Copy lost failure source or raw text'},
 ]),
 ...inLane('hold-release',[
 {name:'released-header-status',file:'run.js',from:'return run.held && (run.display_reason === "held for a fix" || run.steps?.some(step => step.status === "held"));',to:'return run.held;',failure:'held header/plan rail disagree'},
 ]),
];
if(runsDirectly(import.meta.url))await runSelectedControls(controls);

import {inLane,runSelectedControls,runsDirectly} from './removal-controls.mjs';
export const controls=inLane('log-pane',[
 {
  "name": "attempt-pagination-source",
  "file": "log.js",
  "from": "regions.controls.replaceChildren(); view.logs.abort();",
  "to": "view.logs.abort();",
  "failure": "earlier output lost selected command"
 },
 {
  "name": "pod-gives-way",
  "file": "run.js",
  "from": "\"without-pod\", ",
  "to": "",
  "failure": "log header hides name or actions"
 },
 {
  "name": "pod-only-spare-space",
  "file": "run.js",
  "from": "h2, .step-status, .step-start, .step-attempt, .step-pod",
  "to": "h2",
  "failure": "visible header facts must be whole"
 },
 {
  "name": "picked-attempt-reload",
  "file": "app.js",
  "from": "args = {...attemptArgs(view.logAttempt), byte_offset: byteOffset}",
  "to": "args = {...attemptArgs(view.logStep.attempts.length - 1), byte_offset: byteOffset}",
  "failure": "picked attempt did not survive reload or Raw/Copy"
 },
 {
  "name": "live-step-read",
  "file": "app.js",
  "from": "{step: step.plan_path, node_id: chosen.node_id, tail: true, limit: 500}",
  "to": "{node_id: chosen.node_id, container: \"main\"}",
  "failure": "running command lines did not arrive"
 },
 {
  "name": "queued-explanation",
  "file": "log.js",
  "from": "regions.status.replaceChildren(empty(copy.notStartedLog)); return;",
  "to": "return;",
  "failure": "queued step did not explain its absent log"
 },
 {
  "name": "attempt-ordinal",
  "file": "run.js",
  "from": "(i + 1) + \" of \" + count",
  "to": "((native.attempt ?? i) + 1) + \" of \" + count",
  "failure": "attempt labels exceed the total"
 },
 {
  "name": "attempt-node-filter",
  "file": "app.js",
  "from": "{step: step.plan_path, node_id: chosen.node_id, tail: true, limit: 500}",
  "to": "{step: step.plan_path, tail: true, limit: 500}",
  "failure": "newest attempt mixed earlier output"
 },
 {
  "name": "carried-older-step-selector",
  "file": "app.js",
  "from": "{step: step.plan_path, node_id: chosen.node_id, tail: true, limit: 500}",
  "to": "{step: index === view.logStep.attempts.length - 1 ? step.plan_path : undefined, node_id: chosen.node_id, tail: true, limit: 500}",
  "failure": "carried older attempt lost its step selector"
 },
 {
  "name": "manual-attempt-retention",
  "file": "app.js",
  "from": "if (manual) view.logAttemptPicked = true;",
  "to": "if (false) view.logAttemptPicked = true;",
  "failure": "picked attempt did not survive reload or Raw/Copy"
 }
]);
if(runsDirectly(import.meta.url))await runSelectedControls(controls);

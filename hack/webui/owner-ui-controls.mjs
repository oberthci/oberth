import {runSelectedControls,runsDirectly} from './removal-controls.mjs';
export const controls=[
 {
  "only": "run-reasons",
  "name": "owner-cancelled-by",
  "file": "run.js",
  "from": "if (run.status === \"cancelled\") return",
  "to": "if (run.status === \"cancelled\" && !(run.failed > 0)) return",
  "failure": "a cancelled run must name who stopped it"
 },
 {
  "only": "run-reasons",
  "name": "owner-lost-step",
  "file": "run-views.js",
  "from": "visible.find(step => step.plan_path === run.failure?.failed_step) || ",
  "to": "",
  "failure": "a lost step must be selected"
 },
 {
  "only": "run-reasons",
  "name": "owner-no-joined-paragraph",
  "file": "run.js",
  "from": "function runNotice(run) {\n const cause = replacementCause(run.assistance_header);\n const notice = reason => summaryLine(cause ? [reason, cause].filter(Boolean).join(\" · \") : reason, \"run-notice\");\n if (run.schedule_skipped) return notice(run.display_reason);\n if (run.status === \"passed\" && runAssistanceExcluded(run)) return notice(\"Cannot promote: needs an unassisted pass\");\n const detail = (run.detail || \"\").split(\"\\n\");\n // A cancellation names who stopped the run, also when it killed a step. The detail keeps a name too long for the reason.\n if (run.status === \"cancelled\") return notice(run.display_reason !== \"run cancelled\" && run.display_reason || detail.find(line => line.startsWith(\"Cancelled by \")) || run.display_reason);\n if (run.status === \"failed\" && [\"hold released\", \"hold expired\", \"resumed step failed\", \"hold ended without a fix\"].includes(run.display_reason)) return notice(run.display_reason);\n const failedStep = run.failed > 0 || run.held || run.failure?.failed_step || run.failure?.failed_step_name || run.steps?.some(step => step.status === \"failed\" || step.status === \"held\");\n return run.status === \"failed\" && (!failedStep || cause) ? notice(run.display_reason || detail.find(line => line && line !== \"Failure evidence:\")) : null;\n}",
  "to": "function holdHeader(run) {\n const cause = run.assistance_header?.reason === \"held\" && runHeld(run) ? null : run.assistance_header;\n return cause ? cause.reason + \" · \" + assistStep(cause.step) : \"\";\n}\nfunction runNotice(run, holdsUnknown = false) {\n if (run.status === \"passed\") return runAssistanceExcluded(run) ? summaryLine(\"Cannot promote: needs an unassisted pass\", \"run-notice\") : null;\n if (run.status === \"failed\" && [\"hold released\", \"hold expired\", \"resumed step failed\", \"hold ended without a fix\"].includes(run.display_reason)) return summaryLine(run.display_reason, \"run-notice\");\n const reason = [assistSummary(run), runHeld(run) && run.display_reason === \"held for a fix\" ? \"\" : run.display_reason].filter(Boolean).join(\" · \");\n const failed = reason && run.failure && (run.failure.failed_step_name || run.failure.failed_step);\n const summary = failed && ![failed + \" \", failed + \":\"].some(prefix => run.display_reason?.startsWith(prefix)) ? failed + \" · \" + reason : reason;\n const parts = [summary, holdsUnknown ? \"hold availability unknown. List holds or retry.\" : \"\", run.detail && run.detail !== run.display_reason && !(runHeld(run) && run.detail === \"An admitted Pod is held for a fix.\") ? run.detail : \"\", run.next ? \"next: \" + run.next : \"\", run.advisory, ...(run.findings || []).filter(f => f.advisory).map(f => \"Warning · \" + f.path + \" · \" + f.reason + \" · \" + f.remedy), holdHeader(run)].filter(Boolean);\n return parts.length ? summaryLine(parts.join(\" · \"), \"run-notice\") : null;\n}\nfunction assistStep(step) { return step || \"root\"; }\n",
  "failure": "run header repeats the step diagnosis"
 },
 {
  "only": "run-review",
  "name": "owner-paged-failure",
  "file": "run.js",
  "from": "run.failed > 0 || run.held || ",
  "to": "",
  "failure": "paged failed step repeated a run-level cause"
 }
];
if(runsDirectly(import.meta.url))await runSelectedControls(controls);

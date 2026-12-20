"use strict";
function assistSummary(run) {
 if (run.assist_count > 0) return "assisted ×" + run.assist_count;
 return run.assist_requested && !run.assistance_exclusion && !(run.display_reason || "").endsWith("; not evidence") ? "assist available (unused)" : "";
}
function runMessagePrefix(run) { return run.selected_file ? run.selected_file + " selected" : ""; }
function runMessageAssist(run) { return run.assist_detail || (run.assist_count > 0 ? assistSummary(run) : ""); }
function runMessageCause(run) {
 const reason = run.display_reason || "";
 const cause = ["passed before patch", "passed before patch; not predictive"].includes(reason) || (run.assist_count > 0 && reason === "assisted; not evidence") ? "not evidence" : reason;
 return [run.held && cause !== "held for a fix" ? "held for a fix" : "", cause].filter(Boolean).join(" · ");
}
function runMessageReason(run) { return [runMessageAssist(run), runMessageCause(run)].filter(Boolean).join(" · "); }
function runMessage(run) { return (run.held ? [runMessageCause(run), runMessagePrefix(run), runMessageAssist(run)] : [runMessagePrefix(run), runMessageReason(run)]).filter(Boolean).join(" · "); }
function runOrigin(run) {
 const parts = [run.trigger && run.trigger + (run.schedule_entry ? " " + run.schedule_entry : ""), run.rerun_of && "rerun of " + run.rerun_of.slice(0, 8), run.actor && "by " + run.actor].filter(Boolean);
 return parts.join(" · ");
}
function summaryLine(text, kind) {
 return text ? h("p", {class: "summary-line " + kind, "data-key": kind}, text) : null;
}
function runHeld(run) { return run.held && (run.display_reason === "held for a fix" || run.steps?.some(step => step.status === "held")); }
function runNextLine(run) {
 const next = run.next, command = run.next_display;
 if (next?.name === "run_get" && next.message === "newer run" && command) return h("a", {href: "/runs/" + encodeURIComponent(next.arguments.id)}, command);
 const advice = run.status === "failed" ? run.advisory : "";
 return [advice, command].filter(Boolean).join(" · ");
}
function runBranch(run) {
 const name = refName(run.ref), characters = Array.from(name);
 const split = Math.max(Math.ceil(characters.length / 2), characters.length - 8);
 return h("a", {class: "run-branch muted", title: name, href: issueRunURL(run.repo, run.ref)},
  h("span", {class: "run-branch-start"}, characters.slice(0, split).join("")),
  h("span", {class: "run-branch-end"}, characters.slice(split).join("")));
}
function runHeader(run, actions) {
 const branch = runBranch(run);
 const copyBranch = h("button", {type: "button", class: "run-branch-copy", "aria-label": "Copy branch name", onclick: async () => {
  try { await navigator.clipboard.writeText(branch.title); }
  catch { showError({reason: "Copy was refused.", remedy: "Select and copy the branch name."}); }
 }}, "Copy");
 return [h("div", {class: "run-identity"}, h("h1", {}, h("a", {class: "run-repo", title: run.repo, href: issueRunURL(run.repo)}, run.repo.split("/").at(-1))),
  branch, copyBranch, (runHeld(run) ? h("span", {class: "state held", title: "With a waiting agent, a fixable hold pauses new steps. Running steps finish. A passing fix continues the run. Expiry or a final failure ends it."}, "held for a fix") : state(run.status, run.display_reason)), actions),
  runFacts(run),
  runNotice(run),
  summaryLine(runNextLine(run), "run-next")].filter(Boolean);
}
function runNotice(run) {
 if (run.status === "passed" && runAssistanceExcluded(run)) return summaryLine("Cannot promote: needs an unassisted pass", "run-notice");
 const detail = (run.detail || "").split("\n");
 // A cancellation names who stopped the run, also when it killed a step. The detail keeps a name too long for the reason.
 if (run.status === "cancelled") return summaryLine(run.display_reason !== "run cancelled" && run.display_reason || detail.find(line => line.startsWith("Cancelled by ")) || run.display_reason, "run-notice");
 if (run.status === "failed" && ["hold released", "hold expired", "resumed step failed", "hold ended without a fix"].includes(run.display_reason)) return summaryLine(run.display_reason, "run-notice");
 const failedStep = run.failed > 0 || run.held || run.failure?.failed_step || run.failure?.failed_step_name || run.steps?.some(step => step.status === "failed" || step.status === "held");
 return run.status === "failed" && !failedStep ? summaryLine(run.display_reason || detail.find(line => line && line !== "Failure evidence:"), "run-notice") : null;
}
function updateSelectedStep(view, selected) {
 const changed = JSON.stringify(selected) !== JSON.stringify(view.logStep);
 view.logStep = selected;
 const attempt = view.logAttemptPicked ? view.logAttempt : Math.max(0, (selected.attempts?.length || 0) - 1);
 if (view.selectAttempt && selected.attempts?.[attempt] && (attempt !== view.logAttempt || selected.attempts[attempt].node_id !== view.logNode)) {
  view.selectAttempt(attempt, false); return;
 }
 if (view.logHeader) replace(view.logHeader, stepHeader(selected, view));
 if (!changed) return;
 if (!view.logBusy) view.logReload?.();
 else { view.logDirty = true; view.logWake?.(); }
}
function stepSelector(step) { return step.plan_path || step.name; }
function selectedHold(view, step) { return view.holds?.find(hold => hold.step === stepSelector(step)); }
function stepRetry(view, step, hold) {
 const source = hold || view.holds?.find(candidate => candidate.actionable && !candidate.availability_unknown);
 const refusal = view.holdsUnknown ? "hold availability unknown. List holds or retry." : !source ? "Restarting from a step requires an actionable live hold. Use Rerun for the whole plan." : source.availability_unknown ? "hold availability unknown. List holds or retry." : !source.actionable ? source.remedy || "This hold cannot resume. List holds or retry." : "";
 const offered = Boolean(hold && !view.holdsUnknown && !hold.availability_unknown || !view.holds?.length && !view.holdsUnknown || !refusal && step.rerun_from);
 return {source, refusal, offered};
}
// The cause and remedy in a step's detail; the timing record after them stays in Raw and in oberth log --detail.
// A live hold carries its own diagnosis and remedy.
function stepDiagnosis(step, view, hold) {
 let text = (step.detail || "").split(/(?:^|\n)Native timing(?: \(observation coverage may be incomplete\))?:/)[0].trimEnd();
 if (step.status === "passed" && step.assist_detail === "patched and resumed, passed") {
  text = text.replace(/(?:^|\n)Passed before patch\. This check did not validate the patched source\.$/, "").trimEnd();
 }
 return text === step.display_reason || hold && step.status === "held" ? "" : text;
}
function stepHeader(step, view = {}) {
 const hold = selectedHold(view, step), count = Math.max(step.attempt_count || 0, step.attempts?.length || 0, 0);
 const attempt = view.logAttempt ?? Math.max(0, count - 1), native = step.attempts?.[attempt];
 const pod = native?.pod_name || step.logs?.find(log => log.node_id === native?.node_id)?.pod_name || (count <= 1 ? hold?.pod_name : null) || "unknown";
 const selection = count > 1 && step.attempts?.length ? h("select", {"aria-label": "Attempt", "data-key": "step-attempt", onchange: event => view.selectAttempt?.(Number(event.target.value))}, step.attempts.map((native, i) => h("option", {value: i, selected: i === attempt ? "" : null}, (i + 1) + " of " + count))) : count > 1 ? "All attempts" : count === 1 ? "1 of 1" : "-";
 const offset = step.started_at && view.run?.started_at ? "+" + duration(view.run.started_at, step.started_at) : "-";
 const tools = h("div", {class: "log-tools"});
 let release, unavailable = "", stepRefusal = "";
 if (view.run) {
  const {source, refusal, offered} = stepRetry(view, step, hold); unavailable = refusal; if (!hold) stepRefusal = view.holdsUnknown ? refusal : view.run.unarmed_steps?.find(item => item.step === stepSelector(step))?.reason || "";
  view.actionButtons = (view.actionButtons || []).filter(node => node.isConnected);
  if (offered) {
   const resume = action(hold ? "Resume from here" : "Rerun from here", () => call("run_resume", {id: view.run.id, step: source.step, pod_uid: source.pod_uid, hold_generation: source.hold_generation, ...(hold ? {} : {from_step: stepSelector(step)})}, view.controller.signal), view);
   resume.classList.add("primary");
   if (unavailable) { resume.unavailable = true; resume.disabled = true; resume.title = unavailable; }
   tools.append(resume);
  }
  if (hold) {
   release = action("Release", input => call("run_hold_release", {id: view.run.id, reason: "web UI", step: hold.step, ...input}, view.controller.signal), view, {input: () => {
   const category = prompt(copy.abandon.join("\n"));
   if (!category) return null;
   const reason = category === "other" ? prompt(copy.abandonReason[0]) : "web UI";
   return reason === null ? null : {category, reason};
  }});
   release.classList.add("hold-release"); tools.append(release);
  }
  tools.append(h("button", {type: "button", "data-key": "raw", onclick: () => rawStepLog(view)}, "Raw"),
   h("button", {type: "button", "data-key": "copy", onclick: async () => {
    try { await navigator.clipboard.writeText(view.logRegions?.output.textContent || ""); }
    catch { showError({reason: "Copy was refused.", remedy: "Select and copy the log text."}); }
   }}, "Copy"));
 }
 const line = h("div", {class: "log-line"}, h("span", {class: "log-who"}, stepIcon(step), h("h2", {title: step.name}, step.name)),
  h("span", {class: "step-status"}, step.status === "skipped" ? "not run" : step.status, " ", clock(step)),
  h("span", {class: "step-start"}, h("span", {class: "fact-label"}, "started "), offset), h("span", {class: "step-attempt"}, h("span", {class: "fact-label"}, "attempt "), selection),
  h("span", {class: "step-pod", title: pod}, "pod ", pod), tools);
 Promise.resolve().then(() => { if (!line.isConnected) return; fitStepHeader(line); document.fonts.ready.then(() => fitStepHeader(line)); });
 const reason = step.hold_reason || hold?.hold_reason || plainReason(step.display_reason === "held for a fix" && runHeld(view.run || {}) ? "" : step.display_reason || (step.status === "skipped" ? "Not run: a required step did not pass." : ""));
 const holdReasonShown = hold?.actionable && reason && reason === hold.reason;
 const holdEnd = view.holdEnds?.get(hold);
 const next = hold ? holdNext(hold, holdReasonShown, holdEnd, view, reason, unavailable) :
  step.status === "held" && !view.holdsUnknown ? (runHeld(view.run || {}) || reason === "held for a fix" ? "Availability unknown. Read the current hold before resuming." : "Held for a fix; availability unknown. Read the current hold before resuming.") : "";
 const diagnosis = stepDiagnosis(step, view, hold), assist = step.assist_detail, hasReason = reason || diagnosis || next || assist || step.status === "failed";
 const reasonStyle = hold || step.status === "held" ? " held" : assist && step.status === "passed" && !reason && !diagnosis ? " assist-outcome" : "";
 return [line, h("div", {class: "step-more"}), !hasReason && stepRefusal ? h("p", {class: "step-action-status muted"}, stepRefusal) : null, hasReason ? h("div", {class: "step-reason" + reasonStyle}, reason ? h("p", {class: step.hold_reason || hold?.hold_reason ? "hold-participation" : ""}, reason) : null, assist ? h("p", {}, assist) : null, diagnosis ? h("p", {}, diagnosis) : null, next ? h("p", {class: "step-next"}, next) : null, stepRefusal ? h("p", {class: "step-next"}, stepRefusal) : null, h("div", {class: "step-actions"}, release && globalThis.matchMedia?.("(max-width: 699px)")?.matches ? release : null, step.status === "failed" && view.run?.failure ? action("Rerun and hold failed step", () => call("run_rerun", {id: view.run.id, reason: "web UI", assist: true}, view.controller.signal), view, {rerun: true}) : null)) : null].filter(Boolean);
}
function holdNext(hold, reasonShown, end, view, reason, unavailable) {
 const lead = reasonShown || runHeld(view.run || {}) ? "" : "Held for a fix, ";
 const unknown = view.holdsUnknown || hold.availability_unknown;
 const message = [unknown && hold.reason === "availability unknown" ? "" : hold.reason, hold.detail,
  unavailable || hold.remedy || "Push the fix with -o oberth.resume=1, or resume from here."].filter(value =>
  value && value !== reason && !(value === "held for a fix" && runHeld(view.run || {}))).join(" · ");
 if (unknown) return [lead, message];
 if (reasonShown) return [lead, hold.clock_reason ? hold.clock_reason + ". " : "", message];
 if (!Number.isFinite(hold.remaining_seconds)) return [lead, "availability unknown. ", message];
 const remaining = end === undefined ? hold.remaining_seconds + "s left" :
  h("span", {"data-countdown": end, "data-countdown-kind": "hold"}, countdownText("hold", Math.max(0, end - performance.now())));
 return [lead, remaining, hold.clock_reason ? " · " + hold.clock_reason : "", ". ", message];
}
function fitStepHeader(line) {
 if (!line?.isConnected) return;
 const classes = ["without-pod", "without-start", "without-attempt", "without-duration", "without-tools", "without-status", "name-floor", "without-action"];
 const tools = line.querySelector(".log-tools"), more = line.nextElementSibling, first = more.querySelector(".primary");
 line.classList.remove(...classes);
 if (first) tools.prepend(first);
 tools.append(...more.children);
 for (const value of classes) {
  if (!stepHeaderClipped(line)) break;
  line.classList.add(value);
  // Actions that do not fit stay usable in a row below the header.
  if (value === "without-tools") more.append(...[...tools.children].slice(1));
  if (value === "without-action") more.prepend(...tools.children);
 }
}
function stepHeaderClipped(line) {
 const range = document.createRange();
 const facts = [...line.querySelectorAll("h2, .step-status, .step-start, .step-attempt, .step-pod")].filter(node => node.checkVisibility());
 return facts.some(node => { range.selectNodeContents(node); return range.getBoundingClientRect().width > node.getBoundingClientRect().width; }) || line.lastElementChild.getBoundingClientRect().right > line.getBoundingClientRect().right;
}
// A rail row keeps its whole name; a duration without room yields.
function fitStepRail() {
 const rows = [...document.querySelectorAll(".run-workspace .steps .row")];
 for (const row of rows) row.classList.remove("without-duration", "name-floor");
 const tight = rows.filter(row => row.querySelector(".duration").getBoundingClientRect().left < row.querySelector(".step-label").getBoundingClientRect().right);
 for (const row of tight) row.classList.add("without-duration");
 const clipped = rows.filter(row => row.querySelector(".step-label").getBoundingClientRect().right > row.getBoundingClientRect().right - parseFloat(getComputedStyle(row).paddingRight));
 for (const row of clipped) row.classList.add("name-floor");
}
// A running duration grows in place, so the clock rechecks what still fits.
function fitStepClocks() {
 fitStepRail();
 for (const line of document.querySelectorAll(".log-line")) if (stepHeaderClipped(line)) fitStepHeader(line);
}
function placeStepRelease() {
 fitStepRail();
 for (const header of document.querySelectorAll(".loghead")) {
  const release = header.querySelector(".hold-release"), tools = header.querySelector(".log-tools");
  if (release) {
   if (matchMedia("(max-width: 699px)").matches) header.querySelector(".step-actions").prepend(release);
   else tools.insertBefore(release, tools.children[1]);
  }
  fitStepHeader(header.querySelector(".log-line"));
 }
}
function rawStepLog(view) {
 const dialog = h("dialog", {class: "raw-log"}, h("h2", {}, "Raw log"));
 dialog.append(button("Close", () => dialog.close()), h("pre", {}, JSON.stringify({run: view.run, step: view.logStep, holds: view.holds, sources: view.logSources, usage: view.logUsage}, null, 2)), h("pre", {}, view.logRegions?.output.textContent || ""));
 dialog.addEventListener("close", () => dialog.remove(), {once: true}); document.body.append(dialog); dialog.showModal();
}
function stepIcon(step) {
 const qualified = step.status === "passed" && notEvidence(step.display_reason);
 return h("span", {class: "step-icon " + step.status + (qualified ? " other" : ""), role: "img", "aria-label": step.status === "skipped" ? "not run" : step.status, title: plainReason(step.display_reason) || step.status});
}
function assistMark(label, value = "") {
 return h("span", {class: "assist-mark" + (value ? " " + value : ""), title: label, role: "img", "aria-label": label}, document.querySelector("#assist-mark").content.cloneNode(true));
}
function stepAssistMark(step) {
 const value = step.assist_state;
 if (!value) return null;
 return assistMark(step.assist_detail || "assist: " + value, value === "opened" || value === "resumed" ? "opened" : value.endsWith(", passed") ? "fixed" : "gave-up");
}
function stepRows(view, steps, path, pane) {
 const rows = [];
 for (let start = 0; start < steps.length;) {
  const group = steps[start].parallel_group;
  let end = start + 1;
  while (group && end < steps.length && steps[end].parallel_group === group) end++;
  const items = steps.slice(start, end).map(step => stepRow(view, step, path, pane));
  if (group && end - start > 1) rows.push(h("div", {class: "parallel-steps"}, h("span", {class: "parallel-rail", "aria-hidden": "true"}), ...items));
  else rows.push(...items);
  start = end;
 }
 return rows;
}
function stepRow(view, step, path, pane) {
 return h("a", {class: "row", href: "#log", "data-key": step.plan_path, "aria-current": view.selected === step.plan_path ? "step" : null, onclick: event => {
  event.preventDefault(); chooseStep(view, step, path, pane, true);
 }}, stepIcon(step), h("span", {class: "step-label"}, h("span", {class: "step-name", title: step.name}, step.name), stepAssistMark(step), step.credential_intent ? h("span", {class: "secret"}, "secret") : null), step.started_at ? clock(step) : h("span", {class: "duration"}, "-"));
}
function runAssistanceExcluded(run) { return !!run.assistance_exclusion?.reason || run.assist_count > 0; }
function runActions(view, run) {
 view.actionButtons = [];
 const region = h("div", {class: "run-actions"}), signal = view.controller.signal, args = {id: run.id, reason: "web UI"};
 if (["queued", "running"].includes(run.status)) region.append(action("Cancel", () => call("run_cancel", args, signal), view, {question: copy.cancel[0]}));
 if (["passed", "failed", "cancelled"].includes(run.status)) region.append(action("Rerun", () => call("run_rerun", args, signal), view, {rerun: true}));
 if (run.status === "passed" && !runAssistanceExcluded(run) && run.commit_sha && run.next?.name === "promote") region.append(action("Promote", () => call("promote", {...run.next.arguments, reason: "web UI"}, signal), view));
 return region;
}

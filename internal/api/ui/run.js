"use strict";
function assistStep(step) { return step || "root"; }
function assistSummary(run) {
 if (run.assist_count > 0) return "assisted ×" + run.assist_count;
 return run.assist_requested && !run.assistance_exclusion && !(run.display_reason || "").endsWith("; not evidence") ? "assist available (unused)" : "";
}
function runMessagePrefix(run) { return run.selected_file ? run.selected_file + " selected" : ""; }
function runMessageAssist(run) { return run.assist_count > 0 ? assistSummary(run) : ""; }
function runMessageCause(run) {
 const reason = run.display_reason || "";
 const cause = ["passed before patch", "passed before patch; not predictive"].includes(reason) || (run.assist_count > 0 && reason === "assisted; not evidence") ? "not evidence" : reason;
 return [run.held ? "held for a fix" : "", cause].filter(Boolean).join(" · ");
}
function runMessageReason(run) { return [runMessageAssist(run), runMessageCause(run)].filter(Boolean).join(" · "); }
function runMessage(run) { return (run.held ? [runMessageCause(run), runMessagePrefix(run), runMessageAssist(run)] : [runMessagePrefix(run), runMessageReason(run)]).filter(Boolean).join(" · "); }
function runOrigin(run) {
 const parts = [run.trigger && run.trigger + (run.schedule_entry ? " " + run.schedule_entry : ""), run.rerun_of && "rerun of " + run.rerun_of.slice(0, 8), run.actor && "by " + run.actor].filter(Boolean);
 return parts.join(" · ");
}
function runDetail(run, open) {
 return h("details", {class: "run-meta", open: open ? "" : null}, h("summary", {}, "Detail"), run.detail ? h("pre", {}, run.detail) : null,
  ...(run.assist_cycles || []).map(c => h("pre", {}, [c.sequence, assistStep(c.step), c.actor, c.outcome, c.cause].filter(v => v !== undefined && v !== "").join(" · "))),
  run.next_assist_after ? h("a", {href: "?" + params({assist_after: run.next_assist_after})}, "More assistance cycles") : null,
  h("pre", {class: "mono"}, "Object ID: " + run.object_sha), logUsage(run.log_usage));
}
function summaryLine(text, kind, ...content) {
 const line = h("p", {class: "summary-line " + kind, "data-key": kind});
 if (!text) return line;
 const tip = h("span", {class: "summary-tip", popover: "manual", role: "tooltip"}, text);
 const popup = h("span", {id: "summary-" + kind, class: "summary-popup", popover: "auto", role: "dialog", "aria-label": text});
 const close = h("button", {type: "button", "aria-label": "Close", popovertarget: popup.id, popovertargetaction: "hide"}, "×");
 const trigger = h("button", {type: "button", class: "summary-text", "data-key": kind, "aria-label": text, "aria-haspopup": "dialog", popovertarget: popup.id,
  onmouseenter: () => { if (!popup.matches(":popover-open")) { tip.showPopover(); placeSummary(tip, trigger); } },
  onmouseleave: () => tip.hidePopover(),
  onclick: () => tip.hidePopover(),
 }, ...(content.length ? content : [text]));
 popup.addEventListener("beforetoggle", event => {
  if (event.newState !== "open") return;
  // Measure the closed popover before its first paint.
  popup.style.display = "flex";
  placeSummary(popup, trigger);
  popup.style.display = "";
 });
 popup.append(h("span", {}, text), close); line.append(trigger, tip, popup);
 return line;
}
function placeSummary(popup, trigger) {
 const box = trigger.getBoundingClientRect(), size = popup.getBoundingClientRect();
 popup.style.left = Math.max(8, Math.min(box.left, innerWidth - size.width - 8)) + "px";
 popup.style.top = Math.max(8, Math.min(box.bottom + 4, innerHeight - size.height - 8)) + "px";
}
function holdHeader(run) {
 const cause = run.assistance_header;
 return cause ? summaryLine(cause.reason + " · " + assistStep(cause.step), "run-exclusion") : null;
}
function runHeader(run, open) {
 return [h("div", {class: "run-identity run-summary"}, h("a", {class: "run-repo", title: run.repo, href: "/runs?" + params({repo: run.repo})}, run.repo.split("/").at(-1)),
  h("a", {class: "run-branch muted", title: run.ref, href: "/runs?" + params({repo: run.repo, ref: run.ref})}, refName(run.ref)), h("h1", {}, state(run.status, run.display_reason))),
  run.selected_file ? summaryLine("Workflow: " + run.selected_file, "run-file") : null,
  run.next ? summaryLine("next: " + run.next, "run-next") : null,
  runReason(run),
  ...(run.findings || []).filter(f => f.advisory).map((f, index) => summaryLine("Warning · " + f.path + " · " + f.reason + " · " + f.remedy, "run-warning-" + index)),
  holdHeader(run),
  runDetail(run, open)].filter(Boolean);
}
function runReason(run) {
 const assist = assistSummary(run), reason = [assist, run.display_reason].filter(Boolean).join(" · ");
 const failed = reason && run.failure && (run.failure.failed_step_name || run.failure.failed_step);
 const repeated = failed && run.display_reason?.startsWith(failed);
 return summaryLine(repeated ? reason : [failed, reason].filter(Boolean).join(" · "), "run-reason",
  repeated && assist ? assist + " · " : null, failed ? h("b", {class: "failed-step"}, failed) : null,
  failed && !repeated ? " · " : null, repeated ? run.display_reason.slice(failed.length) : reason);
}
function updateSelectedStep(view, selected) {
 if (!selected || JSON.stringify(selected) === JSON.stringify(view.logStep)) return;
 const open = view.logHeader?.querySelector("details")?.open;
 view.logStep = selected;
 if (view.logHeader) replace(view.logHeader, stepHeader(selected, open));
 if (!view.logBusy) view.logReload?.();
 else { view.logDirty = true; view.logWake?.(); }
}
function stepHeader(step, open = false) {
 const reason = step.display_reason;
 return [h("h2", {}, step.name + " · " + step.status), reason ? summaryLine(reason, "step-reason") : null, detail(step.detail, open)].filter(Boolean);
}
function assistMark(label, value = "") {
 return h("span", {class: "assist-mark" + (value ? " " + value : ""), title: label, role: "img", "aria-label": label}, document.querySelector("#assist-mark").content.cloneNode(true));
}
function stepAssistMark(value) {
 return ["picked-up", "fixed", "gave-up"].includes(value) ? assistMark("assist: " + value.replaceAll("-", " "), value) : null;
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
  event.preventDefault(); event.currentTarget.after(pane); chooseStep(view, step, path, pane, true);
 }}, state(step.status, step.display_reason), h("span", {class: "step-assist"}, stepAssistMark(step.assist_state)), h("span", {class: "mono step-name", title: step.name}, step.name), h("span", {class: "step-marks"}, step.credential_intent ? h("span", {class: "secret"}, "secret") : null), clock(step));
}
function runActions(view, run, repositories, holds) {
 view.actionButtons = [];
 const region = h("div", {class: "toolbar"}), signal = view.controller.signal;
 const args = {id: run.id, reason: "web UI"};
 if (["queued", "running"].includes(run.status)) region.append(action("Cancel", () => call("run_cancel", args, signal), view, {question: copy.cancel[0]}));
 if (["passed", "failed", "cancelled"].includes(run.status)) {
  region.append(action("Rerun", () => call("run_rerun", args, signal), view, {rerun: true}));
  if (run.failed && run.failure) region.append(action("Rerun and hold failed step", () => call("run_rerun", {...args, assist: true}, signal), view, {rerun: true}));
 }
 if (run.status === "failed" && run.advisory) region.append(h("span", {class: "muted"}, run.advisory));
 const repository = repositories.find(repo => repo.repo === run.repo);
 if (run.status === "passed" && run.commit_sha && repository?.default_branch && refName(run.ref) !== refName(repository.default_branch)) region.append(action("Promote", () => call("promote", {repo: run.repo, sha: run.commit_sha, reason: "web UI"}, signal), view));
 for (const hold of holds) region.append(h("span", {}, "Step " + (hold.step || "main") + ": ", hold.availability_unknown ? "availability unknown" : ["held since ", time(hold.held_since), " · about " + hold.remaining_seconds + "s left" + (hold.clock_reason ? " · " + hold.clock_reason : "")], (hold.reason ? " · " + hold.reason : "") + (hold.detail ? " · " + hold.detail : "") + (hold.remedy ? " · " + hold.remedy : "")),
  action("Release", input => call("run_hold_abandon", {...args, step: hold.step, ...input}, signal), view, {input: () => {
   const category = prompt(copy.abandon[0]);
   if (!category) return null;
   const reason = category === "other" ? prompt(copy.abandon[1]) : args.reason;
   return reason === null ? null : {category, reason};
  }}));
 return region;
}

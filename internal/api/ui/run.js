"use strict";
function assistStep(step) { return step || "root"; }
function assistSummary(run) {
 if (run.assist_count > 0) return "assisted ×" + run.assist_count;
 return run.assist_requested && !run.assistance_exclusion && !(run.display_reason || "").endsWith("; not evidence") ? "assist available (unused)" : "";
}
function runMessagePrefix(run) { return [run.selected_file ? run.selected_file + " selected" : "", run.assist_count > 0 ? assistSummary(run) : ""].filter(Boolean).join(" · "); }
function runMessage(run) { return [runMessagePrefix(run), run.display_reason].filter(Boolean).join(" · "); }
function runIdentity(run) {
 return h("p", {class: "identity", "aria-label": "Run and commit"}, h("span", {title: "Run ID"}, "run " + run.id.slice(0, 8)), h("span", {class: "commit"}, " · ", h("span", {title: "Commit ID"}, "commit " + (run.commit_sha ? run.commit_sha.slice(0, 12) : "unknown"))));
}
function runOrigin(run) {
 const parts = [run.trigger && run.trigger + (run.schedule_entry ? " " + run.schedule_entry : ""), run.rerun_of && "rerun of " + run.rerun_of.slice(0, 8), run.actor && "by " + run.actor].filter(Boolean);
 return parts.join(" · ");
}
function runDetail(run, open, origin) {
 return h("details", {open: open ? "" : null}, h("summary", {}, "Detail"), run.detail ? h("pre", {}, run.detail) : null,
  ...(run.assist_cycles || []).map(c => h("pre", {}, [c.sequence, assistStep(c.step), c.actor, c.outcome, c.cause].filter(v => v !== undefined && v !== "").join(" · "))),
  run.next_assist_after ? h("a", {href: "?" + params({assist_after: run.next_assist_after})}, "More assistance cycles") : null,
  h("pre", {class: "mono"}, ["Run ID: " + run.id, "Object ID: " + run.object_sha, "Commit ID: " + (run.commit_sha || "unknown"), run.repo + " · " + run.ref, origin, fullTimes(run)].filter(Boolean).join("\n")), logUsage(run.log_usage), otherRuns(run));
}
function otherRuns(run) { return h("a", {href: "/runs?" + params({repo: run.repo, ref: run.ref})}, "Other runs of this ref"); }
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
 const live = run.display_reason === "held for debugging" && (run.holds || []).find(hold => hold.actionable && !hold.availability_unknown);
 const cause = live ? {reason: "held", step: live.step} : run.assistance_exclusion;
 return cause ? summaryLine(cause.reason + " · " + assistStep(cause.step), "run-exclusion") : null;
}
function runHeader(run, actions, open) {
 const counts = [run.passed + "/" + (run.steps_planned_exact ? "" : ">=") + run.step_count + " passed", run.failed && run.failed + " failed", run.pending && run.pending + " pending"].filter(Boolean).map((text, index) => h("span", {}, (index ? " · " : "") + text));
 const origin = runOrigin(run);
 const cancel = ["queued", "running"].includes(run.status) ? actions.querySelector("button") : null;
 const row = h("div", {class: "run-summary"}, h("h1", {title: run.repo + " · " + run.ref}, state(run.status, run.display_reason)), run.started_at ? clock(run) : null, h("span", {class: "run-counts"}, counts), cancel);
 new ResizeObserver((_, observer) => { if (row.isConnected) fitRunHeader(row); else observer.disconnect(); }).observe(row);
 return [row,
  run.selected_file ? summaryLine("Workflow: " + run.selected_file, "run-file") : null,
  runReason(run),
  ...(run.findings || []).filter(f => f.advisory).map((f, index) => summaryLine("Warning · " + f.path + " · " + f.reason + " · " + f.remedy, "run-warning-" + index)),
  holdHeader(run),
  h("div", {class: "run-meta muted"}, h("div", {class: "run-metadata"}, h("span", {class: "run-ref", title: run.repo + " · " + refName(run.ref)}, run.repo + " · " + refName(run.ref)), runIdentity(run), origin ? h("span", {class: "meta-extra", "aria-label": "Started by"}, " · " + origin) : null,
   h("span", {class: "meta-extra"}, " · ", run.started_at ? "Started " : "Created ", h("time", {datetime: run.started_at || run.created_at, title: fullTimes(run)}, time(run.started_at || run.created_at)))), runDetail(run, open, origin))].filter(Boolean);
}
function runReason(run) {
 const reason = [assistSummary(run), run.display_reason].filter(Boolean).join(" · ");
 const failed = reason && run.failure && (run.failure.failed_step_name || run.failure.failed_step);
 return summaryLine([failed, reason].filter(Boolean).join(" · "), "run-reason", failed ? h("b", {class: "failed-step"}, failed) : null, failed ? " · " : null, reason);
}
function fitRunHeader(row) {
 const counts = row.querySelector(".run-counts"), style = getComputedStyle(row), gap = parseFloat(style.columnGap), countGap = parseFloat(getComputedStyle(counts).columnGap);
 const items = row.querySelectorAll(":scope > :not(.run-counts), .run-counts > span");
 const width = Array.from(items).reduce((total, node) => total + node.getBoundingClientRect().width, 0) + (style.gridTemplateColumns.split(" ").length - 1) * gap + (counts.children.length - 1) * countGap;
 row.classList.toggle("wrap-counts", width > row.clientWidth);
 fitRunMetadata(row.parentElement.querySelector(".run-metadata"));
}
function fitRunMetadata(region) {
 const parts = Array.from(region.children), gap = parseFloat(getComputedStyle(region).columnGap);
 const identity = region.querySelector(".identity"); identity.classList.add("same-line");
 for (const node of parts) node.hidden = false;
 const commit = region.querySelector(".commit"); commit.hidden = false;
 for (const node of [commit, ...region.querySelectorAll(".meta-extra")]) {
  const visible = parts.filter(part => !part.hidden);
  const width = visible.reduce((total, part) => total + part.getBoundingClientRect().width, 0) + (visible.length - 1) * gap;
  if (width <= region.clientWidth) break;
  node.hidden = true;
 }
 identity.classList.toggle("same-line", identity.getBoundingClientRect().top < parts[0].getBoundingClientRect().bottom - .5);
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
  event.preventDefault(); chooseStep(view, step, path, pane, true);
 }}, state(step.status, step.display_reason), h("span", {class: "step-assist"}, stepAssistMark(step.assist_state)), h("span", {class: "mono step-name", title: step.name}, step.name), h("span", {class: "step-marks"}, step.credential_intent ? h("span", {class: "secret"}, "secret") : null), clock(step));
}
function runActions(view, run, repositories, holds) {
 view.actionButtons = [];
 const region = h("div", {class: "toolbar"}), signal = view.controller.signal;
 const args = {id: run.id, reason: "web UI"};
 if (["queued", "running"].includes(run.status)) region.append(action("Cancel", () => call("run_cancel", args, signal), view, {question: copy.cancel[0]}));
 if (["passed", "failed", "cancelled"].includes(run.status)) region.append(action("Rerun", () => call("run_rerun", args, signal), view, {rerun: true}));
 const repository = repositories.find(repo => repo.repo === run.repo);
 if (run.status === "passed" && run.commit_sha && repository?.default_branch && refName(run.ref) !== refName(repository.default_branch)) region.append(action("Promote", () => call("promote", {repo: run.repo, sha: run.commit_sha, reason: "web UI"}, signal), view));
 for (const hold of holds) region.append(h("span", {}, "Step " + (hold.step || "main") + ": " + (hold.availability_unknown ? "availability unknown" : "held since " + time(hold.held_since) + " · about " + Math.max(0, Math.ceil((hold.remaining_ms || 0) / 1000)) + "s left") + (hold.reason ? " · " + hold.reason : "") + (hold.detail ? " · " + hold.detail : "")),
  action("Release", category => call("run_hold_abandon", {...args, step: hold.step, category}, signal), view, {question: copy.abandon[0], input: true}));
 return region;
}

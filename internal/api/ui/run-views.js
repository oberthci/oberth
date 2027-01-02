"use strict";
const listRunResumed = run => run.status === "passed" && (run.patched || run.display_reason === "resumed; not evidence");
function runListBadge(run) {
 if (run.schedule_skipped) return badge("muted", run.status, null, run.display_reason);
 if (run.held || run.status === "held") return badge("run", "held", "solid");
 if (run.status === "running") return badge("run", "running", "live");
 if (run.status === "failed") return badge("fail", "failed", "solid");
 if (run.status === "passed" && (listRunResumed(run) || notEvidence(run.display_reason))) {
  return badge("muted", "passed", null, run.patched ? "Patched and resumed: passed, but not evidence" :
   listRunResumed(run) ? "Resumed: passed, but not evidence" : plainReason(run.display_reason));
 }
 return run.status === "passed" ? badge("pass", "passed", "solid") : badge("muted", run.status);
}
function runListMessage(run) {
 if (run.schedule_skipped) return [run.display_reason, run.selected_file].filter(Boolean).join(" · ");
 if (listRunResumed(run)) return (run.patched ? "patched and resumed" : "resumed") + ", passed · not evidence";
 return runMessage(run);
}
function runColumns(state) {
 return [
  ["Status", "104px", runListBadge],
  ["Repository", "128px", run => cellText(state.repoLabels.get(run.repo) || shortIssueRepo(run.repo), "b", run.repo)],
  ["Branch", "168px", run => cellText(refName(run.ref))],
  ["Started", "92px", run => time(run.started_at || run.created_at, {class: "sec num"}), "r"],
  ["Duration", "76px", run => clock(run), "r"],
  ["Message", "minmax(0,1fr)", run => cellText(runListMessage(run), listRunResumed(run) || notEvidence(run.display_reason) ? "muted" : "")]
 ];
}
function runRail(state, filter) {
 const entries = Object.entries(state.page.counts?.repositories || {});
 const labels = repositoryLabels(entries.map(([name]) => name));
 return [sectionHeading("Repositories", "runs"), ...entries.map(([repo, count]) =>
  railButton(state, "repo", repo, repo, repo + " · " + fmt(count) + " runs", filter, cellText(labels.get(repo)), facetCount(count))),
  h("div", {class: "foot"}, "Click to filter · again to clear")];
}
function runFacts(run) {
 const live = run.status === "running", failed = live && run.failed > 0 ? ", " + run.failed + " failed" : "";
 return h("div", {class: "run-facts" + (live ? " live-progress" : "")},
  h("span", {class: "run-commit"}, h("span", {class: "run-fact-label"}, "commit "), h("b", {title: run.commit_sha}, run.commit_sha?.slice(0, 12) || "unknown")),
  h("span", {class: "run-number", title: run.id}, "run ", run.id.slice(0, 8)),
  h("span", {class: "run-duration"}, clock(run)),
  h("span", {class: "run-started"}, "started ", run.started_at ? time(run.started_at) : "not started"),
  h("span", {class: "run-trigger"}, runOrigin(run)),
  run.selected_file ? h("span", {class: "run-workflow", title: run.selected_file}, "Workflow: " + run.selected_file) : null,
  h("span", {class: "run-progress"}, run.passed || 0, "/", run.steps_planned_exact ? run.step_count : ">=" + run.step_count, h("span", {class: "run-fact-label"}, " steps"), " passed", failed),
  run.issues?.length ? runIssueLinks(run.issues) : null);
}
function runIssueLinks(issues) {
 const more = h("button", {type: "button", class: "run-issues-more", hidden: ""});
 const list = h("div", {class: "run-issue-list", popover: "auto", ontoggle: event => {
  if (event.newState === "open") placePopover(list, more);
 }}, ...issues.map(issue => h("a", {href: "/issues/" + issue.id, title: issue.title}, "#" + issue.id + " " + issueListTitle(issue))));
 more.popoverTargetElement = list;
 return h("div", {class: "run-issues"}, ...issues.map(issue => h("a", {class: "run-issue-chip",
  href: "/issues/" + issue.id, title: issueListTitle(issue)}, "#" + issue.id)), more, list);
}
function fitRunIssues(group) {
 const chips = [...group.querySelectorAll(".run-issue-chip")], more = group.querySelector(".run-issues-more");
 const room = group.getBoundingClientRect().width, gap = parseFloat(getComputedStyle(group).columnGap);
 for (const chip of chips) chip.hidden = false;
 const widths = chips.map(chip => chip.getBoundingClientRect().width + gap);
 let used = widths.reduce((total, width) => total + width, 0), shown = chips.length;
 more.hidden = used - gap <= room;
 if (!more.hidden) {
  do {
   used -= widths[--shown];
   more.textContent = "+" + (chips.length - shown) + " more";
  } while (shown && used + more.getBoundingClientRect().width > room);
 }
 for (const chip of chips.slice(shown)) chip.hidden = true;
 const list = more.popoverTargetElement;
 if (list.matches(":popover-open")) {
  if (more.hidden) list.hidePopover();
  else placePopover(list, more);
 }
}
async function runHoldPage(id, signal) {
 const holds = await call("run_hold_list", {id}, signal).catch(() => ({holds: [], unknown: true}));
 const ends = [...(holds.hold_ends || [])];
 // The hold journal returns up to 32 endings per page, oldest first.
 let page = holds;
 while (page.hold_ends?.length === 32 && page.hold_end_cursor && !signal.aborted) {
  const cursor = page.hold_end_cursor;
  page = await call("run_hold_list", {id, hold_end_cursor: cursor}, signal).catch(() => null);
  if (!page || !(page.hold_end_cursor > cursor)) break;
  ends.push(...(page.hold_ends || []));
 }
 return {...holds, hold_ends: ends};
}
function holdClockEnd(hold, observed) {
 if (hold.ttl_paused || hold.availability_unknown) return;
 const remaining = hold.remaining_ms || hold.remaining_seconds * 1000;
 if (remaining > 0) return observed + remaining;
}
function runScreen(view, id) {
 const signal = view.controller.signal, path = "/api/runs/" + encodeURIComponent(id), query = new URLSearchParams(location.search);
 view.filter = {run_ids: [id]};
 view.offset = Math.max(0, Number(query.get("step_offset")) || 0);
 const header = h("section", {class: "run-head"}), steps = h("nav", {class: "steps", "aria-label": "Steps"});
 const pane = h("section", {class: "log", id: "log", "aria-label": "Step log"});
 const issueFit = new ResizeObserver(entries => {
  for (const {target} of entries) if (target.isConnected) fitRunIssues(target);
 });
 signal.addEventListener("abort", () => issueFit.disconnect(), {once: true});
 main.append(header, h("div", {class: "run-workspace"}, steps, pane));
 const readHolds = async () => {
  const holds = await runHoldPage(id, signal), observed = performance.now();
  if (signal.aborted) return holds;
  view.holds = holds.holds; view.holdsUnknown = holds.unknown; view.holdEnds = holds.hold_ends;
  setPageExpiry(view, "holds", Math.min(...holds.holds.map(hold => holdClockEnd(hold, observed)).filter(Number.isFinite)), readExpiredHolds);
  return holds;
 };
 const readExpiredHolds = async () => {
  await readHolds();
  if (!signal.aborted && view.logStep) updateSelectedStep(view, view.logStep);
 };
 view.read = async () => {
  const run = await get(path + "?" + params({view: "full", step_limit: 100, step_offset: view.offset}), signal);
  if (signal.aborted) return;
  if (!visibleRepo(run.repo)) { setPageExpiry(view, "holds"); issueFit.disconnect(); view.logs?.abort(); header.replaceChildren(empty(copy.filteredRuns)); steps.replaceChildren(); pane.replaceChildren(); return; }
  const holds = await readHolds();
  if (signal.aborted) return;
  const title = [shortIssueRepo(run.repo), refName(run.ref), runHeld(run) ? "held for a fix" : run.status].join(" ");
  document.title = [title, "oberth"].join(" · ");
  view.run = run;
  const openList = header.querySelector(".run-issue-list:popover-open");
  const scrollTop = openList?.scrollTop, focused = openList?.contains(document.activeElement) && document.activeElement.href;
  replace(header, runHeader(run, runActions(view, run)));
  issueFit.disconnect();
  const issues = header.querySelector(".run-issues");
  if (issues) {
   fitRunIssues(issues);
   const more = issues.querySelector(".run-issues-more");
   if (openList && !more.hidden) {
    const list = more.popoverTargetElement;
    list.showPopover({source: more});
    list.scrollTop = scrollTop;
    if (focused) [...list.children].find(link => link.href === focused)?.focus({preventScroll: true});
   }
   issueFit.observe(issues);
   document.fonts.ready.then(() => { if (issues.isConnected) fitRunIssues(issues); });
  }
  const visible = run.steps || [];
  let outside;
  if (!query.has("step_offset") && !visible.some(step => step.plan_path === view.selected) && (run.failed || holds.unknown && run.held || holds.holds.some(hold => hold.actionable || hold.availability_unknown)) && !visible.some(step => ["failed", "held"].includes(step.status))) {
   const failures = await get(path + "?" + params({view: "failed", step_limit: 1}), signal);
   if (signal.aborted) return;
   outside = failures.steps?.[0];
  }
  const selected = outside || visible.find(step => step.plan_path === view.selected) || visible.find(step => ["failed", "held"].includes(step.status)) || visible.find(step => step.plan_path === run.failure?.failed_step) || visible.findLast(step => step.started_at || step.attempts?.length || ["running", "passed"].includes(step.status)) || visible[0];
  replace(steps, [h("div", {class: "steps-head"}, "Steps"), ...stepRows(view, visible, path, pane)]);
  const stepURL = offset => "/runs/" + encodeURIComponent(id) + "?" + params({step_offset: offset});
  if (view.offset || run.next_step_offset !== undefined) steps.append(pager("Steps " + pagePosition({offset: view.offset, total: run.step_count}, visible.length, run.steps_planned_exact), view.offset ? stepURL(Math.max(0, view.offset - 100)) : null, run.next_step_offset !== undefined ? stepURL(run.next_step_offset) : null, "Step pages", ["Earlier", "Later"]));
  fitStepRail();
  document.fonts.ready.then(() => { if (!signal.aborted) fitStepClocks(); });
  view.runStatus = run.status;
  if (selected) {
   if (view.selected !== selected.plan_path || !pane.childNodes.length) chooseStep(view, selected, path, pane, false);
   else updateSelectedStep(view, selected);
  } else { view.logs?.abort(); pane.replaceChildren(empty(copy.emptySteps)); view.selected = undefined; }
 };
}

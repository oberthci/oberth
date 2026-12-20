"use strict";
const runViews = [["all", "All runs"], ["running", "Running", "moving"], ["held", "Held for a fix", "stuck"], ["failed", "Failed today", "fail"], ["passed", "Passed today"]];
const selectedRunRepos = query => [...new Set((query.get("repos") || "").split(",").filter(Boolean))];
async function resolveRunRepos(query, signal) {
 const names = await Promise.all(selectedRunRepos(query).map(async repo => {
  if (repo.split("/").length === 3) return repo;
  const page = await get("/api/repos?" + params({repo, names_only: true, archived: "include"}), signal);
  return page.repositories[0].repo;
 }));
 return [...new Set(names)];
}
const selectedRunCounts = (counts, selected) => !selected.length && !counts.repositories ? counts : (counts.repositories || []).filter(group => (!selected.length || selected.includes(group.repo))).reduce((sum, group) => { for (const [status, count] of Object.entries(group.counts)) sum[status] = (sum[status] || 0) + count; sum.held = countRuns(sum); return sum; }, {});
const countRuns = counts => ["queued", "running", "failed", "passed", "cancelled"].reduce((n, key) => n + (counts[key] || 0), 0);
const runViewCount = (counts, key) => key === "running" ? (counts.queued || 0) + (counts.running || 0) : key === "held" ? counts.held || 0 : key === "all" ? countRuns(counts) : counts[key] || 0;
function runViewURL(query, patch = {}) { return "/runs?" + params({...Object.fromEntries(query), before: null, after: null, ...patch}); }
async function runsScreen(view) {
 let painted = false, repoOffset = 0, repoSelection;
 const signal = view.controller.signal;
 const tabs = h("div"), rows = h("div", {class: "runs"}), pages = h("div", {class: "run-pages"}), scope = h("div", {class: "run-scope"});
 const side = h("aside", {class: "milestones run-side", "aria-label": "Repositories"});
 const seenRepos = new Set();
 const chooseRepos = repos => {
  history.replaceState(null, "", upstreamURL(runViewURL(new URLSearchParams(location.search), {repos: repos.join(",") || null})));
  route(true);
 };
 const bar = listFilterBar(view, tabs, "runs");
 main.append(scope, filterWorkspace(bar, [rows, pages], side, "runs-workspace"));
 // Discover repository names alongside the first reads, so route() starts the live wait without one more serial read.
 const discover = () => {
  const pending = view.discovery ||= get("/api/repos?names_only=true&archived=include", signal);
  // Discovery can reject before the count reads settle, including on sign-out.
  // Keep the rejection for this reader and let a later refresh discover again.
  pending.catch(() => { view.discovery = null; });
  return pending;
 };
 discover();
 view.requery = () => {
  const query = new URLSearchParams(location.search), selected = selectedRunRepos(query);
  for (const tab of tabs.querySelectorAll("a.ltab, .tab-more option")) {
   const value = tab.tagName === "OPTION" ? tab.value : tab.href;
   if (!value) continue;
   const key = new URL(value, location.href).searchParams.get("view"), url = runViewURL(query, {view: key, status: null});
   if (tab.tagName === "OPTION") tab.value = url; else tab.href = url;
  }
  for (const chip of scope.querySelectorAll(".repo-chip")) chip.hidden = !selected.some(name => chip.title === name || chip.title.endsWith("/" + name));
  for (const row of side.querySelectorAll("[data-repo]")) {
   row.classList.toggle("repo-dimmed", selected.length > 0 && !selected.includes(row.dataset.repo));
   const chosen = selected.includes(row.dataset.repo);
   row.setAttribute("aria-pressed", String(chosen));
   if (chosen) row.setAttribute("aria-current", "true"); else row.removeAttribute("aria-current");
  }
 };
 view.read = async () => {
  const readSignal = view.readController?.signal || signal;
  const revision = view.revision, query = new URLSearchParams(location.search);
  const stale = () => signal.aborted || view.revision !== revision;
  const selector = query.get("repos") || "";
  if (view.repoSelector !== selector) {
   view.repoSelector = selector;
   const selection = view.selection = resolveRunRepos(query, signal);
   selection.catch(() => { if (view.selection === selection) view.repoSelector = undefined; });
  }
  const discovery = Promise.all([discover(), view.selection]), base = {ref: query.get("ref"), query: query.get("query"), by_repo: true};
  discovery.catch(() => {});
  const all = await get("/api/runs/counts?" + upstreamParams(base), readSignal);
  const since = new Date(Date.parse(all.server_time) - 86400000).toISOString();
  const today = {repositories: all.views.passed}, failures = {repositories: all.views.failed}, held = {repositories: all.views.held};
  const [catalog, selected] = await discovery;
  if (stale()) return;
  let repos = catalog;
  for (const repo of repos.repositories) seenRepos.add(repo.repo);
  const missing = (all.repositories || []).filter(group => !seenRepos.has(group.repo));
  if (missing.length) {
   // Consume each new identity before reading: refusals or an incomplete
   // catalog must not cause another discovery read on every live refresh.
   for (const group of missing) seenRepos.add(group.repo);
   repos = await get("/api/repos?names_only=true&archived=include", readSignal);
   if (stale()) return;
   view.discovery = Promise.resolve(repos);
  }
  if (stale()) return;
  const scopedAll = selectedRunCounts(all, selected), scopedToday = selectedRunCounts(today, selected), scopedFailures = selectedRunCounts(failures, selected), scopedHeld = selectedRunCounts(held, selected);
  const executing = Math.max(0, runViewCount(scopedAll, "running") - runViewCount(scopedHeld, "running"));
  const key = query.get("view") || "all";
  const current = runViews.some(([name]) => name === key) ? key : "all";
  const counts = {...scopedAll, queued: 0, running: executing, failed: scopedFailures.failed, passed: scopedToday.passed, held: scopedHeld.held};
  const readRepository = async repo => {
   if (view.textRead && view.repository?.repo === repo) return view.repository;
   return view.repository = (await get("/api/repos?" + params({repo, archived: "include"}), readSignal)).repositories[0];
  };
  let listError, repositoryError;
  const [page, repository] = await Promise.all([upstreamRuns({limit: 50, repos: selected, ref: base.ref, query: base.query, before: query.get("before"), after: query.get("after"),
   view: ["running", "held"].includes(current) ? current : null,
   status: ["failed", "passed"].includes(current) ? current : null, latest: current === "failed" ? true : null,
   since: ["failed", "passed"].includes(current) ? since : null}, readSignal).catch(error => { if (painted) throw error; listError = error; return null; }),
   selected.length === 1 ? readRepository(selected[0]).catch(error => { repositoryError = error; return null; }) : null]);
  if (stale()) return;
  // After the first paint, a failed read keeps tabs, rows and side together.
  replace(tabs, [viewTabs(runViews.map(([name, title, tone]) => [name, title, runViewCount(name === "all" ? scopedAll : counts, name), tone]), current, name => runViewURL(query, {view: name, status: null}), "Run views", false)]);
  const toggleRepo = repo => {
   const liveQuery = new URLSearchParams(location.search), picked = selectedRunRepos(liveQuery).map(name => selected.find(repo => repo === name || repo.endsWith("/" + name)) || name);
   const next = picked.includes(repo) ? picked.filter(name => name !== repo) : [...picked, repo];
   chooseRepos(next);
  };
  replace(scope, [...selected.map(repo => h("button", {type: "button", class: "repo-chip", title: repo, onclick: () => toggleRepo(repo), "aria-label": "Remove " + repo}, repo.split("/").at(-1) + " ×")),
   ...["ref"].filter(name => query.get(name)).map(name => h("span", {}, query.get(name) + " · ", h("a", {href: runViewURL(query, {[name]: null})}, "Show all")))]);
  view.listItems = page?.runs || [];
  const labels = shortNames(repos.repositories.map(repo => repo.repo));
  replace(rows, !page ? [] : page.runs.length ? [h("div", {class: "row head", "aria-hidden": "true"}, ["Status", "Repository", "Branch", "Started", "Message"].map((word, index) => h("span", {class: index === 3 ? "when" : index === 4 ? "message" : null}, word))),
   ...page.runs.map(run => h("a", {class: "row", href: "/runs/" + encodeURIComponent(run.id), "data-key": run.id, title: run.assist_detail || null, "aria-label": [run.status, run.repo, refName(run.ref), duration(run.started_at, run.finished_at), runMessage(run)].filter(Boolean).join(" · ")}, state(run.status, run.display_reason),
    h("b", {class: "repo", title: run.repo}, labels.get(run.repo) || run.repo), h("span", {class: "ref", title: run.ref}, refName(run.ref)), runWhen(run), runMessageCell(run)))] : [empty([copy.filteredRuns[0]])]);
  replace(pages, page ? [pager(pagePosition(page, page.runs.length), page.next_after ? runViewURL(query, {view: current, after: page.next_after}) : null, page.next_cursor ? runViewURL(query, {view: current, before: page.next_cursor}) : null)] : []);
  const groups = current === "held" ? held.repositories : current === "failed" ? failures.repositories : current === "passed" ? today.repositories : all.repositories;
  const heldByRepo = new Map((held.repositories || []).map(group => [group.repo, group.counts]));
  const hits = new Map((groups || []).map(group => [group.repo, current === "held" ? countRuns(group.counts) : Math.max(0, runViewCount(group.counts, current) - (current === "running" ? runViewCount(heldByRepo.get(group.repo) || {}, "running") : 0))]));
  const members = repos.repositories.filter(repo => visibleRepo(repo.repo));
  const repoRow = repo => h("div", {class: "row ms-row" + (selected.length && !selected.includes(repo.repo) ? " repo-dimmed" : "") + " repo-toggle", title: repo.repo, role: "button", tabindex: "0", "data-repo": repo.repo, "data-key": repo.repo, "aria-pressed": String(selected.includes(repo.repo)), "aria-current": selected.includes(repo.repo) ? "true" : null,
   onclick: event => { if (!event.target.closest("a")) { event.currentTarget.focus({preventScroll: true}); toggleRepo(repo.repo); } }, onkeydown: event => { if (event.target === event.currentTarget && ["Enter", " "].includes(event.key)) { event.preventDefault(); toggleRepo(repo.repo); } }},
   h("span", {class: "ms-name"}, labels.get(repo.repo)),
   h("span", {class: "ms-count"}, number(hits.get(repo.repo) || 0)));
  const selection = selected.join(","), selectedIndex = members.findIndex(repo => selected.includes(repo.repo));
  if (repoSelection !== selection && selectedIndex >= 0 && !members.slice(repoOffset, repoOffset + 10).some(repo => selected.includes(repo.repo))) repoOffset = Math.floor(selectedIndex / 10) * 10;
  repoSelection = selection;
  const paintRepos = () => {
   repoOffset = Math.min(repoOffset, Math.max(0, Math.floor((members.length - 1) / 10) * 10));
   const visible = members.slice(repoOffset, repoOffset + 10);
   const pages = members.length > 10 ? pager(pagePosition({offset: repoOffset, total: members.length}, visible.length), repoOffset ? "#" + (repoOffset - 10) : null, repoOffset + 10 < members.length ? "#" + (repoOffset + 10) : null, "Repository pages") : null;
   pages?.addEventListener("click", event => {
    const link = event.target.closest("a");
    if (!link) return;
    event.preventDefault(); repoOffset = Number(link.hash.slice(1)); paintRepos();
   });
   replace(side, [h("div", {class: "row ms-title"}, h("span", {}, "Repositories"), selected.length ? h("button", {type: "button", class: "repo-reset", onclick: () => chooseRepos([])}, "Reset") : null), h("div", {class: "row head"}, h("span", {}, "Repository"), h("span", {class: "ms-count"}, "Runs")), ...visible.map(repoRow), ...(pages ? [pages] : [])]);
  };
  paintRepos();
  const reason = repository && repoAttention(repository);
  view.repoNotice?.remove();
  if (reason || repositoryError) {
   view.repoNotice ||= h("div", {"data-key": "repository-attention"});
   showError(repositoryError || {reason, remedy: reason === repository.ssh_identity?.display_reason ? repository.ssh_identity.remedy : ""}, view.repoNotice);
   notice.append(view.repoNotice);
  }
  view.textRead = false;
  painted = true;
  if (listError) throw listError;
 };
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
 view.read = async () => {
  const run = await get(path + "?" + params({view: "dashboard", step_limit: 100, step_offset: view.offset}), signal);
  if (signal.aborted) return;
  if (!visibleRepo(run.repo)) { issueFit.disconnect(); view.logs?.abort(); header.replaceChildren(empty(copy.filteredRuns)); steps.replaceChildren(); pane.replaceChildren(); return; }
  view.repositories ||= get("/api/repos?" + params({repo: run.repo}), signal).catch(error => {view.repositories = null; throw error;});
  const [repositories, holds] = await Promise.all([view.repositories, call("run_hold_list", {id}, signal).catch(() => ({holds: [], unknown: true}))]);
  if (signal.aborted) return;
  view.run = run; view.holds = holds.holds; view.holdsUnknown = holds.unknown;
  const openList = header.querySelector(".run-issue-list:popover-open");
  const scrollTop = openList?.scrollTop, focused = openList?.contains(document.activeElement) && document.activeElement.href;
  replace(header, runHeader(run, runActions(view, run, repositories.repositories)));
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

"use strict";
const runViews = [["all", "All runs"], ["running", "Running", "moving"], ["held", "Held for a fix", "stuck"], ["failed", "Failed today", "fail"], ["passed", "Passed today"]];
const selectedRunRepos = query => [...new Set((query.get("repo") || query.get("repos") || "").split(",").filter(Boolean))];
async function resolveRunRepos(query, signal) {
 const names = await Promise.all(selectedRunRepos(query).map(async repo => {
  if (repo.split("/").length === 3) return repo;
  const page = await get("/api/repos?" + params({repo, names_only: true, archived: "include"}), signal);
  return page.repositories[0].repo;
 }));
 return [...new Set(names)];
}
const selectedRunCounts = (counts, selected) => !selected.length ? counts : (counts.repositories || []).filter(group => selected.includes(group.repo)).reduce((sum, group) => { for (const [status, count] of Object.entries(group.counts)) sum[status] = (sum[status] || 0) + count; sum.held = countRuns(sum); return sum; }, {});
const countRuns = counts => ["queued", "running", "failed", "passed", "cancelled"].reduce((n, key) => n + (counts[key] || 0), 0);
const runViewCount = (counts, key) => key === "running" ? (counts.queued || 0) + (counts.running || 0) : key === "held" ? counts.held || 0 : key === "all" ? countRuns(counts) : counts[key] || 0;
function runViewURL(query, patch = {}) { return "/runs?" + params({...Object.fromEntries(query), before: null, after: null, ...patch}); }
async function runsScreen(view) {
 let painted = false;
 const query = new URLSearchParams(location.search), signal = view.controller.signal;
 const tabs = h("div"), rows = h("div", {class: "runs"}), scope = h("div", {class: "run-scope"});
 const side = h("aside", {class: "milestones run-side", "aria-label": "Repositories"});
 const seenRepos = new Set();
 main.append(scope, filterWorkspace(tabs, rows, side, "runs-workspace"));
 // Discover repository names alongside the first reads, so route() starts the live wait without one more serial read.
 const discover = () => {
  const pending = view.discovery ||= Promise.all([get("/api/repos?names_only=true&archived=include", signal), resolveRunRepos(query, signal)]);
  // Discovery can reject before the count reads settle, including on sign-out.
  // Keep the rejection for this reader and let a later refresh discover again.
  pending.catch(() => { view.discovery = null; });
  return pending;
 };
 discover();
 view.read = async () => {
  const discovery = discover(), base = {ref: query.get("ref"), by_repo: true};
  const all = await get("/api/runs/counts?" + upstreamParams(base), signal);
  const since = new Date(Date.parse(all.server_time) - 86400000).toISOString();
  const [today, failures, held, [catalog, selected]] = await Promise.all([
   get("/api/runs/counts?" + upstreamParams({...base, since}), signal),
   get("/api/runs/counts?" + upstreamParams({...base, since, latest: true}), signal),
   get("/api/runs/counts?" + upstreamParams({...base, held: true}), signal),
   discovery]);
  if (signal.aborted) return;
  let repos = catalog;
  for (const repo of repos.repositories) seenRepos.add(repo.repo);
  const missing = (all.repositories || []).filter(group => !seenRepos.has(group.repo));
  if (missing.length) {
   // Consume each new identity before reading: refusals or an incomplete
   // catalog must not cause another discovery read on every live refresh.
   for (const group of missing) seenRepos.add(group.repo);
   repos = await get("/api/repos?names_only=true&archived=include", signal);
   view.discovery = Promise.resolve([repos, selected]);
  }
  if (signal.aborted) return;
  const scopedAll = selectedRunCounts(all, selected), scopedToday = selectedRunCounts(today, selected), scopedFailures = selectedRunCounts(failures, selected), scopedHeld = selectedRunCounts(held, selected);
  const executing = Math.max(0, runViewCount(scopedAll, "running") - runViewCount(scopedHeld, "running"));
  const key = query.get("view") || (executing ? "running" : scopedHeld.held ? "held" : "all");
  const current = runViews.some(([name]) => name === key) ? key : "all";
  if (!query.has("view")) { query.set("view", current); history.replaceState(null, "", "/runs?" + query); }
  const counts = {...scopedAll, queued: 0, running: executing, failed: scopedFailures.failed, passed: scopedToday.passed, held: scopedHeld.held};
  let listError;
  const page = await upstreamRuns({limit: 50, repos: selected, ref: base.ref, before: query.get("before"), after: query.get("after"),
   view: ["running", "held"].includes(current) ? current : null,
   status: ["failed", "passed"].includes(current) ? current : null, latest: current === "failed" ? true : null,
   since: ["failed", "passed"].includes(current) ? since : null}, signal).catch(error => { if (painted) throw error; listError = error; return null; });
  if (signal.aborted) return;
  // After the first paint, a failed read keeps tabs, rows and side together.
  replace(tabs, [viewTabs(runViews.map(([name, title, tone]) => [name, title, runViewCount(name === "all" ? scopedAll : counts, name), tone]), current, name => runViewURL(query, {view: name, status: null}), "Run views")]);
  const toggleRepo = repo => { const next = selected.includes(repo) ? selected.filter(name => name !== repo) : [...selected, repo]; navigate(runViewURL(query, {repo: null, repos: next.join(",")})); };
  replace(scope, [...selected.map(repo => h("button", {type: "button", class: "repo-chip", onclick: () => toggleRepo(repo), "aria-label": "Remove " + repo}, repo.split("/").at(-1) + " ×")),
   ...["ref"].filter(name => query.get(name)).map(name => h("span", {}, query.get(name) + " · ", h("a", {href: runViewURL(query, {[name]: null})}, "Show all")))]);
  view.jumpData = {runs: page?.runs || []};
  const labels = shortNames(repos.repositories.map(repo => repo.repo));
  replace(rows, !page ? [] : page.runs.length ? [h("div", {class: "row head", "aria-hidden": "true"}, ["STATUS", "REPOSITORY", "BRANCH", "STARTED", "MESSAGE"].map(word => h("span", {}, word))),
   ...page.runs.map(run => h("a", {class: "row", href: "/runs/" + encodeURIComponent(run.id), "data-key": run.id, "aria-label": [run.status, run.repo, refName(run.ref), runMessage(run)].filter(Boolean).join(" · ")}, state(run.status, run.display_reason),
    h("b", {class: "repo", title: run.repo}, labels.get(run.repo) || run.repo), h("span", {class: "ref", title: run.ref}, refName(run.ref)), runWhen(run), runMessageCell(run)))] : [empty(copy.filteredRuns)]);
  if (page) rows.append(pager(pagePosition(page, page.runs.length), page.next_after ? runViewURL(query, {view: current, after: page.next_after}) : null, page.next_cursor ? runViewURL(query, {view: current, before: page.next_cursor}) : null));
  const groups = current === "held" ? held.repositories : current === "failed" ? failures.repositories : current === "passed" ? today.repositories : all.repositories;
  const heldByRepo = new Map((held.repositories || []).map(group => [group.repo, group.counts]));
  const hits = new Map((groups || []).map(group => [group.repo, current === "held" ? countRuns(group.counts) : Math.max(0, runViewCount(group.counts, current) - (current === "running" ? runViewCount(heldByRepo.get(group.repo) || {}, "running") : 0))]));
  const members = repos.repositories.filter(repo => visibleRepo(repo.repo));
  const repoRow = repo => h("div", {class: "row ms-row" + (selected.length && !selected.includes(repo.repo) ? " repo-dimmed" : "") + " repo-toggle", title: repo.repo, role: "button", tabindex: "0", "data-repo": repo.repo, "aria-pressed": String(!selected.length || selected.includes(repo.repo)),
   onclick: event => { if (!event.target.closest("a")) toggleRepo(repo.repo); }, onkeydown: event => { if (event.target === event.currentTarget && ["Enter", " "].includes(event.key)) { event.preventDefault(); toggleRepo(repo.repo); } }},
   h("span", {class: "ms-name"}, labels.get(repo.repo)),
   h("span", {class: "ms-count"}, number(hits.get(repo.repo) || 0)));
  replace(side, [h("div", {class: "row ms-title"}, h("span", {}, "Repositories"), selected.length ? h("button", {type: "button", class: "repo-reset", onclick: () => navigate(runViewURL(query, {repo: null, repos: null}))}, "Reset") : null), h("div", {class: "row head"}, ["Repository", "Runs"].map(word => h("span", {}, word))), ...members.map(repoRow)]);
  painted = true;
  if (listError) throw listError;
 };
}
function runFacts(run, actions) {
 const runner = [...new Set((run.native_timing?.attempts || []).map(attempt => attempt.assigned_node).filter(Boolean))].join(", ") || "unknown";
 const facts = [["Trigger", runOrigin(run) || "unknown"], ["Commit", run.commit_sha ? run.commit_sha.slice(0, 12) : "unknown", run.commit_sha],
  ["Started · Duration", [run.started_at ? time(run.started_at) : "not started", " · ", run.started_at ? clock(run) : "-"]], ["Runner", runner], ...(run.issues || []).map(issue => ["Issue", h("a", {href: "/issues/" + issue.id, title: issue.title}, "#" + issue.id + " " + issue.title)])];
 return [h("div", {class: "row ms-title"}, "This run"), ...facts.map(([name, value, title]) => h("div", {class: "row run-fact"}, h("span", {class: "muted"}, name), h("span", {title: title || (typeof value === "string" ? value : null)}, value))), actions];
}
function runScreen(view, id) {
 const signal = view.controller.signal, path = "/api/runs/" + encodeURIComponent(id), query = new URLSearchParams(location.search);
 view.filter = {run_ids: [id]};
 view.offset = Math.max(0, Number(query.get("step_offset")) || 0);
 const header = h("section", {class: "run-head"}), tabs = h("div"), steps = h("div", {class: "steps"});
 const pane = h("section", {class: "log", id: "log", "aria-label": "Step log"}), side = h("aside", {class: "milestones run-side", "aria-label": "This run"});
 main.append(header, h("div", {class: "workspace run-workspace"}, h("section", {class: "list-panel"}, tabs, steps), side));
 view.read = async () => {
  // A tab in the URL is the reader's choice and stays. Without one the first
  // read asks the server's "steps" view (Failed, Running or All, as the run is
  // then) and the page keeps that tab while the run is active; when the run
  // ends it chooses again, so a watched run never ends on an empty tab.
  const requested = query.get("view");
  const readPage = key => get(path + "?" + params({view: ["failed", "running"].includes(key) ? key : key ? "dashboard" : "steps", step_limit: 100, step_offset: view.offset, assist_after: query.get("assist_after")}), signal);
  let run = await readPage(requested || view.autoView);
  if (signal.aborted) return;
  if (!visibleRepo(run.repo)) { view.logs?.abort(); header.replaceChildren(empty(copy.filteredRuns)); steps.replaceChildren(); side.replaceChildren(); return; }
  const ended = !["queued", "running"].includes(run.status);
  if (!requested && (!view.autoView || ended && !view.autoEnded)) {
   const auto = run.failed ? "failed" : run.running ? "running" : "all";
   if (view.autoView && auto !== view.autoView) {
    view.offset = 0;
    run = await readPage(auto);
    if (signal.aborted) return;
   }
   view.autoView = auto; view.autoEnded = ended;
  }
  const current = requested || view.autoView;
  view.repositories ||= get("/api/repos?" + params({repo: run.repo}), signal).catch(error => {view.repositories = null; throw error;});
  const [repositories, holds] = await Promise.all([view.repositories, call("run_hold_list", {id}, signal).catch(() => ({holds: [], unknown: true}))]);
  if (signal.aborted) return;
  const actions = runActions(view, run, repositories.repositories, holds.holds), open = header.querySelector("details")?.open;
  replace(header, runHeader(run, open));
  if (holds.unknown) actions.append(h("p", {class: "muted"}, "hold availability unknown"));
  replace(side, runFacts(run, actions));
  const definitions = [["failed", "Failed", run.failed, "fail"], ["running", "Running", run.running, "moving"], ["all", "All steps", run.steps_planned_exact ? run.step_count : null]];
  replace(tabs, [viewTabs(definitions, current, key => "/runs/" + encodeURIComponent(id) + "?" + params({view: key}), "Step views")]);
  const shown = (run.steps || []).filter(step => current === "all" || step.status === current || current === "running" && step.status === "held"), visible = shown;
  const selected = visible.find(step => step.plan_path === view.selected) || visible.find(step => step.status === "failed") || visible[0];
  const nodes = visible.length ? stepRows(view, visible, path, pane) : [empty(current === "failed" ? copy.noFailedSteps : current === "running" ? copy.noRunningSteps : copy.emptySteps)];
  if (selected?.plan_path === view.selected && pane.isConnected) paintStepRows(steps, nodes, pane, selected.plan_path);
  else replace(steps, nodes);
  const total = current === "failed" ? run.failed : current === "running" ? run.running : run.step_count;
  const stepURL = offset => "/runs/" + encodeURIComponent(id) + "?" + params({...Object.fromEntries(query), view: current, step_offset: offset});
  const position = "Steps " + pagePosition({offset: view.offset, total}, visible.length, current !== "all" || run.steps_planned_exact);
  steps.append(pager(position, view.offset ? stepURL(Math.max(0, view.offset - 100)) : null, run.next_step_offset !== undefined ? stepURL(run.next_step_offset) : null, "Step pages", ["Earlier", "Later"]));
  view.runStatus = run.status;
  view.jumpData = {runs: [run]};
  if (selected) {
   const row = steps.querySelector('[data-key="' + CSS.escape(selected.plan_path) + '"]');
   if (row.nextSibling !== pane) row.after(pane);
   if (view.selected !== selected.plan_path || !pane.childNodes.length) chooseStep(view, selected, path, pane, false);
   else updateSelectedStep(view, selected);
  } else { view.logs?.abort(); pane.remove(); view.selected = undefined; }
 };
}

// Refresh sibling rows without detaching the log: browser text selections and
// the live stream belong to the same connected nodes across refreshes.
function paintStepRows(region, nodes, pane, selected) {
 const anchor = [...region.children].find(node => node === pane || node.contains(pane));
 if (!anchor) { replace(region, nodes); return; }
 if (anchor !== pane) {
  const index = nodes.findIndex(node => node.querySelector('[data-key="' + CSS.escape(selected) + '"]'));
  if (index < 0) { replace(region, nodes); return; }
  paintStepRows(anchor, [...nodes[index].children], pane, selected);
  nodes[index] = anchor;
 } else {
  const index = nodes.findIndex(node => node.dataset.key === selected);
  nodes.splice(index + 1, 0, pane);
 }
 const index = nodes.indexOf(anchor);
 for (const node of [...region.childNodes]) if (node !== anchor) node.remove();
 nodes.forEach((node, at) => { if (node !== anchor) { if (at < index) region.insertBefore(node, anchor); else region.append(node); } });
}

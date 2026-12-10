"use strict";
// A canonical name is upstream/organization/name. Lists show the name under an
// upstream/organization header, and more of the prefix only where two names
// would otherwise read the same.
function shortNames(repos) {
 const cut = (repo, depth) => repo.split("/").slice(depth).join("/");
 return new Map(repos.map(repo => {
  let depth = 2;
  while (depth > 0 && repos.some(other => other !== repo && cut(other, depth) === cut(repo, depth))) depth--;
  return [repo, cut(repo, depth)];
 }));
}
// The assist count is its own part so narrow screens can drop it (runs.css); the cell title, the row name
// and the Run page keep it. Hiding it leaves the separators right: "prefix · reason" or "reason".
function runMessageCell(run) {
 const prefix = runMessagePrefix(run), assist = runMessageAssist(run), reason = runMessageCause(run);
 return h("span", {class: "message", title: runMessage(run) || null},
  prefix ? h("span", {class: "message-prefix", title: prefix}, prefix) : null,
  assist ? h("span", {class: "message-assist"}, prefix ? " · " + assist : assist + (reason ? " · " : "")) : null,
  h("span", {class: "message-reason"}, (prefix && reason ? " · " : "") + reason));
}
function repoMissingRun(repo) { return repo.recent_runs?.length ? "no current runs" : "no runs"; }
function repoAttention(repo, now) {
 if (repo.ssh_identity?.display_reason) return repo.ssh_identity.display_reason;
 if (repo.branch_count === 0) return "no branches synced";
 if (repo.latest_run?.status === "failed") return "last run failed";
 if (!repo.latest_run) return repoMissingRun(repo);
 if (now - Date.parse(repo.latest_run.created_at) >= 7 * 86400000) return "no runs 7d";
 return "";
}
function reposScreen(view) {
 const query = new URLSearchParams(location.search), panel = h("div"), tabs = h("div"), sidebar = h("div");
 const url = patch => "/repos?" + params({...Object.fromEntries(query), ...patch});
 main.append(filterWorkspace(tabs, panel, sidebar, "pages-workspace repository-workspace"));
 view.read = async () => {
  const page = await get("/api/repos?" + params({archived: query.get("archived"), recent_runs: true}), view.controller.signal);
  if (view.controller.signal.aborted) return;
  const repos = page.repositories.filter(item => visibleRepo(item.repo)), now = Date.now();
  const reasons = new Map(repos.map(repo => [repo.repo, repoAttention(repo, now)]));
  const current = ["attention", "healthy", "all"].includes(query.get("view")) ? query.get("view") : "all";
  const upstream = [...new Set((query.get("upstream") || "").split(",").filter(Boolean))];
  const scoped = repos.filter(repo => !upstream.length || upstream.includes(upstreamOf(repo.repo)));
  const count = scoped.filter(repo => reasons.get(repo.repo)).length;
  const selected = scoped.filter(repo => current === "all" || Boolean(reasons.get(repo.repo)) === (current === "attention"));
  const archived = h("label", {class: "archive-choice"}, h("input", {type: "checkbox", checked: query.get("archived") === "include" ? "" : null, onchange: event => navigate(url({archived: event.target.checked ? "include" : null}))}), "Show archived");
  const strip = viewTabs([["all", "All", scoped.length], ["attention", "Needs attention", count, "stuck"], ["healthy", "Healthy", scoped.length - count, "close"]], current, key => url({view: key}), "Repository views", true, [archived]);
  const labels = shortNames(repos.map(repo => repo.repo));
  const rows = selected.map(repo => repoRow(repo, reasons.get(repo.repo), labels.get(repo.repo)));
  tabs.replaceChildren(strip);
  panel.replaceChildren(h("div", {class: "repos needs-attention"},
   h("div", {class: "row head"}, ["Repository", "Default branch", "Latest run", "When", "Last 20", "Why"].map((text, index) => h("span", {title: text, class: index === 3 ? "repo-when" : null}, text))),
   rows.length ? rows : empty(copy.emptyRepos)));
  const upstreams = [...new Set([...(page.upstreams || []).map(up => up.name), ...repos.map(repo => upstreamOf(repo.repo))])].filter(up => visibleRepo(up + "/"));
  const toggle = up => navigate(url({upstream: (upstream.includes(up) ? upstream.filter(name => name !== up) : [...upstream, up]).join(",") || null}));
  sidebar.replaceChildren(pageSide("Upstreams", [h("div", {class: "row head"}, h("span", {}, "Upstream"), h("span", {class: "ms-count"}, "Repos")), ...upstreams.sort().map(up => h("div", {
   class: "row ms-row repo-toggle" + (upstream.length && !upstream.includes(up) ? " repo-dimmed" : ""), role: "button", tabindex: "0", "data-upstream": up,
   "aria-pressed": String(!upstream.length || upstream.includes(up)),
   onclick: () => toggle(up), onkeydown: event => { if (["Enter", " "].includes(event.key)) { event.preventDefault(); toggle(up); } }},
   h("span", {class: "ms-name", title: up}, up), h("span", {class: "ms-count"}, number(repos.filter(repo => upstreamOf(repo.repo) === up).length))))], "",
   upstream.length ? h("button", {type: "button", class: "repo-reset", onclick: () => navigate(url({upstream: null}))}, "Reset") : null));
 };
}
// A repository row links to its run list. Its name is its text cells: the bars
// inside it are links of their own, and a link's name would otherwise take in
// every bar's title.
function repoRow(repo, why = null, label = repo.repo) {
 const cellID = index => "repo-" + encodeURIComponent(repo.repo) + "-" + index;
 const latestState = repo.latest_run ? state(repo.latest_run.status, repo.latest_run.display_reason) : null;
 if (latestState) { latestState.setAttribute("id", cellID("status")); latestState.setAttribute("aria-label", repo.latest_run.status); }
 const identity = repo.ssh_identity;
 const key = identity && (identity.display_reason ? identity.display_reason + " " + (identity.remedy || "") : identity.source + " · " + identity.fingerprint);
 const name = h("span", {class: "repo-name", title: repo.repo}, label);
 const cells = [h("span", {id: cellID(0), class: "repo-cell mono"}, name, key && why !== identity?.display_reason ? h("span", {class: "key-source muted" + (identity.display_reason ? " key-reason" : ""), title: key, "aria-label": key},
  identity.display_reason || h("span", {title: identity.source}, identity.source === "upstream" ? "U" : "R")) : null),
  h("span", {id: cellID(1), class: "branch mono", title: repo.default_branch}, repo.default_branch && refName(repo.default_branch)),
  h("span", {id: cellID(2), class: "latest", title: repo.latest_run && notEvidence(repo.latest_run.display_reason) ? repo.latest_run.display_reason : null}, repo.latest_run ? [latestState,
   h("span", {id: cellID("ref"), class: "latest-ref", title: repo.latest_run.ref}, " · " + refName(repo.latest_run.ref))] : repoMissingRun(repo)),
  repo.latest_run ? time(repo.latest_run.created_at, {id: cellID(3), class: "repo-when"}) : h("time", {id: cellID(3), class: "repo-when", title: repoMissingRun(repo)}, "—"),
  h("span", {id: cellID(4), class: repo.branch_count === 0 ? "running" : null, title: repo.branch_count === 0 ? "fault: no branches synced" : null}, repo.branch_count === null ? "unknown" : String(repo.branch_count))];
 return h("a", {class: "row", href: "/runs?" + params({repo: repo.repo}), "data-key": repo.repo, "aria-labelledby": [0, 1, ...(repo.latest_run ? ["status", "ref"] : [2]), 3, 4].map(cellID).join(" ")},
  cells.slice(0, 4), recentRuns(repo.recent_runs || []), why === null ? cells[4] : h("span", {id: cellID(4), "aria-label": why === identity?.display_reason ? key : null, class: "repo-why running" + (why === identity?.display_reason ? " key-reason" : ""), title: why === identity?.display_reason ? key : why}, why));
}
// A repository's last runs as bars, oldest left: green passed, red failed, yellow
// queued or running, grey cancelled or a pass that is not evidence (its reason ends
// the title). Each bar opens its run and names it in its
// title. The bars sit inside the row's link, which stays the one stop for the
// keyboard and for assistive technology: the strip is hidden from the tree, the
// row's name leaves it out, and the bars take no tab stops.
const barColours = {passed: "passed", failed: "failed", queued: "running", running: "running"};
function recentRuns(runs) {
 return h("span", {class: "recent", "aria-hidden": "true"}, runs.map(run => {
  const words = run.status + " · " + refName(run.ref) + " · " + fullTime(run.created_at) + (run.display_reason ? " · " + run.display_reason : "");
  const colour = run.status === "passed" && notEvidence(run.display_reason) ? "other" : barColours[run.status] || "other";
  return h("a", {class: "bar " + colour, href: "/runs/" + encodeURIComponent(run.id), title: words, tabindex: "-1"});
 }));
}

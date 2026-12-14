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
 if (run.held) return h("span", {class: "message held-message", title: runMessage(run)},
  h("span", {class: "held-label"}, "held for a fix"),
  h("span", {class: "message-reason"}, reason === "held for a fix" ? "" : reason.slice("held for a fix".length)),
  prefix ? h("span", {class: "message-prefix", title: prefix}, " · " + prefix) : null, assist ? h("span", {class: "message-assist"}, " · " + assist) : null);
 return h("span", {class: "message", title: runMessage(run) || null},
  prefix ? h("span", {class: "message-prefix", title: prefix}, prefix) : null,
  assist ? h("span", {class: "message-assist"}, prefix ? " · " + assist : assist + (reason ? " · " : "")) : null,
  h("span", {class: "message-reason"}, (prefix && reason ? " · " : "") + reason));
}
// Keep row type uniform. Only a held message that exceeds its measured cell gives way.
function fitRunMessages(root) {
 for (const cell of root.querySelectorAll(".runs-workspace .held-message")) {
  cell.style.removeProperty("font-size");
  cell.classList.remove("held-prefix-only");
  const size = parseFloat(getComputedStyle(cell).fontSize), list = cell.closest(".runs"), box = list.getBoundingClientRect();
  const room = Math.min(cell.clientWidth, box.left + list.clientWidth - cell.getBoundingClientRect().left);
  const needed = () => [...cell.children].filter(node => node.checkVisibility()).reduce((width, node) => {
   const range = document.createRange(); range.selectNodeContents(node);
   return width + range.getBoundingClientRect().width;
  }, 0);
  const width = needed();
  if (width > room + .5) cell.style.fontSize = Math.max(11, Math.floor(size * room / width * 100) / 100) + "px";
  if (needed() > room + .5) cell.classList.add("held-prefix-only");
 }
}
function fitRepoHistory(root) {
 for (const list of root.querySelectorAll(".repository-workspace .repos")) {
  list.style.removeProperty("grid-template-columns");
  const columns = getComputedStyle(list).gridTemplateColumns.split(" ").map(Number.parseFloat), history = columns.length - 2;
  const style = getComputedStyle(list);
  const width = 20 * parseFloat(style.getPropertyValue("--run-bar-width")) + 19 * parseFloat(style.getPropertyValue("--run-bar-gap"));
  const freed = Math.max(0, columns[history] - width);
  columns[history] -= freed; columns[history + 1] += freed;
  list.style.gridTemplateColumns = columns.map(width => width + "px").join(" ");
 }
}
function repoMissingRun(repo) {
 if (!repo.default_branch) return "default branch unknown";
 const reason = "no run on " + refName(repo.default_branch);
 return reason.length <= 40 ? reason : "no default branch run";
}
function repoAttention(repo, now) {
 if (repo.ssh_identity?.display_reason) return repo.ssh_identity.display_reason;
 if (repo.branch_count === 0) return "no branches synced";
 if (repo.latest_run?.status === "failed") return "default branch failed";
 if (!repo.latest_run) return repoMissingRun(repo);
 if (now - Date.parse(repo.latest_run.created_at) >= 7 * 86400000) return "default branch idle 7d";
 return "";
}
function reposScreen(view) {
 const panel = h("div"), tabs = h("div");
 let query, page;
 const bar = listFilterBar(view, tabs, "repositories");
 const url = patch => "/repos?" + params({...Object.fromEntries(query), ...patch});
 main.append(h("div", {class: "workspace repository-workspace"}, h("section", {class: "issue-list list-panel"}, bar, panel)));
 view.read = async () => {
  page = await get("/api/repos?" + params({archived: new URLSearchParams(location.search).get("archived"), recent_runs: true}), view.controller.signal);
  if (view.controller.signal.aborted) return;
  view.paint();
 };
 view.paint = () => {
  if (!page) return;
  query = new URLSearchParams(location.search);
  const repos = page.repositories.filter(item => visibleRepo(item.repo) && listMatches(item, "repositories", query.get("query"))), now = Date.now();
  const reasons = new Map(repos.map(repo => [repo.repo, repoAttention(repo, now)]));
  const current = ["attention", "healthy", "all"].includes(query.get("view")) ? query.get("view") : "all";
  const count = repos.filter(repo => reasons.get(repo.repo)).length;
  const selected = repos.filter(repo => current === "all" || Boolean(reasons.get(repo.repo)) === (current === "attention"));
  const archived = h("label", {class: "archive-choice"}, h("input", {type: "checkbox", checked: query.get("archived") === "include" ? "" : null, onchange: event => navigate(url({archived: event.target.checked ? "include" : null}))}), "Show archived");
  const strip = viewTabs([["all", "All", repos.length], ["attention", "Needs attention", count, "stuck"], ["healthy", "Healthy", repos.length - count, "close"]], current, key => url({view: key}), "Repository views", true, [archived]);
  const labels = shortNames(repos.map(repo => repo.repo));
  const rows = selected.map(repo => repoRow(repo, reasons.get(repo.repo), labels.get(repo.repo)));
  tabs.replaceChildren(strip);
  const branches = [...new Set(selected.map(repo => refName(repo.default_branch || "")))].filter(Boolean);
  const latestTitle = "Latest on " + (branches.length === 1 ? branches[0] : "default branch");
  panel.replaceChildren(h("div", {class: "repos needs-attention"},
   h("div", {class: "row head"}, ["Repository", "Default branch", latestTitle, "When", "last runs", "Reason"].map((text, index) => h("span", {title: text, class: index === 3 ? "repo-when" : null}, text))),
   rows.length ? rows : empty(query.get("query") ? ["No repositories match this filter."] : copy.emptyRepos)));
 };
}
// A repository row links to its run list. Its name is its text cells: the bars
// inside it are links of their own, and a link's name would otherwise take in
// every bar's title.
function repoRow(repo, why = "", label = repo.repo) {
 const cellID = index => "repo-" + encodeURIComponent(repo.repo) + "-" + index;
 const latestState = repo.latest_run ? state(repo.latest_run.status, repo.latest_run.display_reason) : null;
 if (latestState) { latestState.setAttribute("id", cellID("status")); latestState.setAttribute("aria-label", repo.latest_run.status); }
 const identity = repo.ssh_identity;
 const key = identity && (identity.display_reason ? identity.display_reason + " " + (identity.remedy || "") : "SSH key: " + identity.source);
 const name = h("span", {class: "repo-name", title: repo.repo}, label);
 const cells = [h("span", {id: cellID(0), class: "repo-cell mono"}, name, key && why !== identity?.display_reason ? h("span", {class: "key-source muted" + (identity.display_reason ? " key-reason" : ""), title: key, "aria-label": key},
  identity.display_reason || h("span", {title: key}, identity.source === "upstream" ? "U" : "R")) : null),
  h("span", {id: cellID(1), class: "branch mono", title: repo.default_branch}, repo.default_branch && refName(repo.default_branch)),
  h("span", {id: cellID(2), class: "latest", title: repo.latest_run && notEvidence(repo.latest_run.display_reason) ? plainReason(repo.latest_run.display_reason) : null}, repo.latest_run ? latestState : repoMissingRun(repo)),
  repo.latest_run ? time(repo.latest_run.created_at, {id: cellID(3), class: "repo-when"}) : h("time", {id: cellID(3), class: "repo-when", title: repoMissingRun(repo)}, "—")];
 return h("a", {class: "row", href: "/runs?" + params({repos: repo.repo}), "data-key": repo.repo, "aria-labelledby": [0, 1, ...(repo.latest_run ? ["status"] : [2]), 3, 4].map(cellID).join(" ")},
  cells.slice(0, 4), recentRuns(repo.recent_runs || []), h("span", {id: cellID(4), "aria-label": why === identity?.display_reason ? key : null, class: "repo-why running" + (why === identity?.display_reason ? " key-reason" : ""), title: why === identity?.display_reason ? key : why}, why));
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
  const words = run.status + " · " + refName(run.ref) + " · " + fullTime(run.created_at) + (run.display_reason ? " · " + plainReason(run.display_reason) : "");
  const colour = run.status === "passed" && notEvidence(run.display_reason) ? "other" : barColours[run.status] || "other";
  return h("a", {class: "bar " + colour, href: "/runs/" + encodeURIComponent(run.id), title: words, tabindex: "-1"});
 }));
}

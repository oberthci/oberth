"use strict";
// A canonical name is upstream/organization/name. Lists show the name under an
// upstream/organization header, and more of the prefix only where two names
// would otherwise read the same.
const groupOf = repo => repo.split("/").slice(0, 2).join("/");
function shortNames(repos) {
 const cut = (repo, depth) => repo.split("/").slice(depth).join("/");
 return new Map(repos.map(repo => {
  let depth = 2;
  while (depth > 0 && repos.some(other => other !== repo && cut(other, depth) === cut(repo, depth))) depth--;
  return [repo, cut(repo, depth)];
 }));
}
// Collapsed side-list groups are a per-viewer convenience; the list works without storage.
function collapsedGroups() {
 try { return new Set(JSON.parse(stored("oberth.collapsed") || "[]")); } catch { return new Set(); }
}
function saveCollapsed(groups) {
 try { storeValue("oberth.collapsed", JSON.stringify([...groups])); } catch { /* the list still works */ }
}
// One disclosure per upstream/organization; collapsing hides its rows, not its runs.
// The group holding the chosen repository opens whatever was stored.
function repoGroup([group, members], index, labels, repo, link) {
 const collapsed = collapsedGroups(), open = !collapsed.has(group) || members.includes(repo), id = "repo-group-" + index;
 const rows = h("div", {class: "repo-members", id, role: "group", "aria-label": group, hidden: open ? null : ""},
  members.map(name => h("a", {class: "repo-filter", href: link("repo", name === repo ? "" : name), title: name === repo ? name + ". " + copy.clearRepo[0] : name, "aria-label": name, "aria-current": name === repo ? "true" : null}, labels.get(name))));
 const toggle = h("button", {type: "button", class: "repo-group", title: group, "aria-expanded": String(open), "aria-controls": id, onclick: () => {
  const stored = collapsedGroups(), closing = toggle.getAttribute("aria-expanded") === "true";
  toggle.setAttribute("aria-expanded", String(!closing)); rows.hidden = closing;
  if (closing) stored.add(group); else stored.delete(group);
  saveCollapsed(stored);
 }}, h("span", {class: "chevron", "aria-hidden": "true"}), h("span", {class: "repo-group-name"}, group));
 return [toggle, rows];
}
async function runsScreen(view) {
 const query = new URLSearchParams(location.search), signal = view.controller.signal;
 const repos = await get("/api/repos?names_only=true", signal);
 if (signal.aborted) return;
 const change = key => event => { query.delete("before"); query.set(key, event.target.value); navigate("/runs?" + query); };
 const link = (key, value) => "/runs?" + params({...Object.fromEntries(query), before: null, [key]: value});
 const repo = query.get("repo") || "", status = query.get("status") || "";
 const names = repos.repositories.filter(item => visibleRepo(item.repo)).map(item => item.repo).sort(), labels = shortNames(names), groups = [...Map.groupBy(names, groupOf)];
 main.append(h("h1", {}, "Runs"),
  h("aside", {class: "repo-side", "aria-label": "Repositories"},
   h("a", {class: "repo-group", href: link("repo", ""), "aria-current": repo ? null : "true"}, h("span", {class: "chevron", "aria-hidden": "true"}), h("span", {class: "repo-group-name"}, "All repos")), groups.flatMap((group, index) => repoGroup(group, index, labels, repo, link))),
  h("div", {class: "filters"},
   h("label", {}, "Repository", h("select", {onchange: change("repo")}, h("option", {value: ""}, "all repositories"),
    groups.map(([group, members]) => h("optgroup", {label: group}, members.map(name => h("option", {value: name, selected: name === repo ? "" : null}, labels.get(name))))))),
   h("div", {class: "chips", role: "group", "aria-label": "Status"}, ["", "queued", "running", "passed", "failed", "cancelled"].map(value => h("a", {class: "chip", href: link("status", value), "aria-current": value === status ? "true" : null}, value || "all")))));
 const region = h("div", {class: "runs"}); main.append(region, h("p", {class: "runs-foot"}, "Newest first · 50 runs per page"));
 view.read = async () => {
  const page = await upstreamRuns({limit: 50, repo: query.get("repo"), ref: query.get("ref"), status: query.get("status"), before: query.get("before")}, signal);
  if (signal.aborted) return;
  replace(region, page.runs.length ? [h("div", {class: "row head", "aria-hidden": "true"}, ["STATUS", "REPOSITORY", "REF", "WHEN", "MESSAGE"].map(text => h("span", {}, text))),
   ...page.runs.map(run => h("a", {class: "row", href: "/runs/" + encodeURIComponent(run.id), "data-key": run.id}, state(run.status, run.display_reason), h("b", {class: "repo", title: run.repo}, labels.get(run.repo) || run.repo),
    h("span", {class: "ref", title: run.ref}, refName(run.ref)), runWhen(run), runMessageCell(run))),
   ] : [empty(hasViewFilters(query) ? copy.filteredRuns : copy.emptyRuns)]);
  if (page.next_cursor) region.append(h("a", {class: "pager", href: "/runs?" + params({...Object.fromEntries(query), before: page.next_cursor})}, "Older runs"));
 };
}
function runMessageCell(run) {
 const prefix = runMessagePrefix(run);
 return h("span", {class: "message", title: runMessage(run) || null},
  prefix ? h("span", {class: "message-prefix", title: prefix}, prefix + (run.display_reason ? " · " : "")) : null,
  h("span", {class: "message-reason"}, run.display_reason));
}
function reposScreen(view) {
 const query = new URLSearchParams(location.search), region = h("div", {class: "repos"});
 main.append(h("h1", {}, "Repositories"), h("label", {class: "toolbar"}, h("input", {type: "checkbox", checked: query.get("archived") === "include" ? "" : null, onchange: event => navigate("/repos" + (event.target.checked ? "?archived=include" : ""))}), "Show archived"), region);
 view.read = async () => {
  const page = await get("/api/repos?" + params({archived: query.get("archived"), recent_runs: true}), view.controller.signal);
  if (view.controller.signal.aborted) return;
  page.repositories = page.repositories.filter(item => visibleRepo(item.repo));
  replace(region, page.repositories.length ? [h("div", {class: "row head"}, ["REPOSITORY", "DEFAULT BRANCH", "LATEST RUN", "LAST 20", "BRANCHES"].map(text => h("span", {}, text))),
   ...page.repositories.map(repoRow)] : [empty(copy.emptyRepos)]);
 };
}
// A repository row links to its run list. Its name is its text cells: the bars
// inside it are links of their own, and a link's name would otherwise take in
// every bar's title.
function repoRow(repo) {
 const identity = repo.ssh_identity;
 const key = identity && (identity.display_reason ? identity.display_reason + " " + (identity.remedy || "") : identity.source + " · " + identity.fingerprint);
 const name = h("span", {class: "repo-name", title: repo.repo}, repo.repo);
 const cells = [h("span", {class: "repo-cell mono"}, name, key ? h("span", {class: "key-source muted" + (identity.display_reason ? " key-reason" : ""), title: key, "aria-label": key},
  identity.display_reason || h("span", {title: identity.source}, identity.source === "upstream" ? "U" : "R")) : null),
  h("span", {class: "branch mono", title: repo.default_branch}, repo.default_branch && refName(repo.default_branch)),
  h("span", {class: "latest", title: repo.latest_run && notEvidence(repo.latest_run.display_reason) ? repo.latest_run.display_reason : null}, repo.latest_run ? [state(repo.latest_run.status, repo.latest_run.display_reason),
   h("span", {class: "latest-ref", title: repo.latest_run.ref}, " · " + refName(repo.latest_run.ref)), h("span", {class: "latest-time"}, " · " + time(repo.latest_run.created_at))] : "no runs"),
  h("span", {class: repo.branch_count === 0 ? "running" : null, title: repo.branch_count === 0 ? "fault: no branches synced" : null}, repo.branch_count === null ? "unknown" : String(repo.branch_count))];
 return h("a", {class: "row", href: "/runs?" + params({repo: repo.repo}), "data-key": repo.repo, "aria-label": cells.map(cell => cell.textContent.replace(/\s+/g, " ").trim()).filter(Boolean).join(" ") + (key ? " " + key : "")},
  cells.slice(0, 3), recentRuns(repo.recent_runs || []), cells[3]);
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
  const words = run.status + " · " + refName(run.ref) + " · " + time(run.created_at) + (run.display_reason ? " · " + run.display_reason : "");
  const colour = run.status === "passed" && notEvidence(run.display_reason) ? "other" : barColours[run.status] || "other";
  return h("a", {class: "bar " + colour, href: "/runs/" + encodeURIComponent(run.id), title: words, tabindex: "-1"});
 }));
}

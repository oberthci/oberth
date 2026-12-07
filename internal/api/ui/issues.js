"use strict";
// Read-only issue screens. Filters, search and paging live in the address.
const issueChips = [["all open", "open", {}], ["todo", "todo", {work_status: "todo"}], ["active", "active", {work_status: "active"}], ["landed", "landed", {work_status: "landed"}],
 ["released", "released", {work_status: "released"}], ["stale", "stale", {stale: "true"}], ["closed", "closed", {state: "closed"}]];
const issueChoice = query => Object.fromEntries(["state", "work_status", "stale", "query", "before", "after", "milestone", "unassigned", "kind", "label", "repo"].map(key => [key, query.get(key)]));
const chosenChip = query => query.get("state") === "closed" ? "closed" : query.get("stale") === "true" ? "stale" : query.get("work_status") || "all open";
const number = value => (value || 0).toLocaleString("en-US");
function span(milliseconds, up) {
 const round = up ? Math.ceil : Math.floor, seconds = round(Math.max(0, milliseconds) / 1000);
 if (seconds < 60) return seconds + "s";
 if (seconds < 3600) return round(seconds / 60) + "m";
 return seconds < 172800 ? round(seconds / 3600) + "h" : round(seconds / 86400) + "d";
}
function workChip(word) { return h("span", {class: "state work " + word, title: word}, h("span", {class: "mark " + word, "aria-hidden": "true"}), h("span", {class: "status-word"}, word)); }
function touched(issue, now, compact = false) {
 const age = span(now - Date.parse(issue.updated_at));
 return h("span", {class: "touched" + (issue.stale ? " stale" : ""), title: "Updated " + fullTime(issue.updated_at)},
  issue.stale ? compact ? [h("span", {class: "stale-word"}, "stale "), age] : "stale · " + age + " untouched" : age + " ago");
}
function lockLine(issue, now) {
 return h("span", {class: "lock", title: "Locked by " + issue.lock.owner + " until " + fullTime(issue.lock.expires_at)},
  h("span", {class: "lock-owner", title: issue.lock.owner}, issue.lock.owner), " · " + span(Date.parse(issue.lock.expires_at) - now, true) + " left");
}
const issuePlace = issue => issue.repo || (issue.upstream && issue.upstream !== "global" ? issue.upstream : "global");
function vendorGlyph(vendor) {
 const svg = document.querySelector("#vendor-glyph").content.firstElementChild.cloneNode(true), path = svg.querySelector("path");
 path.setAttribute("d", {claude: "M8 1v14M1 8h14M3 3l10 10M3 13 13 3M5 1l6 14M1 5l14 6", chatgpt: "M8 1l6 3.5v7L8 15l-6-3.5v-7zM11 8a3 3 0 1 1-6 0 3 3 0 1 1 6 0", gemini: "M8 1Q9 7 15 8Q9 9 8 15Q7 9 1 8Q7 7 8 1Z", other: "M14 8a6 6 0 1 1-12 0 6 6 0 1 1 12 0"}[vendor] || "");
 return svg;
}
function agentCell(agent, missing = "-") {
 if (!agent) return h("span", {class: "agent none"}, missing);
 const title = [vendorName[agent.vendor], agent.host, agent.name, agent.mask, agent.online === undefined ? "" : agent.online ? "online" : "offline"].filter(Boolean).join(" · ");
 return h("span", {class: "agent" + (agent.online === false ? " offline" : ""), title}, vendorGlyph(agent.vendor), h("span", {class: "host", title: agent.host}, agent.host));
}
function issueLabels(issue) {
 return [issue.kind === "ci" ? h("span", {class: "issue-label system"}, "CI") : null,
  ...(issue.labels || []).map(label => h("span", {class: "issue-label", title: label}, label))].filter(Boolean);
}
function issueRow(issue, back, now) {
 const repo = issue.repo ? issue.repo.split("/").at(-1) : "—";
 return h("a", {class: "row" + (issue.stale ? " is-stale" : ""), href: "/issues/" + issue.id + back, "data-key": String(issue.id)},
  h("span", {class: "issue-id"}, "#" + issue.id),
  h("span", {class: "issue-title"}, h("span", {class: "title", title: issue.title}, issue.title), h("span", {class: "issue-fit labels"}, issueLabels(issue))),
  h("span", {class: "place", title: issue.repo || "—"}, repo), workChip(issue.state === "closed" ? "closed" : issue.status),
  agentCell(issue.assignment, "—"), h("span", {class: "account", title: issue.assignment?.mask || "—"}, issue.assignment?.mask || "—"), touched(issue, now, true));
}
function issuePager(page, choice, label) {
 const link = (text, cursor, direction, key) => cursor ? h("a", {href: "/issues?" + params({...choice, before: null, after: null, [direction]: cursor}), "aria-keyshortcuts": key}, text) : h("span", {"aria-disabled": "true"}, text);
 const shown = page.issues.length ? number(page.offset + 1) + "-" + number(page.offset + page.issues.length) : "0";
 return h("div", {class: "pages", role: "group", "aria-label": label}, h("span", {class: "position"}, shown + " of " + number(page.total)),
  link("< Newer", page.next_after, "after", "ArrowLeft"), link("Older >", page.next_before, "before", "ArrowRight"));
}
// Search waits for a pause in typing, then rewrites the address and rereads the list in place.
function searchIssues(view, text) {
 view.typing?.abort();
 const typing = view.typing = new AbortController(), stop = () => typing.abort();
 view.controller.signal.addEventListener("abort", stop, {once: true});
 waitRetry(300, typing.signal).then(() => {
  view.controller.signal.removeEventListener("abort", stop);
  if (typing.signal.aborted) return;
  const query = new URLSearchParams(location.search);
  query.delete("before"); query.delete("after");
  if (text.trim()) query.set("query", text.trim()); else query.delete("query");
  history.replaceState(null, "", "/issues" + (query.size ? "?" + query : ""));
  refresh(view);
 });
}
function issuesScreen(view, id) {
 view.filter = null;
 if (id) return issueScreen(view, id);
 const signal = view.controller.signal, chips = h("div", {class: "chips", role: "group", "aria-label": "Issue status"}), top = h("div"), bottom = h("div"), region = h("div", {class: "issues"});
 const heading = h("h1", {}, "Issues"), stats = h("div", {class: "issue-stats"}), sidebar = h("aside", {class: "milestones", "aria-label": "Milestones"});
 const picker = h("select", {class: "milestone-picker", "aria-label": "Milestone", onchange: () => navigate(picker.value)});
 const search = h("input", {type: "search", class: "issue-search", "aria-label": "Search issues", placeholder: "Search titles and bodies", value: new URLSearchParams(location.search).get("query") || "", oninput: () => searchIssues(view, search.value)});
 main.append(h("div", {class: "workspace-top"}, heading, stats), h("div", {class: "filters issue-filters"}, chips, picker, search, button("Reload", () => refresh(view))),
  h("div", {class: "workspace"}, h("div", {class: "issue-list"}, top, region, bottom), sidebar));
 // Finish upstream discovery before paging can cancel and repeat its read.
 view.discovery = get("/api/repos?names_only=true", signal).catch(() => null);
 view.read = async () => {
  const query = new URLSearchParams(location.search), choice = issueChoice(query);
  let [page] = await Promise.all([readIssuePage(choice, signal), view.discovery]);
  if (signal.aborted) return;
  const milestone = page.milestones.find(item => String(item.id) === choice.milestone), counts = milestone?.counts || page.counts;
  if (milestone && counts.open === 0 && counts.closed > 0 && choice.state !== "closed") {
   query.set("state", "closed");
   for (const key of ["work_status", "stale", "before", "after"]) query.delete(key);
   Object.assign(choice, issueChoice(query));
   history.replaceState(null, "", "/issues?" + query);
   page = await readIssuePage(choice, signal);
   if (signal.aborted) return;
  }
  replace(heading, [milestone?.title || "Issues"]);
  heading.title = milestone?.title || "Issues";
  const chosen = chosenChip(query), now = Date.now();
  paintWorkspaceStats(stats, page.presence, page.finished);
  if (page.delivery_incomplete) stats.append(h("span", {class:"workspace-stat"}, "Delivery evidence unavailable"));
  replace(chips, issueChips.map(([label, key, filter]) => h("a", {class: "chip", href: "/issues?" + params({query: choice.query, kind: choice.kind, label: choice.label, milestone: choice.milestone, unassigned: choice.unassigned, ...filter}), "aria-current": label === chosen ? "true" : null}, label + " ", h("b", {class: "count"}, page.counts[key] === null ? "?" : number(page.counts[key] || 0)))));
  replace(top, [issuePager(page, choice, "Pages")]); replace(bottom, [issuePager(page, choice, "Pages, again")]);
  paintMilestones(sidebar, picker, page, choice);
  replace(region, page.issues.length ? [h("div", {class: "row head", "aria-hidden": "true"}, ["#", "ISSUE", "REPO", "STATUS", "AGENT", "ACCOUNT", "UPDATED"].map((text, i) => h("span", {class: "column-heading " + ["issue-id", "issue-title", "place", "state-heading", "agent", "account", "touched"][i]}, text))), ...groupIssues(page, now, choice)]
   : [empty(choice.before || choice.after ? copy.pastIssues : hasViewFilters(query) ? copy.filteredIssues : copy.emptyIssues)]);
 };
}
function paintWorkspaceStats(region, agents, finished) {
 replace(region, [agents ? h("span", {class: "workspace-stat"}, h("b", {}, number(agents.online)), " agents online", ...Object.entries(agents.vendors).map(([vendor, count]) => {
  const agent = workspaceAgent({vendor}); return h("span", {class: "vendor-count", title: vendorName[agent.vendor]}, vendorGlyph(agent.vendor), h("span", {class: "vendor-name"}, vendorName[agent.vendor]), " " + number(count));
 })) : null, finished ? h("span", {class: "workspace-stat"}, h("b", {}, number(finished.count)), " finished, not closed", finished.oldest ? h("span", {class: "muted"}, " · oldest update " + span(Date.now() - Date.parse(finished.oldest))) : null) : null].filter(Boolean));
}
function issueScreen(view, id) {
 const signal = view.controller.signal, region = h("div", {class: "issue"});
 main.append(h("a", {class: "back", href: "/issues" + location.search}, "< Issues"), region);
 view.read = async () => {
  const issue = await readWorkspaceIssue(id, signal);
  if (signal.aborted) return;
  if (!visibleIssue(issue)) { region.replaceChildren(empty(copy.filteredIssues)); return; }
  let workspace;
  if (issue.milestone || issue.kind === "milestone") workspace = await readIssuePage({workspace_milestone: issue.milestone || issue.id, milestone: issue.milestone || issue.id, limit: 1}, signal);
  if (signal.aborted) return;
  const now = Date.now();
  region.replaceChildren(h("section", {class: "issue-head"}, h("h1", {title: issue.title}, "#" + issue.id + " " + issue.title),
   h("div", {class: "issue-states"}, workChip(issue.state), issue.state === "open" ? workChip(issue.status) : null,
    h("span", {class: "issue-fit"}, touched(issue, now), issue.lock ? lockLine(issue, now) : null))),
   issueFields(issue, workspace, now), h("pre", {class: "issue-body"}, issue.body),
   h("p", {class: "issue-meta muted"}, (issue.kind === "ci" ? "CI" : issue.kind) + " · " + issue.occurrences + (issue.occurrences === 1 ? " occurrence" : " occurrences")),
   ...issueActivity(issue), importedSource(issue));
 };
}
function issueFields(issue, workspace, now) {
 const field = (key, ...content) => h("div", {class: "row", title: key}, h("span", {class: "field-key"}, key.toUpperCase()), h("span", {class: "field-value"}, ...content));
 const text = (value, className = "field-main") => h("span", {class: className, title: value}, value);
 const milestone = workspace?.milestones.find(item => item.id === (issue.milestone || issue.id)), agent = issue.assignment, code = issue.code;
 return h("div", {class: "issue-fields"},
  field("Milestone", milestone ? [h("a", {class: "field-main", href: "/issues?milestone=" + milestone.id, title: milestoneTitle(milestone, workspace.milestones)}, milestoneName(milestone, workspace.milestones)), h("span", {class: "issue-fit"}, milestone.counts ? h("span", {}, milestoneBar(milestone.counts), " " + milestoneCount(milestone.counts) + " closed") : null, milestone.due ? text("due " + milestone.due) : null)] : text("No milestone")),
  field("Code", text((code.repo || issuePlace(issue)) + (code.branch ? " · branch " + refName(code.branch) : "")), h("span", {class: "issue-fit"}, code.delivery ? text("delivery " + code.delivery) : null)),
  field("Assignee", agent ? [agentCell(agent), text(agent.mask), h("span", {class: "issue-fit"}, issue.lock ? lockLine(issue, now) : null)] : text("Unassigned")),
  field("Labels", h("span", {class: "issue-fit labels"}, issueLabels(issue).length ? issueLabels(issue) : text("-"))));
}
function issueActivity(issue) {
 if (!issue.activityRows.length) return [];
 return [h("h2", {class: "activity-title"}, "Activity · last 6 hours"), h("div", {class: "issue-activity"},
  h("div", {class: "row head", "aria-hidden": "true"}, ["TIME", "ACTIVITY", "WHAT", "RESULT", "BY"].map((text, i) => h("span", {class: ["at", "event", "what", "result", "by"][i]}, text))),
  ...issue.activityRows.map(row => h(row.href ? "a" : "div", {class: "row", href: row.href},
   h("time", {class: "at", datetime: row.at, title: fullTime(row.at)}, time(row.at)), h("span", {class: "event"}, row.kind),
   h("span", {class: "what"}, h("span", {class: "activity-name", title: row.what}, row.what), h("span", {class: "issue-fit"}, row.calls !== null ? h("span", {}, number(row.calls) + " calls") : null)),
   h("span", {class: "result"}, row.result ? workChip(row.result) : null), h("span", {class: "by"}, agentCell(row.agent)))))];
}
function importedSource(issue) {
 if (!issue.imported) return document.createDocumentFragment();
 return h("section", {class: "imported-source"}, h("h3", {}, "Imported source"),
  h("p", {}, "Opened by " + (issue.author || "unknown") + " · " + fullTime(issue.created_at)),
  (issue.closer || issue.source_closed_at) ? h("p", {}, "Original closer: " + (issue.closer || "unknown") + (issue.source_closed_at ? " · " + fullTime(issue.source_closed_at) : "")) : null,
  h("h4", {}, "Source history"), h("ol", {}, (issue.history || []).map(entry => h("li", {},
   h("p", {}, entry.kind + " · " + (entry.author || "unknown") + " · " + fullTime(entry.at)),
   entry.state ? h("p", {}, entry.state) : null, entry.text ? h("pre", {}, entry.text) : null))));
}

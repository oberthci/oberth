"use strict";
// Read-only issue screens. Filters, search and paging live in the address.
const issueChoice = query => Object.fromEntries(["view", "returnView", "state", "work_status", "stale", "query", "before", "after", "milestone", "unassigned", "kind", "label", "repo"].map(key => [key, query.get(key)]));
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
function readStaleActiveTotal(choice, signal) {
 return readIssuePage({...choice, view: null, before: null, after: null, state: "open", work_status: "active", stale: "true", limit: 1}, signal).then(page => page.total);
}
function readMovingIssues(choice, scoped, signal, initialRead) {
 const stale = initialRead.then(page => page.allCounts.active && page.allCounts.stale ? staleActiveCounts(signal) : {total: 0, counts: new Map()});
 const total = scoped ? initialRead.then(page => page.counts.active && page.counts.stale ? readStaleActiveTotal(choice, signal) : 0) : stale.then(value => value.total);
 return [stale, total, readIssueView(choice, "moving", signal, total)];
}
function issuesScreen(view, id) {
 view.filter = null;
 if (id) return issueScreen(view, id);
 const signal = view.controller.signal, tabs = h("div"), bottom = h("div"), region = h("div", {class: "issues"});
 const sidebar = h("aside", {class: "milestones", "aria-label": "Milestones"});
 const picker = h("select", {class: "milestone-picker", "aria-label": "Milestone", onchange: () => navigate(picker.value)});
 main.append(h("div", {class: "workspace"}, h("div", {class: "issue-list list-panel"}, tabs, picker, region, bottom), sidebar));
 view.discovery = get("/api/repos?names_only=true", signal).catch(() => null);
 view.read = async () => {
  const query = new URLSearchParams(location.search), choice = issueChoice(query);
  const filteredView = legacyIssueView(choice);
  const requested = issueViews.some(([key]) => key === choice.view) ? choice.view : filteredView, initialState = requested === "closed" ? "closed" : "open";
  const scoped = ["milestone", "unassigned", "kind", "label", "repo", "query"].some(key => choice[key]);
  const initialRead = readIssuePage({...choice, view: null, state: initialState, work_status: null, stale: null, limit: requested && !["all", "closed"].includes(requested) ? 1 : 50}, signal, true);
  // Refreshed view URLs already identify their row streams. Start them with metadata.
  let staleRead, totalRead, pageRead;
  if (requested === "moving") [staleRead, totalRead, pageRead] = readMovingIssues(choice, scoped, signal, initialRead);
  else if (requested && !["all", "closed"].includes(requested)) pageRead = readIssueView(choice, requested, signal);
  const [initial] = await Promise.all([initialRead, view.discovery, pageRead, staleRead]);
  if (signal.aborted) return;
  const complete = initialState === "open" && !choice.before && !choice.after && initial.offset === 0 && initial.issues.length === initial.total;
  const moving = issueViewDefinitions.moving;
  const staleRows = complete ? initial.issues.filter(issue => moving.statuses.includes(issue.status) && issue.stale) : [];
  if (!totalRead) {
   if (complete) totalRead = Promise.resolve(staleRows.length);
   else if (initial.counts.active && initial.counts.stale) {
    if (!requested) {
     [staleRead, totalRead, pageRead] = readMovingIssues(choice, scoped, signal, initialRead);
    } else totalRead = readStaleActiveTotal(choice, signal);
   } else totalRead = Promise.resolve(0);
  }
  const [staleTotal, pendingPage, staleData] = await Promise.all([totalRead, pageRead, staleRead]);
  if (signal.aborted) return;
  const milestone = initial.milestones.find(item => String(item.id) === choice.milestone), scopedCounts = milestone?.counts || initial.counts;
  choice.view = requested || (milestone && scopedCounts.open === 0 && scopedCounts.closed > 0 ? "closed" : defaultIssueView(initial.counts, staleTotal));
  for (const key of ["state", "work_status", "stale"]) { choice[key] = null; query.delete(key); }
  query.set("view", choice.view);
  history.replaceState(null, "", "/issues?" + query);
  let staleCounts = new Map();
  if (choice.view === "moving") {
   if (complete && !scoped && !staleRead) {
    const counts = new Map();
    for (const issue of staleRows) countStaleActive(counts, issue);
    staleCounts = milestoneStaleCounts(counts, initial.milestones);
   } else if (staleRead || initial.allCounts?.active && initial.allCounts?.stale) {
    const data = staleData || await staleActiveCounts(signal);
    staleCounts = milestoneStaleCounts(data.counts, initial.milestones);
   }
  }
  let page;
  if (complete && choice.view === "moving" && !requested) page = issuePageCursors({...initial, issues: initial.issues.filter(issue => moving.statuses.includes(issue.status) && (!moving.excludeStale || !issue.stale)), total: issueViewCount(initial.counts, "moving", staleTotal)});
  else if (choice.view === "all" && initialState === "open" || choice.view === "closed" && initialState === "closed") page = initial;
  else page = pendingPage && (requested || choice.view === "moving") ? pendingPage : await readIssueView(choice, choice.view, signal, staleTotal);
  page = {...page, milestones: initial.milestones, counts: initial.counts, allCounts: initial.allCounts, unassigned: initial.unassigned, presence: initial.presence, delivery_incomplete: initial.delivery_incomplete || page.delivery_incomplete};
  if (signal.aborted) return;
  const now = Date.now();
  view.jumpData = {page, choice};
  replace(tabs, [issueViewTabs(page, choice, staleTotal)]);
  replace(bottom, [issuePager(page, choice, "Pages")]);
  paintMilestones(sidebar, picker, page, choice, staleCounts);
  region.className = "issues lens-" + choice.view;
  replace(region, [h("div", {class: "row head", "aria-hidden": "true"}, issueViewColumns(choice.view).map(([text, name]) => h("span", {class: "column-heading " + name}, text))),
   ...groupIssues(page, now, choice, staleCounts),
   ...(!page.issues.length ? [empty(choice.view === "moving" ? ["Nothing is in progress here. Agents show up as soon as they take an issue."] : ["No issues here."])] : [])]);
 };
}
function issueScreen(view, id) {
 const signal = view.controller.signal, region = h("div", {class: "issue"});
 main.append(h("a", {class: "back", href: "/issues" + location.search}, "< Issues"), region);
 view.read = async () => {
  const issue = await readWorkspaceIssue(id, signal);
  if (signal.aborted) return;
  if (!visibleIssue(issue)) { region.replaceChildren(empty(copy.filteredIssues)); return; }
  const workspace = await readIssuePage({limit: 1}, signal, true);
  if (signal.aborted) return;
  const now = Date.now(), query = new URLSearchParams(location.search), tab = ["activity", "description", "runs"].includes(query.get("tab")) ? query.get("tab") : "activity";
  view.jumpData = {choice: issueChoice(query), page: {issues: [issue], milestones: workspace?.milestones || []}};
  const milestone = workspace?.milestones.find(item => item.id === issue.milestone);
  const tabs = pageViewTabs([["activity", "Activity", issue.activityRows.length, "moving"], ["description", "Description"], ["runs", "Runs"]], tab,
   key => "/issues/" + issue.id + "?" + params({...Object.fromEntries(query), tab: key}), "Issue detail views", false);
  const body = h("div", {class: "issue-tab-body"});
  if (tab === "description") body.append(issueFields(issue, workspace, now), h("pre", {class: "issue-body"}, issue.body), importedSource(issue));
  else if (tab === "activity") body.append(...(issue.activityRows.length ? issueActivity(issue) : [empty(["No activity in the last 6 hours."])]));
  else if (!issue.repo || !issue.branch) body.append(empty(["No repository branch is linked to this issue."]));
  else {
   const page = await get("/api/runs?" + params({repo: issue.repo, ref: issue.branch, limit: 50, before: query.get("run_before")}), signal);
   if (signal.aborted) return;
   body.append(h("div", {class: "issue-runs"}, h("div", {class: "row head"}, ["Status", "Branch", "Started", "Message"].map(word => h("span", {}, word))),
    page.runs.length ? page.runs.map(run => h("a", {class: "row", href: "/runs/" + encodeURIComponent(run.id)}, state(run.status, run.display_reason),
     h("span", {class: "ref", title: run.ref}, refName(run.ref)), runWhen(run), h("span", {class: "run-reason"}, run.display_reason))) : empty(["No runs for this issue's branch."])),
    ...(page.next_cursor ? [h("a", {class: "pager", href: "/issues/" + issue.id + "?" + params({...Object.fromEntries(query), tab: "runs", run_before: page.next_cursor})}, "Older runs")] : []));
  }
  region.replaceChildren(h("div", {class: "issue-head"}, h("h1", {title: issue.title}, "#" + issue.id + " " + issue.title)),
   h("div", {class: "workspace pages-workspace issue-detail-workspace"}, h("div", {class: "issue-list list-panel"}, tabs, body),
    pageSide("This issue", [pageFact("Status", workChip(issue.state === "closed" ? "closed" : issue.status)),
     pageFact("Milestone", milestone ? h("a", {href: "/issues?milestone=" + milestone.id, title: milestone.title}, milestone.title) : "none"),
     pageFact("Repository", h("a", {href: "/runs?" + params({repo: issue.repo}), title: issue.repo || issuePlace(issue)}, issue.repo || issuePlace(issue))),
     pageFact("Holder", issue.lock ? agentCell(workspaceAgent(issue.lock)) : "none"),
     pageFact("Created", h("time", {datetime: issue.created_at, title: fullTime(issue.created_at)}, time(issue.created_at))), pageFact("Updated", h("time", {datetime: issue.updated_at, title: fullTime(issue.updated_at)}, time(issue.updated_at)))])),
   h("p", {class: "issue-meta muted"}, (issue.kind === "ci" ? "CI" : issue.kind) + " · " + issue.occurrences + (issue.occurrences === 1 ? " occurrence" : " occurrences")));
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

"use strict";
// Read-only issue screens. Filters, search and paging live in the address.
const issueChoice = query => Object.fromEntries(["view", "returnView", "state", "work_status", "stale", "query", "before", "after", "milestone", "milestones", "unassigned", "kind", "label", "repo"].map(key => [key, query.get(key)]));
const number = value => (value || 0).toLocaleString("en-US", {useGrouping: false});
function span(milliseconds, up) {
 const round = up ? Math.ceil : Math.floor, seconds = round(Math.max(0, milliseconds) / 1000);
 if (seconds < 60) return seconds + "s";
 if (seconds < 3600) return round(seconds / 60) + "m";
 return seconds < 172800 ? round(seconds / 3600) + "h" : round(seconds / 86400) + "d";
}
const issueStatusName = {active: "Working", waiting: "Blocked", landed: "Merged", review: "Review", idle: "Idle", working: "Working", blocked: "Blocked", merged: "Merged", backlog: "Backlog", todo: "Backlog", released: "Merged", closed: "Closed"};
function workChip(word) { const tone = {working:"active", blocked:"waiting", merged:"landed", backlog:"todo"}[word] || word; return h("span", {class: "state work " + tone, title: statusGlossary[{active:"working", waiting:"blocked", landed:"merged", released:"merged", todo:"backlog"}[word] || word] || issueStatusName[word] || word}, h("span", {class: "mark " + word, "aria-hidden": "true"}), h("span", {class: "status-word"}, issueStatusName[word] || word)); }
function touched(issue, now) {
 return time(issue.updated_at, {class: "touched", "data-compact": "true"}, now);
}
function issueHolderLive(issue, now) {
 const lock = issue.lock;
 return !!lock && !lock.ended_at && (lock.run_live || Date.parse(lock.expires_at) > now);
}
function holder(issue, now) {
 const lock = issue.lock || issue.last_worker;
 if (!lock) return h("span", {class: "agent holder none"}, "—");
 const name = lock.agent || lock.owner || lock.host || "—", label = name + (lock.host && (lock.agent || lock.owner) ? "@" + lock.host : "");
 const live = issueHolderLive(issue, now);
 const left = lock.run_live ? "live run" : Math.ceil(Math.max(0, Date.parse(lock.expires_at) - now) / 60000) + "m left";
 const age = span(now - Date.parse(lock.ended_at || lock.expires_at));
 const title = [live ? label : "was " + label + ", " + age, lock.account, ...(live ? ["unverified", lock.run_id, lock.run_state, left] : [])].filter(Boolean).join(" · ");
 const cell = h("span", {class: "agent holder" + (live ? "" : " muted"), title}, vendorGlyph(lock.vendor || "other"),
  h("span", {class: "holder-name"}, (live ? "" : "was ") + name,
   lock.host && (lock.agent || lock.owner) ? h("span", {class: "holder-host"}, "@" + lock.host) : null),
  h("span", {class: "holder-age muted"}, live ? " · " + left : ", " + age));
 return cell;
}
// Measure rendered glyphs, so hidden hosts and ages take no room in the fit.
function fitIssueHolders(root) {
 for (const list of root.querySelectorAll(".issues")) {
  list.classList.remove("labels-hidden", "agent-room", "agent-hidden");
  if ([...list.querySelectorAll(".issue-label")].some(label => {
   if (!label.checkVisibility()) return false;
   const box = label.getBoundingClientRect(), parent = label.parentElement.getBoundingClientRect();
   return box.left < parent.left - .5 || box.right > parent.right + .5 || box.bottom > parent.bottom + .5;
  })) list.classList.add("labels-hidden");
  const measure = document.createElement("canvas").getContext("2d");
  const squeezed = () => [...list.querySelectorAll(".issue-title .title")].some(title => {
   if (!title.checkVisibility() || title.scrollWidth <= title.clientWidth) return false;
   measure.font = getComputedStyle(title).font;
   return title.clientWidth < Math.min(title.scrollWidth, 16 * measure.measureText("0").width);
  });
  const clipped = () => list.scrollWidth > list.clientWidth || [...list.querySelectorAll(".issue-title")].some(cell => cell.scrollWidth > cell.clientWidth) || squeezed();
  if (!clipped()) continue;
  list.classList.add("agent-room");
  if (clipped()) list.classList.add("agent-hidden");
 }
}
const issuePlace = issue => issue.repo || (issue.upstream && issue.upstream !== "global" ? issue.upstream : "global");
function vendorGlyph(vendor) {
 const svg = document.querySelector("#vendor-glyph").content.firstElementChild.cloneNode(true), path = svg.querySelector("path");
 // Simple geometric marks, with quiet interiors at the shared 14 px size.
 path.setAttribute("d", {claude: "M3 3l5 5-5 5M8 3l5 5-5 5", chatgpt: "M2 3h12v8H8l-4 3v-3H2Z", gemini: "M8 2l6 6-6 6-6-6Z", other: "M14 8a6 6 0 1 1-12 0 6 6 0 1 1 12 0M5 8h6"}[vendor] || "");
 return svg;
}
function issueLabels(issue) {
 return [issue.kind === "ci" ? h("span", {class: "issue-label system"}, "CI") : null,
  ...(issue.labels || []).map(label => h("span", {class: "issue-label", title: label}, label))].filter(Boolean);
}
function issueRow(issue, back, now, view = "all") {
 const repo = issue.repo ? issue.repo.split("/").at(-1) : "—";
 const agent = holder(issue, now);
 return h("a", {class: "row" + (issue.stale ? " is-stale" : ""), href: "/issues/" + issue.id + back, "data-key": String(issue.id), title: [issue.title, agent.title].filter(Boolean).join(" · ")},
  h("span", {class: "issue-id"}, "#" + issue.id),
  issueTitleCell(issue),
  h("span", {class: "place", title: issue.repo || "—"}, repo), view === "all" ? workChip(issue.state === "closed" ? "closed" : issue.status) : null,
  agent, touched(issue, now));
}
function issuePager(page, choice, label) {
 const link = (text, cursor, direction, key) => cursor ? h("a", {href: "/issues?" + params({...choice, before: null, after: null, [direction]: cursor}), "aria-keyshortcuts": key}, text) : h("span", {"aria-disabled": "true"}, text);
 const shown = page.issues.length ? number(page.offset + 1) + "-" + number(page.offset + page.issues.length) : "0";
 return h("div", {class: "pages", role: "group", "aria-label": label}, h("span", {class: "position"}, shown + " of " + number(page.total)),
  link("< Newer", page.next_after, "after", "ArrowLeft"), link("Older >", page.next_before, "before", "ArrowRight"));
}
function issuesScreen(view, id) {
 view.filter = null;
 if (id) return issueScreen(view, id);
 if (new URLSearchParams(location.search).get("agents") === "online") return agentsScreen(view);
 const signal = view.controller.signal, tabs = h("div"), scope = h("div", {class: "issue-scope"}), bottom = h("div"), region = h("div", {class: "issues"});
 const sidebar = h("aside", {class: "milestones", "aria-label": "Milestones"});
 const picker = h("select", {class: "milestone-picker", "aria-label": "Milestone", onchange: () => navigate(picker.value)});
 main.append(scope, filterWorkspace(tabs, [picker, region, bottom], sidebar, "issues-workspace"));
 view.discovery = get("/api/repos?names_only=true", signal).catch(() => null);
 view.read = async () => {
  const query = new URLSearchParams(location.search), choice = issueChoice(query);
  const filteredView = issueFilterView(choice);
  if (choice.milestones) {
   const metadata = await readIssuePage({...choice, milestones: null, milestone: null, unassigned: null, limit: 1}, signal, true);
   const canonical = new URL(milestoneSelection(choice, selectedMilestones(choice), metadata.milestones), location.href);
   Object.assign(choice, issueChoice(canonical.searchParams), {before: choice.before, after: choice.after});
   for (const key of ["milestones", "milestone", "unassigned"]) { if (choice[key]) query.set(key, choice[key]); else query.delete(key); }
  }
  const requested = issueViews.some(([key]) => key === choice.view) ? choice.view : filteredView, initialState = issueViewState(requested || "all", choice);
  const initialRead = readIssuePage({...choice, view: "all", state: initialState, work_status: null, stale: null, limit: requested && !["all", "closed"].includes(requested) ? 1 : 50}, signal, true);
  const pageRead = requested && !["all", "closed"].includes(requested) ? readIssueView(choice, requested, signal) : null;
  const [initial, pendingPage] = await Promise.all([initialRead, pageRead, view.discovery]);
  if (signal.aborted) return;
  choice.view = requested || milestoneDefaultView(initial.milestones?.find(item => String(item.id) === choice.milestone));
  for (const key of ["state", "work_status", "stale"]) { choice[key] = null; query.delete(key); }
  query.set("view", choice.view);
  if (!choice.query) { choice.returnView = null; query.delete("returnView"); }
  history.replaceState(null, "", "/issues?" + query);
  let page = ["all", "closed"].includes(choice.view) ? initial : pendingPage;
  if (!requested && choice.view === "closed") page = await readIssueView(choice, "closed", signal);
  page = {...page, milestones: initial.milestones, counts: initial.counts, unassigned: initial.unassigned, presence: initial.presence, delivery_incomplete: initial.delivery_incomplete || page.delivery_incomplete};
  if (signal.aborted) return;
  const now = Date.now();
  view.jumpData = {page, choice};
  replace(scope, [page.delivery_incomplete ? h("span", {class: "workspace-stat"}, "Delivery evidence unavailable") : null,
   ...["label", "repo"].filter(key => choice[key]).map(key => h("span", {class: "issue-filter", "data-filter": key}, key + " " + choice[key] + " · ", h("a", {href: issueViewURL(choice, {[key]: null})}, "Show all")))].filter(Boolean));
  replace(tabs, [issueViewTabs(page, choice)]);
  replace(bottom, [issuePager(page, choice, "Pages")]);
  paintMilestones(sidebar, picker, page, choice);
  region.className = "issues lens-" + choice.view;
  replace(region, [h("div", {class: "row head", "aria-hidden": "true"}, issueViewColumns(choice.view).map(([text, name]) => h("span", {class: "column-heading " + name}, text))),
   ...groupIssues(page, now, choice),
   ...(!page.issues.length ? [empty(choice.view === "working" ? ["No issues are working here. Agents show up as soon as they take an issue."] : ["No issues here."])] : [])]);
 };
}
function issueScreen(view, id) {
 const signal = view.controller.signal, region = h("div", {class: "issue"});
 let painted = false;
 main.append(h("a", {class: "back", href: "/issues" + location.search}, "< Issues"), region);
 view.read = async () => {
  const issue = await readWorkspaceIssue(id, signal);
  if (signal.aborted) return;
  if (!visibleIssue(issue)) { region.replaceChildren(empty(copy.filteredIssues)); return; }
  const now = Date.now(), query = new URLSearchParams(location.search), tab = ["description", "runs"].includes(query.get("tab")) ? query.get("tab") : "description";
  let runsError;
  const runsPage = tab === "runs" && issue.repo && issue.branch ? await get("/api/runs?" + params({repo: issue.repo, ref: issue.branch, limit: 50, before: query.get("run_before")}), signal).catch(error => { if (painted) throw error; runsError = error; return null; }) : null;
  if (signal.aborted) return;
  view.jumpData = {choice: issueChoice(query), page: {issues: [issue], milestones: []}};
  const milestoneValue = h("span", {}, issue.milestone ? h("a", {href: "/issues?milestone=" + issue.milestone}, "Milestone #" + issue.milestone) : "none");
  const fields = h("div");
  const context = workspace => {
   const milestone = workspace?.milestones.find(item => item.id === issue.milestone);
   if (milestone) milestoneValue.replaceChildren(h("a", {href: "/issues?milestone=" + milestone.id, title: milestone.title}, milestone.title));
   if (tab === "description") fields.replaceChildren(issueFields(issue, workspace, now));
  };
  context(null);
  const tabs = viewTabs([["description", "Description"], ["runs", "Runs"]], tab,
   key => "/issues/" + issue.id + "?" + params({...Object.fromEntries(query), tab: key}), "Issue detail views", false);
  const body = h("div", {class: "issue-tab-body"});
  if (tab === "description") body.append(fields, h("pre", {class: "issue-body"}, issue.body), ...(issue.work_status === "waiting" ? [h("div", {class:"blocked-detail"}, h("p",{},issue.waiting_reason || "no reason given"), issue.waiting_detail ? h("pre",{class:"issue-body"},issue.waiting_detail) : null)] : []), importedSource(issue));
  else if (runsError) { /* Keep the issue facts; redraw shows the failed read in the notice. */ }
  else if (!runsPage) body.append(empty(["No repository branch is linked to this issue."]));
  else body.append(h("div", {class: "issue-runs"}, h("div", {class: "row head"}, ["Status", "Branch", "Started", "Message"].map(word => h("span", {}, word))),
   runsPage.runs.length ? runsPage.runs.map(run => h("a", {class: "row", href: "/runs/" + encodeURIComponent(run.id)}, state(run.status, run.display_reason),
    h("span", {class: "ref", title: run.ref}, refName(run.ref)), runWhen(run), h("span", {class: "run-reason"}, run.display_reason))) : empty(["No runs for this issue's branch."])),
   ...(runsPage.next_cursor ? [h("a", {class: "pager", href: "/issues/" + issue.id + "?" + params({...Object.fromEntries(query), tab: "runs", run_before: runsPage.next_cursor})}, "Older runs")] : []));
  region.replaceChildren(h("div", {class: "issue-head"}, h("h1", {title: issue.title}, "#" + issue.id + " " + issue.title)),
   h("div", {class: "workspace pages-workspace issue-detail-workspace"}, h("div", {class: "issue-list list-panel"}, tabs, body),
    pageSide("This issue", [pageFact("Status", workChip(issue.state === "closed" ? "closed" : issue.status)),
     pageFact("Source", (issue.kind === "ci" ? "CI" : issue.kind) + ", " + issue.occurrences + (issue.occurrences === 1 ? " occurrence" : " occurrences")),
     pageFact("Milestone", milestoneValue),
     pageFact("Repository", h("a", {href: "/runs?" + params({repo: issue.repo}), title: issue.repo || issuePlace(issue)}, issue.repo || issuePlace(issue))),
     tab === "runs" ? pageFact("Agent", holder(issue, now)) : null,
     pageFact("Created", time(issue.created_at)), pageFact("Updated", time(issue.updated_at)), issueActivity(issue)])));
  painted = true;
  const metadata = issue.milestone ? readIssuePage({view: "all", limit: 1}, signal, true).then(workspace => {
   if (signal.aborted) return;
   view.jumpData.page.milestones = workspace.milestones;
   context(workspace);
  }).catch(() => {}) : null;
  await metadata;
  if (runsError) throw runsError;
 };
}

function issueFields(issue, workspace, now) {
 const field = (key, ...content) => h("div", {class: "row", title: key}, h("span", {class: "field-key"}, key.toUpperCase()), h("span", {class: "field-value"}, ...content));
 const text = (value, className = "field-main") => h("span", {class: className, title: value}, value);
 const milestone = workspace?.milestones.find(item => item.id === (issue.milestone || issue.id)), code = issue.code;
 return h("div", {class: "issue-fields"},
  field("Milestone", milestone ? [h("a", {class: "field-main", href: "/issues?milestone=" + milestone.id, title: milestoneTitle(milestone, workspace.milestones)}, milestoneName(milestone, workspace.milestones)), h("span", {class: "issue-fit"}, milestone.counts ? h("span", {}, milestoneBar(milestone.counts), " " + milestoneCount(milestone.counts) + " done") : null, milestone.due ? text("due " + milestone.due) : null)] : text("No milestone")),
  field("Code", text((code.repo || issuePlace(issue)) + (code.branch ? " · branch " + refName(code.branch) : "")), h("span", {class: releasedText(issue) ? "release-version" : "issue-fit"}, code.delivery ? text("delivery " + code.delivery) : null)),
  field("Agent", holder(issue, now)),
  field("Labels", h("span", {class: "issue-fit labels"}, issueLabels(issue).length ? issueLabels(issue) : text("-"))));
}
function issueActivity(issue) {
 return h("section", {class: "issue-history", "aria-label": "Activity: status changes, notes, agents, runs"},
  h("h2", {class: "activity-title"}, "Activity: status changes, notes, agents, runs"),
  issue.activityRows.length ? h("div", {class: "issue-events"}, ...issue.activityRows.map(row => h(row.href ? "a" : "div", {class: "row issue-event", href: row.href,
   title: [fullTime(row.at), row.kind, row.what, row.agent?.name].filter(Boolean).join(" · ")},
   time(row.at), h("span", {class: "activity-name", title: row.what || row.kind}, (row.what || row.kind) + (row.calls !== null ? " · " + number(row.calls) + " calls" : "")), row.result ? workChip(row.result) : h("span")))) : h("p", {class: "activity-empty"}, "No activity recorded yet"));
}

function importedSource(issue) {
 if (!issue.imported) return document.createDocumentFragment();
 return h("section", {class: "imported-source"}, h("h3", {}, "Imported source"),
  h("p", {}, "Opened by " + (issue.author || "unknown") + " · ", time(issue.created_at)),
  (issue.closer || issue.source_closed_at) ? h("p", {}, "Original closer: " + (issue.closer || "unknown"), issue.source_closed_at ? [" · ", time(issue.source_closed_at)] : null) : null,
  h("h4", {}, "Source history"), h("ol", {}, (issue.history || []).map(entry => h("li", {},
   h("p", {}, entry.kind + " · " + (entry.author || "unknown") + " · ", time(entry.at)),
   entry.state ? h("p", {}, entry.state) : null, entry.text ? h("pre", {}, entry.text) : null))));
}

function onlineAgentRow(agent, now) {
 const label = agent.agent + (agent.host ? "@" + agent.host : ""), ids = agent.issues || [];
 const links = ids.length > 3 ? [number(ids.length) + " issues"] : ids.map(id => h("a", {href: "/issues/" + id}, "#" + id));
 const doing = agent.run_id ? h("a", {href: "/runs/" + encodeURIComponent(agent.run_id)}, agent.run_id.slice(0, 8) + " · " + agent.run_state + (agent.step ? " · " + agent.step : "")) : "idle for " + span(now - Date.parse(agent.last_seen));
 return h("div", {class: "row online-agent"},
  h("span", {class: "agent-identity", title: label + " · Last seen " + fullTime(agent.last_seen)}, vendorGlyph(agent.vendor), h("span", {}, label)),
  h("span", {class: "agent-issues", title: ids.map(id => "#" + id).join(", ")}, links),
  h("span", {class: "agent-doing", title: agent.run_id ? [agent.run_id, agent.run_state, agent.step].filter(Boolean).join(" · ") : doing}, doing),
  h("span", {class: "agent-seen"}, agent.run_id ? time(agent.last_seen, {"data-compact": "true"}, now) : null));
}
function agentsScreen(view) {
 const signal = view.controller.signal, heading = h("h1", {class: "agents-heading"}), list = h("div", {class: "agents-list"});
 main.append(h("a", {class: "back", href: "/issues"}, "< Issues"), h("section", {class: "list-panel agents-panel"}, heading, list));
 view.read = async () => {
  const page = await readIssuePage({limit: 1}, signal, true);
  if (signal.aborted) return;
  heading.replaceChildren(milestoneAgents(page.presence));
  list.replaceChildren(h("div", {class: "row head", "aria-hidden": "true"}, ["Agent", "Issues", "Current activity", "Last seen"].map(word => h("span", {}, word))),
   ...(page.agents?.rows || []).map(agent => onlineAgentRow(agent, Date.now())));
 };
}

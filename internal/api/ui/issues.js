"use strict";
// Read-only issue screens. Filters, search and paging live in the address.
const issueChoice = query => Object.fromEntries(["view", "query", "before", "after", "milestone", "milestones", "kind", "label", "repo", "priority", "milestone_state", "milestone_query", "milestone_before", "milestone_after"].map(key => [key, query.get(key)]));
const number = value => (value || 0).toLocaleString("en-US", {useGrouping: false});
function span(milliseconds, up) {
 const round = up ? Math.ceil : Math.floor, seconds = round(Math.max(0, milliseconds) / 1000);
 if (seconds < 60) return seconds + "s";
 if (seconds < 3600) return round(seconds / 60) + "m";
 return seconds < 172800 ? round(seconds / 3600) + "h" : round(seconds / 86400) + "d";
}
const issueStatusName = {review: "Review", idle: "Idle", working: "Working", blocked: "Blocked", merged: "Merged", backlog: "Backlog", released: "Merged", closed: "Closed"};
function workChip(word) { return h("span", {class: "state work " + word, title: statusGlossary[word === "released" ? "merged" : word] || issueStatusName[word] || word}, h("span", {class: "mark " + word, "aria-hidden": "true"}), h("span", {class: "status-word"}, issueStatusName[word] || word)); }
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
 const minutes = Math.ceil((Date.parse(lock.expires_at) - now) / 60000);
 const left = lock.run_id && lock.run_live ? "live run" : minutes > 0 ? minutes + "m left" : "";
 const age = span(now - Date.parse(lock.ended_at || lock.expires_at));
 const title = [live ? label : "was " + label + ", " + age, lock.account, ...(live ? ["unverified", lock.run_id, lock.run_state, left] : [])].filter(Boolean).join(" · ");
 const cell = h("span", {class: "agent holder" + (live ? "" : " muted"), title}, vendorGlyph(lock.vendor || "other"),
  h("span", {class: "holder-name"}, (live ? "" : "was ") + name,
   lock.host && (lock.agent || lock.owner) ? h("span", {class: "holder-host"}, "@" + lock.host) : null),
  h("span", {class: "holder-age muted"}, live ? (left ? " · " + left : "") : ", " + age));
 return cell;
}
// Measure rendered glyphs, so hidden hosts and ages take no room in the fit.
function fitIssueHolders(root) {
 for (const list of root.querySelectorAll(".issues")) {
  const narrow = innerWidth < 1440;
  list.classList.remove("labels-hidden", "title-room", "name-room", "agent-room", "agent-hidden");
  list.classList.toggle("repo-short", narrow);
  // Choose labels beside the existing 40ch title; memberships share the remaining text room.
  list.classList.add("fitting-labels");
  if ([...list.querySelectorAll(".issue-label")].some(label => {
   if (!label.checkVisibility()) return false;
   const box = label.getBoundingClientRect(), parent = label.parentElement.getBoundingClientRect();
   return box.left < parent.left - .5 || box.right > parent.right + .5 || box.bottom > parent.bottom + .5;
  })) list.classList.add("labels-hidden");
  list.classList.remove("fitting-labels");
  list.classList.add("title-room");
  const measure = document.createElement("canvas").getContext("2d");
  const squeezed = () => [...list.querySelectorAll(".issue-title .title")].some(title => {
   if (!title.checkVisibility() || title.scrollWidth <= title.clientWidth) return false;
   if (innerWidth >= 1280 && title.hasAttribute("data-short-title")) return true;
   measure.font = getComputedStyle(title).font;
   // Reserve room for the trailing truncation mark on phones.
   const minimum = innerWidth < 520 ? measure.measureText("0".repeat(18) + "\u2026").width : 16 * measure.measureText("0").width;
   return title.clientWidth < Math.min(title.scrollWidth, minimum);
  });
  const clipped = () => list.scrollWidth > list.clientWidth || [...list.querySelectorAll(".issue-title")].some(cell => cell.scrollWidth > cell.clientWidth) || squeezed();
  const cutTitle = () => [...list.querySelectorAll(".issue-title .title")].some(title => title.checkVisibility() && title.scrollWidth > title.clientWidth);
  // Below 1440px whole repository names are shown only when they cut no title.
  list.classList.remove("repo-short");
  if (narrow ? !cutTitle() && !clipped() : !clipped()) continue;
  list.classList.add("repo-short");
  if (!clipped()) continue;
  // An authored short name first takes the room of Last activity and labels.
  if (innerWidth >= 1280 && list.querySelector("[data-short-title]")) {
   list.classList.add("name-room");
   if (!clipped()) continue;
   list.classList.remove("name-room");
  }
  list.classList.add("agent-room");
  if (clipped()) list.classList.add("agent-hidden");
 }
}
const shortIssueRepo = repo => repo.split("/").at(-1);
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
 const repo = issue.repo ? shortIssueRepo(issue.repo) : "—";
 const agent = holder(issue, now);
 return h("a", {class: "row", href: "/issues/" + issue.id + back, "data-key": String(issue.id), title: [issue.title, issue.milestones?.length ? "Milestones: " + issue.milestones.map(id => "#" + id).join(", ") : null, agent.title].filter(Boolean).join(" · ")},
  h("span", {class: "issue-id"}, "#" + issue.id, h("span", {class: "issue-priority " + issue.priority, title: "Priority: " + issue.priority, role: "img", "aria-label": "Priority: " + issue.priority})),
  issueTitleCell(issue),
  h("span", {class: "place", title: issue.repo || "—"}, repo), view === "all" ? workChip(issue.state === "closed" ? "closed" : issue.status) : null,
  agent, touched(issue, now));
}
function issuePager(page, choice, label) {
 const href = (cursor, direction) => cursor ? "/issues?" + params({...choice, before: null, after: null, [direction]: cursor}) : null;
 return pager(pagePosition(page, page.issues.length), href(page.next_after, "after"), href(page.next_before, "before"), label);
}
function issuesScreen(view, id) {
 view.filter = null;
 if (id) return issueScreen(view, id);
 if (new URLSearchParams(location.search).get("agents") === "online") return agentsScreen(view);
 const signal = view.controller.signal, tabs = h("div"), scope = h("div", {class: "issue-scope"}), bottom = h("div"), region = h("div", {class: "issues"});
 const summary = h("div");
 const sidebar = h("aside", {class: "milestones", "aria-label": "Issue filters"});
 const picker = h("select", {class: "milestone-picker", hidden: "", "data-key": "milestone", "aria-label": "Milestone", onchange: () => navigate(picker.value)});
 const priorityPicker = h("select", {class: "milestone-picker priority-picker", "data-key": "priority", "aria-label": "Priority", onchange: () => navigate(priorityPicker.value)});
 paintPriorityPicker(priorityPicker, issueChoice(new URLSearchParams(location.search)));
 const bar = listFilterBar(view, tabs, "issues");
 const workspace = filterWorkspace(bar, [picker, priorityPicker, summary, region, bottom], sidebar, "issues-workspace");
 main.append(workspace);
 const reloadPanel = patch => {
  const query = new URLSearchParams(location.search), choice = {...issueChoice(query), ...patch, milestone_before: null, milestone_after: null};
  for (const key of ["milestone_query", "milestone_before", "milestone_after"]) { if (choice[key]) query.set(key, choice[key]); else query.delete(key); }
  history.replaceState(null, "", "/issues?" + query);
  for (const key of ["milestone_query", "milestone_before", "milestone_after"]) updateListLinks(key, choice[key], path => path === "/issues" || path.startsWith("/issues/"));
  clearTimeout(view.panelTimer);
  view.revision = (view.revision || 0) + 1; view.readController?.abort();
  view.panelTimer = setTimeout(() => { view.reading = null; refresh(view); }, 180);
 };
 signal.addEventListener("abort", () => clearTimeout(view.panelTimer), {once: true});
 view.requery = () => {
  if (view.listData) view.listData.choice.query = new URLSearchParams(location.search).get("query");
 };
 view.discovery = get("/api/repos?names_only=true", signal).catch(() => null);
 view.read = async () => {
  const readSignal = view.readController?.signal || signal;
  const revision = view.revision, query = new URLSearchParams(location.search), choice = issueChoice(query);
  if (signal.aborted || view.revision !== revision) return;
  const requested = issueViews.some(([key]) => key === choice.view) ? choice.view : null, initialState = issueViewState(requested || "all", choice);
  const initialRead = readIssuePage({...choice, view: requested || "all", state: initialState, limit: requested && !["all", "closed"].includes(requested) ? 1 : 50}, readSignal, true);
  const pageRead = requested && !["all", "closed"].includes(requested) ? readIssueView(choice, requested, readSignal) : null;
  const selected = selectedMilestones(choice);
  const summaryRead = selected.length === 1 ? readWorkspaceIssue(selected[0], readSignal) : null;
  const [initial, pendingPage, selectedIssue] = await Promise.all([initialRead, pageRead, summaryRead, view.discovery]);
  if (signal.aborted || view.revision !== revision) return;
  if (choice.milestones) {
   const canonical = new URL(milestoneSelection(choice, selectedMilestones(choice), initial.milestones), location.href);
   Object.assign(choice, issueChoice(canonical.searchParams), {before: choice.before, after: choice.after});
   for (const key of ["milestones", "milestone", "unassigned"]) { if (choice[key]) query.set(key, choice[key]); else query.delete(key); }
  }
  choice.view = requested || milestoneDefaultView(selectedIssue ? {...selectedIssue, counts: selectedIssue.milestone_summary?.counts} : initial.milestones?.find(item => String(item.id) === choice.milestone));
  query.delete("unassigned");
  query.set("view", choice.view);
  history.replaceState(null, "", "/issues?" + query);
  let page = ["all", "closed"].includes(choice.view) ? initial : pendingPage;
  if (!requested && choice.view === "closed") page = await readIssuePage({...choice, state: "closed", limit: 50}, readSignal, true);
  const metadata = !requested && choice.view === "closed" ? page : initial;
  page = {...page, selectedMilestone: selectedIssue ? {...selectedIssue, counts: selectedIssue.milestone_summary?.counts} : null, workspace: metadata.workspace, milestones: metadata.milestones, counts: metadata.counts, presence: initial.presence, delivery_incomplete: initial.delivery_incomplete || page.delivery_incomplete};
  if (signal.aborted || view.revision !== revision) return;
  const now = Date.now();
  view.listItems = page.issues;
  view.listData = {page, choice};
  replace(scope, [page.delivery_incomplete ? h("span", {class: "workspace-stat"}, "Delivery evidence unavailable") : null,
   ...["label", "repo"].filter(key => choice[key]).map(key => h("span", {class: "issue-filter", "data-filter": key}, key + " " + choice[key] + " · ", h("a", {href: issueViewURL(choice, {[key]: null})}, "Show all")))].filter(Boolean));
  if (scope.hasChildNodes()) main.insertBefore(scope, workspace); else scope.remove();
  replace(tabs, [issueViewTabs(page, choice)]);
  replace(bottom, [issuePager(page, choice, "Pages")]);
  const expanded = summary.querySelector(".milestone-summary")?.dataset.key === String(selectedIssue?.id) && summary.querySelector("details")?.open;
  replace(summary, [milestoneSummary(selectedIssue, expanded)].filter(Boolean));
  paintIssueFilters(sidebar, picker, priorityPicker, page, choice, reloadPanel);
  region.className = "issues lens-" + choice.view;
  replace(region, [h("div", {class: "row head", "aria-hidden": "true"}, issueViewColumns(choice.view).map(([text, name]) => h("span", {class: "column-heading " + name}, text))),
   ...page.issues.map(issue => issueRow(issue, location.search, now, choice.view)),
   ...(!page.issues.length ? [empty([choice.view === "working" ? "No issues are working here." : "No issues here."])] : [])]);
 };
}
function issueScreen(view, id) {
 const signal = view.controller.signal, region = h("div", {class: "issue"});
 main.append(h("a", {class: "back", href: "/issues" + location.search}, "< Issues"), region);
 view.read = async () => {
  const issue = await readWorkspaceIssue(id, signal);
  if (signal.aborted) return;
  if (!visibleIssue(issue)) { region.replaceChildren(empty(copy.filteredIssues)); return; }
  const now = Date.now(), query = new URLSearchParams(location.search), tab = ["description", "activity"].includes(query.get("tab")) ? query.get("tab") : "description";
  const memberships = await Promise.all((issue.milestones || []).map((id, index) => issue.milestone_summary?.id === id ? {...issue.milestone_summary, milestone_summary: issue.milestone_summary} : index < 20 ? readWorkspaceIssue(id, signal).catch(() => ({id})) : {id}));
  if (signal.aborted) return;
  const milestoneFacts = memberships.map(m => pageFact("Milestone", h("span", {class: "detail-milestone"},
   h("a", {href: "/issues?milestone=" + m.id, title: m.title}, m.title ? issueListTitle(m) : "Milestone #" + m.id), m.milestone_summary?.counts ? h("span", {}, milestoneCount(m.milestone_summary.counts)) : null)));
  if (!milestoneFacts.length) {
   const m = issue.milestone_summary;
   milestoneFacts.push(pageFact("Milestone", m ? h("span", {class: "detail-milestone"}, h("a", {href: "/issues?milestone=" + m.id, title: m.title}, issueListTitle(m)), m.counts ? milestoneCount(m.counts) : null) : issue.kind === "milestone" ? issue.title : "No milestone"));
  }
  const code = issue.code || {}, codeValue = h("span", {class: "issue-code"},
   h("span", {class: "code-repo", title: code.repo || issuePlace(issue)}, shortIssueRepo(code.repo || issuePlace(issue))),
   code.branch ? [" · ", h("a", {href: "/runs?" + params({repos: code.repo, ref: code.branch}), title: code.branch}, refName(code.branch))] : null);
  const tabs = viewTabs([["description", "Description"], ["activity", "Activity"]], tab,
   key => "/issues/" + issue.id + "?" + params({...Object.fromEntries(query), tab: key}), "Issue detail views", false, [], false);
  const body = h("div", {class: "issue-tab-body"});
  if (tab === "description") body.append(h("pre", {class: "issue-body"}, issue.body), ...(issue.work_status === "waiting" && issue.waiting_detail ? [h("pre", {class:"issue-body waiting-detail"}, issue.waiting_detail)] : []), importedSource(issue));
  else body.append(issueActivity(issue, query));
  region.replaceChildren(h("div", {class: "issue-head"}, h("h1", {title: issue.title}, "#" + issue.id + " " + issue.title)),
   h("div", {class: "workspace pages-workspace issue-detail-workspace"}, h("div", {class: "issue-list list-panel"}, tabs, body),
    pageSide("This issue", [pageFact("Priority", issue.priority), pageFact("Status", workChip(issue.state === "closed" ? "closed" : issue.status)),
     issue.work_status === "waiting" ? h("p", {class:"fact-reason"}, issue.waiting_reason || "no reason given") : null,
     issue.short_title && issue.short_title !== issue.title ? pageFact("Short title", h("span", {class: "short-title"}, issue.short_title)) : null,
     pageFact("Agent", issueAgentFact(issue, now)), ...issueBookingFacts(issue), ...milestoneFacts,
     issue.milestone_summary_reason ? h("p", {class:"fact-reason"}, issue.milestone_summary_reason) : null,
     pageFact("Code", codeValue),
     code.delivery ? pageFact("Delivery", h("span", {class: releasedText(issue) ? "release-version" : "delivery"}, code.delivery)) : null,
     pageFact("Labels", h("span", {class: "labels"}, issueLabels(issue).length ? issueLabels(issue) : "-")),
     pageFact("Source", (issue.kind === "ci" ? "CI" : issue.kind) + ", " + issue.occurrences + (issue.occurrences === 1 ? " occurrence" : " occurrences")),
     pageFact("Created", time(issue.created_at)), pageFact("Updated", time(issue.updated_at))])));
 };
}

function issueAgentFact(issue, now) {
 const agent = holder(issue, now);
 const presence = workspaceAgents(issue.agents);
 return presence?.online ? [agent, h("span", {title: agentVendors(presence)}, " · " + countText(presence.online, "agent") + " online")] : agent;
}

function issueBookingFacts(issue) {
 return (issue.agents?.rows || []).map(agent => {
  const label = agent.agent + (agent.host ? "@" + agent.host : "");
  return pageFact("", h("span", {class: "issue-booking-label", title: label}, label));
 });
}

function issueActivity(issue, query) {
 const total = issue.activityRows.length, size = 20;
 const page = Math.min(Math.max(1, Math.floor(Number(query.get("activity_page"))) || 1), Math.max(1, Math.ceil(total / size)));
 const offset = (page - 1) * size, rows = issue.activityRows.slice(offset, offset + size);
 const url = page => "/issues/" + issue.id + "?" + params({...Object.fromEntries(query), tab: "activity", activity_page: page});
 const capped = total === issueActivityLimit, last = offset + rows.length >= total, terminal = capped && last;
 const branch = issue.repo && issue.branch ? "/runs?" + params({repos: issue.repo, ref: issue.branch}) : null;
 const older = terminal ? branch : last ? null : url(page + 1);
 const olderLabel = terminal ? branch ? "Branch runs" : "Window end" : "Older >";
 return h("section", {class: "issue-history", "aria-label": "Activity"},
  rows.length ? h("div", {class: "issue-events"}, ...rows.map(row => h(row.href ? "a" : "div", {class: "row issue-event", "data-kind": row.kind, href: row.href,
   title: [fullTime(row.at), row.kind === "holder" ? null : row.kind, row.what, row.agent?.name].filter(Boolean).join(" · ")},
   time(row.at), h("span", {class: "activity-name", title: row.what || row.kind}, (row.what || row.kind) + (row.calls !== null ? " · " + countText(row.calls, "call") : "")), row.result ? workChip(row.result) : h("span")))) : h("p", {class: "activity-empty"}, "No activity recorded yet"),
  pager((total ? number(offset + 1) + "-" + number(offset + rows.length) : "0") + " of " + (capped ? "latest " : "") + number(total), page > 1 ? url(page - 1) : null, older, "Activity pages", ["Newer", olderLabel.replace(/ >$/, "")], terminal ? null : "ArrowRight"));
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
 const doing = agent.last_action ? agent.last_action.operation + " " + span(now - Date.parse(agent.last_action.at)) : "";
 return h("div", {class: "row online-agent", title: agent.started_at ? fullTime(agent.started_at) : null},
  h("span", {class: "agent-identity", title: label + " · unverified"}, vendorGlyph(agent.vendor), h("span", {}, label)),
  h("span", {class: "agent-issues", title: ids.map(id => "#" + id).join(", ")}, links),
  h("span", {class: "agent-doing", title: doing}, doing),
  h("span", {class: "agent-state"}, agent.state));
}
function agentsScreen(view) {
 const signal = view.controller.signal, tabs = h("div"), list = h("div", {class: "agents-list"});
 main.append(h("a", {class: "back", href: "/issues"}, "< Issues"), h("section", {class: "list-panel agents-panel"}, tabs, list));
 view.read = async () => {
  const page = await readIssuePage({limit: 1}, signal, true);
  if (signal.aborted) return;
  tabs.replaceChildren(issueViewTabs(page, {view: "agents"}));
  const agents = page.agents?.rows || [], rows = [], now = Date.now();
  for (let offset = 0; offset < agents.length; offset += 50) {
   if (signal.aborted) return;
   rows.push(...agents.slice(offset, offset + 50).map(agent => onlineAgentRow(agent, now)));
   if (offset + 50 < agents.length) await new Promise(requestAnimationFrame);
   if (signal.aborted) return;
  }
  list.replaceChildren(h("div", {class: "row head", "aria-hidden": "true"}, ["Agent", "Issues", "Last action", "State"].map(word => h("span", {}, word))), ...rows);
 };
}

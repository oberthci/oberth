"use strict";
// Translate issue facts at the HTTP boundary. Missing evidence stays absent.
const issueListTitle = issue => issue.short_title || issue.title;
const vendorName = {claude: "Claude", chatgpt: "ChatGPT", gemini: "Gemini", other: "Other"};
function workspaceAgent(value) {
 if (!value) return null;
 const vendor = value.vendor;
 return {vendor: vendorName[vendor] ? vendor : "other", host: value.host || value.owner || "-", name: value.owner || "", mask: value.account || "", online: value.online};
}
function releaseVersion(tag) { return tag.replace(/^refs\/tags\//, ""); }
function releasedText(issue) { return issue.delivery === "released" && issue.released_in ? "released " + releaseVersion(issue.released_in) : null; }
function workspaceIssue(issue) {
 const activity = (issue.activity || []).slice(0, issueActivityLimit), presence = activity.find(row => row.kind === "mcp" && row.actor === issue.lock?.owner);
 const assignment = workspaceAgent(issue.lock);
 if (assignment && presence) assignment.online = presence.status === "online";
 return {...issue, assignment,
  code: {repo: issue.repo, branch: issue.branch, delivery: ["merged", "released"].includes(issue.delivery) ? releasedText(issue) || issue.delivery : null},
  status: issue.view,
  activityRows: activity.map(row => ({at: row.time, kind: row.kind, what: row.kind === "mcp" ? "last call" : (row.kind === "holder" ? row.summary.replace(/^[^:]+:/, "Agent:") : row.summary) + (row.release_tag && row.summary === "Released; issue closed" ? " · " + releaseVersion(row.release_tag) : ""), result: row.status,
   agent: row.actor ? row.actor === issue.lock?.owner ? assignment : workspaceAgent({owner: row.actor}) : null,
   calls: row.kind === "mcp" ? row.calls : null, href: row.run_id ? "/runs/" + encodeURIComponent(row.run_id) : null}))};
}
function workspaceAgents(agents) {
 if (!agents) return null;
 const vendors = {};
 for (const [vendor, count] of Object.entries(agents.by_vendor || {})) {
  const key = workspaceAgent({vendor}).vendor; vendors[key] = (vendors[key] || 0) + count;
 }
 const unknown = agents.count - Object.values(vendors).reduce((sum, count) => sum + count, 0);
 if (unknown > 0) vendors.other = (vendors.other || 0) + unknown;
 return {online: agents.count, vendors};
}
async function readWorkspaceIssue(id, signal) { return workspaceIssue(await get("/api/issues/" + encodeURIComponent(id) + "?activity=all", signal)); }

const issueListPageSize = 50;
const openIssueLimit = 200;
const openIssueOrder = ["in-progress", "idle", "todo"];
const issueListStates = {working: "in-progress", idle: "idle", review: "idle", blocked: "idle", merged: "idle", backlog: "todo", closed: "closed"};
function listIssue(issue) {
 const view = issueListStates[issue.view] || "todo", worker = issue.last_worker || issue.lock;
 const started = Date.parse(worker?.acquired_at), expiry = Date.parse(worker?.expires_at);
 const left = worker?.ended_at || (expiry <= Date.now() ? worker.expires_at : issue.updated_at);
 const worked = (Date.parse(left) - started) / 1000;
 return {...issue, view, agent: worker?.agent || worker?.owner, host: worker?.host, closed_by: issue.closer,
  lease_expires_at: issue.lock?.expires_at, lease_seconds: (Date.parse(issue.lock?.expires_at) - Date.parse(issue.lock?.acquired_at)) / 1000,
  worked_seconds: view === "idle" && worked >= 0 ? worked : undefined, idle_since: view === "idle" && worker ? left : null};
}
function issuePrioritiesFor(query) {
 return query.fields.has("pri") ? new Set(query.values("pri").flatMap(value => value.split(","))) : new Set(priorityNames);
}
function issueMilestoneIDs(query) {
 return query.values("milestone").flatMap(value => value === "none" ? [0] : /^[1-9]\d*$/.test(value) && Number.isSafeInteger(Number(value)) ? [Number(value)] : []);
}
function facetSuggestions(issues) {
 const labels = new Map(), agents = new Set(), repos = new Set();
 for (const issue of issues) {
  for (const label of issue.labels || []) labels.set(label, (labels.get(label) || 0) + 1);
  if (issue.agent) agents.add(issue.agent);
  if (issue.repo) repos.add(issue.repo);
 }
 return {labels: [...labels.keys()].sort((a, b) => labels.get(b) - labels.get(a) || a.localeCompare(b)).slice(0, 8),
  agents: [...agents].sort(), repos: [...repos].sort()};
}
function issueMemberships(issue, parents) {
 if (!issue.milestones?.length) return new Set([0]);
 return new Set(issue.milestones.flatMap(id => parents.has(id) && parents.get(id) ? [id, parents.get(id)] : [id]));
}
function issueBrowserPage(open, query, cursor, parents, panel) {
 const values = query.values, priorities = issuePrioritiesFor(query), selection = issueMilestoneIDs(query);
 const scoped = open.issues.filter(issue => {
  const identity = [issue.agent, issue.host].filter(Boolean).join("@").toLowerCase();
  const repo = issue.repo?.toLowerCase();
  return values("agent").every(agent => identity.includes(agent)) &&
   values("label").every(label => issue.labels?.some(value => value.toLowerCase().includes(label))) &&
   values("repo").every(name => repo && (name === repo || name === shortIssueRepo(repo)));
 });
 const viewMatches = issue => query.view === "open" || query.view === issue.view;
 const views = {open: 0, "in-progress": 0, idle: 0, todo: 0, backlog: 0, closed: open.closed};
 const counts = {high: 0, medium: 0, low: 0}, milestoneCounts = new Map(), matches = [];
 for (const issue of scoped) {
  const memberships = issueMemberships(issue, parents);
  if (viewMatches(issue) && priorities.has(issue.priority)) {
   for (const id of memberships) milestoneCounts.set(id, (milestoneCounts.get(id) || 0) + 1);
  }
  if (values("milestone").length && !selection.some(id => memberships.has(id))) continue;
  if (query.view === "backlog" || viewMatches(issue)) counts[issue.priority]++;
  if (!priorities.has(issue.priority)) continue;
  views.open++; views[issue.view]++;
  if (viewMatches(issue)) matches.push(issue);
 }
 matches.sort((a, b) => openIssueOrder.indexOf(a.view) - openIssueOrder.indexOf(b.view) ||
  priorityNames.indexOf(a.priority) - priorityNames.indexOf(b.priority) ||
  Date.parse(b.updated_at) - Date.parse(a.updated_at) || b.id - a.id);
 const requested = Number(cursor.before ?? cursor.after ?? 0);
 const offset = Math.min(requested, Math.max(0, Math.floor((matches.length - 1) / issueListPageSize) * issueListPageSize));
 const next = offset + issueListPageSize;
 return {issues: matches.slice(offset, next), offset, total: matches.length,
  next_before: next < matches.length ? next : null, next_after: offset ? String(offset - issueListPageSize) : null,
  listLimit: open.total > openIssueLimit ? {size: openIssueLimit, total: open.total} : null,
  counts: {views, priorities: counts}, suggestions: open.suggestions, unassigned_count: milestoneCounts.get(0) || 0,
  ...milestoneListPage(panel, item => milestoneCounts.get(item.id) || 0)};
}
function milestoneListPage(panel, numberFor) {
 return {milestones: (panel.milestones || []).map(item => ({id: item.id, title: item.title, short_title: item.short_title,
  parent: item.milestones?.[0], done: item.counts?.closed || 0, total: (item.counts?.open || 0) + (item.counts?.closed || 0),
  count: numberFor(item)})), milestones_offset: panel.offset, milestones_total: panel.total,
  milestone_next_before: panel.before, milestone_next_after: panel.after};
}
async function loadOpenIssues(args, workspace, signal) {
 const first = await readList("issues", {...args, ...workspace, view: "all", limit: issueListPageSize}, signal);
 const issues = new Map((first.issues || []).map(issue => [issue.id, listIssue(issue)]));
 for (let cursor = first.next_before, pages = 1; cursor && pages < openIssueLimit / issueListPageSize; pages++) {
  signal.throwIfAborted();
  const more = await readList("issues", {...args, view: "all", limit: issueListPageSize, before: cursor}, signal);
  for (const issue of more.issues || []) issues.set(issue.id, listIssue(issue));
  cursor = more.next_before;
 }
 const rows = [...issues.values()];
 return {issues: rows, total: first.total, closed: first.counts?.closed || 0, suggestions: facetSuggestions(rows), workspace: first.workspace};
}
async function readClosedIssues(args, workspace, query, cursor, signal) {
 const priorities = issuePrioritiesFor(query), priority = priorityNames.filter(value => priorities.has(value)).join(",");
 const ignored = [query.values("agent").length ? "agent:" : null, query.values("label").length > 1 ? "extra label:" : null,
  query.values("repo").length > 1 ? "extra repo:" : null].filter(Boolean);
 const result = await readList("issues", {...args, ...workspace, view: "closed", state: "closed", limit: issueListPageSize,
  before: cursor.before, after: cursor.after, priority: priority || null, milestones: issueMilestoneIDs(query),
  label: query.values("label").at(-1), repo: query.values("repo").at(-1)}, signal);
 return {issues: priority ? (result.issues || []).map(listIssue) : [], offset: result.offset,
  total: priority ? result.total : 0, next_before: priority ? result.next_before : null, next_after: priority ? result.next_after : null,
  counts: result.counts || {}, panel: result.workspace || {},
  listNote: ignored.length ? "Closed cannot filter by " + ignored.join(", ") + "." : ""};
}
function issueListReader() {
 let open, panel, scope, hierarchy = new Map(), missing = new Set();
 async function read(query, cursor, selected, signal) {
  const cached = entry => entry?.ready || (entry && !entry.signal.aborted);
  const entry = (key, pending) => {
   const value = {key, signal};
   value.result = pending.then(result => { value.ready = true; return result; });
   return value;
  };
  const upstreams = listScope(query, selected);
  if (scope !== upstreams) { scope = upstreams; hierarchy.clear(); missing.clear(); }
  const args = {upstreams, query: query.text.join(" ") || null};
  const workspace = {workspace: true, milestone_limit: 20,
   milestone_state: query.values("milestones").includes("closed") ? "closed" : "open",
   milestone_before: cursor.milestone_before, milestone_after: cursor.milestone_after};
  const key = JSON.stringify(args), panelKey = JSON.stringify([args, workspace]);
  // The first open read also supplies the rail. Later cursor reads omit it.
  const first = open?.key !== key || !cached(open);
  if (first) open = entry(key, loadOpenIssues(args, workspace, signal));
  const readOpen = open;
  if (first) panel = entry(panelKey, open.result.then(page => page.workspace || {}));
  else if (panel?.key !== panelKey || !cached(panel)) {
   panel = entry(panelKey, readList("issues", {...args, ...workspace, view: "all", limit: 1}, signal).then(page => page.workspace || {}));
  }
  const readPanel = panel;
  try {
   const closed = query.view === "closed" ? readClosedIssues(args, workspace, query, cursor, signal) : null;
   const [snapshot, milestones, closedPage] = await Promise.all([readOpen.result, readPanel.result, closed]);
   signal.throwIfAborted();
   for (const item of milestones.milestones || []) hierarchy.set(item.id, item.milestones?.[0]);
   if (!closedPage && (issueMilestoneIDs(query).some(Boolean) || milestones.milestones?.some(item => !item.milestones?.length))) {
    const unknown = new Set(snapshot.issues.flatMap(issue => issue.milestones || []).filter(id => !hierarchy.has(id) && !missing.has(id)));
    if (unknown.size) {
     for (let before; unknown.size; ) {
      const directory = await readList("issues", {upstreams, view: "all", state: "all", kind: "milestone", limit: 50, before}, signal);
      signal.throwIfAborted();
      for (const item of directory.issues || []) { hierarchy.set(item.id, item.milestones?.[0]); unknown.delete(item.id); }
      before = directory.next_before;
      if (!before) { for (const id of unknown) missing.add(id); break; }
     }
    }
   }
   const page = issueBrowserPage(snapshot, query, cursor, hierarchy, milestones);
   if (!closedPage) return page;
   return {...page, ...closedPage, listLimit: null,
    counts: {views: {...page.counts.views, closed: closedPage.total}, priorities: closedPage.counts},
    unassigned_count: closedPage.panel.unassigned?.closed || 0,
    ...milestoneListPage(closedPage.panel, item => item.counts?.closed || 0)};
  } catch (error) {
   if (open === readOpen) open = null;
   if (panel === readPanel) panel = null;
   throw error;
  }
 }
 return {read, invalidate(events) {
  open = null; panel = null;
  if (!events || events.some(event => hierarchy.has(event.issue_id))) { hierarchy.clear(); missing.clear(); }
 }};
}

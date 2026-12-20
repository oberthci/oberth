"use strict";
// Translate issue facts at the HTTP boundary. Missing evidence stays absent.
const issueListTitle = issue => issue.short_title || issue.title;
const issueReleased = "Released; issue closed";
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
  status: issueDisplayState(issue),
  activityRows: activity.map(row => ({at: row.time, kind: row.kind, what: row.kind === "mcp" ? "last call" : (row.kind === "holder" ? row.summary.replace(/^[^:]+:/, "Agent:") : row.summary) + (row.release_tag && row.summary === issueReleased ? " · " + releaseVersion(row.release_tag) : ""), result: row.summary === issueReleased ? "closed" : row.status,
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
const issueListStates = {working: "in-progress", review: "idle", waiting: "idle", blocked: "idle", merged: "idle", backlog: "todo"};
const currentIssueState = view => Object.hasOwn(issueListStates, view) ? issueListStates[view] : view;
const issueDisplayState = issue => {
 const state = issue.state === "closed" ? "closed" : currentIssueState(issue.view);
 return Object.hasOwn(issueBadges, state) ? state : "todo";
};
function issueLeaseEnd(worker, now) {
 const expiry = Date.parse(worker?.expires_at), ended = worker?.ended_at;
 return expiry <= (ended ? Date.parse(ended) : now) ? worker.expires_at : ended;
}
function listIssue(issue) {
 const view = issueDisplayState(issue), worker = issue.last_worker || issue.lock;
 const started = Date.parse(worker?.acquired_at);
 const left = issueLeaseEnd(worker, Date.now()) || issue.updated_at;
 const worked = (Date.parse(left) - started) / 1000;
 return {...issue, view, agent: worker?.agent || worker?.owner, host: worker?.host,
  leaseExpiresAt: issue.lock?.expires_at, leaseSeconds: (Date.parse(issue.lock?.expires_at) - Date.parse(issue.lock?.acquired_at)) / 1000,
  workedSeconds: view === "idle" && worked >= 0 ? worked : undefined, idleSince: view === "idle" && worker ? left : null};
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
  const repo = issue.repo;
  return values("agent").every(agent => identity.includes(agent)) &&
   values("label").every(label => issue.labels?.some(value => value.toLowerCase().includes(label))) &&
   values("repo").every(name => repo && matchesRepository(name, repo));
 });
 const viewMatches = issue => query.view === "open" || query.view === issue.view;
 const views = {open: 0, "in-progress": 0, idle: 0, todo: 0, backlog: 0, closed: 0};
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
 const recent = query.view === "idle" ? issue => Date.parse(issue.idleSince) || 0 : issue => Date.parse(issue.updated_at);
 matches.sort((a, b) => openIssueOrder.indexOf(a.view) - openIssueOrder.indexOf(b.view) ||
  priorityNames.indexOf(a.priority) - priorityNames.indexOf(b.priority) ||
  recent(b) - recent(a) || b.id - a.id);
 const requested = Number(cursor.before ?? cursor.after ?? 0);
 const offset = Math.min(requested, Math.max(0, Math.floor((matches.length - 1) / issueListPageSize) * issueListPageSize));
 const next = offset + issueListPageSize;
 return {issues: matches.slice(offset, next), offset, total: matches.length,
  next_before: next < matches.length ? next : null, next_after: offset ? String(offset - issueListPageSize) : null,
  listLimit: open.total > openIssueLimit ? {size: openIssueLimit, total: open.total} : null,
  counts: {views, priorities: counts}, suggestions: open.suggestions, unassignedCount: milestoneCounts.get(0) || 0,
  ...milestoneListPage(panel, item => milestoneCounts.get(item.id) || 0)};
}
function milestoneListPage(panel, numberFor) {
 return {milestones: (panel.milestones || []).map(item => ({id: item.id, title: item.title, short_title: item.short_title,
  parent: item.milestones?.[0], done: item.counts?.closed || 0, total: (item.counts?.open || 0) + (item.counts?.closed || 0),
  count: numberFor(item)})), milestonesOffset: panel.offset, milestonesTotal: panel.total,
  milestoneNextBefore: panel.before, milestoneNextAfter: panel.after};
}
async function loadOpenIssues(args, workspace, signal) {
 const first = await readList("/api/issues", {...args, ...workspace, view: "all", limit: issueListPageSize}, signal);
 const issues = new Map((first.issues || []).map(issue => [issue.id, listIssue(issue)]));
 for (let cursor = first.next_before, pages = 1; cursor && pages < openIssueLimit / issueListPageSize; pages++) {
  signal.throwIfAborted();
  const more = await readList("/api/issues", {...args, view: "all", limit: issueListPageSize, before: cursor}, signal);
  for (const issue of more.issues || []) issues.set(issue.id, listIssue(issue));
  cursor = more.next_before;
 }
 const rows = [...issues.values()];
 return {issues: rows, total: first.total, suggestions: facetSuggestions(rows), workspace: first.workspace};
}
function closedIssueFilters(args, query) {
 const priorities = issuePrioritiesFor(query);
 return {...args, view: "closed", state: "closed", priority: priorityNames.filter(value => priorities.has(value)).join(","),
  milestones: issueMilestoneIDs(query), label: query.values("label").at(-1)};
}
const noClosedRows = {issues: [], total: 0, offset: 0};
async function readClosedPage(filters, signal) {
 try { return await readList("/api/issues", filters, signal); }
 catch (error) {
  if (filters.repo && error.status === 404) return null;
  throw error;
 }
}
async function readClosedRepo(filters, signal) {
 const base = {...filters, milestone_limit: 50, milestone_before: null, milestone_after: null};
 const page = await readClosedPage(base, signal);
 if (!page?.workspace?.before) return page;
 const milestones = new Map((page.workspace.milestones || []).map(item => [item.id, item]));
 const seen = new Set();
 for (let before = page.workspace.before; before && !seen.has(before);) {
  seen.add(before);
  const next = await readClosedPage({...base, limit: 1, before: null, after: null, milestone_before: before}, signal);
  for (const item of next?.workspace?.milestones || []) milestones.set(item.id, item);
  before = next?.workspace?.before;
 }
 return {...page, workspace: {...page.workspace, milestones: [...milestones.values()]}};
}
function mergeClosedMilestones(pages, workspace) {
 const all = new Map();
 let unassigned = 0;
 for (const page of pages) {
  unassigned += page.workspace?.unassigned?.closed || 0;
  for (const item of page.workspace?.milestones || []) {
   const previous = all.get(item.id)?.counts;
   all.set(item.id, {...item, counts: {
    open: (previous?.open || 0) + (item.counts?.open || 0),
    closed: (previous?.closed || 0) + (item.counts?.closed || 0)
   }});
  }
 }
 const ordered = [...all.values()].sort((a, b) => Number(!a.due) - Number(!b.due) ||
  (a.due || "").localeCompare(b.due || "") || b.counts.open - a.counts.open || b.id - a.id);
 const cursor = workspace.milestone_before || workspace.milestone_after;
 const position = cursor ? ordered.findIndex(item => item.id === Number(cursor)) : -1;
 if (cursor && position < 0) return {total: ordered.length, milestones: [], unassigned: {closed: unassigned}};
 const size = workspace.milestone_limit;
 const start = workspace.milestone_after ? Math.max(0, position - size) : position + 1;
 const end = workspace.milestone_after ? position : start + size;
 const milestones = ordered.slice(start, end);
 return {milestones, offset: start, total: ordered.length, unassigned: {closed: unassigned},
  before: end < ordered.length ? milestones.at(-1)?.id : null, after: start ? milestones[0]?.id : null};
}
function mergeClosedIssuePages(pages, cursor, workspace) {
 // The released API pages by descending issue ID. Each per-repo read has
 // enough rows to choose one global page, including when paging back.
 const rows = pages.flatMap(page => page.issues || []).sort((a, b) => b.id - a.id);
 const issues = cursor.after ? rows.slice(-issueListPageSize) : rows.slice(0, issueListPageSize);
 const total = pages.reduce((sum, page) => sum + page.total, 0);
 const skipped = issues.length ? rows.findIndex(issue => issue.id === issues[0].id) : 0;
 const offset = pages.reduce((sum, page) => sum + page.offset, skipped);
 return {issues, total, offset, next_before: offset + issues.length < total ? issues.at(-1)?.id : null,
  next_after: offset ? issues[0]?.id : null, workspace: mergeClosedMilestones(pages, workspace)};
}
async function readClosedIssues(filters, workspace, query, cursor, signal, repos) {
 const ignored = [query.values("agent").length ? "Agent filtering" : null, query.values("label").length > 1 ? "multiple label filters" : null,
  query.values("repo").length > 1 ? "multiple repository filters" : null].filter(Boolean);
 const base = {...filters, ...workspace, limit: issueListPageSize, before: cursor.before, after: cursor.after};
 const readRepo = repos.length > 1 ? readClosedRepo : readClosedPage;
 const pages = await Promise.all(repos.map(repo => readRepo({...base, repo}, signal)));
 const available = pages.filter(Boolean);
 if (!available.length) return {...noClosedRows, emptyText: emptyRepositoryList("issues", query.values("repo").at(-1))};
 const result = repos.length === 1 ? available[0] : mergeClosedIssuePages(available, cursor, workspace);
 return {...result, issues: (result.issues || []).map(listIssue), panel: result.workspace || {},
  listNote: ignored.length ? "Unavailable for Closed: " + ignored.join(", ") + "." : ""};
}
function issueListReader(catalog) {
 let open, panel, closedCount, scope, hierarchy = new Map(), missing = new Set();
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
   panel = entry(panelKey, readList("/api/issues", {...args, ...workspace, view: "all", limit: 1}, signal).then(page => page.workspace || {}));
  }
  const readPanel = panel;
  let readCount;
  try {
   // Reuse the open snapshot while resolving the Closed transport's single-repo selector.
   const resolveClosed = async () => {
    const filters = closedIssueFilters(args, query), repo = query.values("repo").at(-1);
    if (!filters.priority) return {filters, repos: [], count: 0};
    if (repo === undefined) return {filters, repos: [undefined]};
    const {names, unknown} = await repositorySelection([repo], catalog, upstreams);
    return {filters, repos: names, count: unknown === undefined ? undefined : 0, unknown};
   };
   const selection = resolveClosed();
   const closed = query.view === "closed" ? selection.then(({filters, repos, unknown}) => {
    signal.throwIfAborted();
    if (repos.length) return readClosedIssues(filters, workspace, query, cursor, signal, repos);
    return {...noClosedRows, emptyText: unknown === undefined ? undefined : emptyRepositoryList("issues", unknown)};
   }) : null;
   const [snapshot, milestones, {filters, repos, count}, closedPage] = await Promise.all([readOpen.result, readPanel.result, selection, closed]);
   signal.throwIfAborted();
   const countKey = JSON.stringify([filters, repos]);
   readCount = closedCount;
   if (!closedPage && count === undefined && repos.length === 1 && (readCount?.key !== countKey || !cached(readCount))) {
    const total = readClosedPage({...filters, repo: repos[0], limit: 1}, signal).then(page => page?.total ?? 0, error => {
     if (error.status === 400) return 0;
     throw error;
    });
    readCount = entry(countKey, total);
    if (open === readOpen) closedCount = readCount;
   }
   const totalClosed = closedPage?.total ?? count ?? (readCount?.key === countKey ? await readCount.result : null);
   signal.throwIfAborted();
   for (const item of milestones.milestones || []) hierarchy.set(item.id, item.milestones?.[0]);
   if (!closedPage && (issueMilestoneIDs(query).some(Boolean) || milestones.milestones?.some(item => !item.milestones?.length))) {
    const unknown = new Set(snapshot.issues.flatMap(issue => issue.milestones || []).filter(id => !hierarchy.has(id) && !missing.has(id)));
    if (unknown.size) {
     for (let before; unknown.size; ) {
      const directory = await readList("/api/issues", {upstreams, view: "all", state: "all", kind: "milestone", limit: 50, before}, signal);
      signal.throwIfAborted();
      for (const item of directory.issues || []) { hierarchy.set(item.id, item.milestones?.[0]); unknown.delete(item.id); }
      before = directory.next_before;
      if (!before) { for (const id of unknown) missing.add(id); break; }
     }
    }
   }
   const page = issueBrowserPage(snapshot, query, cursor, hierarchy, milestones);
   page.counts.views.closed = totalClosed;
   if (!closedPage) return page;
   if (open === readOpen) closedCount = entry(countKey, Promise.resolve(closedPage.total));
   const closedPanel = closedPage.panel || milestones;
   return {...page, ...closedPage, listLimit: null,
    counts: {views: page.counts.views},
    unassignedCount: closedPage.panel?.unassigned?.closed || 0,
    ...milestoneListPage(closedPanel, item => closedPage.panel ? item.counts?.closed || 0 : 0)};
  } catch (error) {
   if (open === readOpen) open = null;
   if (panel === readPanel) panel = null;
   if (closedCount === readCount) closedCount = null;
   throw error;
  }
 }
 return {read, invalidate(events) {
  open = null; panel = null; closedCount = null;
  if (!events || events.some(event => hierarchy.has(event.issue_id))) { hierarchy.clear(); missing.clear(); }
 }};
}

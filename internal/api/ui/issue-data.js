"use strict";
// One boundary for the integrated wire format: lock identity, delivery,
// issue-list presence and read-time activity. Missing evidence stays absent.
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
 return {...issue, assignment, stale: issue.view ? issue.view === "idle" : issue.stale,
  code: {repo: issue.repo, branch: issue.branch, delivery: ["landed", "released"].includes(issue.delivery) ? releasedText(issue) || issue.delivery : null},
  status: issue.view || (["landed", "released"].includes(issue.delivery) ? issue.delivery : issue.work_status || "todo"),
  activityRows: activity.map(row => ({at: row.time, kind: row.kind, what: row.kind === "mcp" ? "last call" : (row.kind === "holder" ? row.summary.replace(/^[^:]+:/, "Agent:") : row.summary) + (row.release_tag && row.summary === "Released; issue closed" ? " · " + releaseVersion(row.release_tag) : ""), result: row.status,
   agent: row.actor ? row.actor === issue.lock?.owner ? assignment : workspaceAgent({owner: row.actor}) : null,
   calls: row.kind === "mcp" ? row.calls : null, href: row.run_id ? "/runs/" + encodeURIComponent(row.run_id) : null}))};
}
function workspacePage(page) {
 const workspace = page.workspace || {};
 return {...page, issues: (page.issues || []).map(workspaceIssue), counts: page.counts || {},
  milestones: workspace.milestones || [], unassigned: workspace.unassigned,
  presence: workspaceAgents(page.agents)};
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
async function readIssuePage(choice, signal, workspace = false) {
 if (choice.milestones) {
  // Read one bounded page per disjoint scope; no unbounded all-issues download.
  const pages = await Promise.all(selectedMilestones(choice).map((id, index) => readIssuePage({...choice, milestones: null, milestone: id === "none" ? null : id, unassigned: id === "none" ? "true" : null}, signal, workspace && index === 0)));
  const limit = choice.limit || 50, all = pages.flatMap(page => page.issues).sort((a, b) => b.id - a.id);
  const issues = choice.after ? all.slice(-limit) : all.slice(0, limit), first = issues[0]?.id;
  const total = pages.reduce((sum, page) => sum + page.total, 0), offset = pages.reduce((sum, page) => sum + page.offset + page.issues.filter(issue => issue.id > first).length, 0);
  const counts = {};
  for (const page of pages) for (const [key, value] of Object.entries(page.counts)) {
   if (key === "views") { counts.views ||= {}; for (const [view, count] of Object.entries(value)) counts.views[view] = (counts.views[view] || 0) + count; }
   else if (value === null || counts[key] === null) counts[key] = null;
   else if (typeof value === "number") counts[key] = (counts[key] || 0) + value;
   else if (typeof value === "boolean") counts[key] ||= value;
  }
  return {...pages[0], issues, counts, total, offset, delivery_incomplete: pages.some(page => page.delivery_incomplete),
   next_after: issues.length && offset ? first : 0, next_before: issues.length && offset + issues.length < total ? issues.at(-1).id : 0};
 }
 const query = {...choice, workspace};
 delete query.returnView;
 delete query.hideIdle;
 return workspacePage(await upstreamIssues(query, signal));
}
async function readWorkspaceIssue(id, signal) { return workspaceIssue(await get("/api/issues/" + encodeURIComponent(id) + "?activity=all", signal)); }

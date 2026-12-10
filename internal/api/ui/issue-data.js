"use strict";
// One boundary for the integrated wire format: lock identity, delivery,
// issue-list presence and read-time activity. Missing evidence stays absent.
const vendorName = {claude: "Claude", chatgpt: "ChatGPT", gemini: "Gemini", other: "Other"};
function workspaceAgent(value) {
 if (!value) return null;
 const vendor = value.vendor;
 return {vendor: vendorName[vendor] ? vendor : "other", host: value.host || value.owner || "-", name: value.owner || "", mask: value.account || "", online: value.online};
}
function workspaceIssue(issue) {
 const activity = (issue.activity || []).slice(0, 50), presence = activity.find(row => row.kind === "mcp" && row.actor === issue.lock?.owner);
 const assignment = workspaceAgent(issue.lock);
 if (assignment && presence) assignment.online = presence.status === "online";
 return {...issue, assignment, stale: issue.view ? issue.view === "idle" : issue.stale,
  code: {repo: issue.repo, branch: issue.branch, delivery: ["landed", "released"].includes(issue.delivery) ? issue.delivery : null},
  status: issue.view || (["landed", "released"].includes(issue.delivery) ? issue.delivery : issue.work_status || "todo"),
  activityRows: activity.map(row => ({at: row.time, kind: row.kind, what: row.kind === "mcp" ? "last call" : row.summary, result: row.status,
   agent: row.actor ? row.actor === issue.lock?.owner ? assignment : workspaceAgent({owner: row.actor}) : null,
   calls: row.kind === "mcp" ? row.calls : null, href: row.run_id ? "/runs/" + encodeURIComponent(row.run_id) : null}))};
}
function workspacePage(page) {
 const workspace = page.workspace || {};
 return {...page, issues: (page.issues || []).map(workspaceIssue), counts: page.counts || {},
  milestones: workspace.milestones || [], allCounts: workspace.counts || page.counts || {}, unassigned: workspace.unassigned,
  finished: page.finished ? {count: page.finished.count, oldest: page.finished.oldest_at} : null, presence: workspaceAgents(page.agents)};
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
 const query = {...choice, workspace};
 delete query.returnView;
 delete query.hideIdle;
 return workspacePage(await upstreamIssues(query, signal));
}
async function readWorkspaceIssue(id, signal) { return workspaceIssue(await get("/api/issues/" + encodeURIComponent(id) + "?activity=all", signal)); }

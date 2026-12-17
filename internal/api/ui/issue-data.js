"use strict";
// One boundary for the integrated wire format: lock identity, delivery,
// issue-list presence and read-time activity. Missing evidence stays absent.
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
function workspacePage(page) {
 const workspace = page.workspace || {};
 return {...page, issues: (page.issues || []).map(workspaceIssue), counts: page.counts || {},
  milestones: workspace.milestones || [],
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
 const query = {...choice, priority: choice.priority || "high,medium", workspace};
 if (choice.milestones) Object.assign(query, {milestones: selectedMilestones(choice), milestone: null, unassigned: null});
 delete query.hideIdle;
 if (!workspace) for (const key of ["milestone_state", "milestone_query", "milestone_before", "milestone_after"]) delete query[key];
 if (workspace) Object.assign(query, {milestone_state: choice.milestone_state || "open", milestone_limit: 20});
 return workspacePage(await upstreamIssues(query, signal));
}
async function readWorkspaceIssue(id, signal) { return workspaceIssue(await get("/api/issues/" + encodeURIComponent(id) + "?activity=all", signal)); }

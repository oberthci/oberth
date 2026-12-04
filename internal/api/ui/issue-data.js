"use strict";
// Compatibility boundary for the workspace slices. Delivery, presence and
// activity use the design's field names here; missing evidence stays absent.
const vendorName = {claude: "Claude", chatgpt: "ChatGPT", gemini: "Gemini", other: "Other"};
function workspaceAgent(value) {
 if (!value) return null;
 const vendor = {anthropic: "claude", openai: "chatgpt", google: "gemini"}[value.vendor] || value.vendor;
 return {vendor: vendorName[vendor] ? vendor : "other", host: value.host || value.name || "-", name: value.name || "", mask: value.mask || value.account || "", online: value.online};
}
function workspaceIssue(issue) {
 const claim = issue.claim;
 return {...issue, assignment: workspaceAgent(claim?.agent || issue.lock), claimed: claim?.at,
  code: {repo: claim?.repo || issue.repo, branch: claim?.branch || issue.branch, head: issue.head, landed: issue.landed?.commit, release: issue.released?.version},
  refusal: issue.refused,
  status: issue.released ? "released" : issue.landed ? "landed" : claim ? "active" : issue.work_status || "todo",
  activityRows: (issue.activity || []).slice(0, 50).map(row => ({at: row.at, kind: row.kind, what: row.what || "", result: row.result || "", reason: row.reason,
   agent: workspaceAgent(row.agent), href: row.run || row.run_id ? "/runs/" + encodeURIComponent(row.run || row.run_id) : null}))};
}
function workspacePage(page) {
 const workspace = page.workspace || {};
 return {...page, issues: (page.issues || []).map(workspaceIssue), counts: page.counts || {},
  milestones: workspace.milestones || [], allCounts: workspace.counts || page.counts || {}, unassigned: workspace.unassigned,
  finished: page.finished ? {count: page.finished.count, oldest: page.finished.oldest_at} : null};
}
function workspaceAgents(status) {
 if (!status.agents) return null;
 return {online: status.agents.online || 0, vendors: status.agents.by_vendor || {}};
}
async function readIssuePage(choice, signal) {
 // Older servers have no delivered statuses yet. Their zero-count chips still
 // select an empty page; other errors retain the shared error handling.
 try { return workspacePage(await upstreamIssues({...choice, workspace: true}, signal)); }
 catch (error) {
  if (error.status !== 400 || !["landed", "released"].includes(choice.work_status)) throw error;
  const page = workspacePage(await upstreamIssues({...choice, workspace: true, work_status: null, before: null, after: null}, signal));
  return {...page, issues: [], total: 0, offset: 0, next_before: 0, next_after: 0};
 }
}
async function readWorkspaceIssue(id, signal) {
 const path = "/api/issues/" + encodeURIComponent(id);
 try { return workspaceIssue(await get(path + "?activity=6h", signal)); }
 catch (error) { if (error.status !== 400) throw error; return workspaceIssue(await get(path, signal)); }
}

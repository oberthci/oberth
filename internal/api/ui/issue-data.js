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

async function readIssuesList(query, cursor, upstreams, signal, catalog) {
 const values = query.values;
 const headers = {"Oberth-Web-Priority-Defaults": "true"};
 const named = values("milestone"), milestones = named.flatMap(value => value === "none" ? [0] : /^[1-9]\d*$/.test(value) && Number.isSafeInteger(Number(value)) ? [value] : []);
 const repo = values("repo").at(-1);
 const fields = {
  upstreams, view: query.view, limit: 50, before: cursor.before, after: cursor.after,
  priority: query.fields.has("pri") ? issuePriorities(query).join(",") || "none" : null,
  label: values("label"), agent: values("agent").at(-1), repo,
  milestones: milestones.length === 1 && milestones[0] === 0 ? [] : milestones,
  unassigned: milestones.length === 1 && milestones[0] === 0 || null,
  query: query.text.join(" ") || null, workspace: true, matching_milestones: true, milestone_limit: 20,
  milestone_state: values("milestones").includes("closed") ? "closed" : "open",
  milestone_before: cursor.milestone_before, milestone_after: cursor.milestone_after
 };
 const selection = upstreams === "" || repo === undefined ? {names: []} : await repositorySelection([repo], catalog, upstreams);
 // The server preserves installation-wide issues even under an empty upstream scope.
 // The picker's explicit None hides those issues as well.
 const empty = {issues: [], total: 0, offset: 0, unassigned_count: 0,
  counts: {views: {open: 0, "in-progress": 0, idle: 0, backlog: 0, closed: 0}, priorities: {high: 0, medium: 0, low: 0}}};
 const unmatched = selection.unknown !== undefined ? ["repo", selection.unknown] : named.length && !milestones.length ? ["milestone", named.at(-1)] : null;
 if (upstreams === "" || unmatched) {
  const {priority_selection} = await readList("/api/issues", {...fields, upstreams: "", repo: null}, signal, headers);
  return {...empty, priority_selection: priority_selection && {...priority_selection, low_hidden: 0}, emptyText: unmatched ? emptyMatch("issues", ...unmatched) : undefined};
 }
 // Issues take one repository: the server names the remedy for a shared short name.
 if (selection.names.length === 1) fields.repo = selection.names[0];
 try { return await readList("/api/issues", fields, signal, headers); }
 catch (error) {
  if (repo && error.status === 404) return {...empty, emptyText: emptyMatch("issues", "repo", repo)};
  throw error;
 }
}

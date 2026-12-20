"use strict";
const issueBadges = {
 "in-progress": ["work", "In progress", "live"], idle: ["run", "Idle"],
 todo: ["muted", "Not started"], backlog: ["muted", "Backlog"], closed: ["pass", "Closed", "solid"]
};
const priorityNames = ["high", "medium", "low"];
function priorityMark(priority, decorative = false) {
 if (!priorityNames.includes(priority)) return h("span", {class: "pri"});
 return h("span", {class: "pri", role: decorative ? null : "img", "aria-hidden": decorative ? "true" : null,
  "aria-label": decorative ? null : capitalize(priority) + " priority"}, h("span", {class: priority}));
}
const issueNumber = issue => h("span", {class: "numc"}, priorityMark(issue.priority), "#" + issue.id);
function issueListCell(issue, state) {
 const names = new Map((state.page.milestones || []).map(item => [String(item.id), item.title]));
 return h("span", {class: "tcell"}, h("span", {class: "ell ttl"}, issueListTitle(issue)),
  h("span", {class: "chips"},
   (issue.milestones || []).map(id => h("span", {class: "chip ms" + (state.query.values("milestone").includes(String(id)) ? " on" : ""), title: names.has(String(id)) ? "Milestone: " + names.get(String(id)) : null}, "#" + id)),
   (issue.labels || []).map(label => h("span", {class: "chip", title: label}, label))));
}
function issueListAgent(issue, closed) {
 if (closed) return h("span", {class: "ell sec"}, issue.closed_by || "—");
 const worker = issue.view === "idle" ? issue.last_worker : issue.lock;
 const agent = issue.agent || worker?.agent || worker?.owner, host = issue.host || worker?.host;
 return agent ? h("span", {class: "ell sec", title: agent + (host ? "@" + host : "")}, agent, host && h("span", {class: "muted"}, "@" + host)) : h("span", {class: "muted"}, "—");
}
function leaseCell(issue) {
 const lock = issue.lock, end = Date.parse(issue.lease_expires_at || lock?.expires_at);
 const length = issue.lease_seconds ? issue.lease_seconds * 1000 : end - Date.parse(lock?.acquired_at);
 const left = Math.max(0, end - Date.now());
 if (!Number.isFinite(left)) return h("span", {class: "muted"}, "—");
 return h("span", {class: "lease"}, progressBar("lbar", left, length), span(left, true) + " left");
}
function issueColumns(state) {
 const view = state.query.view;
 const columns = [
  ["#", "78px", issueNumber, "pad14"],
  ["Issue", "minmax(0,1fr)", issue => issueListCell(issue, state)],
  ["Repo", "64px", issue => cellText(issue.repo ? shortIssueRepo(issue.repo) : "—", "sec", issue.repo)]
 ];
 const agent = [view === "idle" ? "Last agent" : view === "closed" ? "Closed by" : "Agent", "190px", issue => issueListAgent(issue, view === "closed")];
 const updated = [view === "closed" ? "Closed" : "Updated", "76px", issue => time(view === "closed" ? issue.closed_at : issue.updated_at, {class: "sec num", "data-compact": "true"}), "r"];
 if (view === "in-progress") return [...columns, agent, ["Lease", "150px", leaseCell, "r"], updated];
 if (view === "idle") return [...columns, agent,
  ["Worked", "64px", issue => Number.isFinite(issue.worked_seconds) ? span(issue.worked_seconds * 1000) : "", "r"],
  ["Idle for", "72px", issue => issue.idle_since ? h("span", {class: "idlefor"}, span(Date.now() - Date.parse(issue.idle_since))) : "", "r"]];
 if (view === "backlog") return [...columns, updated];
 if (view === "closed") return [...columns, agent, updated];
 return [...columns, ["State", "112px", issue => badge(...(issueBadges[issue.view] || ["muted", issue.view]))], agent, updated];
}
function milestoneRail(state, filter, turn) {
 const milestones = state.page.milestones || [], page = state.page;
 const scope = {offset: page.milestones_offset, total: page.milestones_total, next_after: page.milestone_next_after, next_before: page.milestone_next_before};
 const archived = state.query.values("milestones").includes("closed");
 const entries = milestones.map((item, index) => {
  const done = item.done, total = item.total, child = Boolean(item.parent), count = item.count;
  const title = item.title + " · " + fmt(done) + "/" + fmt(total) + " done";
  const fork = milestones[index + 1]?.parent === item.parent ? "├" : "└";
  return railButton(state, "milestone", String(item.id), "#" + item.id, title, filter,
   h("span", {class: "msname" + (child ? " child" : "")}, child && h("span", {class: "tree", "aria-hidden": "true"}, fork), cellText(item.short_title || item.title, "", item.title)),
   progressBar("pbar", done, total), h("span", {class: "r num muted small"}, done == null || total == null ? "" : done + "/" + total), facetCount(count));
 });
 entries.push(railButton(state, "milestone", "none", "none", "Issues without a milestone", filter,
  h("span", {class: "ell muted no-milestone"}, "No milestone"), h("span"), h("span"), facetCount(page.unassigned_count)));
 return [sectionHeading("Milestones", {open: "open", "in-progress": "in prog."}[state.query.view] || state.query.view), ...entries,
  h("div", {class: "foot"}, h("span", {}, "Click to filter · again to clear"), h("a", {class: "acc", href: listURL("issues", changeQualifier(state.raw, "milestones", archived ? [] : ["closed"]).trim()), "data-key": "archive"}, archived ? "Active" : "Archived")),
  scope.next_after || scope.next_before ? listPager(scope, milestones.length, turn, "Milestone pages", "milestone_") : null];
}

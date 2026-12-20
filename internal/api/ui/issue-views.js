"use strict";
const issueBadges = {
 "in-progress": ["work", "In progress", "live"], idle: ["run", "Idle"],
 todo: ["muted", "Not started"], closed: ["pass", "Closed", "solid"]
};
const issueStateBadge = view => Object.hasOwn(issueBadges, view) ? issueBadges[view] : ["muted", view];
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
function issueListAgent(issue) {
 const {agent, host} = issue;
 return agent ? h("span", {class: "ell sec", title: agent + (host ? "@" + host : "")}, agent, host && h("span", {class: "muted"}, "@" + host)) : h("span", {class: "muted"}, "—");
}
function leaseCell(issue) {
 const end = Date.parse(issue.leaseExpiresAt), length = issue.leaseSeconds * 1000;
 const left = Math.max(0, end - Date.now());
 if (!Number.isFinite(left)) return h("span", {class: "muted"}, "—");
 return h("span", {class: "lease"}, progressBar("lbar", left, length), span(left, true) + " left");
}
function issueRepoCell(issue) {
 if (!issue.repo) return cellText("—", "sec");
 const name = shortIssueRepo(issue.repo), chars = [...name];
 return h("span", {class: "sec issue-repo", title: issue.repo}, cellText(name, "", null),
  h("span", {class: "issue-repo-tail", "aria-hidden": "true", "data-compact": chars.length > 9 ? chars.slice(-4).join("") : null,
   "data-wide": chars.length > 16 ? chars.slice(-8).join("") : null}));
}
function issueColumns(state) {
 const view = state.query.view;
 const columns = [
  ["#", "78px", issueNumber, "pad14"],
  ["Issue", "minmax(0,1fr)", issue => issueListCell(issue, state)],
  ["Repo", "var(--issue-repo-width)", issueRepoCell]
 ];
 const agent = [view === "idle" || view === "closed" ? "Last agent" : "Agent", "190px", issueListAgent];
 const updated = [view === "closed" ? "Closed" : "Updated", "76px", issue => time(view === "closed" ? issue.closed_at : issue.updated_at, {class: "sec num", "data-compact": "true"}), "r"];
 if (view === "in-progress") return [...columns, agent, ["Lease", "150px", leaseCell, "r"], updated];
 if (view === "idle") return [...columns, agent,
  ["Worked", "64px", issue => Number.isFinite(issue.workedSeconds) ? h("span", {class: "sec"}, span(issue.workedSeconds * 1000)) : "", "r"],
  ["Idle for", "72px", issue => issue.idleSince ? h("span", {class: "idlefor"}, span(Date.now() - Date.parse(issue.idleSince))) : "", "r"]];
 if (view === "backlog") return [...columns, updated];
 if (view === "closed") return [...columns, agent, updated];
 return [...columns, ["State", "112px", issue => badge(...issueStateBadge(issue.view))], agent, updated];
}
function milestoneRail(state, filter, turn) {
 const milestones = state.page.milestones || [], page = state.page;
 const scope = {offset: page.milestonesOffset, total: page.milestonesTotal, next_after: page.milestoneNextAfter, next_before: page.milestoneNextBefore};
 const archived = state.query.values("milestones").includes("closed");
 const childrenByParent = new Map(milestones.map(item => [item.id, []]));
 for (const item of milestones) childrenByParent.get(item.parent)?.push(item);
 const renderMilestone = (item, fork) => {
  const {done, total, count} = item;
  const title = item.title + " · " + fmt(done) + "/" + fmt(total) + " done";
  return railButton(state, "milestone", String(item.id), "#" + item.id, title, filter,
   h("span", {class: "msname" + (fork ? " child" : "")}, fork && h("span", {class: "tree", "aria-hidden": "true"}, fork), cellText(item.short_title || item.title, "", item.title)),
   progressBar("pbar", done, total), h("span", {class: "r num muted small"}, done == null || total == null ? "" : done + "/" + total), facetCount(count));
 };
 const entries = milestones.filter(item => !childrenByParent.has(item.parent)).flatMap(item => {
  const children = childrenByParent.get(item.id);
  return [renderMilestone(item), ...children.map((child, index) => renderMilestone(child, index === children.length - 1 ? "└" : "├"))];
 });
 entries.push(railButton(state, "milestone", "none", "none", "Issues without a milestone", filter,
  h("span", {class: "ell muted no-milestone"}, "No milestone"), h("span"), h("span"), facetCount(page.unassignedCount)));
 return [sectionHeading("Milestones", {open: "open", "in-progress": "in prog."}[state.query.view] || state.query.view), ...entries,
  h("div", {class: "foot"}, h("span", {}, "Click to filter · again to clear"), h("a", {class: "acc milestone-archive", href: listURL("issues", changeQualifier(state.raw, "milestones", archived ? [] : ["closed"]).trim()), "data-key": "archive"}, archived ? "Active" : "Archived")),
  scope.next_after || scope.next_before ? listPager(scope, milestones.length, turn, "Milestone pages", "milestone_") : null];
}

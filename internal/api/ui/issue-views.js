"use strict";
const issueBadges = {
 "in-progress": ["work", "In progress", "live"], idle: ["run", "Idle"],
 todo: ["muted", "Not started"], backlog: ["muted", "Backlog"], closed: ["pass", "Closed", "solid"]
};
const issueStateBadge = view => Object.hasOwn(issueBadges, view) ? issueBadges[view] : ["muted", view];
const priorityNames = ["high", "medium", "low"];
const priorityValues = [...priorityNames, "backlog"];
function issuePriorities(query) {
 const values = query.values("pri").flatMap(value => value.split(","));
 return priorityValues.filter(name => values.includes(name));
}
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
const issueAgentLabel = ({agent, host}) => agent + (host ? "@" + host : "");
function issueListAgent(issue, last = false) {
 const {agent, host} = issue, bookings = last ? [] : issue.agents?.rows || [];
 if (!bookings.length) return agent ? h("span", {class: "ell sec", title: issueAgentLabel(issue)}, agent, host && h("span", {class: "muted"}, "@" + host)) : h("span", {class: "muted"}, "—");
 const names = bookings.map(issueAgentLabel);
 // Claims from older clients can have a holder without a booking.
 if (issue.lock && agent) {
  const primary = bookings.findIndex(row => row.agent === agent && (!row.host || !host || row.host === host));
  if (primary < 0) names.unshift(issueAgentLabel(issue));
  else if (primary > 0) names.unshift(names.splice(primary, 1)[0]);
 }
 return h("span", {class: "issue-agents sec", title: names.join(", ")},
  h("span", {class: "ell"}, names[0]), names.length > 1 ? h("span", {}, " +" + (names.length - 1)) : null);
}
function leaseCell(issue, end = issueLeaseCountdown(issue)) {
 const length = issue.lease_seconds * 1000;
 const left = Math.max(0, (end ?? performance.now()) - performance.now());
 if (!Number.isFinite(Date.parse(issue.lease_expires_at))) return h("span", {class: "muted"}, "—");
 return h("span", {class: "lease", "data-countdown": end, "data-countdown-kind": end === undefined ? null : "lease", "data-lease-length": end === undefined ? null : length},
  progressBar("lbar", left, length), countdownText("lease", left));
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
 const agent = [view === "idle" ? "Last agent" : "Agent", "190px", issue => issueListAgent(issue, view === "idle")];
 const updated = [view === "closed" ? "Closed" : "Updated", "76px", issue => time(view === "closed" ? issue.closed_at : issue.updated_at, {class: "sec num", "data-compact": "true"}), "r"];
 if (view === "in-progress") return [...columns, agent, ["Lease", "150px", issue => leaseCell(issue, state.leaseEnds.get(issue.id)), "r"], updated];
 if (view === "idle") return [...columns, agent,
  ["Worked", "64px", issue => Number.isFinite(issue.worked_seconds) ? h("span", {class: "sec"}, span(issue.worked_seconds * 1000)) : "", "r"],
  ["Idle for", "72px", issue => issue.idle_since ? h("span", {class: "idlefor"}, span(Date.now() - Date.parse(issue.idle_since))) : "", "r"]];
 if (view === "backlog") return [...columns, updated];
 if (view === "closed") return [...columns, ["Closed by", "190px", issue => cellText(issue.closed_by || "—", "sec")], updated];
 return [...columns, ["State", "112px", issue => badge(...issueStateBadge(issue.view))], agent, updated];
}
function milestoneRail(state, filter, turn) {
 const milestones = state.page.milestones || [], page = state.page;
 const scope = {offset: page.milestones_offset, total: page.milestones_total, next_after: page.milestone_next_after, next_before: page.milestone_next_before};
 const archived = state.query.values("milestones").includes("closed");
 const selected = state.query.values("milestone");
 const plan = selected.length === 1 && milestones.find(item => item.due && String(item.id) === selected[0]);
 let parent = null;
 const entries = milestones.map((item, index) => {
  // A branch sign belongs to the current on-page parent in server order.
  const child = item.parent != null && item.parent === parent;
  if (!child) parent = item.parent == null ? item.id : null;
  const {done, total, count} = item;
  const title = item.title + " · " + fmt(done) + "/" + fmt(total) + " done";
  const fork = milestones[index + 1]?.parent === item.parent ? "├" : "└";
  return railButton(state, "milestone", String(item.id), "#" + item.id, title, filter,
   h("span", {class: "msname" + (child ? " child" : "")}, child && h("span", {class: "tree", "aria-hidden": "true"}, fork), cellText(item.short_title || item.title, "", item.title)),
   progressBar("pbar", done, total), h("span", {class: "r num muted small"}, done == null || total == null ? "" : done + "/" + total), facetCount(count));
 });
 if (page.unassigned_count > 0) entries.push(railButton(state, "milestone", "none", "none", "Issues without a milestone", filter,
  h("span", {class: "ell muted no-milestone"}, "No milestone"), h("span"), h("span"), facetCount(page.unassigned_count)));
 return [sectionHeading("Milestones", {open: "open", "in-progress": "in prog."}[state.query.view] || state.query.view), ...entries,
  h("div", {class: "foot"}, plan ? h("a", {class: "acc", href: "/issues/" + plan.id + "?" + new URLSearchParams({tab: "timeline", q: state.raw})}, "Timeline #" + plan.id) : h("span", {}, "Click to filter · again to clear", page.milestones_omitted > 0 ? " · " + countText(page.milestones_omitted, "milestone") + " left out" : ""), h("a", {class: "acc milestone-archive", href: listURL("issues", changeQualifier(state.raw, "milestones", archived ? [] : ["closed"]).trim()), "data-key": "archive"}, archived ? "Active" : "Archived")),
  scope.next_after || scope.next_before ? listPager(scope, milestones.length, turn, "Milestone pages", "milestone_") : null];
}

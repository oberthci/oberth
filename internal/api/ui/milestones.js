"use strict";
function milestoneCount(counts = {}) { return number(counts.closed) + "/" + number((counts.open || 0) + (counts.closed || 0)); }
function milestoneBreakdown(counts = {}) {
 return ["landed", "released", "closed", "review", "active", "waiting", "todo"].map(key => (counts[key] === null ? "?" : number(counts[key])) + " " + key).join(" · ");
}
function milestoneBar(counts = {}, className = "milestone-bar") {
 if (counts.landed === null || counts.released === null) return h("span", {class:"muted", title:"Delivery evidence unavailable"}, "?");
 const total = (counts.open || 0) + (counts.closed || 0);
 const bar = h("span", {class: className, role: "img", "aria-label": milestoneBreakdown(counts)});
 for (const kind of ["closed", "released", "landed", "review", "active"]) if (counts[kind]) {
  const part = h("i", {class: "segment-" + kind}); part.style.width = (total ? 100 * counts[kind] / total : 0) + "%"; bar.append(part);
 }
 return bar;
}
function milestoneProgress(counts) {
 if (counts.landed === null || counts.released === null) return null;
 const progress = ["landed", "released"].filter(key => counts[key]).map(key => number(counts[key]) + " " + key).join(" · ");
 return progress ? h("span", {class: "ms-progress"}, " · " + progress) : null;
}
function milestoneAgents(agents) {
 return agents ? h("a", {class: "workspace-stat", href: "/issues?view=working", title: Object.entries(agents.vendors).map(([vendor, count]) => vendorName[vendor] + " " + number(count)).join(" · ")}, h("span", {}, number(agents.online), h("span", {class: "agent-noun"}, agents.online === 1 ? " agent" : " agents"), " online")) : null;
}
function milestoneTitle(milestone, milestones) {
 const parent = milestones.find(item => item.id === milestone.milestone);
 return (parent ? parent.title + " › " : "") + milestone.title;
}
function milestoneName(milestone, milestones) {
 const parent = milestones.find(item => item.id === milestone.milestone);
 return [parent ? h("span", {class: "milestone-parent"}, parent.title + " › ") : null, h("span", {class: "milestone-name", title: milestone.title}, milestone.title)];
}
function viewMilestones(page, choice) {
 return page.milestones.filter(item => item.state === "open" && (choice.view !== "working" || choice.hideIdle === "false" || item.counts?.working || String(item.id) === choice.milestone)).sort((a, b) =>
  (issueViewCount(b.counts, choice.view, {milestone: b.id}) || 0) - (issueViewCount(a.counts, choice.view, {milestone: a.id}) || 0) || a.title.localeCompare(b.title, "en", {numeric: true}));
}
function paintMilestones(sidebar, picker, page, choice) {
 const current = choice.unassigned === "true" ? "none" : choice.milestone || "";
 const milestones = viewMilestones(page, choice), entries = [...milestones, ...(choice.view !== "working" || choice.hideIdle === "false" || page.unassigned?.working || choice.unassigned === "true" ? [{id: "none", title: "No milestone", counts: page.unassigned}] : [])];
 const url = id => milestoneURL(choice, id, page.milestones.find(item => String(item.id) === String(id)));
 replace(sidebar, [h("div", {class: "row ms-title"}, "Milestones", milestoneAgents(page.presence), choice.view === "working" ? h("label", {}, h("input", {type: "checkbox", checked: choice.hideIdle !== "false" ? "" : null, onchange: event => navigate(issueViewURL(choice, {hideIdle: event.target.checked ? null : "false"}))}), "Hide idle") : null),
  h("div", {class: "row head"}, h("span", {}, "Milestone"), h("span", {class: "ms-count"}, issueViewTitle(choice.view)), h("span", {class: "ms-done"}, "Closed")),
  ...entries.map(item => {
   const chosen = String(item.id) === current, counts = item.counts || {}, hits = issueViewCount(counts, choice.view, {milestone: item.id === "none" ? null : item.id});
   const total = (counts.open || 0) + (counts.closed || 0), closed = counts.closed || 0;
   const bar = milestoneBar(counts, "done-bar");
   return h("a", {class: "row ms-row" + (hits === 0 ? " quiet" : ""), href: url(item.id), "aria-current": chosen ? "true" : null, title: item.title + ": " + milestoneBreakdown(counts) + " · " + number(counts.working) + " working · " + number(counts.agents) + " agents"},
    h("span", {class: "ms-name", title: item.title}, item.title), h("span", {class: "ms-count " + choice.view}, hits === null ? "?" : choice.view === "working" ? number(hits) + " · " + number(counts.agents) + " agents" : hits ? number(hits) : "-"),
    h("span", {class: "ms-done"}, bar, h("span", {}, closed + "/" + total), milestoneProgress(counts)));
  })]);
 const selectedClosed = page.milestones.find(item => item.state === "closed" && String(item.id) === current);
 replace(picker, [{id: "", title: "All milestones"}, ...entries, ...(selectedClosed ? [selectedClosed] : [])].map(item => h("option", {value: url(item.id), selected: String(item.id) === current ? "" : null}, item.title)));
}
function groupIssues(page, now, choice) {
 const groups = new Map();
 for (const issue of page.issues) { const id = issue.milestone || 0; if (!groups.has(id)) groups.set(id, []); groups.get(id).push(issue); }
 const sorted = viewMilestones(page, choice), unknown = [...groups.keys()].filter(id => id && !sorted.some(m => m.id === id));
 const order = [...sorted.map(m => m.id), ...unknown, 0].filter(id => groups.has(id));
 const scope = choice.milestone || choice.unassigned === "true";
 const heading = id => {
  const milestone = page.milestones.find(item => item.id === id), rows = scope ? page.issues : groups.get(id) || [], agents = new Set(rows.filter(i => i.lock).map(i => (i.lock.agent || i.lock.owner) + "@" + (i.lock.host || ""))).size;
  const counts = milestone?.counts || (id === 0 ? page.unassigned : null), progress = counts ? milestoneBreakdown(counts) : null;
  return h("div", {class: "row issue-group" + (scope ? " scoped" : ""), title: progress, onclick: event => {
   if (id && !event.target.closest("a") && !event.button && !event.ctrlKey && !event.metaKey && !event.shiftKey && !event.altKey) navigate(milestoneURL(choice, id, milestone));
  }}, h(id ? "a" : "span", {class: "group-name", title: milestone?.title, href: id ? milestoneURL(choice, id, milestone) : null}, milestone?.title || (id ? "Milestone #" + id : "No milestone")),
   counts ? milestoneBar(counts, "done-bar") : null, progress ? h("span", {class: "issue-fit group-progress"}, h("span", {}, progress)) : null,
   h("span", {class: "group-count"}, h("b", {}, number(rows.length) + " " + issueViewTitle(choice.view).toLowerCase()), choice.view === "working" ? ", " + number(agents) + (agents === 1 ? " agent" : " agents") : null, h("span", {class: "group-page"}, " on this page"),
    scope ? h("a", {class: "unscope", href: issueViewURL(choice, {milestone: null, unassigned: null})}, "Show all milestones") : null));
 };
 return [...(scope ? [heading(Number(choice.milestone) || 0)] : []), ...order.flatMap(id => [...(scope ? [] : [heading(id)]), ...groups.get(id).map(issue => issueViewRow(issue, location.search, now, choice.view))])];
}

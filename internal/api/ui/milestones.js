"use strict";
function milestoneCount(counts = {}) { return number(counts.closed) + "/" + number((counts.open || 0) + (counts.closed || 0)); }
function milestoneBar(counts = {}) {
 if (counts.landed === null || counts.released === null) return h("span", {class:"muted", title:"Delivery evidence unavailable"}, "?");
 const segments = [["closed", counts.closed], ["finished", (counts.landed || 0) + (counts.released || 0)], ["active", counts.active], ["todo", (counts.todo || 0) + (counts.waiting || 0) + (counts.review || 0)]];
 const bar = h("span", {class: "milestone-bar", role: "img", "aria-label": milestoneCount(counts) + " closed"});
 for (const [kind, count] of segments) if (count) { const part = h("i", {class: "segment-" + kind}); part.style.flex = String(count); bar.append(part); }
 return bar;
}
function milestoneTitle(milestone, milestones) {
 const parent = milestones.find(item => item.id === milestone.milestone);
 return (parent ? parent.title + " › " : "") + milestone.title;
}
function milestoneName(milestone, milestones) {
 const parent = milestones.find(item => item.id === milestone.milestone);
 return [parent ? h("span", {class: "milestone-parent"}, parent.title + " › ") : null, h("span", {class: "milestone-name", title: milestone.title}, milestone.title)];
}
function viewMilestones(page, choice, staleCounts) {
 return page.milestones.filter(item => item.state === "open").sort((a, b) =>
  (issueViewCount(b.counts, choice.view, staleCounts.get(b.id)) || 0) - (issueViewCount(a.counts, choice.view, staleCounts.get(a.id)) || 0) || a.title.localeCompare(b.title, "en", {numeric: true}));
}
function paintMilestones(sidebar, picker, page, choice, staleCounts = new Map()) {
 const current = choice.unassigned === "true" ? "none" : choice.milestone || "";
 const milestones = viewMilestones(page, choice, staleCounts), entries = [...milestones, {id: "none", title: "No milestone", counts: page.unassigned}];
 const url = id => issueViewURL(choice, {milestone: id === "none" ? null : id, unassigned: id === "none" ? "true" : null, kind: null});
 replace(sidebar, [h("div", {class: "row ms-title"}, "Milestones"),
  h("div", {class: "row head"}, h("span", {}, "Milestone"), h("span", {class: "ms-count"}, issueViewTitle(choice.view)), h("span", {class: "ms-done"}, "Closed")),
  ...entries.map(item => {
   const chosen = String(item.id) === current, counts = item.counts || {}, hits = issueViewCount(counts, choice.view, staleCounts.get(item.id === "none" ? 0 : item.id));
   const total = (counts.open || 0) + (counts.closed || 0), closed = counts.closed || 0;
   const bar = h("span", {class: "done-bar", "aria-hidden": "true"}, h("i")); bar.firstChild.style.width = (total ? 100 * closed / total : 0) + "%";
   return h("a", {class: "row ms-row" + (hits === 0 ? " quiet" : ""), href: url(chosen ? null : item.id), "aria-current": chosen ? "true" : null, title: item.title + ": " + closed + " of " + total + " closed"},
    h("span", {class: "ms-name", title: item.title}, item.title), h("span", {class: "ms-count " + choice.view}, hits === null ? "?" : hits ? number(hits) : "-"),
    h("span", {class: "ms-done"}, bar, h("span", {}, closed + "/" + total)));
  })]);
 const selectedClosed = page.milestones.find(item => item.state === "closed" && String(item.id) === current);
 replace(picker, [{id: "", title: "All milestones"}, ...entries, ...(selectedClosed ? [selectedClosed] : [])].map(item => h("option", {value: url(item.id), selected: String(item.id) === current ? "" : null}, item.title)));
}
function groupIssues(page, now, choice, staleCounts = new Map()) {
 const groups = new Map();
 for (const issue of page.issues) { const id = issue.milestone || 0; if (!groups.has(id)) groups.set(id, []); groups.get(id).push(issue); }
 const sorted = viewMilestones(page, choice, staleCounts), unknown = [...groups.keys()].filter(id => id && !sorted.some(m => m.id === id));
 const order = [...sorted.map(m => m.id), ...unknown, 0].filter(id => groups.has(id));
 const scope = choice.milestone || choice.unassigned === "true";
 const heading = id => {
  const milestone = page.milestones.find(item => item.id === id), rows = scope ? page.issues : groups.get(id) || [], agents = new Set(rows.filter(i => i.lock).map(i => i.lock.owner)).size;
  return h("div", {class: "row issue-group" + (scope ? " scoped" : "")}, h("span", {class: "group-name", title: milestone?.title}, milestone?.title || (id ? "Milestone #" + id : "No milestone")),
   h("span", {class: "group-count"}, h("b", {}, number(scope ? page.total : rows.length) + " " + issueViewTitle(choice.view).toLowerCase()), choice.view === "moving" ? ", " + number(agents) + (agents === 1 ? " agent" : " agents") : null,
    scope ? h("a", {class: "unscope", href: issueViewURL(choice, {milestone: null, unassigned: null})}, "Show all milestones") : null));
 };
 return [...(scope ? [heading(Number(choice.milestone) || 0)] : []), ...order.flatMap(id => [...(scope ? [] : [heading(id)]), ...groups.get(id).map(issue => issueViewRow(issue, location.search, now, choice.view))])];
}

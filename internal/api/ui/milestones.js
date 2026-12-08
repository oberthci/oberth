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
function orderedMilestones(milestones) {
 const sorted = [...milestones].sort((a, b) => a.title.localeCompare(b.title)), out = [];
 for (const item of sorted.filter(item => !sorted.some(parent => parent.id === item.milestone))) {
  out.push(item, ...sorted.filter(child => child.milestone === item.id));
 }
 return out;
}
function milestoneURL(choice, id) {
 const query = {...choice, before: null, after: null, milestone: null, unassigned: null, kind: null};
 if (!id) Object.assign(query, {state: null, work_status: null, stale: null});
 if (choice.kind === "milestone" && id !== "closed") query.state = null;
 if (id === "closed") Object.assign(query, {kind: "milestone", state: "closed", work_status: null, stale: null});
 else if (id === "none") query.unassigned = "true";
 else if (id) query.milestone = id;
 return "/issues?" + params(query);
}
function paintMilestones(sidebar, picker, page, choice) {
 const current = choice.kind === "milestone" ? "closed" : choice.unassigned === "true" ? "none" : choice.milestone || "";
 const milestones = page.milestones.filter(item => item.state === "open" || String(item.id) === current);
 const entries = items => [{id: "", title: "All open issues", counts: page.allCounts}, {id: "none", title: "No milestone", counts: page.unassigned},
  {id: "closed", title: "Closed milestones"}, ...orderedMilestones(items)];
 replace(sidebar, [h("div", {class: "row head"}, "MILESTONES"), ...entries(milestones.filter(item => item.state !== "closed")).map(item => {
  const chosen = String(item.id) === current, counts = item.counts, title = item.title + (counts ? ": " + number(counts.open) + " open · " + number(counts.closed) + " closed" : "") + (item.due ? " · due " + item.due : "");
  return h("a", {class: "row milestone-row" + (typeof item.id === "string" ? " milestone-filter" : "") + (item.milestone ? " child" : ""), href: milestoneURL(choice, item.id), "aria-current": chosen ? "true" : null, title},
   h("span", {class: "milestone-name", title: item.title}, item.title), h("span", {class: "milestone-count"}, typeof item.id === "number" && counts ? milestoneCount(counts) : item.id === "closed" ? number(page.milestones.filter(item => item.state === "closed").length) : counts ? number(counts.open) + " open" : ""), typeof item.id === "number" && counts ? milestoneBar(counts) : null);
 }), h("div", {class: "milestone-legend"}, ["closed", "finished", "active", "todo"].map(kind => h("span", {}, h("i", {class: "segment-" + kind}), kind === "finished" ? "landed or released" : kind)))]);
 replace(picker, entries(milestones).map(item => h("option", {value: milestoneURL(choice, item.id), selected: String(item.id) === current ? "" : null}, (item.milestone ? "  › " : "") + item.title)));
}
function groupIssues(page, now, choice) {
 const groups = new Map(), milestones = page.milestones;
 for (const issue of page.issues) { const id = issue.milestone || 0; if (!groups.has(id)) groups.set(id, []); groups.get(id).push(issue); }
 const order = [...orderedMilestones(milestones).map(item => item.id), ...groups.keys()].filter((id, i, all) => all.indexOf(id) === i && groups.has(id));
 // The unassigned group always ends the page; cursor order within each group stays intact.
 if (order.includes(0)) { order.splice(order.indexOf(0), 1); order.push(0); }
 return order.flatMap(id => {
  const milestone = milestones.find(item => item.id === id), counts = milestone?.counts || (id === 0 ? page.unassigned : null), title = milestone?.title || (id ? "Milestone #" + id : "No milestone");
  return [...(choice.milestone ? [] : [h("div", {class: "row issue-group"}, h("span", {class: "group-name", title: milestone ? milestoneTitle(milestone, milestones) : title}, milestone ? milestoneName(milestone, milestones) : title),
   counts ? h("span", {class: "group-count"}, number(counts.open) + " open", h("span", {class: "closed-count"}, " · " + number(counts.closed) + " closed")) : null)]),
   ...groups.get(id).map(issue => issueRow(issue, location.search, now))];
 });
}

"use strict";
const milestoneViews = ["closed", "merged", "review", "working", "blocked", "idle", "backlog"];
function milestoneCount(counts = {}) {
 const views = counts.views || {};
 return number(views.closed) + "/" + number(milestoneViews.reduce((sum, key) => sum + (views[key] || 0), 0));
}
function milestoneBreakdown(counts = {}) {
 return milestoneViews.filter(key => counts.views?.[key] > 0).map(key => number(counts.views[key]) + " " + issueViewTitle(key)).join(" · ");
}
function milestoneBar(counts = {}, className = "milestone-bar") {
 const views = counts.views || {}, total = milestoneViews.reduce((sum, key) => sum + (views[key] || 0), 0);
 const bar = h("span", {class: className, role: "img", "aria-label": milestoneBreakdown(counts)});
 for (const kind of milestoneViews) if (views[kind]) {
  const part = h("i", {class: "segment-" + kind}); part.style.width = (total ? 100 * views[kind] / total : 0) + "%"; bar.append(part);
 }
 return bar;
}
function agentVendors(agents) { return Object.entries(agents.vendors).map(([vendor, count]) => vendorName[vendor] + " " + number(count)).join(" · "); }
function milestoneAgents(agents, all = false) {
 return agents ? h("a", {class: "workspace-stat", href: "/issues?agents=online" + (all ? "&upstreams=*" : ""), title: agentVendors(agents)}, h("span", {}, number(agents.online), h("span", {class: "agent-noun"}, agents.online === 1 ? " agent" : " agents"), " online")) : null;
}
function viewMilestones(page, choice) {
 return [...page.milestones].sort((a, b) => {
  const open = (b.counts?.open || 0) - (a.counts?.open || 0);
  if (open) return open;
  if (!a.counts?.open) {
   const finished = (Date.parse(b.last_closed_at || b.closed_at) || 0) - (Date.parse(a.last_closed_at || a.closed_at) || 0);
   if (finished) return finished;
  }
  return issueListTitle(a).localeCompare(issueListTitle(b), "en", {numeric: true});
 });
}
function selectedMilestones(choice) {
 return [...new Set((choice.milestones || choice.milestone || "").toString().split(",").filter(Boolean))];
}
function milestoneSelection(choice, ids, milestones) {
 if (ids.length === 1 && !selectedMilestones(choice).length) return milestoneURL(choice, ids[0], milestones.find(item => String(item.id) === ids[0]));
 // A parent includes its children. Keep only the outer selected scopes so counts stay disjoint.
 const added = ids.filter(id => !selectedMilestones(choice).includes(id));
 const scopes = ids.filter(id => !added.some(child => milestones.find(m => String(m.id) === child)?.milestone === Number(id)));
 const selected = scopes.filter(id => !scopes.some(other => other !== id && milestones.find(m => String(m.id) === id)?.milestone === Number(other)));
 return issueViewURL(choice, {milestone: selected.length === 1 ? selected[0] : null, milestones: selected.length > 1 ? selected.join(",") : null});
}
function paintIssueFilters(sidebar, picker, priorityPicker, page, choice) {
 const milestones = milestoneRows(sidebar, picker, page, choice);
 replace(sidebar, [...milestones, ...priorityRows(priorityPicker, choice, milestones.length ? "priority-title" : "ms-title", page.counts)]);
}
function milestoneRows(sidebar, picker, page, choice) {
 const selected = selectedMilestones(choice), current = selected.length === 1 ? selected[0] : "";
 const entries = viewMilestones(page, choice);
 const url = id => milestoneURL(choice, id, page.milestones.find(item => String(item.id) === String(id)));
 sidebar.style.setProperty("--ms-fraction-width", Math.max(4, ...entries.map(item => milestoneCount(item.counts).length)) + "ch");
 const rows = entries.length ? [h("div", {class: "row ms-title"}, "Milestones",
  selected.length ? h("button", {type: "button", class: "repo-reset", onclick: () => navigate(milestoneSelection(choice, [], page.milestones))}, "Reset") : null),
  h("div", {class: "row head"}, h("span", {}, "Milestone"), h("span", {class: "ms-done"}, "Progress")),
  ...entries.map(item => {
   const id = String(item.id), chosen = selected.includes(id), counts = item.counts || {}, hits = issueViewCount(counts, choice.view, {milestone: item.id});
   const toggle = () => navigate(milestoneSelection(choice, chosen ? selected.filter(value => value !== id) : [...selected, id], page.milestones));
   return h("a", {"data-key": id, class: "row ms-row" + (hits === 0 ? " quiet" : "") + (selected.length && !chosen ? " repo-dimmed" : ""), href: url(item.id), "aria-current": chosen ? "true" : null, "aria-pressed": String(!selected.length || chosen), role: "button",
    onclick: event => { if (!event.button && !event.ctrlKey && !event.metaKey && !event.shiftKey && !event.altKey) { event.preventDefault(); event.stopPropagation(); toggle(); } },
    onkeydown: event => { if (event.key === " ") { event.preventDefault(); toggle(); } },
    title: item.title + (milestoneBreakdown(counts) ? ": " + milestoneBreakdown(counts) : "")},
    h("span", {class: "ms-name", title: item.title}, issueListTitle(item)),
    h("span", {class: "ms-done"}, milestoneBar(counts, "done-bar"), h("span", {class: "ms-fraction"}, milestoneCount(counts))));
  })] : [];
 picker.hidden = !entries.length;
 replace(picker, [{id: "", title: selected.length > 1 ? selected.length + " milestones" : "All milestones"}, ...entries].map(item => h("option", {value: url(item.id), title: item.title, selected: String(item.id) === current ? "" : null}, issueListTitle(item) + (item.id === "" ? "" : " " + milestoneCount(item.counts)))));
 return rows;
}

const issuePriorities = ["high", "medium", "low"];
function prioritySelection(choice, priorities) {
 return issueViewURL(choice, {priority: priorities.length ? issuePriorities.filter(priority => priorities.includes(priority)).join(",") : issuePriorities.join(",")});
}
function priorityRows(picker, choice, titleClass, counts = {}) {
 const selected = (choice.priority || "high,medium").split(",");
 const title = priority => priority[0].toUpperCase() + priority.slice(1);
 const rows = [h("div", {class: "row " + titleClass}, "Priority",
  choice.priority && choice.priority !== "high,medium" ? h("button", {type: "button", class: "repo-reset", onclick: () => navigate(issueViewURL(choice, {priority: null}))}, "Reset") : null),
  ...issuePriorities.map(priority => {
   const chosen = selected.includes(priority);
   const href = prioritySelection(choice, chosen ? selected.filter(value => value !== priority) : [...selected, priority]);
   return h("a", {"data-key": "priority-" + priority, class: "row ms-row priority-row" + (chosen ? "" : " repo-dimmed"), href, role: "button", "aria-current": chosen ? "true" : null, "aria-pressed": String(chosen),
    onkeydown: event => { if (event.key === " ") { event.preventDefault(); navigate(href); } }}, h("span", {class: "ms-name"}, title(priority)), h("span", {class: "ms-count"}, number(counts[priority] || 0)));
  })];
 paintPriorityPicker(picker, choice, counts);
 return rows;
}

function paintPriorityPicker(picker, choice, counts) {
 const selected = (choice.priority || "high,medium").split(",");
 const title = priority => priority[0].toUpperCase() + priority.slice(1);
 replace(picker, [["high,medium", "High + medium"], ...issuePriorities.map(priority => [priority, title(priority)]), ["high,medium,low", "All priorities"]].map(([value, label]) =>
  h("option", {value: issueViewURL(choice, {priority: value}), selected: value === selected.join(",") ? "" : null}, label + (counts ? " (" + number(value.split(",").reduce((sum, priority) => sum + (counts[priority] || 0), 0)) + ")" : ""))));
}

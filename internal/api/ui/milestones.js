"use strict";
function milestoneCount(counts = {}) { return (counts.released === null ? "?" : number((counts.closed || 0) + (counts.released || 0))) + "/" + number((counts.open || 0) + (counts.closed || 0)); }
function milestoneBreakdown(counts = {}) {
 return ["landed", "released", "closed", "review", "active", "waiting", "todo"].filter(key => counts[key] === null || counts[key] > 0).map(key => (counts[key] === null ? "?" : number(counts[key])) + " " + key).join(" · ");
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
 return page.milestones.filter(item => item.state === "open" && (choice.view !== "working" || choice.hideIdle === "false" || item.counts?.working || selectedMilestones(choice).includes(String(item.id)))).sort((a, b) =>
  (issueViewCount(b.counts, choice.view, {milestone: b.id}) || 0) - (issueViewCount(a.counts, choice.view, {milestone: a.id}) || 0) || a.title.localeCompare(b.title, "en", {numeric: true}));
}
function selectedMilestones(choice) {
 return [...new Set((choice.milestones || (choice.unassigned === "true" ? "none" : choice.milestone) || "").toString().split(",").filter(Boolean))];
}
function milestoneSelection(choice, ids, milestones) {
 if (ids.length === 1 && !selectedMilestones(choice).length) return milestoneURL(choice, ids[0], milestones.find(item => String(item.id) === ids[0]));
 // A parent includes its children. Keep only the outer selected scopes so counts stay disjoint.
 const added = ids.filter(id => !selectedMilestones(choice).includes(id));
 const scopes = ids.filter(id => !added.some(child => milestones.find(m => String(m.id) === child)?.milestone === Number(id)));
 const selected = scopes.filter(id => !scopes.some(other => other !== id && milestones.find(m => String(m.id) === id)?.milestone === Number(other)));
 return issueViewURL(choice, {milestone: selected.length === 1 && selected[0] !== "none" ? selected[0] : null,
  unassigned: selected.length === 1 && selected[0] === "none" ? "true" : null, milestones: selected.length > 1 ? selected.join(",") : null});
}
function paintMilestones(sidebar, picker, page, choice) {
 const selected = selectedMilestones(choice), current = selected.length === 1 ? selected[0] : "";
 const milestones = viewMilestones(page, choice), entries = [...milestones, ...(choice.view !== "working" || choice.hideIdle === "false" || page.unassigned?.working || selected.includes("none") ? [{id: "none", title: "No milestone", counts: page.unassigned}] : [])];
 const url = id => milestoneURL(choice, id, page.milestones.find(item => String(item.id) === String(id)));
 sidebar.style.setProperty("--ms-fraction-width", Math.max(4, ...entries.map(item => milestoneCount(item.counts).length)) + "ch");
 replace(sidebar, [h("div", {class: "row ms-title"}, "Milestones", milestoneAgents(page.presence),
  choice.view === "working" ? h("label", {}, h("input", {type: "checkbox", checked: choice.hideIdle !== "false" ? "" : null, onchange: event => navigate(issueViewURL(choice, {hideIdle: event.target.checked ? null : "false"}))}), "Hide idle") : null,
  selected.length ? h("button", {type: "button", class: "repo-reset", onclick: () => navigate(milestoneSelection(choice, [], page.milestones))}, "Reset") : null),
  h("div", {class: "row head"}, h("span", {}, "Milestone"), h("span", {class: "ms-count"}, issueViewTitle(choice.view)), h("span", {class: "ms-done"}, "Done")),
  ...entries.map(item => {
   const id = String(item.id), chosen = selected.includes(id), counts = item.counts || {}, hits = issueViewCount(counts, choice.view, {milestone: item.id === "none" ? null : item.id});
   const agents = number(counts.agents) + (counts.agents === 1 ? " agent" : " agents");
   const toggle = () => navigate(milestoneSelection(choice, chosen ? selected.filter(value => value !== id) : [...selected, id], page.milestones));
   return h("a", {class: "row ms-row" + (hits === 0 ? " quiet" : "") + (selected.length && !chosen ? " repo-dimmed" : ""), href: url(item.id), "aria-current": chosen ? "true" : null, "aria-pressed": String(!selected.length || chosen), role: "button",
    onclick: event => { if (!event.button && !event.ctrlKey && !event.metaKey && !event.shiftKey && !event.altKey) { event.preventDefault(); event.stopPropagation(); toggle(); } },
    onkeydown: event => { if (event.key === " ") { event.preventDefault(); toggle(); } },
    title: item.title + (milestoneBreakdown(counts) ? ": " + milestoneBreakdown(counts) : "") + " · " + number(counts.working) + " working · " + agents},
    h("span", {class: "ms-name", title: item.title}, item.title), h("span", {class: "ms-count " + choice.view}, hits === null ? "?" : choice.view === "working" ? agents : number(hits)),
    h("span", {class: "ms-done"}, milestoneBar(counts, "done-bar"), h("span", {class: "ms-fraction"}, milestoneCount(counts))));
  })]);
 const selectedClosed = page.milestones.find(item => item.state === "closed" && String(item.id) === current);
 replace(picker, [{id: "", title: selected.length > 1 ? selected.length + " milestones" : "All milestones"}, ...entries, ...(selectedClosed ? [selectedClosed] : [])].map(item => h("option", {value: url(item.id), selected: String(item.id) === current ? "" : null}, item.title)));
}
function groupIssues(page, now, choice) {
 const groups = new Map();
 for (const issue of page.issues) { const id = issue.milestone || 0; if (!groups.has(id)) groups.set(id, []); groups.get(id).push(issue); }
 const sorted = viewMilestones(page, choice), unknown = [...groups.keys()].filter(id => id && !sorted.some(m => m.id === id));
 const order = [...sorted.map(m => m.id), ...unknown, 0].filter(id => groups.has(id));
 const fractions = [...page.milestones.map(item => milestoneCount(item.counts)), milestoneCount(page.unassigned)];
 const fractionWidth = Math.max(4, ...fractions.map(value => value.length)) + "ch";
 const scope = choice.milestone || choice.unassigned === "true";
 const heading = id => {
  const milestone = page.milestones.find(item => item.id === id), rows = scope ? page.issues : groups.get(id) || [], agents = new Set(rows.filter(i => i.lock).map(i => (i.lock.agent || i.lock.owner) + "@" + (i.lock.host || ""))).size;
  const counts = milestone?.counts || (id === 0 ? page.unassigned : null), progress = counts ? milestoneBreakdown(counts) : null;
  const row = h("div", {class: "row issue-group" + (scope ? " scoped" : ""), title: progress, onclick: event => {
   if (id && !event.target.closest("a") && !event.button && !event.ctrlKey && !event.metaKey && !event.shiftKey && !event.altKey) navigate(milestoneURL(choice, id, milestone));
  }}, h("span", {class: "group-title"}, h(id ? "a" : "span", {class: "group-name", title: milestone?.title, href: id ? milestoneURL(choice, id, milestone) : null}, milestone?.title || (id ? "Milestone #" + id : "No milestone")),
    progress ? h("span", {class: "issue-fit group-progress"}, h("span", {}, progress)) : null),
   h("span", {class: "group-count"}, h("b", {}, number(rows.length) + " " + issueViewTitle(choice.view).toLowerCase()), choice.view === "working" ? h("span", {class: "group-agents"}, ", " + number(agents) + (agents === 1 ? " agent" : " agents")) : null, h("span", {class: "group-page"}, " on this page"),
    scope ? h("a", {class: "unscope", href: issueViewURL(choice, {milestone: null, unassigned: null})}, "Show all milestones") : null),
   counts ? milestoneBar(counts, "done-bar") : h("span"), h("span", {class: "group-fraction"}, counts ? milestoneCount(counts) : ""));
  row.style.setProperty("--ms-fraction-width", fractionWidth);
  return row;
 };
 return [...(scope ? [heading(Number(choice.milestone) || 0)] : []), ...order.flatMap(id => [...(scope ? [] : [heading(id)]), ...groups.get(id).map(issue => issueViewRow(issue, location.search, now, choice.view))])];
}

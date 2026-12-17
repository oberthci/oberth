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
function milestoneViewCounts(counts = {}, view = "all") {
 const views = Object.fromEntries(milestoneViews.filter(key => view === "all" ? key !== "closed" : key === view).map(key => [key, counts.views?.[key] || 0]));
 return {...counts, open: view === "all" ? counts.open || 0 : view === "closed" ? 0 : counts.views?.[view] || 0, closed: view === "closed" ? counts.closed || 0 : 0, views};
}
function viewMilestones(page, choice) {
 const selected = selectedMilestones(choice), state = choice.milestone_state === "closed" ? "closed" : "open";
 const view = state === "closed" ? "closed" : choice.view, query = (choice.milestone_query || "").toLowerCase();
 return page.milestones.map(item => ({...item, counts: milestoneViewCounts(item.counts, view)}))
  .filter(item => selected.includes(String(item.id)) || item.state === state && (state === "closed" || issueViewCount(item.counts, view) > 0) && (item.title + " " + issueListTitle(item)).toLowerCase().includes(query))
  .sort((a, b) => {
   const open = b.counts.open - a.counts.open;
   if (open) return open;
   if (!a.counts.open) {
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
 // A parent includes its children. Keep only the outer selected scopes so counts stay disjoint.
 const added = ids.filter(id => !selectedMilestones(choice).includes(id));
 const scopes = ids.filter(id => !added.some(child => milestones.find(m => String(m.id) === child)?.milestone === Number(id)));
 const selected = scopes.filter(id => !scopes.some(other => other !== id && milestones.find(m => String(m.id) === id)?.milestone === Number(other)));
 return issueViewURL(choice, {milestone: selected.length === 1 ? selected[0] : null, milestones: selected.length > 1 ? selected.join(",") : null});
}
function paintIssueFilters(sidebar, picker, priorityPicker, page, choice) {
 const active = sidebar.contains(document.activeElement) && document.activeElement.matches(".milestone-search");
 const selection = active ? [document.activeElement.selectionStart, document.activeElement.selectionEnd] : null;
 const milestones = milestoneRows(sidebar, picker, priorityPicker, page, choice);
 replace(sidebar, milestones);
 paintPriorityPicker(priorityPicker, choice, page.counts);
 if (active) { const input = sidebar.querySelector(".milestone-search"); input.focus({preventScroll: true}); input.setSelectionRange(...selection); }
}
function milestoneRows(sidebar, picker, priorityPicker, page, choice) {
 const selected = selectedMilestones(choice), current = selected.length === 1 ? selected[0] : "";
 const entries = viewMilestones(page, choice), archived = choice.milestone_state === "closed";
 const selectionChoice = archived ? {...choice, view: "closed", kind: null} : choice;
 const url = item => archived && item.id ? milestoneURL(choice, item.id, item) : issueViewURL(choice, {milestone: item.id || null, milestones: null});
 const count = item => number(issueViewCount(item.counts, selectionChoice.view));
 sidebar.style.setProperty("--ms-fraction-width", Math.max(4, ...entries.map(item => count(item).length)) + "ch");
 const input = sidebar.querySelector(".milestone-search") || h("input", {class: "milestone-search", "data-key": "milestone-search", type: "search", placeholder: "Search", "aria-label": "Filter milestones", enterkeyhint: "search"});
 input.value = choice.milestone_query || "";
 input.oninput = () => {
  choice.milestone_query = input.value || null;
  history.replaceState(null, "", upstreamURL(milestonePanelURL(choice)));
  updateListLinks("milestone_query", input.value, path => path === "/issues" || path.startsWith("/issues/"));
  paintIssueFilters(sidebar, picker, priorityPicker, page, choice);
 };
 input.onkeydown = event => { if (event.key === "Escape") { event.preventDefault(); event.stopPropagation(); input.value = ""; input.oninput(); } };
 const archive = h("a", {class: "milestone-archive", "data-key": "milestone-archive", href: milestonePanelURL(choice, {milestone_state: archived ? null : "closed"}),
  onclick: event => {
   if (event.button || event.ctrlKey || event.metaKey || event.shiftKey || event.altKey) return;
   event.preventDefault(); choice.milestone_state = archived ? null : "closed";
   history.pushState(null, "", upstreamURL(milestonePanelURL(choice)));
   updateListLinks("milestone_state", choice.milestone_state, path => path === "/issues" || path.startsWith("/issues/"));
   paintIssueFilters(sidebar, picker, priorityPicker, page, choice);
  }}, archived ? "Open" : "Archived");
 const rows = [h("div", {class: "row ms-title milestone-title", "aria-label": "Milestones"}, priorityToggles(choice, page.counts), input),
  ...entries.map(item => {
   const id = String(item.id), chosen = selected.includes(id), counts = item.counts || {}, hits = issueViewCount(counts, selectionChoice.view, {milestone: item.id});
   const removed = chosen ? milestoneSelection(choice, selected.filter(value => value !== id), page.milestones) : null;
   const toggle = () => navigate(removed || milestoneSelection(selectionChoice, [...selected, id], page.milestones));
   return h("a", {"data-key": id, class: "row ms-row" + (hits === 0 ? " quiet" : "") + (selected.length && !chosen ? " repo-dimmed" : ""), href: removed || url(item), "aria-current": chosen ? "true" : null, "aria-pressed": String(!selected.length || chosen), role: "button",
    onclick: event => { if (!event.button && !event.ctrlKey && !event.metaKey && !event.shiftKey && !event.altKey) { event.preventDefault(); event.stopPropagation(); toggle(); } },
    onkeydown: event => { if (event.key === " ") { event.preventDefault(); toggle(); } },
    title: item.title + (milestoneBreakdown(counts) ? ": " + milestoneBreakdown(counts) : "")},
    h("span", {class: "ms-name", title: item.title}, issueListTitle(item)),
    h("span", {class: "ms-done"}, milestoneBar(counts, "done-bar"), h("span", {class: "ms-fraction"}, count(item))));
  }), ...(!entries.length ? [h("div", {class: "row milestone-empty"}, "No milestones match these filters")] : []), archive];
 picker.hidden = !entries.length;
 replace(picker, [{id: "", title: selected.length > 1 ? selected.length + " milestones" : "All milestones"}, ...entries].map(item => h("option", {value: url(item), title: item.title, selected: String(item.id) === current ? "" : null}, issueListTitle(item) + (item.id === "" ? "" : " " + count(item)))));
 return rows;
}

function milestonePanelURL(choice, patch = {}) { return "/issues?" + params({...choice, ...patch}); }

const issuePriorities = ["high", "medium", "low"];
function prioritySelection(choice, priorities) {
 return issueViewURL(choice, {priority: priorities.length ? issuePriorities.filter(priority => priorities.includes(priority)).join(",") : issuePriorities.join(",")});
}
function priorityToggles(choice, counts = {}) {
 const selected = (choice.priority || "high,medium").split(",");
 return h("div", {class: "milestone-priorities", role: "group", "aria-label": "Priority"}, issuePriorities.map(priority => {
  const chosen = selected.includes(priority), href = prioritySelection(choice, chosen ? selected.filter(value => value !== priority) : [...selected, priority]);
  return h("a", {"data-key": "priority-" + priority, class: "priority-toggle", href, role: "button", "aria-pressed": String(chosen),
   onkeydown: event => { if (event.key === " ") { event.preventDefault(); navigate(href); } }}, h("span", {class: "priority-name"}, priority[0].toUpperCase() + priority.slice(1)), h("b", {}, number(counts[priority] || 0)));
 }));
}

function paintPriorityPicker(picker, choice, counts) {
 const selected = (choice.priority || "high,medium").split(",");
 const title = priority => priority[0].toUpperCase() + priority.slice(1);
 replace(picker, [["high,medium", "High + medium"], ...issuePriorities.map(priority => [priority, title(priority)]), ["high,medium,low", "All priorities"]].map(([value, label]) =>
  h("option", {value: issueViewURL(choice, {priority: value}), selected: value === selected.join(",") ? "" : null}, label + (counts ? " (" + number(value.split(",").reduce((sum, priority) => sum + (counts[priority] || 0), 0)) + ")" : ""))));
}

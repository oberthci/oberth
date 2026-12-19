"use strict";
const milestoneViews = ["closed", "merged", "review", "working", "blocked", "idle", "backlog"];
function milestoneCount(counts = {}) {
 const views = counts.views || {};
 return number(views.closed) + "/" + number(milestoneViews.reduce((sum, key) => sum + (views[key] || 0), 0));
}
function milestoneBreakdown(counts = {}) {
 return milestoneViews.filter(key => counts.views?.[key] > 0).map(key => number(counts.views[key]) + " " + issueViewTitle(key)).join(" · ");
}
// The bar fills only done (closed) and in progress (merged, review, working);
// every other issue is the empty track that is left to start.
function milestoneBar(counts = {}, className = "milestone-bar") {
 const views = counts.views || {}, sum = keys => keys.reduce((total, key) => total + (views[key] || 0), 0);
 const total = sum(milestoneViews), done = sum(["closed"]), progress = sum(["merged", "review", "working"]);
 const label = total ? number(done) + " done · " + number(progress) + " in progress · " + number(total - done - progress) + " left" : "";
 const bar = h("span", {class: className, role: "img", "aria-label": label, title: label || null});
 for (const [kind, value] of [["done", done], ["progress", progress]]) if (value) {
  const part = h("i", {class: "segment-" + kind}); part.style.width = 100 * value / total + "%"; bar.append(part);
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
 const view = choice.milestone_state === "closed" ? "closed" : choice.view;
 return page.milestones.map(item => ({...item, counts: milestoneViewCounts(item.counts, view)}));
}
function selectedMilestones(choice) {
 return [...new Set((choice.milestones || choice.milestone || "").toString().split(",").filter(Boolean))];
}
function milestoneSelection(choice, ids, milestones) {
 // A parent includes its children; selecting a child replaces its parent.
 const added = ids.filter(id => !selectedMilestones(choice).includes(id));
 const scopes = ids.filter(id => !added.some(child => milestones.find(m => String(m.id) === child)?.milestones?.includes(Number(id))));
 const selected = scopes.filter(id => !scopes.some(other => other !== id && milestones.find(m => String(m.id) === id)?.milestones?.includes(Number(other))));
 return issueViewURL(choice, {milestone: selected.length === 1 ? selected[0] : null, milestones: selected.length > 1 ? selected.join(",") : null});
}
function paintIssueFilters(sidebar, picker, priorityPicker, page, choice, reload = () => {}) {
 const active = sidebar.contains(document.activeElement) && document.activeElement.matches(".milestone-search");
 const selection = active ? [document.activeElement.selectionStart, document.activeElement.selectionEnd] : null;
 const milestones = milestoneRows(sidebar, picker, priorityPicker, page, choice, reload);
 replace(sidebar, milestones);
 paintPriorityPicker(priorityPicker, choice, page.counts);
 if (active) { const input = sidebar.querySelector(".milestone-search"); input.focus({preventScroll: true}); input.setSelectionRange(...selection); }
}
function milestoneRows(sidebar, picker, priorityPicker, page, choice, reload) {
 const selected = selectedMilestones(choice), current = selected.length === 1 ? selected[0] : "";
 const entries = viewMilestones(page, choice), archived = choice.milestone_state === "closed";
 const selectionChoice = archived ? {...choice, view: "closed", kind: null} : choice;
 const url = item => archived && item.id ? milestoneURL(choice, item.id, item) : issueViewURL(choice, {milestone: item.id || null, milestones: null});
 const count = item => number(issueViewCount(item.counts, selectionChoice.view));
 const fractions = page.milestones.map(item => milestoneCount(item.counts));
 sidebar.style.setProperty("--ms-fraction-width", Math.max(4, ...fractions.map(fraction => fraction.length)) + "ch");
 const input = milestoneSearch(sidebar.querySelector(".milestone-search"), choice, reload);
 const rows = [h("div", {class: "row ms-title milestone-title", "aria-label": "Milestones"}, priorityToggles(choice, page.counts), input),
  ...entries.map((item, index) => {
   const id = String(item.id), chosen = selected.includes(id), counts = item.counts || {}, hits = issueViewCount(counts, selectionChoice.view, {milestone: item.id});
   const removed = chosen ? milestoneSelection(choice, selected.filter(value => value !== id), page.milestones) : null;
   const toggle = () => navigate(removed || milestoneSelection(selectionChoice, [...selected, id], page.milestones));
   return h("a", {"data-key": id, class: "row ms-row" + (hits === 0 ? " quiet" : "") + (selected.length && !chosen ? " repo-dimmed" : ""), href: removed || url(item), "aria-current": chosen ? "true" : null, "aria-pressed": String(!selected.length || chosen), role: "button",
    onclick: event => { if (!event.button && !event.ctrlKey && !event.metaKey && !event.shiftKey && !event.altKey) { event.preventDefault(); event.stopPropagation(); toggle(); } },
    onkeydown: event => { if (event.key === " ") { event.preventDefault(); toggle(); } },
    title: item.title + (milestoneBreakdown(counts) ? ": " + milestoneBreakdown(counts) : "")},
    h("span", {class: "ms-name", title: item.title}, issueListTitle(item)),
    h("span", {class: "ms-done"}, milestoneBar(page.milestones[index].counts, "done-bar"), h("span", {class: "ms-fraction"}, fractions[index])));
  }), ...(!entries.length ? [h("div", {class: "row milestone-empty"}, "No milestones match these filters")] : []), milestoneFooter(page, choice)];
 const choices = [{id: "", title: selected.length > 1 ? selected.length + " milestones" : "All milestones"}, ...entries];
 if (current && !entries.some(item => String(item.id) === current) && page.selectedMilestone) choices.push({...page.selectedMilestone, counts: page.counts});
 picker.hidden = choices.length === 1 && !selected.length;
 replace(picker, choices.map(item => h("option", {value: url(item), title: item.title, selected: String(item.id) === current ? "" : null}, issueListTitle(item) + (item.id === "" ? "" : " " + count(item)))));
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

function milestoneSearch(input, choice, reload) {
 input ||= h("input", {class: "milestone-search filter-input", "data-key": "milestone-search", type: "search", placeholder: "Filter milestones", "aria-label": "Filter milestones", enterkeyhint: "search"});
 input.value = choice.milestone_query || "";
 input.oninput = () => reload({milestone_query: input.value || null});
 input.onkeydown = event => { if (event.key === "Escape") { event.preventDefault(); event.stopPropagation(); input.value = ""; input.oninput(); } };
 return input;
}
function milestoneFooter(page, choice) {
 const workspace = page.workspace || {}, archived = choice.milestone_state === "closed";
 const cursor = (id, direction) => id ? milestonePanelURL(choice, {milestone_before: null, milestone_after: null, [direction]: id}) : null;
 const link = (text, href) => h(href ? "a" : "span", {href, "aria-disabled": href ? null : "true"}, text);
 return h("div", {class: "milestone-footer"},
  h("div", {class: "milestone-pages", role: "group", "aria-label": "Milestone pages"},
   link("< Newer", cursor(workspace.after, "milestone_after")),
   h("span", {class: "position"}, pagePosition(workspace, page.milestones.length)),
   link("Older >", cursor(workspace.before, "milestone_before"))),
  h("a", {class: "milestone-archive", href: milestonePanelURL(choice, {milestone_state: archived ? null : "closed", milestone_before: null, milestone_after: null})}, archived ? "Open" : "Archived"),
  selectedMilestones(choice).length ? h("a", {class: "milestone-clear", href: issueViewURL(choice, {milestone: null, milestones: null})}, "Show all") : null
 );
}
function milestoneSummary(issue, expanded = false) {
 if (!issue?.id) return null;
 const counts = issue.milestone_summary?.counts, body = issue.body || "";
 const preview = Array.from(body.split("\n").slice(0, 3).join("\n")).slice(0, 180).join(""), remainder = body.slice(preview.length).replace(/^\n/, "");
 const url = "/issues?milestone=" + issue.id;
 const copy = h("button", {type: "button", onclick: async () => {
  try { await navigator.clipboard.writeText(new URL(url, location.href).href); copy.textContent = "Copied"; }
  catch { copy.textContent = "Copy failed"; }
 }}, "Copy link");
 return h("section", {class: "milestone-summary", "data-key": String(issue.id), "aria-label": "Selected milestone"},
  h("div", {class: "milestone-summary-title"}, h("a", {href: url}, issue.title), copy),
  h("div", {class: "milestone-summary-facts"}, issue.due ? "Due " + issue.due : "No due date",
   counts ? " · " + number(counts.open) + " open · " + number(counts.closed) + " closed" : " · " + (issue.milestone_summary_reason || "Progress unavailable")),
  preview ? h("pre", {class: "milestone-intent"}, preview) : null,
  remainder ? h("details", {open: expanded ? "" : null}, h("summary", {}, "More"), h("pre", {class: "milestone-intent"}, remainder)) : null);
}

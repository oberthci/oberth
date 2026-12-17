"use strict";
// Views compose today's disjoint status streams, in the API's issue-ID order.
const issueViewDefinitions = {
 all: {title: "Open"},
 working: {title: "Working", short: "Work"},
 review: {title: "Review", short: "Rev"},
 blocked: {title: "Blocked", short: "Block"},
 idle: {title: "Idle"},
 merged: {title: "Merged"},
 backlog: {title: "Backlog"},
 closed: {title: "Closed", state: "closed"}
};
const issueViews = Object.entries(issueViewDefinitions).map(([key, spec]) => [key, spec.title]);
function issueViewState(view) { return issueViewDefinitions[view].state || "open"; }
function issueViewCount(counts = {}, view) {
 if (view === "all" || view === "closed") return counts[view === "all" ? "open" : "closed"] || 0;
 return counts.views?.[view] || 0;
}
const issueViewTitle = view => issueViewDefinitions[view].title;
function issueViewURL(choice, patch = {}) {
 const next = {...choice, before: null, after: null, ...patch};
 if (["view", "query", "priority", "repo", "label", "kind"].some(key => Object.hasOwn(patch, key))) { next.milestone_before = null; next.milestone_after = null; }
 return "/issues?" + params(next);
}
function milestoneDefaultView(milestone) { return milestone && (milestone.state === "closed" || milestone.counts?.open === 0) ? "closed" : "all"; }
function milestoneURL(choice, id, milestone) {
 if (!id) return issueViewURL(choice, {milestone: null, milestones: null, kind: null});
 return issueViewURL(choice, {view: milestoneDefaultView(milestone), milestones: null, milestone: id, kind: null});
}
function pageSide(title, rows, summary = "", action = null) {
 return h("aside", {class: "milestones page-side", "aria-label": title},
  h("div", {class: "row ms-title"}, h("span", {}, title), h("span", {class: "muted"}, summary), action), rows);
}
function filterWorkspace(tabs, content, sidebar, classes = "") {
 return h("div", {class: "workspace filter-workspace filter-body " + classes}, h("section", {class: "issue-list list-panel"}, tabs,
  h("div", {class: "filter-results"}, content)), sidebar);
}
function pageFact(label, value, title = typeof value === "string" ? value : null) {
 return h("div", {class: "row ms-row page-fact"}, h("span", {class: "muted"}, label), h("span", {class: "fact-value", title}, value));
}
function issueViewTabs(page, choice) {
 const definitions = issueViews.map(([view, title]) => [view, title, issueViewCount(page.counts, view, choice), null, issueViewDefinitions[view].short || title]);
 if (page.presence) definitions.splice(2, 0, ["agents", "Agents", page.presence.online, null, "Agents", {href: "/issues?agents=online", title: agentVendors(page.presence)}]);
 return viewTabs(definitions, choice.view, view => issueViewURL(choice, {view}), "Issue views");
}

async function readIssueView(choice, view, signal) {
 return readIssuePage({...choice, view, state: issueViewState(view), limit: 50}, signal);
}
function issueTitleCell(issue) {
 const reason = releasedText(issue);
 return h("span", {class: "issue-title"}, h("span", {class: "title", title: issue.title, "data-short-title": issue.short_title ? "true" : null}, issueListTitle(issue)),
  issue.milestones?.length ? h("span", {class: "issue-milestones", title: "Milestones: " + issue.milestones.map(id => "#" + id).join(", ")}, issue.milestones.map(id => "#" + id).join(" · ")) : null,
  h("span", {class: "issue-fit labels"}, issueLabels(issue)), reason ? h("span", {class: "issue-reason"}, reason) : null,
  !reason && issue.work_status === "waiting" ? h("span", {class: "blocked-reason"}, issue.waiting_reason || "no reason given") : null);
}
function issueViewColumns(view) {
 const columns = [["#", "issue-id"], ["Issue", "issue-title"], ["Repo", "place"]];
 if (view === "all") columns.push(["Status", "state-heading"]);
 return [...columns, ["Agent", "agent"], ["Last activity", "touched"]];
}

// Exact-zero list tabs are dim text; empty detail tabs stay reachable. Omitted counts have no badge.
function viewTabs(definitions, current, url, label, disableEmpty = true, controls = [], glossary = true) {
 const more = definitions.length > 3 || controls.length > 0;
 const disabled = (count, link) => disableEmpty && count === 0 && !link.href;
 return h("div", {class: "lens-tabs", role: "navigation", "aria-label": label}, definitions.map(([key, title, count, tone, short, link = {}]) => {
  const zero = disableEmpty && count === 0, inactive = disabled(count, link);
  const tab = h(inactive ? "span" : "a", {class: "ltab " + key + (tone ? " " + tone : "") + (zero ? " none" : ""), href: inactive ? null : link.href || url(key), title: link.title,
   "aria-current": current === key ? "page" : null, "aria-disabled": inactive ? "true" : null}, short ? h("span", {class: "tab-title", "data-short": short, title}, title) : title, count === undefined ? null : h("b", {}, count === null ? "?" : number(count)));
  return tab;
 }), more ? h("select", {class: "tab-more", "aria-label": "More " + label.toLowerCase(), onchange: event => { if (event.target.value) navigate(event.target.value); }},
  h("option", {value: "", selected: "", disabled: ""}, "More"), definitions.map(([key, title, count, , , link = {}]) => h("option", {value: link.href || url(key), title: link.title, disabled: disabled(count, link) ? "" : null}, title + (count === undefined ? "" : " " + (count === null ? "?" : number(count)))))) : null,
 glossary ? tabGlossary(definitions, label) : null, controls);
}

// Measure full labels and only rendered controls after a paint or viewport resize.
function fitTabs(root) {
 fitRepoHistory(root);
 fitIssueHolders(root);
 fitRunMessages(root);
 for (const strip of root.querySelectorAll(".lens-tabs")) {
  if (!strip.querySelector(".tab-more")) continue;
  strip.classList.remove("tabs-folded");
  const children = [...strip.children].filter(node => node.getClientRects().length);
  const gap = parseFloat(getComputedStyle(strip).columnGap) || 0;
  const width = children.reduce((sum, node) => {
   const style = getComputedStyle(node);
   return sum + node.getBoundingClientRect().width + (parseFloat(style.marginLeft) || 0) + (parseFloat(style.marginRight) || 0);
  }, gap * (children.length - 1));
  strip.classList.toggle("tabs-folded", width > strip.clientWidth + .5);
 }
}

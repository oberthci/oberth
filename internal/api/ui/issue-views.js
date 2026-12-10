"use strict";
// Views compose today's disjoint status streams, in the API's issue-ID order.
const issueViewDefinitions = {
 all: {title: "All"},
 working: {title: "Working", short: "Work", statuses: ["active"]},
 review: {title: "Review", short: "Rev", statuses: ["review"]},
 blocked: {title: "Blocked", short: "Block", statuses: ["waiting"]},
 idle: {title: "Idle"},
 merged: {title: "Merged", statuses: ["landed"]},
 closed: {title: "Closed", state: "closed"}
};
const issueViews = Object.entries(issueViewDefinitions).map(([key, spec]) => [key, spec.title]);
function issueFilterView(choice) {
 return choice.state === "closed" ? "closed" : choice.stale === "true" ? "idle" : issueViews.find(([key]) => issueViewDefinitions[key].statuses?.includes(choice.work_status))?.[0];
}
function issueViewState(view) { return issueViewDefinitions[view].state || "open"; }
function issueViewCount(counts = {}, view) {
 if (view === "all" || view === "closed") return counts[view === "all" ? "open" : "closed"] || 0;
 if (view === "merged" && counts.landed === null) return null;
 return counts.views?.[view] || 0;
}
const issueViewTitle = view => issueViewDefinitions[view].title;
function issueViewURL(choice, patch = {}) {
 const next = {...choice, before: null, after: null, ...patch};
 if (!next.query) next.returnView = null;
 else if (patch.view && !Object.hasOwn(patch, "query")) next.returnView = patch.view;
 return "/issues?" + params(next);
}
function milestoneDefaultView(milestone) { return milestone && (milestone.state === "closed" || milestone.counts?.open === 0) ? "closed" : "all"; }
function milestoneURL(choice, id, milestone) {
 if (!id) return issueViewURL(choice, {milestone: null, unassigned: null, kind: null});
 return issueViewURL(choice, {view: milestoneDefaultView(milestone), milestone: id === "none" ? null : id, unassigned: id === "none" ? "true" : null, kind: null, state: null, work_status: null, stale: null});
}
function pageSide(title, rows, summary = "") {
 return h("aside", {class: "milestones page-side", "aria-label": title},
  h("div", {class: "row ms-title"}, h("span", {}, title), h("span", {class: "muted"}, summary)), rows);
}
function pageFact(label, value) {
 return h("div", {class: "row ms-row page-fact"}, h("span", {class: "muted"}, label), h("span", {class: "fact-value", title: typeof value === "string" ? value : null}, value));
}
function issueViewTabs(page, choice) {
 const tabs = viewTabs(issueViews.map(([view, title]) => [view, title, issueViewCount(page.counts, view, choice), null, issueViewDefinitions[view].short || title]), choice.view,
  view => issueViewURL(choice, {view, state: null, work_status: null, stale: null}), "Issue views");
 tabs.append(h("span", {class: "tab-agents"}, milestoneAgents(page.presence)));
 return tabs;
}

async function readIssueView(choice, view, signal) {
 return readIssuePage({...choice, view, state: issueViewState(view), work_status: null, stale: null, working: null, limit: 50}, signal);
}
// #2216 work lease integration point: extend these view columns when linked runs exist.
function issueViewRow(issue, back, now, view) {
 if (view === "blocked") return h("a", {class:"row",href:"/issues/" + issue.id + back,"data-key":String(issue.id)},
  h("span",{class:"issue-id"},"#"+issue.id), h("span",{class:"issue-title"},h("span",{class:"title",title:issue.title},issue.title)),
  h("span",{class:"blocked-reason"},issue.waiting_reason || "no reason given"));
 if (!["working", "idle"].includes(view)) return issueRow(issue, back, now);
 const who = issueWorker(issue, now);
 return h("a", {class: "row" + (issue.stale ? " is-stale" : ""), href: "/issues/" + issue.id + back, "data-key": String(issue.id)},
  h("span", {class: "issue-id"}, "#" + issue.id), h("span", {class: "issue-title"}, h("span", {class: "title", title: issue.title}, issue.title)),
  h("span", {class: "place", title: issue.repo || "-"}, issue.repo?.split("/").at(-1) || "-"),
  view === "idle" ? workChip("idle") : null, who,
  view === "idle" ? h("span", {class: "quiet-age", title: "Updated " + fullTime(issue.updated_at)}, "quiet ", time(issue.updated_at, {}, now)) : null);
}
function issueViewColumns(view) {
 return {blocked: [["#", "issue-id"], ["Issue", "issue-title"], ["Reason", "blocked-reason"]], working: [["#", "issue-id"], ["Issue", "issue-title"], ["Repo", "place"], ["Agent", "holder"]],
  idle: [["#", "issue-id"], ["Issue", "issue-title"], ["Repo", "place"], ["Status", "state-heading"], ["Holder", "holder"], ["Quiet", "quiet-age"]]}[view]
  || [["#", "issue-id"], ["Issue", "issue-title"], ["Repo", "place"], ["Status", "state-heading"], ["Agent", "agent"], ["Account", "account"], ["Updated", "touched"]];
}

// Exact-zero list tabs are dim text; empty detail tabs stay reachable. Omitted counts have no badge.
function viewTabs(definitions, current, url, label, disableEmpty = true) {
 return h("div", {class: "lens-tabs", role: "navigation", "aria-label": label}, definitions.map(([key, title, count, tone, short]) => {
  const disabled = disableEmpty && count === 0;
  const tab = h(disabled ? "span" : "a", {class: "ltab " + key + (tone ? " " + tone : "") + (disabled ? " none" : ""), href: disabled ? null : url(key),
   "aria-current": current === key ? "page" : null, "aria-disabled": disabled ? "true" : null}, short ? h("span", {class: "tab-title", "data-short": short, title}, title) : title, count === undefined ? null : h("b", {}, count === null ? "?" : number(count)));
  if (key === "idle") { const info = statusInfo("idle"); if (info) tab.append(info); }
  return tab;
 }));
}

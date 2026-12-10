"use strict";
// Views compose today's disjoint status streams, in the API's issue-ID order.
const issueViewDefinitions = {
 all: {title: "All", selector: "all"},
 moving: {title: "Working", selector: "working", statuses: ["active"]},
 review: {title: "Review", selector: "review", statuses: ["review"]},
 waiting: {title: "Blocked", selector: "blocked", statuses: ["waiting"]},
 stuck: {title: "Idle", selector: "idle"},
 close: {title: "Merged", selector: "merged", statuses: ["landed"]},
 closed: {title: "Closed", selector: "closed", state: "closed"}
};
const issueViews = Object.entries(issueViewDefinitions).map(([key, spec]) => [key, spec.title]);
function legacyIssueView(choice) {
 return choice.state === "closed" ? "closed" : choice.stale === "true" ? "stuck" : issueViews.find(([key]) => issueViewDefinitions[key].statuses?.includes(choice.work_status))?.[0];
}
function issueViewState(view) { return issueViewDefinitions[view].state || "open"; }
function issueViewCount(counts = {}, view) {
 const spec = issueViewDefinitions[view];
 if (view === "all" || view === "closed") return counts[view === "all" ? "open" : "closed"] || 0;
 if (view === "close" && counts.landed === null) return null;
 return counts.views?.[spec.selector] || 0;
}
const issueViewTitle = view => issueViewDefinitions[view].title;
function issueViewURL(choice, patch = {}) {
 const next = {...choice, before: null, after: null, ...patch};
 if (!next.query) next.returnView = null;
 else if (patch.view && !Object.hasOwn(patch, "query")) next.returnView = patch.view;
 return "/issues?" + params(next);
}
function milestoneURL(choice, id) {
 if (!id) return issueViewURL(choice, {milestone: null, unassigned: null, kind: null});
 return issueViewURL(choice, {view: "all", milestone: id === "none" ? null : id, unassigned: id === "none" ? "true" : null, kind: null, state: null, work_status: null, stale: null});
}
function pageSide(title, rows, summary = "") {
 return h("aside", {class: "milestones page-side", "aria-label": title},
  h("div", {class: "row ms-title"}, h("span", {}, title), h("span", {class: "muted"}, summary)), rows);
}
function pageFact(label, value) {
 return h("div", {class: "row ms-row page-fact"}, h("span", {class: "muted"}, label), h("span", {class: "fact-value", title: typeof value === "string" ? value : null}, value));
}
function issueViewTabs(page, choice) {
 const tabs = viewTabs(issueViews.map(([view, title]) => [view, title, issueViewCount(page.counts, view, choice)]), choice.view,
  view => issueViewURL(choice, {view, state: null, work_status: null, stale: null}), "Issue views");
 tabs.append(h("span", {class: "tab-agents"}, milestoneAgents(page.presence)));
 return tabs;
}

function issuePageCursors(page) {
 return {...page, next_after: page.issues.length && page.offset > 0 ? page.issues[0].id : 0,
  next_before: page.issues.length && page.offset + page.issues.length < page.total ? page.issues.at(-1).id : 0};
}
async function readIssueView(choice, view, signal) {
 const spec = issueViewDefinitions[view];
 return readIssuePage({...choice, view: spec.selector, state: issueViewState(view), work_status: null, stale: null, working: null, limit: 50}, signal);
}
// #2216 work lease integration point: extend these view columns when linked runs exist.
function issueViewRow(issue, back, now, view) {
 if (view === "waiting") return h("a", {class:"row",href:"/issues/" + issue.id + back,"data-key":String(issue.id)},
  h("span",{class:"issue-id"},"#"+issue.id), h("span",{class:"issue-title"},h("span",{class:"title",title:issue.title},issue.title)),
  h("span",{class:"blocked-reason"},issue.waiting_reason || "no reason given"));
 if (!["moving", "stuck"].includes(view)) return issueRow(issue, back, now);
 const who = issueWorker(issue, now);
 return h("a", {class: "row" + (issue.stale ? " is-stale" : ""), href: "/issues/" + issue.id + back, "data-key": String(issue.id)},
  h("span", {class: "issue-id"}, "#" + issue.id), h("span", {class: "issue-title"}, h("span", {class: "title", title: issue.title}, issue.title)),
  h("span", {class: "place", title: issue.repo || "-"}, issue.repo?.split("/").at(-1) || "-"),
  view === "stuck" ? workChip("idle") : null, who,
  view === "stuck" ? h("span", {class: "quiet-age", title: "Updated " + fullTime(issue.updated_at)}, "quiet ", time(issue.updated_at, {}, now)) : null);
}
function issueViewColumns(view) {
 return {waiting: [["#", "issue-id"], ["Issue", "issue-title"], ["Reason", "blocked-reason"]], moving: [["#", "issue-id"], ["Issue", "issue-title"], ["Repo", "place"], ["Agent", "holder"]],
  stuck: [["#", "issue-id"], ["Issue", "issue-title"], ["Repo", "place"], ["Status", "state-heading"], ["Holder", "holder"], ["Quiet", "quiet-age"]]}[view]
  || [["#", "issue-id"], ["Issue", "issue-title"], ["Repo", "place"], ["Status", "state-heading"], ["Agent", "agent"], ["Account", "account"], ["Updated", "touched"]];
}

// Exact-zero list tabs are dim text; empty detail tabs stay reachable. Omitted counts have no badge.
function viewTabs(definitions, current, url, label, disableEmpty = true) {
 return h("div", {class: "lens-tabs", role: "navigation", "aria-label": label}, definitions.map(([key, title, count, tone]) => {
  const disabled = disableEmpty && count === 0;
  const tab = h(disabled ? "span" : "a", {class: "ltab " + key + (tone ? " " + tone : "") + (disabled ? " none" : ""), href: disabled ? null : url(key),
   "aria-current": current === key ? "page" : null, "aria-disabled": disabled ? "true" : null}, title, count === undefined ? null : h("b", {}, count === null ? "?" : number(count)));
  if (key === "stuck") { const info = statusInfo("idle"); if (info) tab.append(info); }
  return tab;
 }));
}

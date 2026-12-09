"use strict";
// Views compose today's disjoint status streams, in the API's issue-ID order.
const issueViewDefinitions = {
 all: {title: "All", counts: ["open"]},
 moving: {title: "In progress", statuses: ["active"], excludeStale: true},
 stuck: {title: "Stuck", counts: ["stale"], stale: "true"},
 close: {title: "Can close", statuses: ["landed", "released"]},
 waiting: {title: "Waiting", statuses: ["waiting", "review"]},
 todo: {title: "Not started", statuses: ["todo"]},
 closed: {title: "Closed", counts: ["closed"], state: "closed"}
};
const issueViews = Object.entries(issueViewDefinitions).map(([key, spec]) => [key, spec.title]);
function legacyIssueView(choice) {
 return choice.state === "closed" ? "closed" : choice.stale === "true" ? "stuck" : issueViews.find(([key]) => issueViewDefinitions[key].statuses?.includes(choice.work_status))?.[0];
}
function issueViewState(view, choice = {}) {
 return view === "all" && choice.milestone ? "all" : issueViewDefinitions[view].state || "open";
}
function issueViewCount(counts = {}, view, choice = {}) {
 const spec = issueViewDefinitions[view], keys = issueViewState(view, choice) === "all" ? ["open", "closed"] : spec.statuses || spec.counts;
 const count = keys.some(key => counts[key] === null) ? null : keys.reduce((n, key) => n + (counts[key] || 0), 0);
 return spec.excludeStale ? Math.max(0, count - (counts.stale_active || 0)) : count;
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
 return h("div", {}, viewTabs(issueViews.map(([view, title]) => [view, title, issueViewCount(page.counts, view, choice)]), choice.view,
  view => issueViewURL(choice, {view, state: null, work_status: null, stale: null}), "Issue views"), h("div", {class: "view-summary"}, h("span", {class: "muted view-hint"}, "Stuck also appears under its status"),
  h("span", {class: "tab-agents"}, milestoneAgents(page.presence)),
  page.delivery_incomplete ? h("span", {class: "workspace-stat"}, "Delivery evidence unavailable") : null,
  ["label", "repo"].filter(key => choice[key]).map(key => h("span", {class: "issue-filter", "data-filter": key}, key + " " + choice[key] + " · ", h("a", {href: issueViewURL(choice, {[key]: null})}, "Show all")))));
}
function issuePageCursors(page) {
 return {...page, next_after: page.issues.length && page.offset > 0 ? page.issues[0].id : 0,
  next_before: page.issues.length && page.offset + page.issues.length < page.total ? page.issues.at(-1).id : 0};
}
async function readIssueView(choice, view, signal) {
 const spec = issueViewDefinitions[view], statuses = spec.statuses;
 const base = {...choice, view: null, state: issueViewState(view, choice), work_status: null, stale: spec.stale || null, limit: 50};
 if (statuses?.length > 1) {
  const pages = await Promise.all(statuses.map(work_status => readIssuePage({...base, work_status}, signal)));
  const rows = pages.flatMap(page => page.issues).sort((a, b) => b.id - a.id), issues = choice.after ? rows.slice(-50) : rows.slice(0, 50);
  const offset = choice.after ? pages.reduce((n, page) => n + page.offset + page.issues.length, 0) - issues.length : pages.reduce((n, page) => n + page.offset, 0);
  return issuePageCursors({...pages[0], issues, offset, total: pages.reduce((n, page) => n + page.total, 0)});
 }
 if (!spec.excludeStale) return readIssuePage({...base, work_status: statuses?.[0]}, signal);
 return readIssuePage({...base, work_status: statuses[0], exclude_stale: true}, signal);
}
// #2216 work lease integration point: extend these view columns when linked runs exist.
function issueViewRow(issue, back, now, view) {
 if (!["moving", "stuck"].includes(view)) return issueRow(issue, back, now);
 const holder = issue.lock;
 const who = h("span", {class: "holder" + (holder ? "" : " none"), title: holder ? [holder.owner, holder.host].filter(Boolean).join(" on ") : null},
  holder ? [view === "moving" ? vendorGlyph(holder.vendor || "other") : "was ", h("span", {class: "holder-name", title: holder.owner}, holder.owner),
   view === "moving" && holder.host ? h("span", {class: "holder-host muted", title: holder.host}, "on " + holder.host) : null] : "-");
 return h("a", {class: "row" + (issue.stale ? " is-stale" : ""), href: "/issues/" + issue.id + back, "data-key": String(issue.id)},
  h("span", {class: "issue-id"}, "#" + issue.id), h("span", {class: "issue-title"}, h("span", {class: "title", title: issue.title}, issue.title)),
  h("span", {class: "place", title: issue.repo || "-"}, issue.repo?.split("/").at(-1) || "-"),
  view === "stuck" ? workChip(issue.status) : null, who,
  view === "stuck" ? h("span", {class: "quiet-age", title: "Updated " + fullTime(issue.updated_at)}, "quiet " + span(now - Date.parse(issue.updated_at))) : null);
}
function issueViewColumns(view) {
 return {moving: [["#", "issue-id"], ["Issue", "issue-title"], ["Repo", "place"], ["Agent", "holder"]],
  stuck: [["#", "issue-id"], ["Issue", "issue-title"], ["Repo", "place"], ["Status", "state-heading"], ["Holder", "holder"], ["Quiet", "quiet-age"]]}[view]
  || [["#", "issue-id"], ["Issue", "issue-title"], ["Repo", "place"], ["Status", "state-heading"], ["Agent", "agent"], ["Account", "account"], ["Updated", "touched"]];
}

// Exact-zero list tabs are dim text; empty detail tabs stay reachable. Omitted counts have no badge.
function viewTabs(definitions, current, url, label, disableEmpty = true) {
 return h("div", {class: "lens-tabs", role: "navigation", "aria-label": label}, definitions.map(([key, title, count, tone]) => {
  const disabled = disableEmpty && count === 0;
  return h(disabled ? "span" : "a", {class: "ltab " + key + (tone ? " " + tone : "") + (disabled ? " none" : ""), href: disabled ? null : url(key),
   "aria-current": current === key ? "page" : null, "aria-disabled": disabled ? "true" : null}, title, count === undefined ? null : h("b", {}, count === null ? "?" : number(count)));
 }));
}

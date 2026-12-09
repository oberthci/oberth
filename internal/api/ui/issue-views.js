"use strict";
// Views compose today's disjoint status streams, in the API's issue-ID order.
const issueViewDefinitions = {
 moving: {title: "In progress", statuses: ["active"], excludeStale: true},
 stuck: {title: "Stuck", counts: ["stale"], stale: "true"},
 close: {title: "Can close", statuses: ["landed", "released"]},
 waiting: {title: "Waiting", statuses: ["waiting", "review"]},
 todo: {title: "Not started", statuses: ["todo"]},
 all: {title: "All open", counts: ["open"]},
 closed: {title: "Closed", counts: ["closed"], state: "closed"}
};
const issueViews = Object.entries(issueViewDefinitions).map(([key, spec]) => [key, spec.title]);
function legacyIssueView(choice) {
 return choice.state === "closed" ? "closed" : choice.stale === "true" ? "stuck" : issueViews.find(([key]) => issueViewDefinitions[key].statuses?.includes(choice.work_status))?.[0];
}
function issueViewCount(counts = {}, view, staleActive = 0) {
 const spec = issueViewDefinitions[view], keys = spec.statuses || spec.counts;
 const count = keys.some(key => counts[key] === null) ? null : keys.reduce((n, key) => n + (counts[key] || 0), 0);
 return spec.excludeStale ? Math.max(0, count - staleActive) : count;
}
const defaultIssueView = (counts, staleActive) => issueViewCount(counts, "moving", staleActive) ? "moving" : counts.stale ? "stuck" : "all";
const issueViewTitle = view => issueViewDefinitions[view].title;
function issueViewURL(choice, patch = {}) {
 return "/issues?" + params({...choice, before: null, after: null, ...patch});
}
// The same tab strip serves list views and detail tabs. Empty detail tabs stay reachable.
function pageViewTabs(definitions, current, url, label, disableEmpty = true) {
 return h("div", {class: "lens-tabs", role: "navigation", "aria-label": label}, definitions.map(([key, title, count, tone]) => {
  const disabled = disableEmpty && count === 0;
  return h(disabled ? "span" : "a", {class: "ltab " + (tone || key) + (disabled ? " none" : ""), href: disabled ? null : url(key),
   "aria-current": key === current ? "page" : null, "aria-disabled": disabled ? "true" : null}, title, count == null ? null : h("b", {}, count === "?" ? "?" : number(count)));
 }));
}
function pageSide(title, rows, summary = "") {
 return h("aside", {class: "milestones page-side", "aria-label": title},
  h("div", {class: "row ms-title"}, h("span", {}, title), h("span", {class: "muted"}, summary)), rows);
}
function pageFact(label, value) {
 return h("div", {class: "row ms-row page-fact"}, h("span", {class: "muted"}, label), h("span", {class: "fact-value", title: typeof value === "string" ? value : null}, value));
}
function issueViewTabs(page, choice, staleActive) {
 return h("div", {}, viewTabs(issueViews.map(([view, title]) => [view, title, issueViewCount(page.counts, view, staleActive)]), choice.view,
  view => issueViewURL(choice, {view, state: null, work_status: null, stale: null}), "Issue views"), h("div", {class: "view-summary"}, h("span", {class: "muted view-hint"}, "Stuck also appears under its status"),
  page.delivery_incomplete ? h("span", {class: "workspace-stat"}, "Delivery evidence unavailable") : null,
  ["label", "repo"].filter(key => choice[key]).map(key => h("span", {class: "issue-filter", "data-filter": key}, key + " " + choice[key] + " · ", h("a", {href: issueViewURL(choice, {[key]: null})}, "Show all")))));
}
function issuePageCursors(page) {
 return {...page, next_after: page.issues.length && page.offset > 0 ? page.issues[0].id : 0,
  next_before: page.issues.length && page.offset + page.issues.length < page.total ? page.issues.at(-1).id : 0};
}
async function readIssueView(choice, view, signal, staleActive) {
 const spec = issueViewDefinitions[view], statuses = spec.statuses;
 const base = {...choice, view: null, state: spec.state || "open", work_status: null, stale: spec.stale || null, limit: 50};
 if (statuses?.length > 1) {
  const pages = await Promise.all(statuses.map(work_status => readIssuePage({...base, work_status}, signal)));
  const rows = pages.flatMap(page => page.issues).sort((a, b) => b.id - a.id), issues = choice.after ? rows.slice(-50) : rows.slice(0, 50);
  const offset = choice.after ? pages.reduce((n, page) => n + page.offset + page.issues.length, 0) - issues.length : pages.reduce((n, page) => n + page.offset, 0);
  return issuePageCursors({...pages[0], issues, offset, total: pages.reduce((n, page) => n + page.total, 0)});
 }
 if (!spec.excludeStale) return readIssuePage({...base, work_status: statuses?.[0]}, signal);
 const active = {...base, work_status: statuses[0]};
 const [page, staleTotal] = await Promise.all([readMovingPage(choice, active, signal), staleActive ?? readIssuePage({...active, before: null, after: null, stale: "true", limit: 1}, signal).then(page => page.total)]);
 return issuePageCursors({...page, total: page.total - staleTotal, offset: page.offset ?? page.total - staleTotal});
}
async function readMovingPage(choice, active, signal) {
 let page = await readIssuePage(active, signal), first = page, issues = page.issues.filter(issue => !issue.stale);
 // Retain at most 99 candidates; stale rows never shorten a page or hide its continuation.
 while (issues.length < 50 && (choice.after ? page.next_after : page.next_before)) {
  page = await readIssuePage({...active, before: choice.after ? null : page.next_before, after: choice.after ? page.next_after : null}, signal);
  issues = issues.concat(page.issues.filter(issue => !issue.stale));
 }
 issues.sort((a, b) => b.id - a.id); issues = choice.after ? issues.slice(-50) : issues.slice(0, 50);
 let offset = choice.before ? null : 0;
 if (issues.length && (choice.before || choice.after)) {
  const newer = {...active, before: null, after: issues[0].id, limit: 1};
  const [all, quiet] = await Promise.all([readIssuePage(newer, signal), readIssuePage({...newer, stale: "true"}, signal)]);
  offset = all.offset + all.issues.length - quiet.offset - quiet.issues.length;
 }
 return {...first, issues, offset};
}
// Read totals and raw milestone counters together; metadata can arrive in parallel.
async function staleActiveCounts(signal) {
 const counts = new Map();
 let before, total = 0;
 do {
  const page = await readIssuePage({state: "open", work_status: "active", stale: "true", before, limit: 50}, signal);
  if (!before) total = page.total;
  for (const issue of page.issues) countStaleActive(counts, issue);
  before = page.next_before;
 } while (before && !signal.aborted);
 return {total, counts};
}
function countStaleActive(counts, issue) {
 const id = issue.milestone || 0;
 counts.set(id, (counts.get(id) || 0) + 1);
}
function milestoneStaleCounts(counts, milestones) {
 const result = new Map([[0, counts.get(0) || 0], ...milestones.map(m => [m.id, counts.get(m.id) || 0])]);
 for (const milestone of milestones) if (milestone.milestone && result.has(milestone.milestone)) {
  result.set(milestone.milestone, result.get(milestone.milestone) + (counts.get(milestone.id) || 0));
 }
 return result;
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

// Shared tab row: an exact zero is dim text, never an empty destination.
function viewTabs(definitions, current, url, label) {
 return h("div", {class: "lens-tabs", role: "navigation", "aria-label": label}, definitions.map(([key, title, count, tone]) =>
  h(count === 0 ? "span" : "a", {class: "ltab " + key + (tone ? " " + tone : "") + (count === 0 ? " none" : ""), href: count === 0 ? null : url(key),
   "aria-current": current === key ? "page" : null, "aria-disabled": count === 0 ? "true" : null}, title, h("b", {}, count === null ? "?" : number(count)))));
}

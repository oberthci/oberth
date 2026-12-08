"use strict";
// Views compose today's disjoint status streams, in the API's issue-ID order.
const issueViews = [["moving", "In progress"], ["stuck", "Stuck"], ["close", "Can close"], ["waiting", "Waiting"], ["todo", "Not started"], ["all", "All open"], ["closed", "Closed"]];
function issueViewCount(counts = {}, view, staleActive = 0) {
 const sum = keys => keys.some(key => counts[key] === null) ? null : keys.reduce((n, key) => n + (counts[key] || 0), 0);
 if (view === "moving") return Math.max(0, (counts.active || 0) - staleActive);
 return sum({stuck: ["stale"], close: ["landed", "released"], waiting: ["waiting", "review"], todo: ["todo"], all: ["open"], closed: ["closed"]}[view]);
}
const defaultIssueView = (counts, staleActive) => issueViewCount(counts, "moving", staleActive) ? "moving" : counts.stale ? "stuck" : "all";
const issueViewTitle = view => issueViews.find(([key]) => key === view)[1];
function issueViewURL(choice, patch = {}) {
 return "/issues?" + params({...choice, before: null, after: null, ...patch});
}
function issueViewTabs(page, choice, staleActive) {
 return h("div", {class: "lens-tabs", role: "navigation", "aria-label": "Issue views"}, issueViews.map(([view, title]) => {
  const count = issueViewCount(page.counts, view, staleActive), current = view === choice.view;
  return h(count === 0 ? "span" : "a", {class: "ltab " + view + (count === 0 ? " none" : ""), href: count === 0 ? null : issueViewURL(choice, {view, state: null, work_status: null, stale: null}),
   "aria-current": current ? "page" : null, "aria-disabled": count === 0 ? "true" : null}, title, h("b", {}, count === null ? "?" : number(count)));
 }));
}
function issuePageCursors(page) {
 return {...page, next_after: page.issues.length && page.offset > 0 ? page.issues[0].id : 0,
  next_before: page.issues.length && page.offset + page.issues.length < page.total ? page.issues.at(-1).id : 0};
}
async function readIssueView(choice, view, signal, staleActive) {
 const base = {...choice, view: null, state: view === "closed" ? "closed" : "open", work_status: null, stale: null, limit: 50};
 const statuses = {close: ["landed", "released"], waiting: ["waiting", "review"]}[view];
 if (statuses) {
  const pages = await Promise.all(statuses.map(work_status => readIssuePage({...base, work_status}, signal)));
  const rows = pages.flatMap(page => page.issues).sort((a, b) => b.id - a.id), issues = choice.after ? rows.slice(-50) : rows.slice(0, 50);
  const offset = choice.after ? pages.reduce((n, page) => n + page.offset + page.issues.length, 0) - issues.length : pages.reduce((n, page) => n + page.offset, 0);
  return issuePageCursors({...pages[0], issues, offset, total: pages.reduce((n, page) => n + page.total, 0)});
 }
 if (view !== "moving") return readIssuePage({...base, work_status: view === "todo" ? "todo" : null, stale: view === "stuck" ? "true" : null}, signal);
 const active = {...base, work_status: "active"}, uncursored = {...active, before: null, after: null, limit: 1};
 const staleTotal = staleActive ?? (await readIssuePage({...uncursored, stale: "true"}, signal)).total;
 let page = await readIssuePage(active, signal), first = page, issues = page.issues.filter(issue => !issue.stale);
 // Retain at most 99 candidates; stale rows never shorten a page or hide its continuation.
 while (issues.length < 50 && (choice.after ? page.next_after : page.next_before)) {
  page = await readIssuePage({...active, before: choice.after ? null : page.next_before, after: choice.after ? page.next_after : null}, signal);
  issues = issues.concat(page.issues.filter(issue => !issue.stale));
 }
 issues.sort((a, b) => b.id - a.id); issues = choice.after ? issues.slice(-50) : issues.slice(0, 50);
 let offset = choice.after ? 0 : first.total - staleTotal;
 if (issues.length) {
  const newer = {...uncursored, after: issues[0].id};
  const [all, quiet] = await Promise.all([readIssuePage(newer, signal), readIssuePage({...newer, stale: "true"}, signal)]);
  offset = all.offset + all.issues.length - quiet.offset - quiet.issues.length;
 }
 return issuePageCursors({...first, issues, total: first.total - staleTotal, offset});
}
// Count stale active work against the existing workspace milestone aggregates.
// Stream metadata in 50-row pages; retain only counters for milestones already in the workspace.
async function staleActiveCounts(milestones, signal) {
 const counts = new Map([[0, 0], ...milestones.map(m => [m.id, 0])]);
 let before;
 do {
  const page = await readIssuePage({state: "open", work_status: "active", stale: "true", before, limit: 50}, signal);
  for (const issue of page.issues) {
   const id = issue.milestone || 0, parent = milestones.find(m => m.id === id)?.milestone;
   if (counts.has(id)) counts.set(id, counts.get(id) + 1);
   if (parent && counts.has(parent)) counts.set(parent, counts.get(parent) + 1);
  }
  before = page.next_before;
 } while (before && !signal.aborted);
 return counts;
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

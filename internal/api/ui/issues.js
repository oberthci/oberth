"use strict";
const number = value => (value || 0).toLocaleString("en-US", {useGrouping: false});
function span(milliseconds, up) {
 const round = up ? Math.ceil : Math.floor, seconds = round(Math.max(0, milliseconds) / 1000);
 if (seconds < 60) return seconds + "s";
 if (seconds < 3600) return round(seconds / 60) + "m";
 return seconds < 172800 ? round(seconds / 3600) + "h" : round(seconds / 86400) + "d";
}
function workChip(word, explanation = null) {
 const view = word;
 const [, label] = issueStateBadge(view);
 return h("span", {class: "state work " + view, title: explanation || statusGlossary[word] || label},
  h("span", {class: "mark " + view, "aria-hidden": "true"}), h("span", {class: "status-word"}, label));
}
function issueHolderLive(issue, now) {
 const lock = issue.lock;
 return !!lock && !lock.ended_at && (lock.run_live || Date.parse(lock.expires_at) > now);
}
function holder(issue, now) {
 const lock = issue.lock || issue.last_worker;
 if (!lock) return h("span", {class: "agent holder none"}, "—");
 const name = lock.agent || lock.owner || lock.host || "—", label = name + (lock.host && (lock.agent || lock.owner) ? "@" + lock.host : "");
 const live = issueHolderLive(issue, now);
 const minutes = Math.ceil((Date.parse(lock.expires_at) - now) / 60000);
 const left = lock.run_id && lock.run_live ? "live run" : minutes > 0 ? minutes + "m left" : "";
 const age = span(now - Date.parse(issue.idle_since || lock.ended_at || lock.expires_at));
 const title = [live ? label : "was " + label + ", " + age, lock.account, ...(live ? ["unverified", lock.run_id, lock.run_state, left] : [])].filter(Boolean).join(" · ");
 const cell = h("span", {class: "agent holder" + (live ? "" : " muted"), title}, vendorGlyph(lock.vendor || "other"),
  h("span", {class: "holder-name"}, (live ? "" : "was ") + name,
   lock.host && (lock.agent || lock.owner) ? h("span", {class: "holder-host"}, "@" + lock.host) : null),
  h("span", {class: "holder-age muted"}, live ? (left ? " · " + left : "") : ", " + age));
 return cell;
}
const shortIssueRepo = repo => repo.split("/").at(-1);
const issuePlace = issue => issue.repo || (issue.upstream && issue.upstream !== "global" ? issue.upstream : "global");
function vendorGlyph(vendor) {
 const svg = document.querySelector("#vendor-glyph").content.firstElementChild.cloneNode(true), path = svg.querySelector("path");
 // Simple geometric marks, with quiet interiors at the shared 14 px size.
 path.setAttribute("d", {claude: "M3 3l5 5-5 5M8 3l5 5-5 5", chatgpt: "M2 3h12v8H8l-4 3v-3H2Z", gemini: "M8 2l6 6-6 6-6-6Z", other: "M14 8a6 6 0 1 1-12 0 6 6 0 1 1 12 0M5 8h6"}[vendor] || "");
 return svg;
}
function issueLabels(issue) {
 return [issue.kind === "ci" ? h("span", {class: "issue-label system"}, "CI") : null,
  ...(issue.labels || []).map(label => h("span", {class: "issue-label", title: label}, label))].filter(Boolean);
}
function viewTabs(definitions, current, url) {
 return h("div", {class: "lens-tabs", role: "navigation", "aria-label": "Issue detail views"},
  definitions.map(([key, title]) => h("a", {class: "ltab", href: url(key), "aria-current": key === current ? "page" : null}, title)));
}
function pageFact(label, value, title = typeof value === "string" ? value : null) {
 return h("div", {class: "row ms-row page-fact"}, h("span", {class: "muted"}, label), h("span", {class: "fact-value", title}, value));
}
function pageSide(title, rows) {
 return h("aside", {class: "milestones page-side", "aria-label": title}, h("div", {class: "row ms-title"}, title), rows);
}
function issueBackURL() {
 const query = new URLSearchParams(location.search);
 return listURL("issues", ...(query.has("q") ? [query.get("q")] : []));
}
function issuePainter(region, signal) {
 let shown, pending;
 function flush() {
  if (!pending || signal.aborted || (document.activeElement && region.contains(document.activeElement))) return;
  const snapshot = pending, {panes, title} = snapshot;
  pending = null;
  document.title = title;
  if (!panes) {
   shown = null;
   region.replaceChildren(empty(copy.filteredIssues));
   return;
  }
  if (!shown) {
   const [heading, content, facts] = panes;
   region.replaceChildren(heading, h("div", {class: "workspace pages-workspace issue-detail-workspace"}, content, facts));
   shown = [...panes];
   return;
  }
  const selection = document.getSelection();
  const range = selection?.rangeCount && !selection.isCollapsed ? selection.getRangeAt(0) : null;
  const x = window.scrollX, y = window.scrollY;
  for (const [index, node] of panes.entries()) {
   const previous = shown[index];
   if (previous.isEqualNode(node)) continue;
   if (range?.intersectsNode(previous)) { pending = snapshot; continue; }
   previous.replaceWith(node);
   shown[index] = node;
  }
  if (window.scrollX !== x || window.scrollY !== y) window.scrollTo(x, y);
 }
 document.addEventListener("selectionchange", flush, {signal});
 document.addEventListener("focusout", event => {
  // Focus can move to another control in this issue.
  if (pending && region.contains(event.target)) requestAnimationFrame(flush);
 }, {signal});
 return (panes, title = "Oberth") => { pending = {panes, title}; flush(); };
}
function issueScreen(view, id) {
 const signal = view.controller.signal, region = h("div", {class: "issue"});
 const paint = issuePainter(region, signal);
 let issueIDs = new Set([Number(id)]), repo, branch;
 view.filter = {};
 view.eventsChanged = (events, gap) => gap || events.some(event => issueIDs.has(event.issue_id) ||
  (branch && event.repo === repo && event.ref && refName(event.ref) === branch));
 main.append(h("a", {class: "back", href: issueBackURL()}, "< Issues"), region);
 view.read = async () => {
  const issue = await readWorkspaceIssue(id, signal);
  if (signal.aborted) return;
  view.priorityIssue = visibleIssue(issue) ? issue : null;
  if (!view.priorityIssue) { paint(null); return; }
  issueIDs = new Set([issue.id, ...(issue.milestones || [])]);
  repo = issue.repo;
  branch = issue.branch ? refName(issue.branch) : null;
  const now = Date.now(), query = new URLSearchParams(location.search), tab = ["description", "activity"].includes(query.get("tab")) ? query.get("tab") : "description";
  const memberships = await Promise.all((issue.milestones || []).map((id, index) => issue.milestone_summary?.id === id ? {...issue.milestone_summary, milestone_summary: issue.milestone_summary} : index < 20 ? readWorkspaceIssue(id, signal).catch(() => ({id})) : {id}));
  if (signal.aborted) return;
  const milestoneFacts = memberships.map(m => pageFact("Milestone", h("span", {class: "detail-milestone"},
   h("a", {href: issueMilestoneURL(m.id), title: m.title}, m.title ? issueListTitle(m) : "Milestone #" + m.id), m.milestone_summary?.counts ? h("span", {}, milestoneCount(m.milestone_summary.counts)) : null)));
  if (!milestoneFacts.length) {
   const m = issue.milestone_summary;
   milestoneFacts.push(pageFact("Milestone", m ? h("span", {class: "detail-milestone"}, h("a", {href: issueMilestoneURL(m.id), title: m.title}, issueListTitle(m)), m.counts ? milestoneCount(m.counts) : null) : issue.kind === "milestone" ? issue.title : "No milestone"));
  }
  const code = issue.code || {}, codeValue = h("span", {class: "issue-code"},
   h("span", {class: "code-repo", title: code.repo || issuePlace(issue)}, shortIssueRepo(code.repo || issuePlace(issue))),
   code.branch ? [" · ", h("a", {href: issueRunURL(code.repo, code.branch), title: code.branch}, refName(code.branch))] : null);
  const tabs = viewTabs([["description", "Description"], ["activity", "Activity"]], tab,
   key => "/issues/" + issue.id + "?" + params({...Object.fromEntries(query), tab: key}));
  const body = h("div", {class: "issue-tab-body"});
  if (tab === "description") body.append(h("pre", {class: "issue-body"}, issue.body), importedSource(issue));
  else body.append(issueActivity(issue, query));
  const heading = "#" + issue.id + " " + issue.title;
  paint([h("div", {class: "issue-head"}, h("h1", {title: issue.title}, heading)),
   h("div", {class: "issue-list list-panel"}, tabs, body),
    pageSide("This issue", [pageFact("Priority", issuePriority(view, issue)), pageFact("Status", workChip(issue.view, statusGlossary[issue.view])),
     issue.short_title && issue.short_title !== issue.title ? pageFact("Short title", h("span", {class: "short-title"}, issue.short_title)) : null,
     pageFact("Agent", issueAgentFact(issue, now)), ...issueBookingFacts(issue), ...milestoneFacts,
     issue.milestone_summary_reason ? h("p", {class:"fact-reason"}, issue.milestone_summary_reason) : null,
     pageFact("Code", codeValue),
     code.delivery ? pageFact("Delivery", h("span", {class: releasedText(issue) ? "release-version" : "delivery"}, code.delivery)) : null,
     pageFact("Labels", h("span", {class: "labels"}, issueLabels(issue).length ? issueLabels(issue) : "-")),
     pageFact("Source", (issue.kind === "ci" ? "CI" : issue.kind) + ", " + issue.occurrences + (issue.occurrences === 1 ? " occurrence" : " occurrences")),
     pageFact("Created", time(issue.created_at)), pageFact("Updated", time(issue.updated_at))])], [heading, "oberth"].join(" · "));
 };
}

function issuePriority(view, issue) {
 if (issue.state === "closed" || !issue.revision) return issue.priority;
 const signal = view.controller.signal;
 return h("select", {"aria-label": "Priority", onchange: async event => {
  const select = event.target, current = view.priorityIssue;
  if (view.prioritySaving || !current?.revision || current.state === "closed") {
   select.value = view.prioritySaving || current?.priority || issue.priority;
   return;
  }
  const args = {id: current.id, priority: select.value, expected_revision: current.revision};
  view.prioritySaving = args.priority;
  select.setAttribute("aria-busy", "true");
  try {
   await exchange("/api/issues/update", {method: "POST", signal, headers: {"Content-Type": "application/json"}, body: JSON.stringify(args)});
  } catch (error) {
   if (!signal.aborted) showError(error);
  } finally {
   // A refused write also needs the revision that the other writer saved.
   if (!signal.aborted) await refresh(view);
   select.value = view.priorityIssue?.priority || current.priority;
   view.prioritySaving = null;
   select.removeAttribute("aria-busy");
  }
 }}, [...priorityNames, "backlog"].map(priority => h("option", {value: priority, selected: priority === issue.priority ? "" : null}, priority)));
}

function issueAgentFact(issue, now) {
 const agent = holder(issue, now);
 const presence = workspaceAgents(issue.agents);
 return presence?.online ? [agent, h("span", {title: agentVendors(presence)}, " · " + countText(presence.online, "agent") + " online")] : agent;
}

function issueBookingFacts(issue) {
 return (issue.agents?.rows || []).map(agent => {
  const label = agent.agent + (agent.host ? "@" + agent.host : "");
  return pageFact("", h("span", {class: "issue-booking-label", title: label}, label));
 });
}

function issueActivity(issue, query) {
 const total = issue.activityRows.length, size = 20;
 const page = Math.min(Math.max(1, Math.floor(Number(query.get("activity_page"))) || 1), Math.max(1, Math.ceil(total / size)));
 const offset = (page - 1) * size, rows = issue.activityRows.slice(offset, offset + size);
 const url = page => "/issues/" + issue.id + "?" + params({...Object.fromEntries(query), tab: "activity", activity_page: page});
 const capped = total === issueActivityLimit, last = offset + rows.length >= total, terminal = capped && last;
 const branch = issue.repo && issue.branch ? issueRunURL(issue.repo, issue.branch) : null;
 const older = terminal ? branch : last ? null : url(page + 1);
 const olderLabel = terminal ? branch ? "Branch runs" : "Window end" : "Older >";
 return h("section", {class: "issue-history", "aria-label": "Activity"},
  rows.length ? h("div", {class: "issue-events"}, ...rows.map(row => h(row.href ? "a" : "div", {class: "row issue-event", "data-kind": row.kind, href: row.href,
   title: [fullTime(row.at), row.kind === "holder" ? null : row.kind, row.what, row.agent?.name].filter(Boolean).join(" · ")},
   time(row.at), h("span", {class: "activity-name", title: row.what || row.kind}, (row.what || row.kind) + (row.calls !== null ? " · " + countText(row.calls, "call") : "")), row.result ? workChip(row.result) : h("span")))) : h("p", {class: "activity-empty"}, "No activity recorded yet"),
  pager((total ? number(offset + 1) + "-" + number(offset + rows.length) : "0") + " of " + (capped ? "latest " : "") + number(total), page > 1 ? url(page - 1) : null, older, "Activity pages", ["Newer", olderLabel.replace(/ >$/, "")], terminal ? null : "ArrowRight"));
}

function importedSource(issue) {
 if (!issue.imported) return document.createDocumentFragment();
 return h("section", {class: "imported-source"}, h("h3", {}, "Imported source"),
  h("p", {}, "Opened by " + (issue.author || "unknown") + " · ", time(issue.created_at)),
  (issue.closer || issue.source_closed_at) ? h("p", {}, "Original closer: " + (issue.closer || "unknown"), issue.source_closed_at ? [" · ", time(issue.source_closed_at)] : null) : null,
  h("h4", {}, "Source history"), h("ol", {}, (issue.history || []).map(entry => h("li", {},
   h("p", {}, entry.kind + " · " + (entry.author || "unknown") + " · ", time(entry.at)),
   entry.state ? h("p", {}, entry.state) : null, entry.text ? h("pre", {}, entry.text) : null))));
}

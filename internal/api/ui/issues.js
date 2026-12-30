"use strict";
const number = value => (value || 0).toLocaleString("en-US", {useGrouping: false});
function span(milliseconds, up) {
 const round = up ? Math.ceil : Math.floor, seconds = round(Math.max(0, milliseconds) / 1000);
 if (seconds < 60) return seconds + "s";
 if (seconds < 3600) return round(seconds / 60) + "m";
 return seconds < 172800 ? round(seconds / 3600) + "h" : round(seconds / 86400) + "d";
}
function workChip(word, explanation = null) {
 const [, label] = issueStateBadge(word);
 return h("span", {class: "state work " + word, title: explanation || statusGlossary[word] || label},
  h("span", {class: "mark " + word, "aria-hidden": "true"}), h("span", {class: "status-word"}, label));
}
function issueLeaseCountdown(issue, now = Date.now(), observed = performance.now()) {
 const lock = issue.lock;
 if (lock?.ended_at) return;
 if (lock?.seconds_left > 0) return observed + lock.seconds_left * 1000;
 const left = Date.parse(issue.lease_expires_at || lock?.expires_at) - now;
 if (left > 0) return observed + left;
}
function issueLeaseEnd(issue, now, observed) {
 if (!issue.lock?.run_live) return issueLeaseCountdown(issue, now, observed);
}
function issueHolderLive(issue, now) {
 const lock = issue.lock;
 return !!lock && !lock.ended_at && (lock.run_live || lock.seconds_left > 0 || Date.parse(lock.expires_at) > now);
}
function holder(issue, now, end) {
 if (!issue.lock && issue.view === "in-progress" && issue.agent) {
  const label = issueAgentLabel(issue);
  return h("span", {class: "agent holder", title: label}, label);
 }
 const lock = issue.lock || issue.last_worker;
 if (!lock) return h("span", {class: "agent holder none"}, "—");
 const {agent, host, owner} = issue.agent ? issue : lock;
 const name = agent || owner || host || "—", suffix = host && (agent || owner) ? "@" + host : "", label = name + suffix;
 const live = issueHolderLive(issue, now);
 const leftMS = Math.max(0, end === undefined ? Date.parse(lock.expires_at) - now : end - performance.now());
 const left = lock.run_id && lock.run_live ? "live run" : leftMS > 0 ? countdownText("holder", leftMS) : "";
 const age = span(now - Date.parse(issue.idle_since || lock.ended_at || lock.expires_at));
 const title = [live ? label : "was " + label + ", " + age, lock.account, ...(live ? ["unverified", lock.run_id, lock.run_state] : [])].filter(Boolean).join(" · ");
 const cell = h("span", {class: "agent holder" + (live ? "" : " muted"), title: live && left ? title + " · " + left : title}, vendorGlyph(lock.vendor || "other"),
  h("span", {class: "holder-name"}, (live ? "" : "was ") + name,
   suffix ? h("span", {class: "holder-host"}, suffix) : null),
  h("span", {class: "holder-age muted", "data-countdown": end, "data-countdown-kind": end === undefined ? null : "holder", "data-holder-title": end === undefined ? null : title}, live ? (left ? " · " + left : "") : ", " + age));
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
 function paint(next) {
  if (!shown) {
   const [heading, content, facts] = next;
   region.replaceChildren(heading, h("div", {class: "workspace pages-workspace issue-detail-workspace"}, content, facts));
   shown = [...next];
   return;
  }
  const selection = document.getSelection();
  const active = document.activeElement;
  const range = selection?.rangeCount && !selection.isCollapsed ? selection.getRangeAt(0) : null;
  const x = window.scrollX, y = window.scrollY;
  pending = null;
  for (const [index, node] of next.entries()) {
   const previous = shown[index];
   if (previous.isEqualNode(node)) continue;
   const inside = previous.contains(active);
   const focused = inside && active.href;
   // Selected text and a control in use stay until the person is done. A link gets its focus back.
   if (range?.intersectsNode(previous) || (inside && !focused)) { pending = next; continue; }
   const {scrollLeft, scrollTop} = previous.querySelector(".timeline-scroll") || {};
   previous.replaceWith(node);
   if (scrollLeft || scrollTop) node.querySelector(".timeline-scroll")?.scrollTo(scrollLeft, scrollTop);
   if (focused) [...node.querySelectorAll("a")].find(link => link.href === focused)?.focus({preventScroll: true});
   shown[index] = node;
  }
  if (window.scrollX !== x || window.scrollY !== y) window.scrollTo(x, y);
 }
 const resume = () => { if (pending && !signal.aborted) paint(pending); };
 document.addEventListener("selectionchange", resume, {signal});
 // The next control takes the focus after this event.
 document.addEventListener("focusout", () => requestAnimationFrame(resume), {signal});
 return {paint, clear: () => { shown = pending = null; region.replaceChildren(empty(copy.filteredIssues)); }};
}
function issueScreen(view, id) {
 const signal = view.controller.signal, region = h("div", {class: "issue"});
 const painter = issuePainter(region, signal);
 let issueIDs = new Set([Number(id)]), repo, branch, timeline;
 view.filter = {};
 view.eventsChanged = (events, gap) => gap || events.some(event => issueIDs.has(event.issue_id) ||
  (timeline && event.kind?.startsWith("issue.")) ||
  (branch && event.repo === repo && event.ref && refName(event.ref) === branch));
 main.append(h("a", {class: "back", href: issueBackURL()}, "< Issues"), region);
 let memberships;
 const read = async (expiry = false) => {
  const issue = await readWorkspaceIssue(id, signal);
  if (signal.aborted) return;
  if (!visibleIssue(issue)) { setPageExpiry(view, "issue"); painter.clear(); return; }
  const previous = view.latestIssue;
  view.latestIssue = issue;
  issueIDs = new Set([issue.id, ...(issue.milestones || [])]);
  repo = issue.repo;
  branch = issue.branch ? refName(issue.branch) : null;
  const now = Date.now(), query = new URLSearchParams(location.search);
  const views = [["description", "Description"], ["activity", "Activity"]];
  if (issue.kind === "milestone" && issue.due) views.push(["timeline", "Timeline"]);
  const tab = views.find(([key]) => key === query.get("tab"))?.[0] || "description";
  timeline = tab === "timeline";
  const observed = performance.now(), end = issueLeaseCountdown(issue, now, observed);
  if (!expiry || JSON.stringify(previous?.milestones) !== JSON.stringify(issue.milestones)) memberships = await Promise.all((issue.milestones || []).map((id, index) => issue.milestone_summary?.id === id ? {...issue.milestone_summary, milestone_summary: issue.milestone_summary} : index < 20 ? readWorkspaceIssue(id, signal).catch(() => ({id})) : {id}));
  if (signal.aborted) return;
  setPageExpiry(view, "issue", issueLeaseEnd(issue, now, observed), () => read(true));
  const milestoneFacts = memberships.map(m => pageFact("Milestone", h("span", {class: "detail-milestone"},
   h("a", {href: issueMilestoneURL(m.id), title: m.title}, m.title ? issueListTitle(m) : "Milestone #" + m.id), m.milestone_summary?.counts ? h("span", {}, milestoneCount(m.milestone_summary.counts)) : null)));
  if (!milestoneFacts.length) {
   const m = issue.milestone_summary;
   milestoneFacts.push(pageFact("Milestone", m ? h("span", {class: "detail-milestone"}, h("a", {href: issueMilestoneURL(m.id), title: m.title}, issueListTitle(m)), m.counts ? milestoneCount(m.counts) : null) : issue.kind === "milestone" ? issue.title : "No milestone"));
  }
  const code = issue.code || {}, codeValue = h("span", {class: "issue-code"},
   h("span", {class: "code-repo", title: code.repo || issuePlace(issue)}, shortIssueRepo(code.repo || issuePlace(issue))),
   code.branch ? [" · ", h("a", {href: issueRunURL(code.repo, code.branch), title: code.branch}, refName(code.branch))] : null);
  const tabs = viewTabs(views, tab,
   key => "/issues/" + issue.id + "?" + params({...Object.fromEntries(query), tab: key}));
  const body = h("div", {class: "issue-tab-body"});
  if (tab === "description") body.append(h("pre", {class: "issue-body"}, issue.body), importedSource(issue));
  else if (timeline) {
   const plan = await get("/api/issues/" + issue.id + "/timeline", signal);
   if (signal.aborted) return;
   body.append(milestoneTimeline(plan));
   setPageExpiry(view, "timeline", observed + plan.refresh_seconds * 1000, () => read(true));
  } else body.append(issueActivity(issue, query));
  const heading = "#" + issue.id + " " + issue.title;
  document.title = [heading, "oberth"].join(" · ");
  painter.paint([h("div", {class: "issue-head"}, h("h1", {title: issue.title}, heading)),
   h("div", {class: "issue-list list-panel"}, tabs, body),
    timeline ? h("div", {hidden: ""}) : pageSide("This issue", [pageFact("Priority", issuePriority(view, issue)), pageFact("Status", workChip(issue.view, statusGlossary[issue.view])),
     issue.short_title && issue.short_title !== issue.title ? pageFact("Short title", h("span", {class: "short-title"}, issue.short_title)) : null,
     pageFact("Agent", issueAgentFact(issue, now, issue.lock?.run_id && issue.lock.run_live ? undefined : end)), ...issueBookingFacts(issue), ...milestoneFacts,
     issue.milestone_summary_reason ? h("p", {class:"fact-reason"}, issue.milestone_summary_reason) : null,
     pageFact("Code", codeValue),
     code.delivery ? pageFact("Delivery", h("span", {class: releasedText(issue) ? "release-version" : "delivery"}, code.delivery)) : null,
     pageFact("Labels", h("span", {class: "labels"}, issueLabels(issue).length ? issueLabels(issue) : "-")),
     pageFact("Source", (issue.kind === "ci" ? "CI" : issue.kind) + ", " + issue.occurrences + (issue.occurrences === 1 ? " occurrence" : " occurrences")),
     pageFact("Created", time(issue.created_at)), pageFact("Updated", time(issue.updated_at))])]);
 };
 view.read = read;
}

function issuePriority(view, issue) {
 if (issue.state === "closed" || !issue.revision) return issue.priority;
 const signal = view.controller.signal;
 return h("select", {"aria-label": "Priority", onchange: async event => {
  const select = event.target;
  if (view.prioritySaving) { select.value = issue.priority; return; }
  const focused = document.activeElement === select;
  // Other changes may have come while the menu was open. The server refuses a priority or state that the person has not seen.
  const {latestIssue} = view;
  const seen = latestIssue.priority === issue.priority && latestIssue.state === issue.state;
  const expected_revision = (seen ? latestIssue : issue).revision;
  const args = {id: issue.id, priority: select.value, expected_revision};
  view.prioritySaving = select.disabled = true;
  try {
   await exchange("/api/issues/update", {method: "POST", signal, headers: {"Content-Type": "application/json"}, body: JSON.stringify(args)});
  } catch (error) {
   if (!signal.aborted) showError(error);
  } finally {
   view.prioritySaving = false;
   select.value = issue.priority;
   select.disabled = false;
  }
  // Also after a refusal: the next try needs the version that another writer saved.
  if (signal.aborted) return;
  select.blur();
  await refresh(view);
  if (focused && !signal.aborted && document.activeElement === document.body) main.querySelector(".page-side select")?.focus({preventScroll: true});
 }}, [...priorityNames, "backlog"].map(priority => h("option", {value: priority, selected: priority === issue.priority ? "" : null}, priority)));
}

function issueAgentFact(issue, now, end) {
 const agent = holder(issue, now, end);
 const presence = workspaceAgents(issue.agents);
 return presence?.online ? [agent, h("span", {title: agentVendors(presence)}, " · " + countText(presence.online, "agent"))] : agent;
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

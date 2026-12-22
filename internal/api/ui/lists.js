"use strict";
function repositoryLabels(names) {
 const groups = new Map();
 for (const full of names) {
  const name = shortIssueRepo(full);
  groups.set(name, (groups.get(name) || 0) + 1);
 }
 return new Map(names.map(full => {
  const name = shortIssueRepo(full);
  return [full, groups.get(name) === 1 ? name : full];
 }));
}
const fmt = value => value == null ? "—" : value.toLocaleString("en-US");
const capitalize = word => word[0].toUpperCase() + word.slice(1);
const cellText = (value, css = "", title = value) => h("span", {class: "ell " + css, title}, value);
const sectionHeading = (title, right) => h("div", {class: "thead flexhead"}, h("span", {}, title), h("span", {}, right));
const facetCount = value => h("span", {class: "r num b" + (value ? "" : " muted")}, fmt(value));
function badge(tone, label, mark, title) {
 return h("span", {class: "badge t-" + tone, title}, h("span", {class: "badge-mark " + (mark || ""), "aria-hidden": "true"}), label);
}
function progressPercent(done, total) {
 return (total > 0 ? Math.max(0, Math.min(100, Math.round(100 * done / total))) : 0) + "%";
}
function progressBar(css, done, total) {
 const fill = h("span");
 fill.style.width = progressPercent(done, total);
 return h("span", {class: css, "aria-hidden": "true"}, fill);
}
function listPosition(page, length) {
 const offset = page.offset || 0;
 return (length ? fmt(offset + 1) + "–" + fmt(offset + length) : "0") + " of " + fmt(page.total);
}
function listPager(page, length, turn, label, prefix = "") {
 const link = (word, direction, cursor, key) => {
  const node = h("button", {type: "button", class: "page-turn", "data-key": prefix + direction, "aria-keyshortcuts": prefix ? null : key,
   "aria-disabled": cursor ? null : "true", onclick: () => { if (cursor) turn({[prefix + direction]: cursor}, prefix); }}, word);
  return node;
 };
 const position = listPosition(page, length);
 return h("span", {class: "list-pages", role: "group", "aria-label": label}, h("span", {class: "num"}, position),
  link("Newer", "after", page.next_after, "ArrowLeft"), link("Older", "before", page.next_before, "ArrowRight"));
}
function railButton(state, key, value, token, title, apply, ...cells) {
 const selected = state.query.values(key);
 const on = key === "repo" ? selected.some(word => matchesRepository(word, value)) : selected.includes(value);
 return h("button", {type: "button", class: "msr" + (on ? " on" : ""), "data-key": value, title, "aria-pressed": String(on),
  onclick: () => apply(key, on ? [] : [token])}, cells);
}
const listViews = {
 issues: {
  columns: state => issueColumns(state), rail: (...args) => milestoneRail(...args),
  href: (item, raw) => "/issues/" + item.id + "?" + new URLSearchParams({q: raw}),
  title: item => item.title,
  sort: {open: "state, priority, then recent", idle: "priority, then most recently left", closed: "closed time, newest first"},
  empty: {backlog: "Backlog is empty. Backlog is for issues nobody picks up unless asked.", "in-progress": "No agent holds an issue right now."}
 },
 runs: {columns: state => runColumns(state), rail: (...args) => runRail(...args), href: item => "/runs/" + encodeURIComponent(item.id),
  title: item => [item.repo, refName(item.ref), runListMessage(item)].filter(Boolean).join(" · "),
  sort: {all: "newest first"}, empty: {held: "No run is held for a fix right now."}},
 repos: {columns: repoColumns, href: item => issueRunURL(item.repo), title: item => item.repo,
  sort: {all: "attention first, then name"}, empty: {}}
};

function listScreen(view, kind) {
 const spec = listQueries[kind], layout = listViews[kind], signal = view.controller.signal;
 const catalog = view.discoverListRepositories = listCatalog(signal), reader = listReader(kind, catalog);
 const input = h("input", {id: "q", type: "text", "aria-label": spec.label, autocomplete: "off", spellcheck: "false",
  autocapitalize: "none", autocorrect: "off", enterkeyhint: "search"});
 const reset = h("button", {class: "reset", type: "button", onclick: () => setQuery(resetQuery(kind, input.value))}, "Reset");
 const suggestions = h("div", {class: "sugg", hidden: ""});
 const search = h("div", {class: "qwrap"}, h("div", {class: "qbox"}, shape("search"), input, reset, h("kbd", {}, "/")), suggestions);
 const tabs = h("div", {class: "tabs", role: "navigation", "aria-label": spec.label.replace("Filter ", "") + " status"});
 const tabsByView = new Map(spec.views.map(([name, label, description, tone]) => {
  const counter = h("span", {class: "cnt"});
  const tab = h("button", {class: "tab", type: "button", title: description, onclick: () => setQuery(changeListView(input.value, name))}, label, counter);
  tabs.append(tab);
  return [name, {tab, counter, tone}];
 }));
 const priority = kind === "issues" ? priorityBox(filter, signal) : null;
 const archive = kind === "repos" ? h("input", {type: "checkbox", onchange: event => filter("archived", event.target.checked ? ["yes"] : [])}) : null;
 const rows = h("div", {class: "list-table " + kind + "-table"});
 const rail = layout.rail && h("aside", {class: "card rail list-rail " + kind + "-rail", tabindex: "-1", "aria-label": kind === "issues" ? "Milestones" : "Repositories"});
 const scroller = h("div", {class: "scroll", tabindex: "0", role: "region", "aria-label": capitalize(kind === "repos" ? "repositories" : kind) + " table"}, rows);
 const feedback = h("div", {class: "list-feedback", role: "status", hidden: ""});
 const table = h("section", {class: "card list-card", hidden: ""}, scroller, feedback);
 const workspace = h("div", {class: "ws results" + (rail ? "" : " norail")},
  h("div", {class: "stack list-controls"}, h("div", {class: "tabrow"}, tabs,
   h("div", {class: "tab-extra"}, priority?.node || (archive && h("label", {class: "combo chk"}, archive, "Show archived")))), search), table, rail);
 if (rail) rail.hidden = true;
 main.append(workspace);
 let page, timer, suggestionsKey, shown, stopLoading, generation = 0, skipped = false;
 const selection = () => JSON.stringify([input.value, history.state?.listPage || {}, upstreamSelection]);
 function showLoading() {
  stopLoading?.();
  table.setAttribute("aria-busy", "true");
  if (shown !== undefined && !scroller.hidden) return;
  stopLoading = loadingAfter(() => {
   feedback.replaceChildren(loadingText);
   feedback.hidden = false; scroller.hidden = true; table.hidden = false;
  }, signal);
 }
 view.readFailure = error => {
  if (shown === selection()) return false;
  stopLoading?.();
  const retry = button("Retry", () => { feedback.hidden = true; table.hidden = true; showLoading(); refresh(view); });
  feedback.replaceChildren(h("p", {}, error.reason || "Could not load this list.", error.remedy ? " " + error.remedy : ""), retry);
  table.removeAttribute("aria-busy");
  scroller.hidden = true; feedback.hidden = false; table.hidden = false;
  if (rail) rail.hidden = true;
  return true;
 };
 function parsed() { return readListQuery(kind, input.value); }
 function paintControls() {
  const query = parsed();
  reset.hidden = queryWords(input.value).join(" ") === queryWords(resetQuery(kind, input.value)).join(" ");
  for (const [name, {tab, counter, tone}] of tabsByView) {
   tab.setAttribute("aria-current", query.view === name ? "page" : "false");
   const count = page?.counts?.views?.[name];
   counter.textContent = fmt(count);
   if (tone) counter.classList.toggle("hot-" + tone, count > 0);
  }
  if (archive) archive.checked = query.values("archived").includes("yes");
  priority?.paint(page?.priority_selection, page?.counts?.priorities, query);
 }
 function paintSuggestions() {
  const groups = [["is", spec.views.slice(1).map(([name]) => name)]];
  const wire = page?.suggestions || {};
  const supplied = {label: wire.labels, agent: wire.agents, repo: wire.repos, milestone: page?.milestones?.filter(item => item.parent).map(item => "#" + item.id)};
  const defaults = kind === "runs" ? {branch: ["land/", "fix/", "walk/", "tag"]} : kind === "repos" ? {upstream: upstreamNames || []} : {};
  for (const key of (kind === "issues" ? ["label", "milestone", "agent", "repo"] : kind === "runs" ? ["repo", "branch", "agent"] : ["upstream"])) {
   const items = supplied[key] ?? defaults[key];
   if (items?.length) groups.push([key, items]);
  }
  const key = JSON.stringify(groups);
  if (suggestionsKey === key) return;
  suggestionsKey = key;
  replace(suggestions, [...groups.map(([name, values]) => h("div", {class: "sg"}, h("span", {class: "sk"}, name + ":"),
   values.map(value => h("button", {type: "button", class: "sv", "data-key": qualifier(name, String(value)), onpointerdown: event => event.preventDefault(),
    title: name === "repo" ? value : null, onclick: () => filter(name, [String(value)], name === "label")},
    name === "repo" ? repositoryLabels(values).get(value) : value)))),
   h("p", {class: "pophint"}, "Status, priority and the side panel all write into this query. Edit it like GitHub.")], input);
 }
 function filter(key, values, append = false) { setQuery(changeQualifier(input.value, key, values, append)); }
 function setQuery(value, typing = false) {
  input.value = value;
  const url = listURL(kind) + "?" + new URLSearchParams({q: value});
  if (location.pathname + location.search !== url || history.state?.listPage) {
   // One history entry for a typing burst. Button changes and page turns can be undone individually.
   if (typing && view.filterPending) history.replaceState(null, "", url);
   else history.pushState(null, "", url);
  }
  updateRead(typing);
 }
 function updateRead(typing = false) {
  clearTimeout(timer);
  skipped = false;
  view.revision = (view.revision || 0) + 1;
  view.readController?.abort();
  view.reading = null;
  view.filterPending = typing;
  rememberListQuery(kind, input.value);
  readUpstreamURL();
  paintControls();
  updateReloadLinks();
  if (shown !== selection()) showLoading();
  if (typing) timer = setTimeout(() => { view.filterPending = false; refresh(view, false, true); }, 180);
  else return refresh(view, false, true);
 }
 function turn(cursor, prefix) {
  const other = Object.fromEntries(Object.entries(history.state?.listPage || {}).filter(([key]) => prefix ? !key.startsWith(prefix) : key.startsWith("milestone_")));
  history.pushState({listPage: {...other, ...cursor}}, "");
  if (!prefix) scrollTo(0, 0);
  updateRead();
 }
 input.value = addressQuery(kind);
 if (kind === "issues") paintControls();
 rememberListQuery(kind, input.value);
 const canonical = listURL(kind) + "?" + new URLSearchParams({q: input.value});
 if (location.pathname + location.search !== canonical) history.replaceState(history.state, "", canonical);
 input.addEventListener("input", () => setQuery(input.value, true));
 input.addEventListener("focus", () => { priority?.close(); paintSuggestions(); suggestions.hidden = false; });
 search.addEventListener("focusout", event => {
  // A refresh replaces the buttons and restores focus by key in the same turn.
  if (!search.contains(event.relatedTarget)) queueMicrotask(() => {
   if (!search.contains(document.activeElement)) suggestions.hidden = true;
  });
 });
 signal.addEventListener("abort", () => { clearTimeout(timer); feedback.hidden = true; }, {once: true});
 view.changeUpstreams = () => { history.replaceState(null, ""); return updateRead(); };
 view.listInput = input;
 view.dismissListMenu = () => {
  if (priority?.close(true)) return true;
  if (suggestions.hidden) return false;
  suggestions.hidden = true;
  if (search.contains(document.activeElement)) document.activeElement.blur();
  return true;
 };
 view.requery = () => { input.value = addressQuery(kind); return updateRead(); };
 function invalidate() { generation++; }
 view.invalidateList = invalidate;
 view.eventsChanged = (events, gap) => {
  const relevant = events.filter(event => event.kind?.startsWith("run.") ||
   (kind === "issues" && event.kind?.startsWith("issue.")) ||
   (kind !== "runs" && /^(release|promotion|publication)\./.test(event.kind)));
  if (!gap && !relevant.length) return false;
  invalidate();
  return true;
 };
 view.read = async () => {
  const request = view.readController?.signal || signal;
  const state = {raw: input.value, query: parsed()}, started = generation, requested = selection();
  if (shown === undefined && !stopLoading) showLoading();
  const midnight = kind === "runs" ? performance.now() + nextLocalMidnight() : undefined;
  state.page = await reader.read(state.query, history.state?.listPage || {}, upstreamSelection, request);
  if (request.aborted || signal.aborted) return;
  // Drop one event-outdated result in a row so continuous activity cannot prevent a paint.
  skipped = started !== generation && !skipped;
  if (skipped) return;
  if (kind === "repos") state.page = repositoryView(state.page, state.query);
  page = state.page;
  const items = page[kind === "repos" ? "repositories" : kind] || [];
  if (kind === "issues") {
   const observed = performance.now(), now = Date.now();
   state.leaseEnds = new Map(items.map(item => [item.id, issueLeaseCountdown(item, now, observed)]));
   const claims = items.filter(item => !item.lock?.run_live).map(item => state.leaseEnds.get(item.id));
   // A matching agent's booking can expire before the claim, even off this page.
   if (state.query.fields.has("agent") && page.agents?.next_expiry_s > 0) claims.push(observed + page.agents.next_expiry_s * 1000);
   setPageExpiry(view, "list", Math.min(...claims.filter(Number.isFinite)));
  }
  if (kind === "runs") {
   const counts = page.counts?.views;
   setPageExpiry(view, "list", counts?.["failed-today"] || counts?.["passed-today"] ? midnight : undefined);
  }
  state.repoLabels = repositoryLabels([...new Set([...Object.keys(page.counts?.repositories || {}), ...items.map(item => item.repo).filter(Boolean)])]);
  const columns = layout.columns(state), template = columns.map(([, width]) => width).join(" ");
  rows.style.setProperty("--columns", template);
  const head = h("div", {class: "thead"}, columns.map(([label, , , css]) => h("span", {class: css}, label)));
  const display = items.map(item => h("a", {class: "row", href: layout.href(item, state.raw), title: layout.title(item), "data-key": String(item.id ?? item.repo)},
   columns.map(([, , cell, css]) => h("span", {class: "cell" + (css === "r" ? " r" : "")}, cell(item)))));
  const sort = layout.sort[state.query.view] || layout.sort.all || "priority, then recent";
  const paging = page.next_before || page.next_after;
  const foot = h("div", {class: "foot"}, h("span", {}, "Sorted by " + sort), paging ? listPager(page, items.length, turn, "Pages") :
   h("span", {class: "num"}, page.total == null ? "" : listPosition(page, items.length)));
  const scrollY = window.scrollY, scrollX = scroller.scrollLeft;
  replace(rows, [head, ...(display.length ? display : [h("div", {class: "empty"}, page.emptyText || layout.empty[state.query.view] || "No " + (kind === "repos" ? "repositories" : kind) + " match these filters.")]),
   foot], scroller);
  shown = requested;
  stopLoading?.(); stopLoading = null;
  table.removeAttribute("aria-busy");
  feedback.hidden = true; scroller.hidden = false; table.hidden = false;
  scroller.scrollLeft = scrollX;
  if (rail) { replace(rail, layout.rail(state, filter, turn), rail); rail.hidden = false; }
  paintControls();
  if (!suggestions.hidden) paintSuggestions();
  if (window.scrollY !== scrollY) scrollTo(0, scrollY);
 };
}

function priorityBox(filter, signal) {
 const summary = h("b"), hidden = h("span", {class: "muted small"});
 const trigger = h("button", {type: "button", class: "combo", "aria-haspopup": "true", "aria-expanded": "false", "aria-controls": "priority-options"},
  h("span", {class: "muted"}, "Priority"), summary, hidden, shape("chev"));
 const options = h("div", {id: "priority-options", class: "pop priority-options", role: "group", "aria-label": "Priority", hidden: ""});
 const node = h("div", {class: "menuroot"}, trigger, options);
 let selected = [], query;
 const selectors = priorityNames.map(name => {
  const input = h("input", {type: "checkbox", "aria-label": capitalize(name) + " priority", onchange: () => {
   const next = priorityValues.filter(priority => priority === name ? input.checked : selected.includes(priority));
   filter("pri", query.view === "in-progress" && priorityNames.every(priority => next.includes(priority)) ? [] : [next.join(",") || "none"]);
  }});
  const count = h("span", {class: "muted num"});
  options.append(h("label", {class: "opt popt"}, input, priorityMark(name, true), h("span", {}, capitalize(name)), count));
  return {name, input, count};
 });
 options.append(h("p", {class: "pophint"}, "Counts follow the other filters."));
 function close(focus = false) {
  if (options.hidden) return false;
  options.hidden = true;
  trigger.setAttribute("aria-expanded", "false");
  if (focus) trigger.focus({preventScroll: true});
  return true;
 }
 trigger.addEventListener("click", () => {
  if (close()) return;
  options.hidden = false;
  trigger.setAttribute("aria-expanded", "true");
  placePopover(options, trigger, true);
 });
 document.addEventListener("click", event => { if (!node.contains(event.target)) close(); }, {signal});
 window.addEventListener("resize", () => { if (!options.hidden) placePopover(options, trigger, true); }, {signal});
 window.addEventListener("scroll", () => { if (!options.hidden) placePopover(options, trigger, true); }, {signal});
 node.addEventListener("focusout", event => { if (!node.contains(event.relatedTarget)) close(); });
 return {node, close, paint(selection, counts, currentQuery) {
  query = currentQuery;
  trigger.disabled = !selection;
  selected = selection?.selected ? selection.selected.split(",").filter(name => priorityValues.includes(name)) : priorityNames;
  summary.textContent = !selection ? "" : priorityNames.every(name => selected.includes(name)) ? "Any" : selected.map(capitalize).join(", ") || "None";
  hidden.textContent = selection?.low_hidden ? "· " + fmt(selection.low_hidden) + " low hidden" : "";
  hidden.hidden = !hidden.textContent;
  for (const {name, input, count} of selectors) {
   input.checked = selected.includes(name); count.hidden = !counts; count.textContent = counts ? fmt(counts[name]) : "";
  }
  if (!options.hidden) placePopover(options, trigger, true);
 }};
}
function repoAttention(repo) { return repo.display_reason || ""; }
function repoReason(repo) {
 const reason = repoAttention(repo);
 const remedy = repo.ssh_identity?.display_reason === reason ? repo.ssh_identity.remedy : null;
 const detail = [reason, remedy].filter(Boolean).join(" · ");
 return h("span", {class: "ell reason", title: detail || null, role: remedy ? "group" : null, "aria-label": remedy ? detail : null}, reason);
}
function repositoryView(page, query) {
 const words = query.text.map(word => word.toLowerCase()), scope = listScope(query, upstreamSelection);
 const upstreams = scope?.split(",") || null;
 const archived = query.values("archived").includes("yes");
 const scoped = page.repositories.filter(item => {
  const text = [item.repo, repoAttention(item)].join(" ").toLowerCase();
  return (archived || !item.archived) && (upstreams === null || upstreams.includes(upstreamOf(item.repo))) && words.every(word => text.includes(word)) &&
   query.values("repo").every(word => matchesRepository(word, item.repo));
 });
 const order = (a, b) => Number(Boolean(repoAttention(b))) - Number(Boolean(repoAttention(a))) ||
  shortIssueRepo(a.repo).localeCompare(shortIssueRepo(b.repo)) || a.repo.localeCompare(b.repo);
 const attention = scoped.filter(item => repoAttention(item)).length;
 const repositories = scoped.filter(item => query.view === "all" || Boolean(repoAttention(item)) === (query.view === "attention")).sort(order);
 return {...page, repositories, total: repositories.length, counts: {views: {all: scoped.length, attention, healthy: scoped.length - attention}}};
}
function repoColumns(state) {
 return [
  ["Repository", "minmax(160px,1.1fr)", item => h("span", {class: "ell b", title: item.repo}, state.repoLabels.get(item.repo), item.archived ? [" ", h("span", {class: "chip archived"}, "archived")] : null)],
  ["Upstream", "84px", item => cellText(upstreamOf(item.repo), "sec")],
  ["Default branch", "108px", item => cellText(refName(item.default_branch || ""))],
  ["Latest on main", "164px", item => item.latest_run ? runListBadge(item.latest_run) : h("span", {class: "sec"}, "no default branch run")],
  ["When", "64px", item => time(item.latest_run?.created_at, {class: "sec num", "data-compact": "true"}) || cellText("—", "sec num"), "r"],
  ["Last runs", "214px", item => recentRuns(item.recent_runs || []), "r"],
  ["Reason", "minmax(0,1fr)", repoReason]
 ];
}
function recentRuns(runs) {
 const tones = {passed: "pass", failed: "fail", running: "run"};
 const statuses = runs.map(run => run.status === "passed" && notEvidence(run.display_reason) ? "other" : Object.hasOwn(tones, run.status) ? run.status : "other");
 const count = status => statuses.filter(name => name === status).length;
 const name = "Last " + runs.length + " runs: " + count("passed") + " passed, " + count("failed") + " failed, " + count("other") + " other" + (count("running") ? ", " + count("running") + " running" : "");
 return h("span", {class: "hist", role: "img", "aria-label": name}, statuses.map(status => h("span", {class: "hist-" + (tones[status] || "other"), title: status})));
}

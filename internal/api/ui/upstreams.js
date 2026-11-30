"use strict";
let upstreamSelection = null, upstreamNames = null;
const upstreamToggle = document.querySelector("#upstream-toggle"), upstreamOptions = document.querySelector("#upstream-options");
const upstreamOf = repo => repo.split("/")[0];
const visibleRepo = repo => upstreamSelection === null || upstreamSelection.includes(upstreamOf(repo));
const visibleIssue = issue => issue.repo ? visibleRepo(issue.repo) : !issue.upstream || issue.upstream === "global" || upstreamSelection === null || upstreamSelection.includes(issue.upstream);
function parseUpstreams(value) { return value === "*" ? null : [...new Set(value.split(",").filter(Boolean))].sort(); }
function upstreamURL(path) {
 const url = new URL(path, location.href);
 if (!url.searchParams.has("upstreams") && (upstreamSelection !== null || new URLSearchParams(location.search).has("upstreams"))) url.searchParams.set("upstreams", upstreamSelection === null ? "*" : upstreamSelection.join(","));
 return url.pathname + url.search + url.hash;
}
function readUpstreamURL() {
 const query = new URLSearchParams(location.search);
 if (!query.has("upstreams") && upstreamSelection !== null) {
  query.set("upstreams", "*"); history.replaceState(null, "", location.pathname + "?" + query + location.hash);
 }
 upstreamSelection = query.has("upstreams") ? parseUpstreams(query.get("upstreams")) : null;
 if (query.has("upstreams")) storeValue("oberth.upstreams", upstreamSelection === null ? "*" : upstreamSelection.join(","));
 paintUpstreams();
 document.querySelectorAll("header a").forEach(link => {
  const url = new URL(link.href); url.searchParams.delete("upstreams"); link.href = upstreamURL(url.pathname + url.search);
 });
}
function discoverUpstreams(page) {
 upstreamNames = [...new Set((page.upstreams || []).map(item => item.name))].sort();
 paintUpstreams();
}
function paintUpstreams() {
 upstreamToggle.textContent = "Upstreams: " + (upstreamSelection === null ? "all" : upstreamSelection.length ? upstreamSelection.length : "none");
 if (upstreamNames === null) return;
 const inputs = [...upstreamOptions.querySelectorAll("input")];
 if (upstreamOptions.childNodes.length && JSON.stringify(inputs.map(input => input.dataset.key)) === JSON.stringify(upstreamNames)) {
  inputs.forEach(input => { input.checked = upstreamSelection === null || upstreamSelection.includes(input.dataset.key); }); return;
 }
 const focused = upstreamOptions.contains(document.activeElement) ? document.activeElement.dataset.key : null;
 upstreamOptions.replaceChildren(h("div", {class: "upstream-actions"}, h("button", {type: "button", "data-key": "*", onclick: () => chooseUpstreams(null)}, "All"), h("button", {type: "button", "data-key": "", onclick: () => chooseUpstreams([])}, "None")),
  ...upstreamNames.map(name => h("label", {}, h("input", {type: "checkbox", "data-key": name, checked: upstreamSelection === null || upstreamSelection.includes(name) ? "" : null, onchange: event => {
   const selected = new Set(upstreamSelection === null ? upstreamNames : upstreamSelection);
   if (event.target.checked) selected.add(name); else selected.delete(name);
   chooseUpstreams([...selected].sort());
  }}), name)));
 if (focused !== undefined && focused !== null) [...upstreamOptions.querySelectorAll("[data-key]")].find(input => input.dataset.key === focused)?.focus();
}
function chooseUpstreams(selection) {
 upstreamSelection = selection;
 const url = new URL(location.href);
 url.searchParams.set("upstreams", selection === null ? "*" : selection.join(","));
 url.searchParams.delete("before"); url.searchParams.delete("after");
 if (url.searchParams.get("repo") && !visibleRepo(url.searchParams.get("repo"))) url.searchParams.delete("repo");
 history.pushState(null, "", url.pathname + url.search); route();
}
function closeUpstreams() { upstreamOptions.hidden = true; upstreamToggle.setAttribute("aria-expanded", "false"); }
function initUpstreams() {
 const query = new URLSearchParams(location.search), saved = stored("oberth.upstreams");
 if (!query.has("upstreams") && saved !== null) {
  query.set("upstreams", saved); history.replaceState(null, "", location.pathname + "?" + query + location.hash);
 }
 upstreamToggle.addEventListener("click", () => {
  upstreamOptions.hidden = !upstreamOptions.hidden; upstreamToggle.setAttribute("aria-expanded", String(!upstreamOptions.hidden));
 });
 document.addEventListener("click", event => { if (!event.target.closest("#upstream-picker")) closeUpstreams(); });
 document.addEventListener("keydown", event => {
  if (event.key === "Escape" && !upstreamOptions.hidden) { event.preventDefault(); event.stopImmediatePropagation(); closeUpstreams(); upstreamToggle.focus(); }
 }, true);
 document.querySelector("#upstream-picker").addEventListener("focusout", event => { if (!event.currentTarget.contains(event.relatedTarget)) closeUpstreams(); });
}
async function upstreamRuns(query, signal) {
 if (upstreamSelection !== null) {
  const selected = upstreamSelection.filter(name => upstreamNames?.includes(name));
  if (!selected.length || (query.repo && !visibleRepo(query.repo))) return {runs: []};
  if (selected.length <= 32) query = {...query, upstreams: selected.join(",")};
 }
 const page = await get("/api/runs?" + params(query), signal);
 page.runs = page.runs.filter(run => visibleRepo(run.repo));
 return page;
}
async function upstreamCounts(signal) {
 if (upstreamSelection === null) return get("/api/runs/counts", signal);
 if (upstreamNames === null) await get("/api/repos?names_only=true", signal);
 const counts = {queued: 0, running: 0, passed: 0, failed: 0, cancelled: 0};
 let before;
 do {
  const page = await upstreamRuns({limit: 100, before}, signal);
  for (const run of page.runs) counts[run.status]++;
  before = page.next_cursor;
 } while (before && !signal.aborted);
 return counts;
}
// Issues lack an upstream query. Read their existing pages, then count and page
// the selected metadata; bodies are still read only on the issue's own page.
async function upstreamIssues(choice, signal) {
 if (upstreamSelection === null) return get("/api/issues?" + params({limit: 50, ...choice}), signal);
 const issues = [];
 for (const state of ["open", "closed"]) {
  let before;
  do {
   const page = await get("/api/issues?" + params({limit: 50, state, query: choice.query, before}), signal);
   issues.push(...page.issues.filter(visibleIssue)); before = page.next_before;
  } while (before && !signal.aborted);
  if (signal.aborted) return;
 }
 return pageUpstreamIssues(issues, choice);
}
function pageUpstreamIssues(issues, choice) {
 const counts = {open: 0, closed: 0, todo: 0, active: 0, waiting: 0, review: 0, stale: 0};
 for (const issue of issues) {
  counts[issue.state]++;
  if (issue.state === "open") { counts[issue.work_status]++; if (issue.stale) counts.stale++; }
 }
 const selected = issues.filter(issue => issue.state === (choice.state || "open") && (!choice.work_status || issue.work_status === choice.work_status) && (choice.stale !== "true" || issue.stale)).sort((a, b) => b.id - a.id);
 const end = choice.after ? selected.filter(issue => issue.id > Number(choice.after)).length : selected.length;
 const offset = choice.after ? Math.max(0, end - 50) : choice.before ? selected.filter(issue => issue.id >= Number(choice.before)).length : 0;
 const page = selected.slice(offset, Math.min(end, offset + 50));
 return {issues: page, counts, total: selected.length, offset, next_after: page.length && offset > 0 ? page[0].id : null, next_before: page.length && offset + page.length < selected.length ? page.at(-1).id : null};
}

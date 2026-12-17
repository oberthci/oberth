"use strict";
let upstreamSelection = null, upstreamNames = null, upstreamCounts = new Map();
const upstreamToggle = document.querySelector("#upstream-toggle"), upstreamOptions = document.querySelector("#upstream-options");
const upstreamOf = repo => repo.split("/")[0];
const visibleRepo = repo => upstreamSelection === null || upstreamSelection.includes(upstreamOf(repo));
const visibleIssue = issue => issue.repo ? visibleRepo(issue.repo) : !issue.upstream || issue.upstream === "global" || upstreamSelection === null || upstreamSelection.includes(issue.upstream);
function parseUpstreams(value) { return value === "*" ? null : [...new Set(value.split(",").filter(Boolean))].sort(); }
function upstreamURL(path) {
 const url = new URL(path, location.href);
 if (!url.searchParams.has("upstreams")) url.searchParams.set("upstreams", upstreamSelection === null ? "*" : upstreamSelection.join(","));
 return url.pathname + url.search + url.hash;
}
function readUpstreamURL() {
 const query = new URLSearchParams(location.search);
 document.querySelector("#upstream-picker").hidden = location.pathname === "/status";
 if (location.pathname === "/status") closeUpstreams();
 upstreamSelection = parseUpstreams(query.get("upstreams") ?? "*");
 query.set("upstreams", upstreamSelection === null ? "*" : upstreamSelection.join(","));
 history.replaceState(null, "", location.pathname + "?" + query + location.hash);
 storeValue("oberth.upstreams", query.get("upstreams"));
 paintUpstreams();
 document.querySelectorAll("header a").forEach(link => {
  const url = new URL(link.href); url.searchParams.delete("upstreams"); link.href = upstreamURL(url.pathname + url.search);
 });
}
function discoverUpstreams(page) {
 upstreamNames = [...new Set((page.upstreams || []).map(item => item.name))].sort();
 upstreamCounts = new Map(upstreamNames.map(name => [name, (page.repositories || []).filter(repo => !repo.archived && upstreamOf(repo.repo) === name).length]));
 paintUpstreams();
}
function paintUpstreams() {
 const all = upstreamSelection === null || upstreamNames?.length > 0 && upstreamNames.every(name => upstreamSelection.includes(name));
 const label = "Upstreams: " + (all ? "all" : upstreamSelection.length ? upstreamSelection.length : "none");
 upstreamToggle.setAttribute("aria-label", label); upstreamToggle.setAttribute("title", label);
 const count = document.querySelector("#upstream-count");
 count.hidden = all; count.textContent = all ? "" : String(upstreamSelection.length);
 if (upstreamNames === null) return;
 const inputs = [...upstreamOptions.querySelectorAll("input")];
 if (upstreamOptions.childNodes.length && JSON.stringify(inputs.map(input => input.dataset.key)) === JSON.stringify(upstreamNames)) {
  inputs.forEach(input => { input.checked = upstreamSelection === null || upstreamSelection.includes(input.dataset.key); const full = input.dataset.key + " " + number(upstreamCounts.get(input.dataset.key)); input.parentElement.lastChild.textContent = full; input.parentElement.lastChild.title = full; input.parentElement.title = full; input.parentElement.setAttribute("aria-label", full); }); if (!upstreamOptions.hidden) placePopover(upstreamOptions, upstreamToggle); return;
 }
 const focused = upstreamOptions.contains(document.activeElement) ? document.activeElement.dataset.key : null;
 upstreamOptions.replaceChildren(h("div", {class: "upstream-actions"}, h("button", {type: "button", "data-key": "*", onclick: () => chooseUpstreams(null)}, "All"), h("button", {type: "button", "data-key": "", onclick: () => chooseUpstreams([])}, "None")),
  ...upstreamNames.map(name => {
   const full = name + " " + number(upstreamCounts.get(name));
   return h("label", {title: full, "aria-label": full}, h("input", {type: "checkbox", "data-key": name, checked: upstreamSelection === null || upstreamSelection.includes(name) ? "" : null, onchange: event => {
   const selected = new Set(upstreamSelection === null ? upstreamNames : upstreamSelection);
   if (event.target.checked) selected.add(name); else selected.delete(name);
   chooseUpstreams([...selected].sort());
  }}), h("span", {title: full}, full)); }));
 if (!upstreamOptions.hidden) placePopover(upstreamOptions, upstreamToggle);
 if (focused !== undefined && focused !== null) [...upstreamOptions.querySelectorAll("[data-key]")].find(input => input.dataset.key === focused)?.focus();
}
function chooseUpstreams(selection) {
 upstreamSelection = selection;
 const url = new URL(location.href);
 url.searchParams.set("upstreams", selection === null ? "*" : selection.join(","));
 url.searchParams.delete("before"); url.searchParams.delete("after");
 if (url.pathname === "/issues") { url.searchParams.delete("milestone_before"); url.searchParams.delete("milestone_after"); }
 if (url.pathname === "/runs") {
  const repos = selectedRunRepos(url.searchParams).filter(visibleRepo);
  if (repos.length) url.searchParams.set("repos", repos.join(",")); else url.searchParams.delete("repos");
 } else if (url.searchParams.get("repo") && !visibleRepo(url.searchParams.get("repo"))) url.searchParams.delete("repo");
 history.pushState(null, "", url.pathname + url.search); route();
}
function closeUpstreams() { upstreamOptions.hidden = true; upstreamToggle.setAttribute("aria-expanded", "false"); }
function initUpstreams() {
 new ResizeObserver(() => { if (!upstreamOptions.hidden) placePopover(upstreamOptions, upstreamToggle); }).observe(upstreamOptions);
 const query = new URLSearchParams(location.search), saved = stored("oberth.upstreams");
 if (!query.has("upstreams") && saved !== null) {
  query.set("upstreams", saved); history.replaceState(null, "", location.pathname + "?" + query + location.hash);
 }
 upstreamToggle.addEventListener("click", () => {
  upstreamOptions.hidden = !upstreamOptions.hidden; upstreamToggle.setAttribute("aria-expanded", String(!upstreamOptions.hidden));
  if (!upstreamOptions.hidden) placePopover(upstreamOptions, upstreamToggle);
 });
 window.addEventListener("resize", () => { if (!upstreamOptions.hidden) placePopover(upstreamOptions, upstreamToggle); });
 document.addEventListener("click", event => { if (!event.target.closest("#upstream-picker")) closeUpstreams(); });
 document.addEventListener("keydown", event => {
  if (event.key === "Escape" && !upstreamOptions.hidden) { event.preventDefault(); event.stopImmediatePropagation(); closeUpstreams(); upstreamToggle.focus(); }
 }, true);
 document.querySelector("#upstream-picker").addEventListener("focusout", event => { if (!event.currentTarget.contains(event.relatedTarget)) closeUpstreams(); });
}
async function upstreamRuns(query, signal) {
 if (upstreamSelection !== null) {
  const selected = upstreamSelection.filter(name => upstreamNames?.includes(name));
  if (!selected.length) return {runs: []};
  if (selected.length <= 32) query = {...query, upstreams: selected.join(",")};
 }
 const selectedRepos = query.repos || [];
 const runParams = new URLSearchParams(params({...query, repos: null}));
 for (const repo of selectedRepos) runParams.append("repos", repo);
 const page = await get("/api/runs?" + runParams, signal);
 page.runs = page.runs.filter(run => visibleRepo(run.repo));
 return page;
}
function upstreamParams(values = {}) {
 const query = new URLSearchParams(params(values));
 query.set("upstreams", upstreamSelection === null ? "*" : upstreamSelection.join(","));
 return query;
}
async function upstreamIssues(choice, signal) {
 const query = upstreamParams({limit: 50, ...choice, milestones: choice.milestones?.length ? choice.milestones.join(",") : null});
 if (upstreamSelection === null) query.delete("upstreams");
 return get("/api/issues?" + query, signal);
}

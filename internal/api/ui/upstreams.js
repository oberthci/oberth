"use strict";
let upstreamSelection = null, upstreamNames = null, upstreamCounts = new Map();
const upstreamToggle = document.querySelector("#upstream-toggle"), upstreamOptions = document.querySelector("#upstream-options");
const upstreamOf = repo => repo.split("/")[0];
const upstreamListLimit = 32;
const visibleRepo = repo => upstreamSelection === null || upstreamSelection.includes(upstreamOf(repo));
const visibleIssue = issue => upstreamSelection?.length !== 0 && (issue.repo ? visibleRepo(issue.repo) : !issue.upstream || issue.upstream === "global" || upstreamSelection === null || upstreamSelection.includes(issue.upstream));
function readUpstreamURL() {
 const status = location.pathname === "/status";
 document.querySelector("#upstream-picker").hidden = status || !signin.hidden;
 if (status) closeUpstreams();
 paintUpstreams();
}
function discoverUpstreams(page) {
 const names = [...new Set((page.upstreams || []).map(item => item.name))].sort();
 upstreamCounts = new Map(names.map(name => [name, (page.repositories || []).filter(repo => !repo.archived && upstreamOf(repo.repo) === name).length]));
 const unchanged = JSON.stringify(names) === JSON.stringify(upstreamNames);
 upstreamNames = names;
 if (upstreamSelection !== null && allUpstreams(upstreamSelection)) {
  upstreamSelection = null;
  storeValue("oberth.upstreams", null);
 }
 if (!unchanged) {
  const button = (text, selection) => h("button", {type: "button", class: "hbtn", "data-key": text, onclick: () => chooseUpstreams(selection)}, text);
  replace(upstreamOptions, [h("div", {class: "hrow"}, button("All", null), button("None", [])), ...names.map(name =>
   h("label", {class: "opt hopt", title: name, tabindex: "-1"}, h("input", {type: "checkbox", "data-key": name, onchange: event => {
    const selected = new Set(upstreamSelection === null ? upstreamNames : upstreamSelection);
    if (event.target.checked) selected.add(name); else selected.delete(name);
    chooseUpstreams([...selected].sort());
   }}), cellText(name), h("span", {class: "hmuted num"})))]);
 }
 paintUpstreams();
}
function paintUpstreams() {
 const total = upstreamSelection?.length ?? upstreamNames?.length;
 upstreamToggle.setAttribute("aria-label", "Upstreams: " + (total ?? "all"));
 upstreamToggle.title = "Upstreams";
 const count = document.querySelector("#upstream-count");
 count.hidden = total == null;
 count.textContent = total ?? "";
 upstreamOptions.querySelectorAll("input").forEach(input => {
  const name = input.dataset.key, total = fmt(upstreamCounts.get(name));
  input.checked = upstreamSelection === null || upstreamSelection.includes(name);
  input.setAttribute("aria-label", name + " " + total);
  input.parentElement.lastChild.textContent = total;
 });
 if (!upstreamOptions.hidden) placeUpstreamMenu();
}
function placeUpstreamMenu() { placePopover(upstreamOptions, upstreamToggle, true, 10); }
const allUpstreams = selection => selection === null ||
 (upstreamNames?.length > 0 && upstreamNames.every(name => selection.includes(name)));
function chooseUpstreams(selection) {
 if (allUpstreams(selection)) selection = null;
 if (selection?.length > upstreamListLimit) {
  paintUpstreams();
  showError({reason: "Select up to 32 upstreams.", remedy: "Choose All to include every upstream."});
  return;
 }
 upstreamSelection = selection;
 storeValue("oberth.upstreams", selection === null ? null : JSON.stringify(selection));
 paintUpstreams();
 if (screen?.changeUpstreams) screen.changeUpstreams();
 else route();
}
function closeUpstreams() { upstreamOptions.hidden = true; upstreamToggle.setAttribute("aria-expanded", "false"); }
function initUpstreams() {
 try {
  const selection = JSON.parse(stored("oberth.upstreams"));
  if (Array.isArray(selection) && selection.every(name => typeof name === "string")) upstreamSelection = selection;
 } catch { /* a missing preference selects every upstream */ }
 upstreamToggle.addEventListener("click", () => {
  upstreamOptions.hidden = !upstreamOptions.hidden;
  upstreamToggle.setAttribute("aria-expanded", String(!upstreamOptions.hidden));
  if (!upstreamOptions.hidden) placeUpstreamMenu();
 });
 for (const event of ["resize", "scroll"]) window.addEventListener(event, () => { if (!upstreamOptions.hidden) placeUpstreamMenu(); });
 document.addEventListener("click", event => { if (!event.target.closest("#upstream-picker")) closeUpstreams(); });
 document.addEventListener("keydown", event => {
  if (event.key === "Escape" && !upstreamOptions.hidden) { event.preventDefault(); event.stopImmediatePropagation(); closeUpstreams(); upstreamToggle.focus(); }
 }, true);
 document.querySelector("#upstream-picker").addEventListener("focusout", event => { if (!event.currentTarget.contains(event.relatedTarget)) closeUpstreams(); });
}

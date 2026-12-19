"use strict";
function listMatches(item, kind, text) {
 const query = (text || "").toLowerCase();
 const words = kind === "issues" ? ["#" + item.id, item.title, item.body || "", item.repo || "", (item.labels || []).join(" "), ...(item.short_title ? [item.short_title] : [])]
  : kind === "runs" ? [item.id, item.commit_sha, item.repo, item.ref] : [item.repo];
 return kind === "runs" ? words.filter(Boolean).some(word => word.toLowerCase().includes(query)) : words.join(" ").toLowerCase().includes(query);
}
function filterLoadedRows(view, kind, text) {
 const matches = new Set((view.listItems || []).filter(item => listMatches(item, kind, text)).map(item => String(item.id)));
 for (const row of main.querySelectorAll(".issues a.row, .runs a.row")) row.hidden = !matches.has(row.dataset.key);
 for (const heading of main.querySelectorAll(".issue-group")) {
  let row = heading.nextElementSibling, visible = false;
  while (row && !row.classList.contains("issue-group")) { if (row.matches("a.row") && !row.hidden) visible = true; row = row.nextElementSibling; }
  heading.hidden = !visible;
 }
}
function listFilterBar(view, tabs, kind) {
 let timer;
 const input = view.filterInput = h("input", {class: "filter-input", type: "search", enterkeyhint: "search", placeholder: "Filter " + kind, "aria-label": "Filter " + kind,
  value: new URLSearchParams(location.search).get("query") || "",
  oninput: () => {
   const url = new URL(location.href);
   if (input.value) url.searchParams.set("query", input.value); else url.searchParams.delete("query");
   url.searchParams.delete("before"); url.searchParams.delete("after");
   if (kind === "issues") { url.searchParams.delete("milestone_before"); url.searchParams.delete("milestone_after"); }
   history.replaceState(null, "", url.pathname + url.search);
   clearTimeout(timer);
   if (kind === "repositories") { view.paint(); fitTabs(main); return; }
   view.revision = (view.revision || 0) + 1;
   view.readController?.abort();
   view.filterPending = true;
   filterLoadedRows(view, kind, input.value);
   view.requery();
   updateListLinks("query", input.value, path => path === location.pathname);
   timer = setTimeout(() => {
    view.filterPending = false;
    view.textRead = true;
    view.reading = null;
    refresh(view);
   }, 180);
  },
  onkeydown: event => {
   if (event.key === "Escape") { event.preventDefault(); event.stopPropagation(); input.value = ""; input.dispatchEvent(new Event("input")); }
  }});
 view.controller.signal.addEventListener("abort", () => clearTimeout(timer), {once: true});
 return h("div", {class: "list-filter-bar"}, tabs, h("label", {class: "list-filter"}, input, h("kbd", {"aria-hidden": "true"}, "/")));
}

function updateListLinks(key, value, accepts) {
 for (const link of main.querySelectorAll("a[href], option[value]")) {
  const href = link.tagName === "OPTION" ? link.value : link.href;
  if (!href) continue;
  const target = new URL(href, location.href);
  if (!accepts(target.pathname)) continue;
  if (value) target.searchParams.set(key, value); else target.searchParams.delete(key);
  if (link.tagName === "OPTION") link.value = target.pathname + target.search; else link.href = target.pathname + target.search;
 }
}

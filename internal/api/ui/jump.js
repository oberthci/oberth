"use strict";
let jumpRepos = null;
function jumpSuggestions(text, view, pageName) {
 const q = text.trim().toLowerCase().replace(/^#/, "");
 if (!q) return [];
 const choice = view.jumpData?.choice || issueChoice(new URLSearchParams(location.search)), page = view.jumpData?.page;
 const rank = label => { const name = label.toLowerCase(); return name.startsWith(q) ? 0 : name.split(/[\s/-]+/).some(word => word.startsWith(q)) ? 1 : q.length >= 3 && name.includes(q) ? 2 : 9; };
 const result = [], add = (label, kind, href, order, also = label) => { const score = Math.min(rank(label), rank(also)); if (score < 9) result.push({label, kind, href, score, order}); };
 if (pageName === "issues") {
  for (const [key, title] of issueViews) add(title, "view", issueViewURL(choice, {view: key}), 0);
  for (const milestone of view.jumpMilestones || page?.milestones || []) add(issueListTitle(milestone), "milestone", milestoneURL(choice, milestone.id, milestone), 1, milestone.title);
  for (const label of new Set((page?.issues || []).flatMap(issue => issue.labels || []))) add(label, "label", issueViewURL(choice, {label}), 3);
 }
 if (/^\d+$/.test(q)) result.push({label: "issue #" + q, kind: "issue", href: "/issues/" + q + (pageName === "issues" ? location.search : ""), score: 0, order: -1});
 if (pageName === "runs") {
  if (/^[a-f0-9]{8,}$/i.test(q)) add(q, "run", "/runs/" + encodeURIComponent(q), 0);
  if (q.length > 1) result.push({label: "Branch " + text.trim(), kind: "branch", href: "/runs?" + params({repos: new URLSearchParams(location.search).get("repos"), ref: text.trim().startsWith("refs/") ? text.trim() : "refs/heads/" + text.trim(), view: "all"}), score: 3, order: 5});
  for (const run of view.jumpData?.runs || []) {
   add(refName(run.ref), "branch", "/runs?" + params({repos: run.repo, ref: run.ref, view: "all"}), 1);
   add(run.id, "run", "/runs/" + encodeURIComponent(run.id), 0);
  }
 }
 for (const repo of (jumpRepos || []).filter(item => visibleRepo(item.repo))) add(repo.repo, "repo", pageName === "issues" ? issueViewURL(choice, {repo: repo.repo}) : "/runs?" + params({repos: repo.repo}), 2);
 result.sort((a, b) => a.score - b.score || a.order - b.order || a.label.localeCompare(b.label, "en", {numeric: true}));
 const search = pageName === "issues" ? {label: "Search titles and bodies for \"" + text.trim() + "\"", kind: "search", href: issueViewURL(choice, {view: "all", query: text.trim(), returnView: choice.query ? choice.returnView : choice.view})} : null;
 return [...result.slice(0, 7), ...(search ? [search] : [])];
}
function fitHeaderJump() {
 const input = document.querySelector("#header-jump input");
 if (!input) return;
 const style = getComputedStyle(input), context = document.createElement("canvas").getContext("2d");
 context.font = getComputedStyle(input, "::placeholder").font;
 const width = input.getBoundingClientRect().width - parseFloat(style.borderLeftWidth) - parseFloat(style.borderRightWidth) - parseFloat(style.paddingLeft) - parseFloat(style.paddingRight);
 const fits = text => context.measureText(text).width + text.length * (parseFloat(style.letterSpacing) || 0) <= width;
 input.placeholder = [input.dataset.hint, input.dataset.shortHint, "Jump"].find(fits) || "";
}
function mountHeaderJump(view, pageName) {
 const appliedQuery = pageName === "issues" ? new URLSearchParams(location.search).get("query") || "" : "";
 const region = document.querySelector("#header-jump"), list = h("div", {class: "jump-list", id: "jump-list", role: "listbox", hidden: ""});
 let options = [], selected = 0, milestonesRead;
 const close = () => { list.hidden = true; input.setAttribute("aria-expanded", "false"); input.removeAttribute("aria-activedescendant"); };
 const paint = () => {
  options = jumpSuggestions(input.value, view, pageName); selected = Math.min(selected, Math.max(0, options.length - 1));
  list.replaceChildren(...options.map((option, index) => h("div", {class: "jump-option", id: "jump-option-" + index, role: "option", "aria-selected": String(index === selected),
   onmousedown: event => { event.preventDefault(); close(); navigate(option.href); }}, h("span", {class: "jump-label", title: option.label}, jumpLabel(option.label, input.value)), h("span", {class: "muted"}, option.kind))));
  list.hidden = !options.length; input.setAttribute("aria-expanded", String(!!options.length));
  if (options.length) input.setAttribute("aria-activedescendant", "jump-option-" + selected); else input.removeAttribute("aria-activedescendant");
 };
 const hint = {issues: "Jump or search", runs: "Jump to a repository, branch or run", repos: "Jump to a repository", status: "Jump to a repository"}[pageName] || "Jump to a repository";
 const shortHint = {issues: "Search", runs: "Jump to a run"}[pageName] || "Jump to a repo";
 const input = h("input", {type: "search", role: "combobox", "aria-label": pageName === "issues" ? "Jump to a view, milestone, repository, label or issue" : hint, "aria-controls": "jump-list", "aria-autocomplete": "list", "aria-expanded": "false",
  "data-hint": hint, "data-short-hint": shortHint, placeholder: hint,
  value: appliedQuery,
  oninput: () => {
   if (location.pathname === "/issues" && appliedQuery && !input.value.trim()) { close(); const choice = issueChoice(new URLSearchParams(location.search)); navigate(issueViewURL(choice, {query: null, view: choice.returnView || choice.view, returnView: null})); document.querySelector("#header-jump input").focus(); return; }
   selected = 0; paint();
   if (pageName === "issues" && location.pathname !== "/issues" && input.value.trim() && !milestonesRead) {
    milestonesRead = readIssuePage({limit: 1}, view.controller.signal, true).then(page => {
     if (view.controller.signal.aborted) return;
     view.jumpMilestones = page.milestones;
     if (document.activeElement === input && input.value.trim()) paint();
    }).catch(() => {});
   }
  }, onfocus: paint, onblur: close,
  onkeydown: event => {
   if (event.key === "ArrowDown" || event.key === "ArrowUp") { event.preventDefault(); selected = Math.max(0, Math.min(options.length - 1, selected + (event.key === "ArrowDown" ? 1 : -1))); paint(); }
   else if (event.key === "Enter" && options[selected]) { event.preventDefault(); close(); navigate(options[selected].href); }
   else if (event.key === "Escape") { event.preventDefault(); event.stopPropagation(); input.value = appliedQuery; close(); input.blur(); }
  }});
 region.replaceChildren(input, h("kbd", {}, "/"), list);
 fitHeaderJump();
 const size = new ResizeObserver(fitHeaderJump); size.observe(input);
 view.controller.signal.addEventListener("abort", () => size.disconnect(), {once: true});
 document.fonts.ready.then(fitHeaderJump);
}
function jumpLabel(label, text) {
 const q = text.trim().replace(/^#/, ""), start = label.toLowerCase().indexOf(q.toLowerCase());
 return !q || start < 0 ? label : [label.slice(0, start), h("mark", {}, label.slice(start, start + q.length)), label.slice(start + q.length)];
}

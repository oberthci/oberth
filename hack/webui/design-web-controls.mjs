import {inLane,runSelectedControls,runsDirectly} from './removal-controls.mjs';

const browserControls=inLane('design-web',[
 {name:'explicit-backlog-query',file:'issue-views.js',from:'return priorityValues.filter(name => values.includes(name));',to:'return priorityNames.filter(name => values.includes(name));',failure:'explicit backlog priorities survive copied links'},
 {name:'progress-any-unfiltered',file:'lists.js',from:'query.view === "in-progress" && priorityNames.every(priority => next.includes(priority)) ? [] : [next.join(",") || "none"]',to:'[next.join(",") || "none"]',failure:'In progress Any restores the unfiltered query, URL, counts and backlog row'},
 {name:'status-detail-focus',file:'status.js',from:'else if (active?.matches("summary")) general.querySelector("summary")?.focus({preventScroll: true});',to:'',
  failure:'Status keeps focus on the open Detail summary during a live refresh'},
 {name:'live-suggestion-focus',file:'lists.js',from:'if (!search.contains(event.relatedTarget)) queueMicrotask(() => {',
  to:'if (!search.contains(event.relatedTarget)) suggestions.hidden = true; queueMicrotask(() => {',
  failure:'a new label preserves the focused suggestion and menu'},
 {name:'address-keeps-one-query',file:'lists.js',from:'new URLSearchParams({q: value})',to:'new URLSearchParams({query: value})',failure:'is:open milestone:#7'},
 {name:'counts-cover-the-loaded-open-set',file:'lists.js',from:'counter.textContent = fmt(count);',to:'counter.textContent = fmt(page?.issues?.length || 0);',failure:'Open200'},
 {name:'cursor-refresh-discards-obsolete-snapshot',file:'lists.js',from:'skipped = started !== generation && !skipped;',to:'skipped = false;',failure:'an obsolete cursor snapshot painted between events'},
 {name:'table-arrow-stays-with-the-scroller',file:'app.js',from:'  if (event.target.closest(".scroll")) return;',to:'',failure:'true'},
 {name:'resume-reason-does-not-imply-a-patch',file:'run-views.js',from:'run.patched ? "Patched and resumed: passed, but not evidence"',to:'listRunResumed(run) ? "Patched and resumed: passed, but not evidence"',failure:'Resumed: passed, but not evidence'},
 {name:'live-keeps-the-priority-menu',file:'lists.js',from:'  priority?.paint(page?.priority_selection, page?.counts?.priorities, query);',to:'  priority?.paint(page?.priority_selection, page?.counts?.priorities, query); priority?.close();',failure:'open: true'},
 {name:'phone-scroll-stays-in-the-card',file:'issues.css',from:'.scroll { overflow-x: auto; }',to:'.scroll { overflow-x: visible; }',failure:'auto'},
]);
export const controls=[...browserControls,{name:'page-only-priority-default',file:'issue-data.js',
 from:'query.fields.has("pri") ? issuePriorities(query).join(",") || "none" : null',
 to:'query.fields.has("pri") ? issuePriorities(query).join(",") || "none" : query.view === "in-progress" ? null : "high,medium"',
 test:'list-filter',failure:'issue tabs leave the priority default to the server and preserve every explicit filter'}];
if(runsDirectly(import.meta.url))await runSelectedControls(controls);

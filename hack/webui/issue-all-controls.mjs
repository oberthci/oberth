import {runControls} from './removal-controls.mjs';
const controls=[
 {name:'default',file:'issues.js',from:'? choice.view : filteredView, initialState',to:'? choice.view : filteredView || "working", initialState',failure:'default landing must show all open issues'},
 {name:'tab-order',file:'issue-views.js',from:'const issueViews = Object.entries(issueViewDefinitions).map(([key, spec]) => [key, spec.title]);',to:'const issueViews = Object.entries(issueViewDefinitions).map(([key, spec]) => [key, spec.title]); issueViews.push(issueViews.shift());',failure:'All must be the first leftmost tab'},
 {name:'tab-position',file:'issues.css',from:'.lens-tabs[aria-label="Issue views"] .ltab.all { margin-left: 0; border-left: 0; }',to:'',failure:'All must be the first leftmost tab'},
 {name:'both-states',file:'issue-views.js',from:'view === "all" && choice.milestone ? "all"',to:'false ? "all"',failure:'milestone All must contain all 27 open and closed issues'},
 {name:'scoped-count',file:'issue-views.js',from:'issueViewCount(page.counts, view, choice)',to:'issueViewCount(page.counts, view)',failure:'milestone tab counts must share the selected scope'},
 {name:'sidebar-count',file:'milestones.js',from:'hits = issueViewCount(counts, choice.view, {milestone: item.id === "none" ? null : item.id})',to:'hits = issueViewCount(counts, choice.view)',failure:'global All sidebar must count the complete milestone'},
 {name:'milestone-view',file:'issue-views.js',from:'{view: "all", milestone: id === "none"',to:'{view: choice.view, milestone: id === "none"',failure:'milestone navigation must select All and reset status/cursors'},
 {name:'selected-row',file:'milestones.js',from:'href: url(item.id)',to:'href: url(chosen ? null : item.id)',failure:'milestone navigation must select All and reset status/cursors'},
 {name:'group-click',file:'milestones.js',from:'if (id && !event.target.closest("a")',to:'if (false && !event.target.closest("a")',failure:'milestone navigation must select All and reset status/cursors'},
 {name:'group-link',file:'milestones.js',from:'h(id ? "a" : "span", {class: "group-name"',to:'h("span", {class: "group-name"',failure:'milestone group title must be a shareable keyboard link'},
 {name:'workspace-reuse',file:'issues.js',from:'let page = ["all", "closed"].includes(choice.view) ? initial : pendingPage;',to:'let page = ["all", "closed"].includes(choice.view) ? await readIssuePage({...choice, state: initialState}, signal, true) : pendingPage;',failure:'plain refresh must read exactly one workspace'},
];
await runControls('issue-all',controls.filter(control=>!process.argv[2]||process.argv[2]===control.name));

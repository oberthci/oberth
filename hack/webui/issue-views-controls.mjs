import {runControls} from './removal-controls.mjs';
await runControls('issue-views',[
 {name:'smart-default',file:'issue-views.js',from:'issueViewCount(counts, "working", staleActive) ? "working" : counts.stale ? "idle" : "all"',to:'"all"',failure:'smart default or active exclusion failed'},
 {name:'merge-review',file:'issue-views.js',from:'const statuses = {merged: ["landed", "released"], waiting: ["waiting", "review"]}[view];',to:'const statuses = {merged: ["landed", "released"], waiting: ["waiting"]}[view];',failure:'view rows wrong waiting'},
 {name:'exclude-stale',file:'issue-views.js',from:'issues = page.issues.filter(issue => !issue.stale);',to:'issues = page.issues;',failure:'smart default or active exclusion failed'},
 {name:'milestone-sort',file:'milestones.js',from:'(issueViewCount(b.counts, choice.view, staleCounts.get(b.id)) || 0) - (issueViewCount(a.counts, choice.view, staleCounts.get(a.id)) || 0)',to:'(issueViewCount(a.counts, choice.view, staleCounts.get(a.id)) || 0) - (issueViewCount(b.counts, choice.view, staleCounts.get(b.id)) || 0)',failure:'milestone work order wrong'},
 {name:'jump-natural-order',file:'jump.js',from:'a.label.localeCompare(b.label, "en", {numeric: true})',to:'a.label.localeCompare(b.label, "en")',failure:'natural jump order'},
 {name:'scope-clear',file:'milestones.js',from:'class: "unscope"',to:'class: "removed-scope-link"',failure:'selected milestone scope missing'},
 {name:'nav-inset',file:'app.css',from:':root header nav a[aria-current="page"] { color: var(--fg); border: 0; font-weight: 700; background: color-mix(in srgb, var(--accent) 12%, transparent); box-shadow: inset 0 -3px var(--accent); }',to:':root header nav a[aria-current="page"] { box-shadow: none; }',failure:'selected navigation lost its inset edge'},
 {name:'list-title',file:'app.js',from:'mountHeaderJump(view, parts[0]);',to:'mountHeaderJump(view, parts[0]); main.append(h("h1", {}, "Issues"));',failure:'smart default or active exclusion failed'},
]);
await runControls('upstreams',[
 {name:'metadata-page-reuse',file:'issues.js',from:'const page = (choice.view === "all" && initialState === "open" || choice.view === "closed" && initialState === "closed") ? initial : await readIssueView(choice, choice.view, signal, staleTotal);',to:'const page = await readIssueView(choice, choice.view, signal, staleTotal);',failure:'10k issues used more requests than All'},
]);

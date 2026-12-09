import {runControls} from './removal-controls.mjs';
await runControls('issue-refresh',[
 {name:'moving-page-parallel',file:'issue-views.js',from:'readMovingPage(choice, active, signal), staleActive',to:'Promise.resolve(staleActive).then(() => readMovingPage(choice, active, signal)), staleActive',failure:'refresh sequential round-trip budget'},
 {name:'stale-total-reuse',file:'issues.js',from:': stale.then(value => value.total);',to:': readStaleActiveTotal(choice, signal);',failure:'refresh fixed request count'},
 {name:'detail-workspace',file:'issues.js',from:'readIssuePage({limit: 1}, signal, true)',to:'readIssuePage({limit: 1}, signal)',failure:'issue detail must retain its workspace read'},
 {name:'workspace-default',file:'issue-data.js',from:'workspace = false',to:'workspace = true',failure:'refresh workspace aggregate budget'},
 {name:'serial-view-reads',file:'issues.js',from:'if (requested === "moving") [staleRead, totalRead, pageRead] = readMovingIssues(choice, scoped, signal, initialRead);',to:'if (requested === "moving") { /* begin the view after metadata */ }',failure:'refresh sequential round-trip budget'},
 {name:'initial-workspace-reuse',file:'issues.js',from:'milestones: initial.milestones, counts: initial.counts',to:'milestones: page.milestones, counts: initial.counts',failure:'refresh lost initial workspace or counts'},
 {name:'agent-title-row',file:'milestones.js',from:'"Milestones", milestoneAgents(page.presence)',to:'"Milestones", null',failure:'workspace stats placement'},
 {name:'incomplete-tab-notice',file:'issue-views.js',from:'page.delivery_incomplete ? h("span", {class: "workspace-stat"}, "Delivery evidence unavailable") : null',to:'null',failure:'workspace stats placement'},
]);
await runControls('issue-progress',[
 {name:'scoped-row-line',file:'issues.css',from:'.group-count { display: inline-flex; align-items: center; margin-left: auto; flex: none; }',to:'.group-count { margin-left: auto; flex: none; }',failure:'milestone progress rows wrap'},
 {name:'landed-segment',file:'milestones.js',from:'["closed", "released", "landed", "review", "active"]',to:'["closed", "released", "review", "active"]',failure:'milestone landed progress'},
 {name:'landed-figure',file:'milestones.js',from:'milestoneProgress(counts)))',to:'null))',failure:'milestone landed progress'},
 {name:'full-breakdown',file:'milestones.js',from:'title: progress},',to:'title: null},',failure:'milestone full progress breakdown'},
 {name:'responsive-figure',file:'issues.css',from:'@media (max-width: 1100px) { .ms-progress, .group-progress { display: none; } }',to:'@media (max-width: 1100px) { .group-progress { display: none; } }',failure:'milestone responsive progress figure'},
]);

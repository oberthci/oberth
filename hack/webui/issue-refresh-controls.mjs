import {runControls} from './removal-controls.mjs';
await runControls('issue-refresh',[
 {name:'workspace-default',file:'issue-data.js',from:'workspace = false',to:'workspace = true',failure:'refresh workspace aggregate budget'},
 {name:'duplicate-aggregate',file:'issues.js',from:'const now = Date.now();\n  view.jumpData = {page, choice};',to:'await readIssuePage({limit: 1}, signal, true); const now = Date.now();\n  view.jumpData = {page, choice};',failure:'refresh workspace aggregate budget'},
 {name:'stale-active-count',file:'issue-views.js',from:'count - (counts.stale_active || 0)',to:'count',failure:'refresh lost initial workspace or counts'},
 {name:'initial-workspace-reuse',file:'issues.js',from:'milestones: initial.milestones, counts: initial.counts',to:'milestones: page.milestones, counts: initial.counts',failure:'refresh lost initial workspace or counts'},
 {name:'agent-title-row',file:'milestones.js',from:'"Milestones", milestoneAgents(page.presence)',to:'"Milestones", null',failure:'workspace stats placement'},
 {name:'incomplete-tab-notice',file:'issue-views.js',from:'page.delivery_incomplete ? h("span", {class: "workspace-stat"}, "Delivery evidence unavailable") : null',to:'null',failure:'workspace stats placement'},
]);
await runControls('issue-progress',[
 {name:'landed-segment',file:'milestones.js',from:'["closed", "released", "landed", "review", "active"]',to:'["closed", "released", "review", "active"]',failure:'milestone landed progress'},
 {name:'landed-figure',file:'milestones.js',from:'milestoneProgress(counts)))',to:'null))',failure:'milestone landed progress'},
 {name:'full-breakdown',file:'milestones.js',from:'title: progress},',to:'title: null},',failure:'milestone full progress breakdown'},
]);

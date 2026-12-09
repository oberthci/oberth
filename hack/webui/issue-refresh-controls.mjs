import {runControls} from './removal-controls.mjs';
await runControls('issue-refresh',[
 {name:'duplicate-row-read',file:'issue-views.js',from:' return readIssuePage({...base, work_status: statuses?.[0] || null}, signal);',to:' return (await Promise.all([readIssuePage({...base, work_status: statuses?.[0] || null}, signal), readIssuePage({...base, work_status: statuses?.[0] || null}, signal)]))[0];',failure:'refresh fixed request count'},
 {name:'detail-workspace',file:'issues.js',from:'readIssuePage({limit: 1}, signal, true)',to:'readIssuePage({limit: 1}, signal)',failure:'issue detail must retain its workspace read'},
 {name:'workspace-default',file:'issue-data.js',from:'workspace = false',to:'workspace = true',failure:'refresh workspace aggregate budget'},
 {name:'serial-view-reads',file:'issues.js',from:'const pageRead = requested && !["all", "closed"].includes(requested) ? readIssueView(choice, requested, signal) : null;',to:'const pageRead = null;',failure:'refresh sequential round-trip budget'},
 {name:'duplicate-aggregate',file:'issues.js',from:'const now = Date.now();\n  view.jumpData = {page, choice};',to:'await readIssuePage({limit: 1}, signal, true); const now = Date.now();\n  view.jumpData = {page, choice};',failure:'refresh workspace aggregate budget'},
 {name:'initial-workspace-reuse',file:'issues.js',from:'milestones: initial.milestones, counts: initial.counts',to:'milestones: page.milestones, counts: initial.counts',failure:'refresh lost initial workspace or counts'},
 {name:'agent-title-row',file:'milestones.js',from:'"Milestones", milestoneAgents(page.presence)',to:'"Milestones", null',failure:'workspace stats placement'},
 {name:'incomplete-tab-notice',file:'issue-views.js',from:'page.delivery_incomplete ? h("span", {class: "workspace-stat"}, "Delivery evidence unavailable") : null',to:'null',failure:'workspace stats placement'},
]);
await runControls('issue-progress',[
 {name:'landed-segment',file:'milestones.js',from:'["closed", "released", "landed", "review", "active"]',to:'["closed", "released", "review", "active"]',failure:'milestone landed progress'},
 {name:'landed-figure',file:'milestones.js',from:'milestoneProgress(counts)))',to:'null))',failure:'milestone landed progress'},
 {name:'full-breakdown',file:'milestones.js',from:'title: progress},',to:'title: null},',failure:'milestone full progress breakdown'},
]);

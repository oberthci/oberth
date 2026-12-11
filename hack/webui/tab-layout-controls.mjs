import {runControls} from './removal-controls.mjs';
await runControls('shared-tabs',[
 {name:'unneeded-more',file:'issue-views.js',from:'width > strip.clientWidth + .5',to:'width > strip.clientWidth + .5 || strip.clientWidth < 700',failure:'tabs that fit must not fold into More'},
 {name:'resize-fitting',file:'app.js',from:'window.addEventListener("resize", () => fitTabs(main));',to:'',failure:'overflow must retain every tab in More'},
 {name:'paint-fitting',file:'app.js',from:'try { await view.read(); } finally { fitTabs(main); }',to:'await view.read();',failure:'shared tab strip or row overflow'},
 {name:'sticky-position',file:'status.css',from:'.filter-body .milestones { border:',to:'.filter-body .milestones { position: static; border:',failure:'filter must stick while the long list scrolls'},
 {name:'sticky-scroll-container',file:'issues.css',from:'.list-panel { overflow: clip;',to:'.list-panel { overflow: hidden;',failure:'filter must stick while the long list scrolls'},
 {name:'plain-filter-title',file:'run-views.js',from:'h("span", {}, "Repositories")',to:'h("a", {href: "/repos"}, "Repositories")',failure:'Runs filter title must be plain text'},
]);

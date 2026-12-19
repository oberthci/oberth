import {runControls} from './removal-controls.mjs';
await runControls('shared-tabs',[
 {name:'header-nav-spacing',file:'app.css',from:'header nav { flex: none; align-self: stretch; gap: 2px; }',to:'header nav { flex: none; align-self: stretch; gap: 0; } header nav a { padding: 0 !important; }',failure:'header nav must keep shared spacing in every theme'},
 {name:'theme-fitting',file:'app.js',from:'document.addEventListener("themechange", () => { fitTabs(main); });',to:'document.addEventListener("themechange", () => {});',failure:'shared tab strip or row overflow'},
 {name:'sticky-scroll-container',file:'status.css',from:'.filter-body > * { min-width: 0; }',to:'.filter-body > * { min-width: 0; } .workspace.filter-body { overflow: hidden; }',failure:'level lines in both boxes'},
 {name:'sticky-header-gap',file:'status.css',from:'.filter-body .milestones { top: 48px;',to:'.filter-body .milestones { top: 60px;',failure:'filter must stick while the long list scrolls'},
 {name:'floating-card-edge',file:'issues.css',from:'position: sticky; top: 60px;',to:'position: sticky; top: 48px;',failure:'floating card must retain its released title inset'},
 {name:'sticky-content-spacing',file:'issues.css',from:'position: sticky; top: 60px;',to:'position: sticky; top: 60px; padding-top: 12px;',failure:'level lines in both boxes'},
 {name:'unneeded-more',file:'issue-views.js',from:'width > strip.clientWidth + .5',to:'width > strip.clientWidth + .5 || strip.clientWidth < 700',failure:'tabs that fit must not fold into More'},
 {name:'resize-fitting',file:'app.js',from:'window.addEventListener("resize", () => { fitTabs(main); placeStepRelease(); });',to:'window.addEventListener("resize", () => { placeStepRelease(); });',failure:'overflow must retain every tab in More'},
 {name:'paint-fitting',file:'page-read.js',from:'finally { signal.removeEventListener("abort", stop); fitTabs(main); updateReloadLinks(); }',to:'finally { signal.removeEventListener("abort", stop); updateReloadLinks(); }',failure:'paint must refit tabs'},
 {name:'sticky-position',file:'status.css',from:'.filter-body .milestones { top: 48px;',to:'.filter-body .milestones { position: static; top: 48px;',failure:'filter must stick while the long list scrolls'},
 {name:'plain-filter-title',file:'run-views.js',from:'h("span", {}, "Repositories")',to:'h("a", {href: "/repos"}, "Repositories")',failure:'Runs filter title must be plain text'},
].filter(control=>!process.argv[2]||process.argv[2]===control.name));

import {runControls} from './removal-controls.mjs';
await runControls('shared-tabs',[
 {name:'header-nav-spacing',file:'app.css',from:' /* status: a mark and the word;',to:' nav { gap: 0; } nav a { padding: 0; }\n /* status: a mark and the word;',failure:'header nav must keep shared spacing in every theme'},
 {name:'theme-fitting',file:'app.js',from:'themeButton.textContent = "Theme: " + value; storeValue("oberth.theme", value);\n fitTabs(main);',to:'themeButton.textContent = "Theme: " + value; storeValue("oberth.theme", value);',failure:'shared tab strip or row overflow'},
 {name:'sticky-header-gap',file:'status.css',from:'.filter-body .milestones { top: 48px;',to:'.filter-body .milestones { top: 60px;',failure:'filter must stick while the long list scrolls'},
 {name:'floating-card-edge',file:'issues.css',from:'position: sticky; top: 60px;',to:'position: sticky; top: 48px;',failure:'floating card must retain its released title inset'},
 {name:'sticky-content-spacing',file:'issues.css',from:'position: sticky; top: 60px;',to:'position: sticky; top: 60px; padding-top: 12px;',failure:'filter title must align with the list header at rest'},
 {name:'unneeded-more',file:'issue-views.js',from:'width > strip.clientWidth + .5',to:'width > strip.clientWidth + .5 || strip.clientWidth < 700',failure:'tabs that fit must not fold into More'},
 {name:'resize-fitting',file:'app.js',from:'window.addEventListener("resize", () => { fitTabs(main); fitHeaderJump(); placeStepRelease(); });',to:'window.addEventListener("resize", () => { fitHeaderJump(); placeStepRelease(); });',failure:'overflow must retain every tab in More'},
 {name:'paint-fitting',file:'app.js',from:'finally { signal.removeEventListener("abort", stop); fitTabs(main); updateReloadLinks(); }',to:'finally { signal.removeEventListener("abort", stop); updateReloadLinks(); }',failure:'paint must refit tabs'},
 {name:'sticky-position',file:'status.css',from:'.filter-body .milestones { top: 48px;',to:'.filter-body .milestones { position: static; top: 48px;',failure:'filter must stick while the long list scrolls'},
 {name:'sticky-scroll-container',file:'issues.css',from:'.list-panel { overflow: clip;',to:'.list-panel { overflow: hidden;',failure:'filter title must align with the list header at rest'},
 {name:'plain-filter-title',file:'run-views.js',from:'h("span", {}, "Repositories")',to:'h("a", {href: "/repos"}, "Repositories")',failure:'Runs filter title must be plain text'},
].filter(control=>!process.argv[2]||process.argv[2]===control.name));

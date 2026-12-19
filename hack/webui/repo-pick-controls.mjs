import {pathToFileURL} from 'node:url';
import {runControls} from './removal-controls.mjs';
export const controls=[
 {name:'keyboard-focus',file:'app.css',from:'border-bottom-color: transparent; color: var(--fg); font-weight: var(--weight-heading);',to:'border-bottom-color: transparent; outline: none; color: var(--fg); font-weight: var(--weight-heading);',failure:'selected row must retain keyboard focus indicator'},
 {name:'shared-selected-style',file:'app.css',from:'border-bottom-color: transparent; color: var(--fg); font-weight: var(--weight-heading);',to:'border-bottom-color: transparent; color: var(--fg);',failure:'Milestones selected row needs half tint, 3px left bar and bold text'},
 {name:'left-bar',file:'app.css',from:'left / 3px 100% no-repeat',to:'left / 0px 100% no-repeat',failure:'Milestones selected row needs half tint, 3px left bar and bold text'},
 {name:'half-tint',file:'app.css',from:'color-mix(in srgb, var(--selected) 50%, var(--panel))',to:'var(--selected)',failure:'Milestones selected row needs half tint, 3px left bar and bold text'},
 {name:'joined-selection',file:'app.css',from:'border-bottom-color: transparent; color: var(--fg); font-weight: var(--weight-heading);',to:'border-bottom-color: var(--accent); color: var(--fg); font-weight: var(--weight-heading);',failure:'Milestones selected row needs half tint, 3px left bar and bold text'},
 {name:'replace-history',file:'run-views.js',from:'history.replaceState(null, "", upstreamURL(runViewURL(',to:'history.pushState(null, "", upstreamURL(runViewURL(',failure:'repository toggle must replace history and retain page nodes'},
 {name:'mounted-workspace',file:'run-views.js',from:'  route(true);',to:'  route();',failure:'repository toggle must replace history and retain page nodes'},
 {name:'repository-selection-style',file:'run-views.js',from:'"aria-current": selected.includes(repo.repo) ? "true" : null,',to:'"aria-current": null,',failure:'repository selected style differs from Milestones or lacks contrast'},
 {name:'unselected-aria',file:'run-views.js',from:'"aria-pressed": String(selected.includes(repo.repo)),',to:'"aria-pressed": "true",',failure:'unselected repository rows must not be pressed'},
 {name:'reset-in-place',file:'run-views.js',from:'onclick: () => chooseRepos([])',to:'onclick: () => navigate(runViewURL(query, {repos: null}))',failure:'Reset must clear selection in place'},
];
if(import.meta.url===pathToFileURL(process.argv[1]).href)await runControls('repo-pick',controls.filter(control=>!process.argv[2]||process.argv.slice(2).includes(control.name)));

import {pathToFileURL} from 'node:url';
import {runControls} from './removal-controls.mjs';
export const controls=[
 {name:'left-edge',file:'issues.css',from:'.ltab, .priority-toggle { display: inline-flex;',to:'.ltab.all { margin-left: auto; border-left: 1px solid var(--line); }\n.ltab, .priority-toggle { display: inline-flex;',failure:'shared tabs must start with All at the left edge'},
 {name:'runs-all-first',file:'run-views.js',from:'const runViews = [["all", "All runs"], ["running", "Running", "moving"], ["held", "Held for a fix", "stuck"], ["failed", "Failed today", "fail"], ["passed", "Passed today"]];',to:'const runViews = [["running", "Running", "moving"], ["held", "Held for a fix", "stuck"], ["failed", "Failed today", "fail"], ["passed", "Passed today"], ["all", "All runs"]];',failure:'shared tabs must start with All at the left edge'},
 {name:'shared-responsive-style',file:'issues.css',from:'.ltab, .priority-toggle { display: inline-flex;',to:'.lens-tabs[aria-label="Issue views"] .ltab { padding-inline: 9px; }\n.ltab, .priority-toggle { display: inline-flex;',failure:'primary tab strips must share position, height and style'},
 {name:'desktop-count-visibility',file:'issues.css',from:'@container (max-width: 1000px) {',to:'@container (max-width: 1000px) {\n .lens-tabs .ltab b { display: none; }',failure:'all tab counts must be visible at desktop widths'},
 {name:'right-filter-columns',file:'status.css',from:'.filter-body > * { min-width: 0; }',to:'.filter-body > * { min-width: 0; } .filter-body aside { transform: translateX(-700px); }',failure:'level lines in both boxes'},
 {name:'narrow-archive',file:'issues.css',from:'.lens-tabs .archive-choice { margin-inline: 4px; gap: 4px; letter-spacing: normal; }',to:'.lens-tabs .archive-choice { display: none; }',failure:'Show archived must remain reachable above 360px'},
 {name:'narrow-control-labels',file:'issues.css',from:' min-inline-size: 76px;',to:' min-inline-size: 0; inline-size: 20px;',failure:'More control must keep its full label'},

 {name:'keyboard-list-first',changes:[{file:'issue-views.js',from:'}, h("section", {class: "issue-list list-panel"}, tabs,\n  h("div", {class: "filter-results"}, content)), sidebar);',to:'}, sidebar, h("section", {class: "issue-list list-panel"}, tabs, h("div", {class: "filter-results"}, content)));'},{file:'status.css',from:'.filter-body > * { min-width: 0; }',to:'.filter-body > * { min-width: 0; } .workspace.filter-body > aside { grid-column: 2; grid-row: 1; } .workspace.filter-body > .list-panel { grid-column: 1; grid-row: 1; }'}],failure:'two separate floating boxes'},
 {name:'narrow-picker-above',file:'issues.css',from:' .list-panel .milestone-picker { display: block;',to:' .list-panel .milestone-picker { display: none;',failure:'narrow boxes must keep the list before its side panel'},
];
if(import.meta.url===pathToFileURL(process.argv[1]).href)await runControls('shared-tabs',controls);

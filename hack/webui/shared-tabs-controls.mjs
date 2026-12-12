import {runControls} from './removal-controls.mjs';
await runControls('shared-tabs',[
 {name:'left-edge',file:'issues.css',from:'.ltab { display: inline-flex;',to:'.ltab.all { margin-left: auto; border-left: 1px solid var(--line); }\n.ltab { display: inline-flex;',failure:'shared tabs must start with All at the left edge'},
 {name:'runs-all-first',file:'run-views.js',from:'const runViews = [["all", "All runs"], ["running", "Running", "moving"], ["held", "Held for a fix", "stuck"], ["failed", "Failed today", "fail"], ["passed", "Passed today"]];',to:'const runViews = [["running", "Running", "moving"], ["held", "Held for a fix", "stuck"], ["failed", "Failed today", "fail"], ["passed", "Passed today"], ["all", "All runs"]];',failure:'shared tabs must start with All at the left edge'},
 {name:'shared-responsive-style',file:'issues.css',from:'.ltab { display: inline-flex;',to:'.lens-tabs[aria-label="Issue views"] .ltab { padding-inline: 9px; }\n.ltab { display: inline-flex;',failure:'primary tab strips must share position, height and style'},
 {name:'desktop-count-visibility',file:'issues.css',from:'@container (max-width: 1000px) {',to:'@container (max-width: 1000px) {\n .lens-tabs .ltab b { display: none; }',failure:'all tab counts must be visible at desktop widths'},
 {name:'right-filter-columns',file:'status.css',from:'.filter-body > * { min-width: 0; }',to:'.filter-body > * { min-width: 0; } .filter-body aside { order: -1; }',failure:'filter column must be on the right'},
 {name:'narrow-archive',file:'issues.css',from:'.lens-tabs .archive-choice { margin-inline: 4px; gap: 4px; letter-spacing: normal; }',to:'.lens-tabs .archive-choice { display: none; }',failure:'Show archived must remain reachable above 360px'},
 {name:'narrow-control-labels',file:'issues.css',from:' min-inline-size: 76px;',to:' min-inline-size: 0; inline-size: 20px;',failure:'More control must keep its full label'},
 {name:'keyboard-list-first',changes:[
  {file:'issue-views.js',from:'}, h("div", {class: "filter-results"}, content), sidebar)',to:'}, sidebar, h("div", {class: "filter-results"}, content))'},
  {file:'status.css',from:'.filter-body > * { min-width: 0; }',to:'.filter-body > * { min-width: 0; } .filter-body > .filter-results { order: -1; }'},
 ],failure:'keyboard order must reach the list before its side panel'},
 {name:'narrow-picker-above',file:'issues.css',from:' .list-panel .milestone-picker { display: block;',to:' .list-panel .milestone-picker { display: none;',failure:'narrow list must keep its visible picker above the rows and hide its side panel'},
]);

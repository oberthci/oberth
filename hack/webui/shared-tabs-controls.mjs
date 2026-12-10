import {runControls} from './removal-controls.mjs';
await runControls('shared-tabs',[
 {name:'left-edge',file:'issues.css',from:'.ltab { display: inline-flex;',to:'.ltab.all { margin-left: auto; border-left: 1px solid var(--line); }\n.ltab { display: inline-flex;',failure:'shared tabs must start with All at the left edge'},
 {name:'runs-all-first',file:'run-views.js',from:'const runViews = [["all", "All runs"], ["running", "Running", "moving"], ["held", "Held for a fix", "stuck"], ["failed", "Failed today", "fail"], ["passed", "Passed today"]];',to:'const runViews = [["running", "Running", "moving"], ["held", "Held for a fix", "stuck"], ["failed", "Failed today", "fail"], ["passed", "Passed today"], ["all", "All runs"]];',failure:'shared tabs must start with All at the left edge'},
 {name:'shared-responsive-style',file:'issues.css',from:'.ltab { display: inline-flex;',to:'.lens-tabs[aria-label="Issue views"] .ltab { padding-inline: 9px; }\n.ltab { display: inline-flex;',failure:'primary tab strips must share position, height and style'},
 {name:'desktop-count-visibility',file:'issues.css',from:'@container (max-width: 1000px) {',to:'@container (max-width: 1000px) {\n .lens-tabs .ltab b { display: none; }',failure:'all tab counts must be visible at desktop widths'},
 {name:'left-filter-columns',file:'issue-views.js',from:'h("div", {class: "workspace filter-body"}, sidebar, h("div", {class: "filter-results"}, content))',to:'h("div", {class: "workspace filter-body"}, h("div", {class: "filter-results"}, content), sidebar)',failure:'filter column must be on the left'},
 {name:'narrow-archive',file:'issues.css',from:'.lens-tabs .archive-choice { margin-inline: 4px; gap: 4px; letter-spacing: normal; }',to:'.lens-tabs .archive-choice { display: none; }',failure:'Show archived must remain reachable above 360px'},
 {name:'narrow-control-labels',changes:[
  {file:'issues.css',from:' min-inline-size: 76px;',to:''},
  {file:'issues.css',from:' .lens-tabs { gap: 2px; }\n',to:''},
  {file:'issues.css',from:' letter-spacing: normal;',to:''},
 ],failure:'narrow repository views must keep archive reachable'},
]);

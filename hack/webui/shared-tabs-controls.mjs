import {runControls} from './removal-controls.mjs';
await runControls('shared-tabs',[
 {name:'left-edge',file:'issues.css',from:'.ltab { display: inline-flex;',to:'.ltab.all { margin-left: auto; border-left: 1px solid var(--line); }\n.ltab { display: inline-flex;',failure:'shared tabs must start with All at the left edge'},
 {name:'runs-all-first',file:'run-views.js',from:'const runViews = [["all", "All runs"], ["running", "Running", "moving"], ["held", "Held for a fix", "stuck"], ["failed", "Failed today", "fail"], ["passed", "Passed today"]];',to:'const runViews = [["running", "Running", "moving"], ["held", "Held for a fix", "stuck"], ["failed", "Failed today", "fail"], ["passed", "Passed today"], ["all", "All runs"]];',failure:'shared tabs must start with All at the left edge'},
 {name:'shared-responsive-style',file:'issues.css',from:'.ltab { display: inline-flex;',to:'.lens-tabs[aria-label="Issue views"] .ltab { padding-inline: 9px; }\n.ltab { display: inline-flex;',failure:'primary tab strips must share position, height and style'},
]);

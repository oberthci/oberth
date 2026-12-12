import {resolve} from 'node:path';
import {runControls} from './removal-controls.mjs';
const root=resolve(process.env.OBERTH_UI_ARTIFACTS||'.cache/webui','detail-review-controls');
for(const control of [
 {name:'agent-suffix',case:'agent',file:'issues.css',from:'.holder-age { flex: none; white-space: pre; }',to:'.holder-age { display: none; }',failure:'Agent fact lease and run value whole'},
 {name:'agent-width',case:'agent',file:'status.css',from:'.issue-detail-workspace .page-fact .holder { min-width: 0; max-width: 100%;',to:'.issue-detail-workspace .page-fact .holder { min-width: 0; max-width: 12ch;',failure:'Agent fact lease and run value whole'},
 {name:'agent-glyph',case:'agent',file:'status.css',from:'.issue-detail-workspace .page-fact .holder .vendor-glyph { display: inline-block;',to:'.issue-detail-workspace .page-fact .holder .vendor-glyph { display: none;',failure:'Agent fact lease and run value whole'},
 {name:'agent-classic-spacing',case:'agent',file:'status.css',from:' .issue-detail-workspace .page-fact { padding-inline: 6px; column-gap: 4px; }',to:'',failure:'Agent fact lease and run value whole'},
 {name:'reason-classic-spacing',case:'reasons',file:'status.css',from:' .issue-detail-workspace .fact-reason { padding-inline: 6px; }',to:'',failure:'status and aggregate reasons have one fact home'},
 {name:'stack-breakpoint',case:'placement',file:'status.css',from:'@media (max-width: 1339px) {\n .issue-detail-workspace .page-side',to:'@media (max-width: 759px) {\n .issue-detail-workspace .page-side',failure:'stacked facts precede the tab panel'},
 {name:'stack-grid',case:'placement',file:'status.css',from:'.issue-detail-workspace .page-fact .holder { min-width: 0; max-width: 100%; gap: 3px; }',to:'@media (min-width: 1100px) and (max-width: 1339px) { .issue-detail-workspace { grid-template-columns: minmax(0, 1fr) 420px; } }\n.issue-detail-workspace .page-fact .holder { min-width: 0; max-width: 100%; gap: 3px; }',failure:'stacked facts precede the tab panel'},
 {name:'window-count',case:'window',file:'issues.js',from:'(capped ? "latest " : "")',to:'""',failure:'Activity describes the capped window'},
 {name:'window-terminal',case:'window',file:'issues.js',from:'const olderLabel = capped && last ? branch ? "Branch runs" : "Window end" : "Older >";',to:'const olderLabel = "Older >";',failure:'Activity window ends with honest branch navigation'},
 {name:'status-reason',case:'reasons',file:'issues.js',from:'issue.work_status === "waiting" ? h("p", {class:"fact-reason"}, issue.waiting_reason || "no reason given") : null,',to:'null,',failure:'status and aggregate reasons have one fact home'},
 {name:'summary-reason',case:'reasons',file:'issues.js',from:'issue.milestone_summary_reason ? h("p", {class:"fact-reason"}, issue.milestone_summary_reason) : null,',to:'null,',failure:'status and aggregate reasons have one fact home'},
].filter(control=>process.argv.length===2||process.argv.slice(2).includes(control.name))) {
 process.env.UIDETAIL_CASE=control.case;
 process.env.OBERTH_UI_ARTIFACTS=resolve(root,control.name);
 await runControls('issue-tabs',[control]);
}

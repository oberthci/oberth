import {runSelectedControls} from './removal-controls.mjs';
const controls=[
 {"only":"issue-views","name":"word-prefix","file":"jump.js","from":"name.split(/[\\s/-]+/)","to":"name.split(/[\\\\s/-]+/)","failure":"F1: short word-prefix pr is missing"},
 {"only":"issue-views","name":"clear-search","file":"jump.js","from":"if (location.pathname === \"/issues\" && appliedQuery && !input.value.trim())","to":"if (false)","failure":"F2: blank search retained applied filter"},
 {"only":"issue-views","name":"escape-query","file":"jump.js","from":"input.value = appliedQuery; close(); input.blur();","to":"input.value = \"\"; close(); input.blur();","failure":"F2: Escape hides an applied query"},
 {"only":"shared-tabs","name":"sidebar-breakpoint","file":"status.css","from":".workspace.filter-body { grid-template-columns: minmax(0, 1fr) 280px; }","to":".workspace.filter-body { grid-template-columns: minmax(0, 1fr) 420px; }","failure":"filter columns retain their widths"},
 {"only":"issue-views","name":"run-repo-discovery","file":"app.js","from":"if (!query.has(\"repo\")) discoverUpstreams(page, !query.has(\"archived\") || query.get(\"archived\") === \"include\");","to":"discoverUpstreams(page, true);","failure":"F4: run facts discarded discovery"},
 {"only":"issue-views","name":"complete-repo-reuse","file":"app.js","from":"discoverUpstreams(page, !query.has(\"archived\") || query.get(\"archived\") === \"include\")","to":"discoverUpstreams(page, query.get(\"names_only\") === \"true\")","failure":"F4: complete repository list must supply jump names"},
 {"only":"issue-views","name":"panel-frame","file":"issues.css","from":".list-panel .issues { border: 0; border-radius: 0; box-shadow: none; }","to":".list-panel .issues { border: 1px solid var(--line); border-radius: 8px; }","failure":"P3 frame"},
 {"only":"issue-views","name":"header-geometry","file":"app.css","from":".brand { flex: 0 0 214px; margin-right: 0; }","to":".brand { flex: none; margin-right: 18px; }","failure":"P3 header geometry"},
 {"only":"issue-views","name":"mobile-nav-width","file":"app.css","from":"header nav { grid-column: 2 / -1; grid-row: 1; order: 0; min-width: 0; }","to":"header nav { grid-column: 2; grid-row: 1; order: 0; min-width: 0; }","failure":"P3 header overflow or overlapping nav labels"},
 {"only":"issue-views","name":"ordinary-count","file":"issues.css","from":".ltab b { color: var(--fg);","to":".ltab b { color: var(--muted) !important;","failure":"P3 emphasis"},
 {"only":"issue-views","name":"milestone-title-size","file":"issues.css","from":"background: var(--panel2); font-size: 12px; font-weight: 700;","to":"background: var(--panel2); font-size: 13px; font-weight: 700;","failure":"P3 emphasis"},
 {"only":"issue-views","name":"milestone-title-surface","file":"issues.css","from":"align-items: center; background: var(--panel2); font-size: 12px;","to":"align-items: center; background: var(--panel); font-size: 12px;","failure":"P3 emphasis"},
 {"only":"issue-views","name":"group-count-bold","file":"milestones.js","from":"h(\"b\", {}, number(rows.length))","to":"number(rows.length)","failure":"P3 emphasis"},
 {"only":"issue-views","name":"rounded-bar","file":"issues.css","from":".done-bar { border-radius: 2px;","to":".done-bar { border-radius: 0;","failure":"P3 emphasis"},
 {"only":"issue-views","name":"slash-keycap","file":"app.css","from":"height: 18px; padding: 0 6px; border: 1px solid var(--line);","to":"height: 18px; padding: 0 6px; border: 0;","failure":"P3 slash keycap"},
 {"only":"issue-views","name":"jump-mark","file":"jump.js","from":"jumpLabel(option.label, input.value)","to":"option.label","failure":"P3 jump highlighting"},
 {"only":"issue-views","name":"jump-tint","file":"app.css","from":".jump-option[aria-selected=\"true\"] { background: color-mix(in srgb, var(--accent) 18%, transparent); }","to":".jump-option[aria-selected=\"true\"] { background: var(--panel); }","failure":"P3 jump highlighting"},
];
await runSelectedControls(controls);

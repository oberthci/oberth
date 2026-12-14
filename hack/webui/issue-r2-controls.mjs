import {runSelectedControls} from './removal-controls.mjs';
const controls=[
 {"only":"shared-tabs","name":"sidebar-breakpoint","file":"status.css","from":"calc(280px - var(--workspace-gap))","to":"calc(420px - var(--workspace-gap))","failure":"filter columns retain their widths"},
 {"only":"issue-views","name":"panel-frame","file":"issues.css","from":".list-panel .issues { border: 0; border-radius: 0; box-shadow: none; }","to":".list-panel .issues { border: 1px solid var(--line); border-radius: 8px; }","failure":"P3 frame"},
 {"only":"issue-views","name":"header-geometry","file":"app.css","from":".brand { flex: 0 0 214px; margin-right: 0; }","to":".brand { flex: none; margin-right: 18px; }","failure":"P3 header geometry"},
 {"only":"issue-views","name":"mobile-nav-width","file":"app.css","from":"header nav { grid-column: 2 / -1; grid-row: 1; order: 0; min-width: 0; }","to":"header nav { grid-column: 2; grid-row: 1; order: 0; min-width: 0; }","failure":"P3 header overflow or overlapping nav labels"},
 {"only":"issue-views","name":"ordinary-count","file":"issues.css","from":".ltab b { color: var(--fg);","to":".ltab b { color: var(--muted) !important;","failure":"P3 emphasis"},
 {"only":"issue-views","name":"milestone-title-size","file":"issues.css","from":"background: var(--panel2); font-size: 12px; font-weight: 700;","to":"background: var(--panel2); font-size: 13px; font-weight: 700;","failure":"P3 emphasis"},
 {"only":"issue-views","name":"milestone-title-surface","file":"issues.css","from":"align-items: center; background: var(--panel2); font-size: 12px;","to":"align-items: center; background: var(--panel); font-size: 12px;","failure":"P3 emphasis"},
 {"only":"issue-views","name":"rounded-bar","file":"issues.css","from":".done-bar { border-radius: 2px;","to":".done-bar { border-radius: 0;","failure":"P3 emphasis"},
 {"only":"issue-views","name":"slash-keycap","file":"app.css","from":"height: 18px; padding: 0 6px; border: 1px solid var(--line);","to":"height: 18px; padding: 0 6px; border: 0;","failure":"P3 slash keycap"},
];
await runSelectedControls(controls);

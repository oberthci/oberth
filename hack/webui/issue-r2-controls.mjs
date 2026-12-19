import {pathToFileURL} from 'node:url';
import {runSelectedControls} from './removal-controls.mjs';
export const controls=[
 {"only":"shared-tabs","name":"sidebar-breakpoint","file":"status.css","from":"calc(280px - var(--workspace-gap))","to":"calc(420px - var(--workspace-gap))","failure":"filter columns retain their widths"},
 {"only":"issue-views","name":"panel-frame","file":"issues.css","from":".list-panel .issues { border: 0; border-radius: 0; box-shadow: none; }","to":".list-panel .issues { border: 1px solid var(--line); border-radius: 8px; }","failure":"P3 frame"},
 {"only":"issue-views","name":"header-geometry","file":"app.css","from":".brand { flex: 0 0 214px; margin-right: 0; }","to":".brand { flex: none; margin-right: 18px; }","failure":"P3 header geometry"},
 {"only":"issue-views","name":"ordinary-count","file":"issues.css","from":".ltab b, .priority-toggle b { color: var(--fg);","to":".ltab b, .priority-toggle b { color: var(--muted) !important;","failure":"P3 emphasis"},
 {"only":"issue-views","name":"milestone-title-size","file":"issues.css","from":"border-bottom-color: var(--strip-line); font-size: var(--text-sm); font-weight: var(--weight-heading); }","to":"border-bottom-color: var(--strip-line); font-size: 13px; font-weight: var(--weight-heading); }","failure":"P3 emphasis"},
 {"only":"issue-views","name":"milestone-title-surface","file":"issues.css","from":".milestones .ms-title { display: flex; align-items: center; gap: var(--space-2); background: var(--strip);","to":".milestones .ms-title { display: flex; align-items: center; gap: var(--space-2); background: var(--panel);","failure":"P3 emphasis"},
 {"only":"issue-views","name":"rounded-bar","file":"issues.css","from":".done-bar { border-radius: 2px;","to":".done-bar { border-radius: 0;","failure":"P3 emphasis"},
 {"only":"issue-views","name":"slash-keycap","file":"issues.css","from":".list-filter kbd { position: absolute;","to":".list-filter kbd { display: none; position: absolute;","failure":"P3 slash keycap"},
 {"only":"issue-views","name":"filter-background","file":"issues.css","from":".filter-input { background: transparent;","to":".filter-input {","failure":"filter background must match its bar"},
];
if(import.meta.url===pathToFileURL(process.argv[1]).href)await runSelectedControls(controls);

import {runSelectedControls} from './removal-controls.mjs';
const controls=[
 {"only":"issue-views","name":"milestone-sort","file":"milestones.js","from":"(issueViewCount(b.counts, choice.view, {milestone: b.id}) || 0) - (issueViewCount(a.counts, choice.view, {milestone: a.id}) || 0)","to":"(issueViewCount(a.counts, choice.view, {milestone: a.id}) || 0) - (issueViewCount(b.counts, choice.view, {milestone: b.id}) || 0)","failure":"milestone work order wrong"},
 {"only":"issue-views","name":"jump-natural-order","file":"jump.js","from":"a.label.localeCompare(b.label, \"en\", {numeric: true})","to":"a.label.localeCompare(b.label, \"en\")","failure":"natural jump order"},
 {"only":"issue-views","name":"nav-inset","file":"app.css","from":":root header nav a[aria-current=\"page\"] { color: var(--fg); border: 0; font-weight: 700; background: color-mix(in srgb, var(--accent) 12%, transparent); box-shadow: inset 0 -3px var(--accent); }","to":":root header nav a[aria-current=\"page\"] { box-shadow: none; }","failure":"selected navigation lost its inset edge"},
 {"only":"issue-views","name":"list-title","file":"app.js","from":"mountHeaderJump(view, parts[0]);","to":"mountHeaderJump(view, parts[0]); main.append(h(\"h1\", {}, \"Issues\"));","failure":"All default must include the ended-claim issue classified Idle"},
];
await runSelectedControls(controls);

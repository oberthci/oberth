import {runSelectedControls,runsDirectly} from './removal-controls.mjs';
export const controls=[
 {"only":"issue-views","name":"milestone-sort","file":"milestones.js","from":"return page.milestones.map(item =>","to":"return [...page.milestones].reverse().map(item =>","failure":"milestone server order wrong"},
 {"only":"issue-views","name":"nav-inset","file":"app.css","from":":root header nav a[aria-current=\"page\"] { color: var(--fg); border: 0; font-weight: var(--weight-heading); background: var(--header-current); box-shadow: inset 0 -3px var(--accent); }","to":":root header nav a[aria-current=\"page\"] { box-shadow: none; }","failure":"selected navigation lost its inset edge"},
 {"only":"issue-views","name":"list-title","file":"app.js","from":"main.replaceChildren(); notice.replaceChildren();","to":"main.replaceChildren(); notice.replaceChildren(); main.append(h(\"h1\", {}, \"Issues\"));","failure":"All default must include the ended-claim issue classified Idle"},
];
if(runsDirectly(import.meta.url))await runSelectedControls(controls);

import {runSelectedControls} from './removal-controls.mjs';
const controls=[
 {"only":"issue-all","name":"default","file":"issues.js","from":"? choice.view : null, initialState","to":"? choice.view : \"working\", initialState","failure":"default landing must show all open issues"},
 {"only":"issue-all","name":"tab-order","file":"issue-views.js","from":"const issueViews = Object.entries(issueViewDefinitions).map(([key, spec]) => [key, spec.title]);","to":"const issueViews = Object.entries(issueViewDefinitions).map(([key, spec]) => [key, spec.title]); issueViews.push(issueViews.shift());","failure":"All must be the first leftmost tab"},
 {"only":"issue-all","name":"milestone-view","file":"issue-views.js","from":"view: milestoneDefaultView(milestone),","to":"view: choice.view,","failure":"milestone navigation must select All and reset status/cursors"},
 {"only":"issue-all","name":"group-click","file":"milestones.js","from":"if (id && !event.target.closest(\"a\")","to":"if (false && !event.target.closest(\"a\")","failure":"milestone navigation must select All and reset status/cursors"},
 {"only":"issue-all","name":"group-link","file":"milestones.js","from":"h(id ? \"a\" : \"span\", {class: \"group-name\"","to":"h(\"span\", {class: \"group-name\"","failure":"milestone group title must be a shareable keyboard link"},
 {"only":"issue-all","name":"workspace-reuse","file":"issues.js","from":"let page = [\"all\", \"closed\"].includes(choice.view) ? initial : pendingPage;","to":"let page = [\"all\", \"closed\"].includes(choice.view) ? await readIssuePage({...choice, state: initialState}, signal, true) : pendingPage;","failure":"plain refresh must read exactly one workspace"},
];
await runSelectedControls(controls);

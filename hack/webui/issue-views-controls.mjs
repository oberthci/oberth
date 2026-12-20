import {runSelectedControls,runsDirectly} from './removal-controls.mjs';
export const controls=[
 {"only":"issue-views","name":"list-title","file":"app.js","from":"main.replaceChildren(); notice.replaceChildren();","to":"main.replaceChildren(); notice.replaceChildren(); main.append(h(\"h1\", {}, \"Issues\"));","failure":"All default must include the ended-claim issue classified Idle"},
];
if(runsDirectly(import.meta.url))await runSelectedControls(controls);

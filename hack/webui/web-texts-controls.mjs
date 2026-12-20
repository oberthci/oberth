import {runUnitControls,runsDirectly} from './removal-controls.mjs';

const counters='Status fix-resume counters agree for one and several';
export const controls=[
 {test:'web-texts',name:'total-runs',file:'status.js',from:'countText(c.window_run_count, "run")',to:'c.window_run_count + " runs"',failure:counters},
 {test:'web-texts',name:'repository-runs',file:'status.js',from:'countText(repo.window_run_count, "run")',to:'repo.window_run_count + " runs"',failure:counters},
 {test:'web-texts',name:'activity-calls',file:'issues.js',from:'countText(row.calls, "call")',to:'number(row.calls) + " calls"',failure:'activity call counts agree for zero, one, several, thousands and absent counts'},
];
if(runsDirectly(import.meta.url))await runUnitControls(controls);

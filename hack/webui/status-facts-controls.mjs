import {runUnitControls,runsDirectly} from './removal-controls.mjs';

export const controls=[
 {test:'status-facts',name:'upstream-noun',file:'status.js',from:'countText(none ? 0 : (repositories.upstreams || []).length, "upstream")',to:'(repositories.upstreams || []).length + " upstreams"',failure:'Status counts one upstream as one upstream'},
];
if(runsDirectly(import.meta.url))await runUnitControls('status-facts',controls);

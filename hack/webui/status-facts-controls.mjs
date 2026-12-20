import {runUnitControls,runsDirectly} from './removal-controls.mjs';

export const controls=[
 {test:'status-facts',name:'upstream-noun',file:'status.js',from:'countText(none ? 0 : (repositories.upstreams || []).length, "upstream")',to:'(repositories.upstreams || []).length + " upstreams"',failure:'Status counts one upstream as one upstream'},
 {test:'status-facts',name:'setting-source',file:'status.js',from:'source === "default" ? "default" : "observed"',to:'"default"',failure:'Status shows counted agents and repositories, configuration sources and the whole service remedy'},
];
if(runsDirectly(import.meta.url))await runUnitControls('status-facts',controls);

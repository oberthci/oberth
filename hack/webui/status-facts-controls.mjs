import {runUnitControls,runsDirectly} from './removal-controls.mjs';

export const controls=[
 {test:'status-facts',name:'status-server-total',file:'status.js',from:'todayCount.data = fmt(today.total) + ", ";',to:'todayCount.data = fmt(page.counts.views["passed-today"]) + " passed, ";',failure:'Runs today counts and links to the same local-midnight failed view'},
 {test:'status-facts',name:'status-agents-online',file:'status.js',from:'countText(agents, "agent") + " online"',to:'countText(agents, "agent")',failure:'Status shows counted agents and repositories, configuration sources and the whole service remedy'},
];
if(runsDirectly(import.meta.url))await runUnitControls(controls);

import {runSelectedControls,runsDirectly} from './removal-controls.mjs';
export const controls=[
 {"only":"agents-list","name":"online-link","file":"milestones.js","from":"href: \"/issues?agents=online\"","to":"href: \"/issues?view=working\"","failure":"online link count must equal agent rows"},
 {"only":"agents-list","name":"online-rows","file":"issues.js","from":"const agents = page.agents?.rows || [], rows = []","to":"const agents = [], rows = []","failure":"online link count must equal agent rows"},
 {"only":"agents-list","name":"phone-issues","file":"issues.css","from":".agent-issues a, .agent-doing a { padding-inline: 0; }","to":"@media (max-width: 600px) { .agents-list .agent-issues { display: none; } }","failure":"agent rows must fit every width"},
 {"only":"agents-list","name":"responsive-columns","file":"issues.css","from":"@media (max-width: 760px) {\n .agents-list {","to":"@media (max-width: 100px) {\n .agents-list {","failure":"agent rows must fit every width"},
 {"only":"agents-list","name":"workspace-read","file":"issues.js","from":"const page = await readIssuePage({limit: 1}, signal, true);","to":"const page = await readIssuePage({limit: 1}, signal);","failure":"online link count must equal agent rows"},
 {only:'agents-list',name:'last-action',file:'issues.js',from:'agent.last_action.operation + " " + span(now - Date.parse(agent.last_action.at))',to:'""',failure:'agent last action and session state'},
 {only:'agents-list',name:'connection-state',file:'issues.js',from:'{class: "agent-state"}, agent.state',to:'{class: "agent-state"}, "gone"',failure:'agent last action and session state'},
 {"only":"agents-list-status","name":"all-scope","file":"status.js","from":"milestoneAgents(workspaceAgents(presence.agents), true)","to":"milestoneAgents(workspaceAgents(presence.agents), false)","failure":"Status agents must link to all upstreams"},
 {"only":"agents-list-status","name":"honour-scope","file":"upstreams.js","from":"parseUpstreams(query.get(\"upstreams\") ?? \"*\")","to":"parseUpstreams(\"mirror\")","failure":"Status count and all-scope roster must match"},
 {"only":"agents-list-status","name":"shared-count-text","file":"status.js","from":"const agents = milestoneAgents(workspaceAgents(presence.agents), true);","to":"const agents = milestoneAgents(workspaceAgents(presence.agents), true); agents.replaceChildren(\"3\");","failure":"Status must preserve shared agent count text"},
];
if(runsDirectly(import.meta.url))await runSelectedControls(controls);

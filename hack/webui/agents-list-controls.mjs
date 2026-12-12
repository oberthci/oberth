import {runSelectedControls} from './removal-controls.mjs';
const controls=[
 {"only":"agents-list","name":"online-link","file":"milestones.js","from":"href: \"/issues?agents=online\"","to":"href: \"/issues?view=working\"","failure":"online link count must equal agent rows"},
 {"only":"agents-list","name":"online-rows","file":"issues.js","from":"(page.agents?.rows || []).map","to":"[].map","failure":"online link count must equal agent rows"},
 {"only":"agents-list","name":"phone-issues","file":"issues.css","from":".agent-issues a, .agent-doing a { padding-inline: 0; }","to":"@media (max-width: 600px) { .agents-list .agent-issues { display: none; } }","failure":"agent rows must fit every width"},
 {"only":"agents-list","name":"responsive-columns","file":"issues.css","from":"@media (max-width: 1000px) {\n .agents-list .row","to":"@media (max-width: 100px) {\n .agents-list .row","failure":"agent rows must fit every width"},
 {"only":"agents-list","name":"workspace-read","file":"issues.js","from":"const page = await readIssuePage({limit: 1}, signal, true);","to":"const page = await readIssuePage({limit: 1}, signal);","failure":"online link count must equal agent rows"},
 {"only":"agents-list","name":"idle-duplicate","file":"issues.js","from":"agent.run_id ? time(agent.last_seen, {\"data-compact\": \"true\"}, now) : null","to":"time(agent.last_seen, {\"data-compact\": \"true\"}, now)","failure":"agent rows must fit every width"},
 {"only":"agents-list","name":"group-count","file":"milestones.js","from":"\" on this page\"));","to":"\", 1 agent on this page\"));","failure":"group headers retain accurate page counts without duplicate agent or progress facts"},
 {"only":"agents-list-status","name":"all-scope","file":"status.js","from":"milestoneAgents(workspaceAgents(presence.agents), true)","to":"milestoneAgents(workspaceAgents(presence.agents), false)","failure":"Status agents must link to all upstreams"},
 {"only":"agents-list-status","name":"honour-scope","file":"upstreams.js","from":"parseUpstreams(query.get(\"upstreams\") ?? \"*\")","to":"parseUpstreams(\"mirror\")","failure":"Status count and all-scope roster must match"},
 {"only":"agents-list-status","name":"shared-count-text","file":"status.js","from":"const agents = milestoneAgents(workspaceAgents(presence.agents), true);","to":"const agents = milestoneAgents(workspaceAgents(presence.agents), true); agents.replaceChildren(\"3\");","failure":"Status must preserve shared agent count text"},
];
await runSelectedControls(controls);

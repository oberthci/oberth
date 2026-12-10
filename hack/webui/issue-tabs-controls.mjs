import {runControls} from './removal-controls.mjs';
await runControls('issue-tabs',[
 {name:'short-agent-presence',file:'issues.css',from:' .lens-tabs[aria-label="Issue views"] .agent-noun { display: none; }',to:'',failure:'issue tabs scroll, wrap or overlap'},
 {name:'compact-tab-titles',file:'issues.css',from:'content: attr(data-short) / "";',to:'content: none;',failure:'issue tabs scroll, wrap or overlap'},
]);

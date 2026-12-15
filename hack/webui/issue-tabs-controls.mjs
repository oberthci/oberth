import {runSelectedControls} from './removal-controls.mjs';
const controls=[
 {only:'one-line-rows',name:'list-title-room',file:'status.css',from:'calc(280px - var(--workspace-gap))',to:'280px',failure:'issue titles must retain v0.30.48 characters'},
 {only:'shared-tabs',name:'agent-place',file:'issue-views.js',from:'definitions.splice(2, 0,',to:'definitions.splice(3, 0,',failure:'Agents tab immediately after Working'},
 {only:'shared-tabs',name:'level-lines',file:'status.css',from:'.filter-body .milestones { top: 48px;',to:'.filter-body .milestones { margin-top: 5px; top: 48px;',failure:'level lines in both boxes'},
 {only:'shared-tabs',name:'separate-boxes',file:'status.css',from:'.filter-body > * { min-width: 0; }',to:'.filter-body > * { min-width: 0; } .workspace.filter-body { gap: 0; }',failure:'level lines in both boxes'},
];
await runSelectedControls(controls);

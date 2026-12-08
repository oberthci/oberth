import {runControls} from './removal-controls.mjs';

await runControls('milestone-view', [
 {name:'1-finished-selection',file:'issues.js',from:'if (milestone && counts.open === 0 && counts.closed > 0 && choice.state !== "closed")',to:'if (false)',failure:'finished milestone did not select closed issues'},
 {name:'1-closed-milestone',file:'issues.js',from:'milestone?.counts || page.counts',to:'milestone?.counts || {}',failure:'closed milestone without progress did not select closed issues'},
 {name:'2-milestone-title',file:'issues.js',from:'replace(heading, [milestone?.title || "Issues"]);',to:'replace(heading, ["Issues"]);',failure:'milestone title missing'},
 {name:'3-group-header',file:'milestones.js',from:'...(choice.milestone ? [] : [h(',to:'...(false ? [] : [h(',failure:'selected milestone repeats group header'},
 {name:'4-column-header',file:'milestones.js',from:'{class: "row head"}, "MILESTONES", h("label"',to:'{class: "row head"}, "MILESTONES", h("span", {}, "CLOSED"), h("label"',failure:'redundant CLOSED milestone column'},
 {name:'5-filter-order',changes:[
  {file:'milestones.js',from:'{id: "closed", title: "Closed milestones"}, ...orderedMilestones(items)]',to:'...orderedMilestones(items), {id: "closed", title: "Closed milestones"}]'},
 ],failure:'special filters are not pinned'},
 {name:'5-filter-style',file:'issues.css',from:'.milestone-filter { color: var(--muted); background: var(--panel2); }',to:'.milestone-filter { color: var(--fg); background: var(--panel); }',failure:'special filters lack quieter style or divider'},
 {name:'5-filter-divider',file:'issues.css',from:'.milestone-filter + .milestone-row:not(.milestone-filter) { border-top: 1px solid var(--edge); padding-top: 6px; }',to:'.milestone-filter + .milestone-row:not(.milestone-filter) { border-top: 0; }',failure:'special filters lack quieter style or divider'},
 {name:'6-closed-choices',file:'milestones.js',from:'entries(milestones.filter(item => item.state !== "closed")).map(item => {',to:'entries(milestones).map(item => {',failure:'closed milestone remains among named choices'},
 {name:'6-open-sidebar-order',file:'milestones.js',from:'entries(milestones.filter(item => item.state !== "closed")).map(item => {',to:'entries(milestones).filter(item => item.state !== "closed").map(item => {',failure:'closed parent reordered open sidebar milestones'},
]);

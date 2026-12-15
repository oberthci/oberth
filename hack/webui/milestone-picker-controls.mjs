import {runSelectedControls} from './removal-controls.mjs';
const controls=[
 {only:'milestone-picker',name:'current-closed-option',file:'milestones.js',from:'const entries = viewMilestones(page, choice);',to:'const entries = viewMilestones(page, choice).filter(item => item.state === "open");',failure:'closed picker selection changed'},
 {only:'milestone-picker',name:'closed-progress-count',file:'milestones.js',from:'issueListTitle(item) + (item.id === "" ? "" : " " + milestoneCount(item.counts))',to:'issueListTitle(item) + (item.id === "" ? "" : " 0/0")',failure:'closed picker selection changed'},
];
await runSelectedControls(controls);

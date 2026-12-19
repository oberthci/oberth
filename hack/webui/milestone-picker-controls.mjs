import {runSelectedControls,runsDirectly} from './removal-controls.mjs';
export const controls=[
 {only:'milestone-picker',name:'current-closed-option',file:'milestones.js',from:'const entries = viewMilestones(page, choice), archived = choice.milestone_state === "closed";',to:'const entries = viewMilestones(page, choice).filter(item => item.state === "open"), archived = choice.milestone_state === "closed";',failure:'closed picker selection changed'},
 {only:'milestone-picker',name:'closed-progress-count',file:'milestones.js',from:'issueListTitle(item) + (item.id === "" ? "" : " " + count(item))',to:'issueListTitle(item) + (item.id === "" ? "" : " 0/0")',failure:'closed picker selection changed'},
];
if(runsDirectly(import.meta.url))await runSelectedControls(controls);

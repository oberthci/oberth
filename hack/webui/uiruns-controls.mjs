import {inLane,runSelectedControls,runsDirectly} from './removal-controls.mjs';
export const controls=[
 ...inLane('run-header',[
 {name:'run-header-links',file:'run.js',from:'href: issueRunURL(run.repo, run.ref)',to:'href: "/runs"',failure:'run header links lost scope'},
 {name:'run-header-number',file:'run-views.js',from:'  h("span", {class: "run-number", title: run.id}, "run ", run.id.slice(0, 8)),',to:'',failure:'run header identity text differs'},
 {name:'run-header-whole-issue-links',file:'run-views.js',from:'for (const chip of chips.slice(shown)) chip.hidden = true;',to:'',failure:'run header must fit whole issue numbers'},
 {name:'run-header-issue-list',file:'run-views.js',from:'issue.id + " " + issueListTitle(issue)',to:'issue.id + " " + issue.title',failure:'more issues must open the full titled list'},
 {name:'run-header-issue-rows',file:'runs.css',from:'box-shadow: var(--shadow-float); white-space: nowrap; }',to:'box-shadow: var(--shadow-float); white-space: normal; }',failure:'issue list rows must stay on one line'},
 {name:'run-header-issue-refresh',file:'run-views.js',from:'list.showPopover({source: more});',to:'',failure:'run refresh must keep the issue list open at the focused link'},
 {name:'run-header-issue-escape',file:'app.js',from:' && !main.querySelector(".run-issue-list:popover-open")',to:'',failure:'Escape must close the issue list and keep the run page'},
 {name:'run-header-branch-copy',file:'run.js',from:'navigator.clipboard.writeText(branch.title)',to:'navigator.clipboard.writeText(branch.firstElementChild.textContent)',failure:'copy must use the full branch name'},
 {name:'run-header-middle-ellipsis',file:'runs.css',from:'.run-branch-start { overflow: hidden; text-overflow: ellipsis; }',to:'.run-branch-start { overflow: hidden; }',failure:'run branch must show both ends'},
 {name:'run-header-live-progress-fit',file:'runs.css',from:' .run-facts.live-progress .run-progress { align-self: center; font-family: var(--sans); }',to:'',failure:'running header must fit its failed count and issue menu'},
 {name:'run-header-live-duration',file:'runs.css',from:'.run-facts.live-progress:has(.run-issues) .run-duration',to:'.run-facts.live-progress .missing',failure:'running header must fit its failed count and issue menu'},
 {name:'run-header-live-labels',file:'runs.css',from:' .run-facts.live-progress .run-fact-label,',to:'',failure:'running header must fit its failed count and issue menu'},
 {name:'run-facts-commit',file:'run-views.js',from:'run.commit_sha?.slice(0, 12)',to:'run.commit_sha',failure:'run facts lost their one home'},
 ]),
];
if(runsDirectly(import.meta.url))await runSelectedControls(controls);

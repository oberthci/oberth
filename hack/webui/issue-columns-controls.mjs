import {inLane,runSelectedControls,runsDirectly} from './removal-controls.mjs';
export const controls=[
 ...inLane('one-line-rows',[
 {name:'narrow-desktop-title-room',file:'issues.css',from:'@media (min-width: 1100px) and (max-width: 1339px) { .issues .row { padding-inline: 0; } }',to:'',failure:'issue titles and memberships must retain the release column space'},
 {name:'desktop-label-room',file:'issues.css',from:'@media (min-width: 1100px) and (max-width: 1339px) { .issues .row { padding-inline: 0; } }',to:'@media (min-width: 1100px) and (max-width: 1199px) { .issues .row { padding-inline: 0; } }',failure:'production labels must retain their release visibility'},
 {name:'phone-agent-priority',file:'issues.js',from:'(innerWidth < 520 ? 18 : 16) * measure.measureText("0").width',to:'(innerWidth < 520 ? 40 : 16) * measure.measureText("0").width',failure:'Agent must stay on phones where v0.30.48 shows it'},
 {name:'large-phone-row-room',file:'issues.css',from:'@media (max-width: 519px) {\n .issues .row { padding-inline: 0; gap: 1px; font-size: var(--text-xs); }',to:'@media (max-width: 399px) {\n .issues .row { padding-inline: 0; gap: 1px; font-size: var(--text-xs); }',failure:'issue titles must keep their room beside a blocked reason'},
 {name:'labels-before-title',file:'issues.css',from:'.issues.title-room .labels { flex: none; margin-left: auto; }',to:'',failure:'production labels must retain their release visibility'},
 {name:'labels-measured-first',file:'issues.css',from:'.issues .title { max-width: 40ch; flex: 0 1 auto;',to:'.issues .title { flex: 0 1 auto;',failure:'production labels must retain their release visibility'},
 {name:'phone-number-gap',file:'issues.css',from:'@media (min-width: 360px) and (max-width: 519px) { .issues .issue-id { margin-inline: 2px 3px; } }',to:'',failure:'issue number must stay apart from its title'},
 {name:'repository-column-cap',file:'issues.css',from:'.issues.repo-short .row:not(.head) > .place { max-width: 6ch; }',to:'@media (min-width: 1200px) { .issues .row:not(.head) > .place { max-width: 5ch; } }',failure:'repository names must stay whole when the list fits'},
 {name:'repository-fit-step',file:'issues.js',from:'  list.classList.add("repo-short");',to:'',failure:'issue titles and memberships must retain the release column space'},
 {name:'title-width-cap',file:'issues.css',from:'.issues.title-room .title { max-width: none; }',to:'',failure:'issue title must use its available column'},
 ]),
];
if(runsDirectly(import.meta.url))await runSelectedControls(controls);

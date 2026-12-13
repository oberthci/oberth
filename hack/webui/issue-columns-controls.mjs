import {runControls} from './removal-controls.mjs';
await runControls('one-line-rows',[
 {name:'narrow-desktop-title-room',file:'issues.css',from:'@media (min-width: 1100px) and (max-width: 1199px) { .issues .row { padding-inline: 5px; } }',to:'',failure:'issue titles must retain v0.30.48 characters'},
 {name:'phone-title-priority',file:'issues.js',from:'(innerWidth < 400 ? 40 : 16) * measure.measureText("0").width',to:'16 * measure.measureText("0").width',failure:'issue titles must retain v0.30.48 characters'},
 {name:'desktop-reason-tracking',file:'issues.css',from:'@media (min-width: 1100px) { .issues .blocked-reason { letter-spacing: -.25px; } }',to:'',failure:'issue titles must retain v0.30.48 characters'},
 {name:'labels-before-title',file:'issues.css',from:'.issues.title-room .labels { flex: none; margin-left: auto; }',to:'',failure:'production labels must retain their release visibility'},
 {name:'labels-measured-first',file:'issues.css',from:'.issues .title { max-width: 40ch; flex: 0 1 auto;',to:'.issues .title { flex: 0 1 auto;',failure:'production labels must retain their release visibility'},
 {name:'phone-number-gap',file:'issues.css',from:'@media (min-width: 360px) and (max-width: 399px) { .issues .issue-id { margin-inline: 2px 3px; } }',to:'',failure:'issue number must stay apart from its title'},
 {name:'repository-column-cap',file:'issues.css',from:'.issues.repo-short .row:not(.head) > .place { max-width: 6ch; }',to:'@media (min-width: 1200px) { .issues .row:not(.head) > .place { max-width: 5ch; } }',failure:'repository names must stay whole when the list fits'},
 {name:'repository-fit-step',file:'issues.js',from:'  list.classList.add("repo-short");',to:'',failure:'issue titles must retain v0.30.48 characters'},
 {name:'title-width-cap',file:'issues.css',from:'.issues.title-room .title { max-width: none; }',to:'',failure:'issue title must use its available column'},
]);
await runControls('polish',[
 {name:'desktop-reason-room',file:'issues.css',from:'@media (min-width: 1100px) { .issues .row { column-gap: 6px; padding-inline: 6px; } }',to:'@media (min-width: 1100px) { .issues .row { column-gap: 8px; padding-inline: 8px; } }',failure:'Last activity header and cells must appear together from 1100px'},
]);

import {runControls} from './removal-controls.mjs';
await runControls('one-line-rows',[
 {name:'sidebar-room',file:'issues.js',from:'if (reserve) list.style.width = Math.max(0, list.getBoundingClientRect().width - reserve) + "px";',to:'',failure:'wider issue list must retain its visible columns'},
 {name:'repository-column-cap',file:'issues.css',from:'.issues.repo-short .row:not(.head) > .place { max-width: 5ch; }',to:'@media (min-width: 1200px) { .issues .row:not(.head) > .place { max-width: 5ch; } }',failure:'repository names must stay whole when the list fits'},
 {name:'repository-fit-step',file:'issues.js',from:'  list.classList.add("repo-short");',to:'',failure:'wider issue list must retain its visible columns'},
 {name:'title-width-cap',file:'issues.css',from:'.issues .title { flex: 0 1 auto;',to:'.issues .title { max-width: 40ch; flex: 0 1 auto;',failure:'issue title must use its available column'},
]);
await runControls('polish',[
 {name:'desktop-reason-room',file:'issues.css',from:'@media (min-width: 1100px) { .issues .row { column-gap: 6px; padding-inline: 6px; } }',to:'@media (min-width: 1100px) { .issues .row { column-gap: 8px; padding-inline: 8px; } }',failure:'Last activity header and cells must appear together from 1100px'},
]);

import {runControls} from './removal-controls.mjs';
await runControls('narrow-viewport',[
 {name:'phone-run-columns',changes:[
  {file:'runs.css',from:' .runs-workspace .runs { grid-template-columns: 11px minmax(0, 1fr); }\n .runs-workspace .runs .row > .message { display: none; }',to:''},
  {file:'app.css',from:'grid-template-columns: calc(13ch + 12px) minmax(calc(40ch + 25px), 1fr);',to:'grid-template-columns: calc(13ch + 12px) minmax(calc(40ch + 25px), 1fr); overflow-x: auto;'},
 ],failure:'every page must fit at phone widths without horizontal scrolling outside log terminals'},
 {name:'run-tab-folding',changes:[
  {file:'issue-views.js',from:'strip.classList.toggle("tabs-folded", width > strip.clientWidth + .5);',to:'strip.classList.toggle("tabs-folded", strip.getAttribute("aria-label") !== "Run views" && width > strip.clientWidth + .5);'},
  {file:'issues.css',from:'gap: 4px; overflow-x: hidden; border-bottom:',to:'gap: 4px; overflow-x: auto; border-bottom:'},
 ],failure:'every page must fit at phone widths without horizontal scrolling outside log terminals'},
]);
await runControls('list-rows',[
 {name:'phone-run-shrink',file:'runs.css',from:'grid-template-columns: 11px minmax(0, 1fr) minmax(min-content, max-content);',to:'grid-template-columns: 11px minmax(40px, 1fr) minmax(min-content, max-content);',failure:'list must not scroll horizontally'},
]);

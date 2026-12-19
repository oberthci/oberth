import {inLane,runSelectedControls,runsDirectly} from './removal-controls.mjs';
export const controls=[
 ...inLane('narrow-viewport',[
 {name:'phone-run-columns',changes:[
  {file:'runs.css',from:' .runs-workspace .runs .row > .message { display: none; }',to:''},
  {file:'app.css',from:'grid-template-columns: calc(13ch + 12px) minmax(calc(40ch + 25px), 1fr);',to:'grid-template-columns: calc(13ch + 12px) minmax(calc(40ch + 25px), 1fr); overflow-x: auto;'},
 ],failure:'UI layout rules'},
 {name:'run-tab-folding',changes:[
  {file:'issue-views.js',from:'strip.classList.toggle("tabs-folded", width > strip.clientWidth + .5);',to:'strip.classList.toggle("tabs-folded", strip.getAttribute("aria-label") !== "Run views" && width > strip.clientWidth + .5);'},
  {file:'issues.css',from:'gap: 4px; overflow-x: hidden; border-bottom:',to:'gap: 4px; overflow-x: auto; border-bottom:'},
 ],failure:'UI layout rules'},
 ]),
 ...inLane('list-rows',[
 {name:'phone-run-shrink',file:'runs.css',from:'grid-template-columns: 11px fit-content(40%) minmax(3ch, 1fr) max-content;',to:'grid-template-columns: 11px minmax(240px, 1fr) minmax(3ch, 1fr) max-content;',failure:'list must not scroll horizontally'},
 ]),
];
if(runsDirectly(import.meta.url))await runSelectedControls(controls);

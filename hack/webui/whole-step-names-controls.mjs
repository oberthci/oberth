import {runSelectedControls,runsDirectly} from './removal-controls.mjs';
export const controls=[
 {only:'log-pane',name:'whole-held-name-floor',file:'runs.css',from:'.log-line.name-floor h2 { font-size: var(--text-xs); }',to:'',failure:'authored step name must stay whole beside first action'},
 {only:'log-pane',name:'whole-header-name',file:'run.js',from:'Promise.resolve().then(() => { if (!line.isConnected) return; fitStepHeader(line); document.fonts.ready.then(() => fitStepHeader(line)); });',to:'',failure:'pod must disappear before shortening a step name'},
 {only:'log-pane',name:'whole-name-tools-reachable',file:'run.js',from:'more.append(...[...tools.children].slice(1))',to:'[...tools.children].slice(1).forEach(node => node.remove())',failure:'authored step name must stay whole beside first action'},
 {only:'log-pane',name:'whole-name-growing-clock',file:'app.js',from:'document.querySelectorAll("[data-start]").forEach(node => { node.textContent = duration(node.dataset.start, node.dataset.end, now); });\n if (!document.hidden) document.querySelectorAll(".hold-timeline").forEach(node => node.updateClock?.(now));\n fitStepClocks();',to:'document.querySelectorAll("[data-start]").forEach(node => { node.textContent = duration(node.dataset.start, node.dataset.end, now); });\n if (!document.hidden) document.querySelectorAll(".hold-timeline").forEach(node => node.updateClock?.(now));',failure:'a growing duration must not cut the step name'},
 {only:'log-pane',name:'rail-duration-yields',file:'run.js',from:'for (const row of tight) row.classList.add("without-duration");',to:'',failure:'authored step name must stay whole beside first action'},
 {only:'log-pane',name:'whole-rail-name',changes:[
  {file:'runs.css',from:'grid-template-columns: minmax(max-content, 240px) minmax(0, 1fr)',to:'grid-template-columns: 240px minmax(0, 1fr)'},
  {file:'runs.css',from:'grid-template-columns: minmax(max-content, 200px) minmax(0, 1fr)',to:'grid-template-columns: 200px minmax(0, 1fr)'},
  {file:'runs.css',from:'grid-template-columns: minmax(max-content, 140px) minmax(0, 1fr)',to:'grid-template-columns: 140px minmax(0, 1fr)'},
  {file:'runs.css',from:'grid-template-columns: 16px max-content minmax(0, 1fr);',to:'grid-template-columns: 16px minmax(0, 1fr) max-content;'},
 ],failure:'authored step name must stay whole beside first action'},
];
if(runsDirectly(import.meta.url))await runSelectedControls(controls);

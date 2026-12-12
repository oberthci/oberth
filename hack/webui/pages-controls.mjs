import {runSelectedControls} from './removal-controls.mjs';
const controls=[
 {"only":"pages","name":"repos-branch-80px","file":"status.css","failure":"row cells overlap or spill","from":".repository-workspace .repos > .row { grid-column: 1 / -1; grid-template-columns: subgrid; font-size: 12px; }","to":".repository-workspace .repos > .row { grid-column: 1 / -1; grid-template-columns: minmax(130px, 1fr) 80px minmax(220px, 1.4fr) 138px 64px; font-size: 12px; }"},
 {"only":"pages","name":"repos-row-grids","file":"status.css","failure":"header and row columns do not line up","from":".repository-workspace .repos > .row { grid-column: 1 / -1; grid-template-columns: subgrid; font-size: 12px; }","to":".repository-workspace .repos > .row { grid-column: 1 / -1; grid-template-columns: minmax(130px, 1fr) 120px minmax(220px, 1.4fr) 138px max-content; font-size: 12px; }"},
 {"only":"pages","name":"part-remedy-hover-only","file":"status.js","failure":"not-ready part lost its remedy or the server detail","from":"    !part.ready && part.remedy ? h(\"p\", {class: \"part-remedy\"}, part.remedy) : null]),","to":"    null]),"},
 {"only":"pages","name":"server-detail-dropped","file":"status.js","failure":"not-ready part lost its remedy or the server detail","from":"typeof value === \"string\" ? value : value?.textContent))), view.serverDetail),","to":"typeof value === \"string\" ? value : value?.textContent)))),"},
];
await runSelectedControls(controls);

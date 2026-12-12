import {runControls} from './removal-controls.mjs';

await runControls('hold-stats',[
 {name:'stats-value-alignment',file:'status.css',from:'.hold-stats-table .setting-row > span:last-child { text-align: right; }',to:'',failure:'stats values must share one value column'},
 {name:'stats-wide-shared-columns',file:'status.css',from:'@media (max-width: 599px) {\n .hold-stats-table .stats-reason',to:'@media (max-width: 1999px) {\n .hold-stats-table .stats-reason',failure:'stats values must share one value column'},
 {name:'stats-long-reason-room',file:'status.css',from:'.hold-stats-table .setting-row > span { padding-inline: 4px; }',to:'',failure:'stats rows overlap, wrap or clip'},
 {name:'stats-reason-columns',file:'status.css',from:' .hold-stats-table .stats-reason { grid-template-columns: minmax(0, 1fr) max-content; }',to:'',failure:'stats region must fit without sideways scrolling'},
 {name:'stats-phone-fact-font',file:'status.css',from:'@media (max-width: 399px) { .hold-stats-table { font-size: 11px; } }',to:'',failure:'stats region must fit without sideways scrolling'},
 {name:'stats-repository-scope',file:'status.css',from:'.hold-stats-table .stats-sub > span:first-child { padding-left: 1.5rem; }',to:'',failure:'repository statistics must be visibly scoped'},
 {name:'stats-visible-run-repository',file:'status.js',from:', row(run.repo, "", true, true)',to:'',failure:'top run repositories must be indented one-line rows'},
 {name:'stats-run-repository-indent',file:'status.js',from:', row(run.repo, "", true, true)',to:', row(run.repo, "", true)',failure:'top run repositories must be indented one-line rows'},
 {name:'stats-redundant-value-titles',file:'status.js',from:'h("span", {}, value)',to:'h("span", {title: "of cancelled"}, value)',failure:'stats values must not repeat visible facts in hover titles'},
 {name:'stats-visible-cancelled-qualifier',file:'status.js',from:'"Of cancelled: superseded"',to:'"Superseded while held"',failure:'of cancelled qualifier must be visible'},
 {name:'stats-long-repository-facts',file:'status.js',from:'...countRows(repo, true)',to:'...(repo.repo.length > 100 ? [] : countRows(repo, true))',failure:'stats long repository values missing from visible rows'},
 {name:'stats-repository-column-cap',file:'status.css',from:'.hold-stats-table { display: grid; width: 100%; grid-template-columns: fit-content(calc(100% - 14ch)) minmax(0, 1fr); font-size: 12px; }',to:'.hold-stats-table { display: grid; width: 100%; grid-template-columns: minmax(0, max-content) minmax(0, 1fr); font-size: 12px; }',failure:'stats region must fit without sideways scrolling'},
 {name:'stats-repository-facts',file:'status.js',from:', ...countRows(repo, true)',to:'',failure:'stats repository values missing from visible rows'},
 {name:'stats-repository-name-border',file:'status.css',from:'.hold-stats-table .stats-repo { min-width: 0; overflow: hidden; text-overflow: ellipsis; }',to:'.hold-stats-table .stats-repo { max-width: 20ch; min-width: 0; overflow: hidden; text-overflow: ellipsis; }',failure:'stats repository identifiers or row borders clipped'},
 {name:'stats-columns',file:'status.css',from:'.hold-stats-table { display: grid; width: 100%; grid-template-columns: fit-content(calc(100% - 14ch)) minmax(0, 1fr); font-size: 12px; }',to:'.hold-stats-table { display: grid; width: max-content; min-width: 100%; grid-template-columns: minmax(12rem, max-content) minmax(16rem, 1fr); font-size: 12px; }',failure:'stats region must fit without sideways scrolling'},
 {name:'wide-stats-values',file:'status.js',from:'row(repo.repo, repo.run_count + " runs", true)',to:'row(repo.repo, repo.run_count + " runs | execs " + repo.exec_sessions + " (" + number(repo.median_exec_sessions_per_run) + " median/run); holds " + repo.holds_offered + " (" + number(repo.median_holds_offered_per_run) + " median/run); resumes " + repo.resumes + " (" + number(repo.median_resumes_per_run) + " median/run)", true)',failure:'stats region must fit without sideways scrolling'},
 {name:'full-stats-id-title',file:'status.js',from:', title: run.id}, run.id.slice(0, 12)',to:'}, run.id.slice(0, 12)',failure:'short stats IDs lack full hover or link targets'},
 {name:'short-stats-id',file:'status.js',from:'run.id.slice(0, 12)',to:'run.id',failure:'stats region must fit without sideways scrolling'},
 {name:'stats-every-refresh',file:'status.js',from:'view.stats ||= call("run_hold_stats"',to:'view.stats = call("run_hold_stats"',failure:'fix-resume statistics read on a live refresh or not on disclosure'},
 {name:'stats-not-on-disclosure',file:'status.js',from:'if (details.open) { view.stats = null; refresh(view); }',to:'',failure:'fix-resume statistics read on a live refresh or not on disclosure'},
]);

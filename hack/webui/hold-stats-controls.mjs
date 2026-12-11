import {runControls} from './removal-controls.mjs';

await runControls('hold-stats',[
 {name:'stats-long-repository-facts',file:'status.js',from:'...activityRows(repo)',to:'...(repo.repo.length > 100 ? [] : activityRows(repo))',failure:'stats long repository values missing from visible rows'},
 {name:'stats-repository-column-cap',file:'status.css',from:'.hold-stats-table { display: grid; width: 100%; grid-template-columns: fit-content(calc(100% - 14ch)) minmax(0, 1fr); font-size: 12px; }',to:'.hold-stats-table { display: grid; width: 100%; grid-template-columns: minmax(0, max-content) minmax(0, 1fr); font-size: 12px; }',failure:'stats region must fit without sideways scrolling'},
 {name:'stats-repository-facts',file:'status.js',from:', ...activityRows(repo)',to:'',failure:'stats repository values missing from visible rows'},
 {name:'stats-repository-name-border',file:'status.css',from:'.hold-stats-table .stats-repo { min-width: 0; overflow: hidden; text-overflow: ellipsis; }',to:'.hold-stats-table .stats-repo { max-width: 20ch; min-width: 0; overflow: hidden; text-overflow: ellipsis; }',failure:'stats repository identifiers or row borders clipped'},
 {name:'stats-columns',file:'status.css',from:'.hold-stats-table { display: grid; width: 100%; grid-template-columns: fit-content(calc(100% - 14ch)) minmax(0, 1fr); font-size: 12px; }',to:'.hold-stats-table { display: grid; width: max-content; min-width: 100%; grid-template-columns: minmax(12rem, max-content) minmax(16rem, 1fr); font-size: 12px; }',failure:'stats region must fit without sideways scrolling'},
 {name:'wide-stats-values',file:'status.js',from:'row(repo.repo, repo.run_count + " runs", activity(repo), true)',to:'row(repo.repo, repo.run_count + " runs | " + activity(repo), "", true)',failure:'stats region must fit without sideways scrolling'},
 {name:'full-stats-id-title',file:'status.js',from:', title: run.id}, run.id.slice(0, 12)',to:'}, run.id.slice(0, 12)',failure:'short stats IDs lack full hover or link targets'},
 {name:'short-stats-id',file:'status.js',from:'run.id.slice(0, 12)',to:'run.id',failure:'stats region must fit without sideways scrolling'},
 {name:'stats-every-refresh',file:'status.js',from:'view.stats ||= call("run_hold_stats"',to:'view.stats = call("run_hold_stats"',failure:'fix-resume statistics read on a live refresh or not on disclosure'},
 {name:'stats-not-on-disclosure',file:'status.js',from:'if (details.open) { view.stats = null; refresh(view); }',to:'',failure:'fix-resume statistics read on a live refresh or not on disclosure'},
]);

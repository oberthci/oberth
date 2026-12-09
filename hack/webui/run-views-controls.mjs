import {runControls} from './removal-controls.mjs';

// Each control puts back one REL61 defect; the run-views check must fail on it.
await runControls('run-views',[
 {name:'side-null',file:'run-views.js',from:'...(quiet.length ? [h("details", {}, h("summary", {}, number(quiet.length) + " other repositories"), quiet.map(repoRow))] : [])]);',
  to:'quiet.length ? h("details", {}, h("summary", {}, number(quiet.length) + " other repositories"), quiet.map(repoRow)) : null]);',failure:'stray value text on the page'},
 {name:'side-bars-capped',file:'runs.css',from:'/* The bar column is as wide as its bars (20 bars: 138px) plus the row padding; never capped. */',
  to:'.run-side .recent { max-width: 100px; }',failure:'row cells overlap or spill'},
 {name:'step-tab-sticky',file:'run-views.js',from:'(!view.autoView || ended && !view.autoEnded)',to:'!view.autoView',failure:'finished run kept an empty default tab'},
 {name:'step-tab-empty-text',file:'run-views.js',from:'current === "failed" ? copy.noFailedSteps : current === "running" ? copy.noRunningSteps : copy.emptySteps',
  to:'copy.emptySteps',failure:'finished run kept an empty default tab'},
]);

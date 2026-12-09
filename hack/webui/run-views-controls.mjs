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
 {name:'runs-early-paint',file:'run-views.js',failure:'Runs half-painted after a refused list read',
  from:'  const page = await upstreamRuns({limit: 50,',to:'  replace(tabs, [viewTabs(runViews.map(([name, title, tone]) => [name, title, runViewCount(name === "all" ? all : counts, name), tone]), current, name => runViewURL(query, {view: name, status: null}), "Run views")]);\n  const page = await upstreamRuns({limit: 50,'},
]);

// The Run page facts keep one 22px line whatever fonts the browser draws; the run-header check decides.
await runControls('run-header',[
 {name:'run-fact-metrics',file:'runs.css',failure:'row height depends on font metrics',changes:[
  {file:'runs.css',from:'justify-content: space-between; block-size: 37px; line-height: 22px; white-space: nowrap; }',to:'justify-content: space-between; white-space: nowrap; }'},
  {file:'runs.css',from:'.run-fact > * { block-size: 22px; }\n.run-fact > * * { vertical-align: top; }\n',to:''}]},
]);

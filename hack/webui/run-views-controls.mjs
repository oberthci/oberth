import {runControls} from './removal-controls.mjs';

// Each control puts back one REL61 defect; the run-views check must fail on it.
await runControls('run-views',[
 {name:'side-selected-only',file:'run-views.js',from:'const members = repos.repositories.filter(repo => visibleRepo(repo.repo));',to:'const members = repos.repositories.filter(repo => visibleRepo(repo.repo) && selected.includes(repo.repo));',failure:'repository toggle lines missing'},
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
 {name:'run-fact-grid',file:'app.css',from:'--row: 37px;',to:'',failure:'run facts/detail lost'},
]);

import {runControls} from './removal-controls.mjs';

// Each control puts back one REL61 defect; the run-views check must fail on it.
await runControls('run-views',[
 {name:'optional-repository-facts',file:'run-views.js',from:'.then(page => page.repositories[0]).catch(() => null) : null',to:'.then(page => page.repositories[0]) : null',failure:'optional repository facts failure must retain the runs list'},
 {name:'side-selected-only',file:'run-views.js',from:'const members = repos.repositories.filter(repo => visibleRepo(repo.repo));',to:'const members = repos.repositories.filter(repo => visibleRepo(repo.repo) && selected.includes(repo.repo));',failure:'repository toggle lines missing'},
 {name:'side-bars-capped',file:'runs.css',from:'/* The bar column is as wide as its bars (20 bars: 138px) plus the row padding; never capped. */',
  to:'.run-side .recent { max-width: 100px; }',failure:'row cells overlap or spill'},
 {name:'runs-early-paint',file:'run-views.js',failure:'Runs half-painted after a refused list read',
  from:'  const page = await upstreamRuns({limit: 50,',to:'  replace(tabs, [viewTabs(runViews.map(([name, title, tone]) => [name, title, runViewCount(name === "all" ? all : counts, name), tone]), current, name => runViewURL(query, {view: name, status: null}), "Run views")]);\n  const page = await upstreamRuns({limit: 50,'},
]);

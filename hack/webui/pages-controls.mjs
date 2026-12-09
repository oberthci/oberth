import {runControls} from './removal-controls.mjs';

// Each control puts back one REL61 defect; the pages check must fail on it.
await runControls('pages',[
 {name:'repos-branch-80px',file:'status.css',failure:'row cells overlap or spill',
  from:'.repository-workspace .repos > .row { grid-column: 1 / -1; grid-template-columns: subgrid; font-size: 12px; }',
  to:'.repository-workspace .repos > .row { grid-column: 1 / -1; grid-template-columns: minmax(130px, 1fr) 80px minmax(220px, 1.4fr) 138px 64px; font-size: 12px; }'},
 {name:'repos-row-grids',file:'status.css',failure:'header and row columns do not line up',
  from:'.repository-workspace .repos > .row { grid-column: 1 / -1; grid-template-columns: subgrid; font-size: 12px; }',
  to:'.repository-workspace .repos > .row { grid-column: 1 / -1; grid-template-columns: minmax(130px, 1fr) 120px minmax(220px, 1.4fr) 138px max-content; font-size: 12px; }'},
 {name:'issue-runs-row-grids',file:'status.css',failure:'header and row columns do not line up',
  from:'.issue-runs > .row { grid-column: 1 / -1; grid-template-columns: subgrid; }',
  to:'.issue-runs > .row { grid-column: 1 / -1; grid-template-columns: max-content minmax(120px, 1fr) max-content minmax(40ch, 1.4fr); }'},
]);

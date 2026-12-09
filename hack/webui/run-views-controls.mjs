import {runControls} from './removal-controls.mjs';

// Each control puts back one REL61 defect; the run-views check must fail on it.
await runControls('run-views',[
 {name:'side-null',file:'run-views.js',from:'...(quiet.length ? [h("details", {}, h("summary", {}, number(quiet.length) + " other repositories"), quiet.map(repoRow))] : [])]);',
  to:'quiet.length ? h("details", {}, h("summary", {}, number(quiet.length) + " other repositories"), quiet.map(repoRow)) : null]);',failure:'stray value text on the page'},
]);

import {runSelectedControls} from './removal-controls.mjs';
const controls=[
 {only:'list-rows',name:'scoped-phone-ref',file:'runs.css',
  from:' .runs-workspace .runs .row > .ref, .runs-workspace .runs .row > .when { display: block; }',
  to:' .runs-workspace .runs .row > .when { display: block; }',
  failure:'repo-scoped phone rows must show their ref and age'},
];
await runSelectedControls(controls);

import {runControls} from './removal-controls.mjs';
await runControls('list-rows',[
 {name:'scoped-phone-age',changes:[
  {file:'runs.css',from:'  .runs { grid-template-columns: 11px minmax(0, 1fr) max-content; }\n',to:''},
  {file:'runs.css',from:'  .runs .row > .when { display: block; }\n',to:''},
 ],failure:'repo-scoped phone rows must show their ref and age'},
]);

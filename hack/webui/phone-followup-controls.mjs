import {runSelectedControls} from './removal-controls.mjs';
const controls=[
 {"only":"list-rows","name":"scoped-phone-ref","file":"runs.css","from":" .run-scope:has(> .repo-chip):not(:has(> .repo-chip ~ .repo-chip)) + .runs-workspace {\n  .runs { grid-template-columns: 11px minmax(0, 1fr) max-content; }\n  .runs .row > .repo { display: none; }\n  .runs .row > .ref { display: block; }\n  .runs .row > .when { display: block; }\n }","to":"","failure":"repo-scoped phone rows must show their ref and age"},
];
await runSelectedControls(controls);

import {runControls} from './removal-controls.mjs';
await runControls('narrow-viewport',[
 {name:'body-width-floor',file:'app.css',from:'body { margin: 0; background:',to:'body { margin: 0; min-width: 320px; background:',failure:'page must fit the usable width with a classic scrollbar'},
 {name:'phone-header-columns',file:'app.css',from:'@media (max-width: 359px) { header { column-gap: 1px; } }',to:'',failure:'page must fit the usable width with a classic scrollbar'},
 {name:'theme-room',file:'app.css',from:'main { padding-block: 40px 72px; }',to:'main { padding-block: 16px 72px; }',failure:'intentional theme room must stay unchanged'},
]);

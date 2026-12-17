import {runSelectedControls} from './removal-controls.mjs';
await runSelectedControls([
 {only:'design-pass',name:'auth-reservation',file:'app.css',from:':root[data-ui-auth-pending] > body > header[hidden] { display: flex !important; visibility: hidden; pointer-events: none; }',to:'',failure:'stored-token shell reserves space'},
 {only:'design-pass',name:'scope-reservation',file:'issues.css',from:'min-block-size: calc(1lh + 16px); ',to:'',failure:'scope and auth arrival must not move'},
 {only:'design-pass',name:'initial-priority',file:'issues.js',from:' paintPriorityPicker(priorityPicker, issueChoice(new URLSearchParams(location.search)));',to:'',failure:'initial phone filters have known options'},
 {only:'design-pass',name:'popup-placement',file:'app.css',from:'#upstream-options { position: fixed; right: auto;',to:'#upstream-options { position: absolute; right: 0;',failure:'upstream choices stay whole-height and viewport-contained'},
 {only:'design-pass',name:'touch-font',file:'app.css',from:') { font-size: 16px; }',to:') { font-size: 12px; }',failure:'touch-editable filters must use 16px'},
 {only:'design-pass',name:'pointer-feedback',file:'app.js',from:'pressedButton = target; target.setAttribute("data-pointer-pressed", "");',to:'pressedButton = target;',failure:'only pointer press uses the shared feedback duration'},
 {only:'design-pass',name:'chrome-theme',file:'theme.js',from:' document.querySelector(\'meta[name="theme-color"]\').content = value === "dark" ? "#191a21" : "#282a36";',to:'',failure:'browser chrome follows explicit themes'},
 {only:'design-pass',name:'run-heading',file:'runs.css',from:'min-block-size: 58px; ',to:'',failure:'run heading reserves its final geometry'},
 {only:'design-pass',name:'rail-floor',file:'runs.css',from:'.run-workspace .steps .row.name-floor .step-name { font-size: 11px; }',to:'',failure:'whole rail names and badges fit'},
]);

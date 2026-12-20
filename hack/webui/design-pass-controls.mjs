import {pathToFileURL} from 'node:url';
import {runSelectedControls} from './removal-controls.mjs';
export const controls=[
 {only:'design-pass',name:'auth-reservation',file:'app.css',from:':root[data-ui-auth-pending] > body > header[hidden] { display: flex !important; visibility: hidden; pointer-events: none; }',to:'',failure:'stored-token shell reserves space'},
 {only:'design-pass',name:'pointer-feedback',file:'app.js',from:'pressedButton = target; target.setAttribute("data-pointer-pressed", "");',to:'pressedButton = target;',failure:'only pointer press uses the shared feedback duration'},
 {only:'design-pass',name:'chrome-theme',file:'theme.js',from:' document.querySelector(\'meta[name="theme-color"]\').content = value === "dark" ? "#191a21" : "#282a36";',to:'',failure:'browser chrome follows explicit themes'},
 {only:'design-pass',name:'run-heading',file:'runs.css',from:'min-block-size: 58px; ',to:'',failure:'run heading reserves its final geometry'},
 {only:'design-pass',name:'rail-floor',file:'runs.css',from:'.run-workspace .steps .row.name-floor .step-name { font-size: var(--text-xs); }',to:'',failure:'whole rail names and badges fit'},
];
if(import.meta.url===pathToFileURL(process.argv[1]).href)await runSelectedControls(controls);

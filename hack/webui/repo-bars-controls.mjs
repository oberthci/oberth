import {inLane,runSelectedControls,runsDirectly} from './removal-controls.mjs';
export const controls=inLane('repositories',[
 {name:'reason-heading',file:'lists.js',from:'"Last runs", "Reason"',to:'"Last runs", "Why"',failure:'repositories page overflowed or lost its head'},
 {name:'history-gap',file:'status.css',from:'.repository-workspace .repos .row > :nth-child(5) { display: flex; }',to:'.repository-workspace .repos .row > :nth-child(5) { display: flex; } @media (min-width: 1340px) and (max-width: 1439px) { .repository-workspace .repos .row > :nth-child(5) { display: none; } }',failure:'history visible and When intrinsic'},
 {name:'fixed-bars',file:'app.css',from:'.bar { flex: none; width: var(--run-bar-width);',to:'.bar { flex: none; width: 14px;',failure:'fixed upright history bars and equal gaps'},
 {name:'upright-height',file:'app.css',from:'gap: var(--run-bar-gap); height: 20px; background: var(--panel);',to:'gap: var(--run-bar-gap); height: 12px; background: var(--panel);',failure:'fixed upright history bars and equal gaps'},
 {name:'even-gap',file:'app.css',from:'--run-bar-gap: 2px;',to:'--run-bar-gap: 0px;',failure:'fixed upright history bars and equal gaps'},
 {name:'history-cap',file:'lists.js',from:'Math.max(0, columns[history] - width)',to:'columns[history] * .2',failure:'history column fits twenty books and its heading'},
 {name:'wide-when',file:'status.css',from:'minmax(min-content, max-content) max-content minmax(var(--run-bar-width), 1.55fr)',to:'minmax(min-content, max-content) minmax(0, 1fr) minmax(var(--run-bar-width), 1.55fr)',failure:'history visible and When intrinsic'},
 {name:'oldest-right',file:'app.css',from:'.recent { display: flex; justify-content: flex-end;',to:'.recent { display: flex; justify-content: flex-start;',failure:'newest history retained at right edge'},
]);
if(runsDirectly(import.meta.url))await runSelectedControls(controls);

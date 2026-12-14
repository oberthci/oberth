import {runControls} from './removal-controls.mjs';
await runControls('repositories',[
 {name:'history-gap',file:'status.css',from:'.repository-workspace .repos .row > :nth-child(5) { display: flex; }',to:'.repository-workspace .repos .row > :nth-child(5) { display: flex; } @media (min-width: 1340px) and (max-width: 1439px) { .repository-workspace .repos .row > :nth-child(5) { display: none; } }',failure:'history visible and When intrinsic'},
 {name:'fixed-bars',file:'app.css',from:'max(var(--run-bar-width), calc((100cqw - 38px) / 20))',to:'var(--run-bar-width)',failure:'twenty history places fill the column'},
 {name:'wide-when',file:'status.css',from:'minmax(min-content, max-content) max-content minmax(var(--run-bar-width), 1.55fr)',to:'minmax(min-content, max-content) minmax(0, 1fr) minmax(var(--run-bar-width), 1.55fr)',failure:'history visible and When intrinsic'},
 {name:'oldest-right',file:'app.css',from:'.recent { display: flex; container-type: inline-size; justify-content: flex-end;',to:'.recent { display: flex; container-type: inline-size; justify-content: flex-start;',failure:'newest history retained at right edge'},
].filter(control=>!process.argv[2]||process.argv.slice(2).includes(control.name)));

import {runControls} from './removal-controls.mjs';
await runControls('milestone-segments',[
 {name:'idle-tone',file:'issues.css',from:'.segment-idle { background: var(--running); }',to:'.segment-idle { background: var(--dim); }',failure:'milestone segment must share its view tab tone'},
 {name:'blocked-tone',file:'issues.css',from:'.segment-blocked { background: var(--failed); }',to:'.segment-blocked { background: var(--running); }',failure:'milestone segment must share its view tab tone'},
 {name:'segment-minimum',file:'issues.css',from:'min-width: 2px; height: 100%; flex: 0 1 auto;',to:'height: 100%; flex: 0 1 auto;',failure:'nonzero milestone segment clipped or below minimum'},
 {name:'segment-shrink',file:'issues.css',from:'min-width: 2px; height: 100%; flex: 0 1 auto;',to:'min-width: 2px; height: 100%; flex: none;',failure:'nonzero milestone segment clipped or below minimum'},
 {name:'shared-bar-sizing',file:'issues.css',from:'.milestone-bar i, .done-bar i {',to:'.milestone-bar i {',failure:'nonzero milestone segment clipped or below minimum'},
].filter(control=>!process.argv[2]||process.argv[2]===control.name));

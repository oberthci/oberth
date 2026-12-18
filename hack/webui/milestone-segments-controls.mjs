import {runControls} from './removal-controls.mjs';
await runControls('milestone-segments',[
 {name:'done-tone',file:'issues.css',from:'.segment-done { background: var(--passed); }',to:'.segment-done { background: var(--merged); }',failure:'milestone segment must use the runs passed and running colours'},
 {name:'progress-tone',file:'issues.css',from:'.segment-progress { background: var(--running); }',to:'.segment-progress { background: var(--accent); }',failure:'milestone segment must use the runs passed and running colours'},
 {name:'done-segment',file:'milestones.js',from:'done = sum(["closed"])',to:'done = 0',failure:'nonzero milestone segment missing'},
 {name:'segment-minimum',file:'issues.css',from:'min-width: 2px; height: 100%; flex: 0 1 auto;',to:'height: 100%; flex: 0 1 auto;',failure:'nonzero milestone segment clipped or below minimum'},
 {name:'segment-shrink',file:'issues.css',from:'min-width: 2px; height: 100%; flex: 0 1 auto;',to:'min-width: 2px; height: 100%; flex: none;',failure:'nonzero milestone segment clipped or below minimum'},
 {name:'shared-bar-sizing',file:'issues.css',from:'.milestone-bar i, .done-bar i {',to:'.milestone-bar i {',failure:'nonzero milestone segment clipped or below minimum'},
].filter(control=>!process.argv[2]||process.argv[2]===control.name));

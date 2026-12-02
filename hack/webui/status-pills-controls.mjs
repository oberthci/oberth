import {runControls} from './removal-controls.mjs';

const controls=[
 {name:'width',file:'app.css',from:'inline-size: 13ch; ',to:'',failure:'run pills have unequal widths'},
 {name:'date-room',file:'app.css',from:'minmax(calc(7ch + 6px), 1fr) max-content;',to:'minmax(calc(7ch + 6px), 1fr) auto;',failure:'status pills clip content or change row height'},
 {name:'wrench',file:'app.js',from:'kind === "other" && reason === "assisted; not evidence"',to:'false',failure:'assisted pass lacks its wrench'},
 {name:'accessible-reason',file:'run.js',from:'"aria-label": label',to:'"aria-label": "assisted"',failure:'assisted wrench lacks its accessible reason'},
 {name:'tooltip',file:'app.js',from:', title: kind === "other" ? reason : null',to:'',failure:'qualified pass lost its bounded reason tooltip'},
];
await runControls('status-pills',controls);

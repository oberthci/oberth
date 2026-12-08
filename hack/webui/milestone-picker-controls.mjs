import {runControls} from './removal-controls.mjs';

await runControls('milestone-picker', [
 {name:'current-closed-option',file:'milestones.js',from:'item.state === "open" || String(item.id) === current',to:'item.state === "open"',failure:'selected closed milestone falsely displays another filter in mobile picker'},
]);

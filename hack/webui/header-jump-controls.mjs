import {runControls} from './removal-controls.mjs';

await runControls('narrow-viewport',[
 {name:'jump-placeholder-fit',file:'jump.js',from:'input.placeholder = [input.dataset.hint, "Jump"].find(fits) || "";',to:'input.placeholder = input.dataset.hint;',failure:'jump placeholder must fit as whole words'},
 {name:'jump-list-width',file:'app.css',from:'.jump-list { position: fixed; top: auto; left: 8px; right: 8px; width: auto; min-width: 0; margin-top: 6px; }',to:'',failure:'open jump list must fit the usable width'},
]);

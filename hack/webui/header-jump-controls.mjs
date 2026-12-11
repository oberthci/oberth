import {runControls} from './removal-controls.mjs';

await runControls('narrow-viewport',[
 {name:'jump-placeholder-fit',file:'jump.js',from:'input.placeholder = [input.dataset.hint, "Jump"].find(fits) || "";',to:'input.placeholder = input.dataset.hint;',failure:'jump placeholder must fit as whole words'},
]);

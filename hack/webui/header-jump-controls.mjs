import {runControls} from './removal-controls.mjs';

await runControls('narrow-viewport',[
 {name:'jump-phone-hint-space',file:'app.css',from:'.jump input { padding-left: 6px; }',to:'',failure:'320px jump hint must stay visible'},
 {name:'jump-dead-viewport-rule',file:'app.css',from:'.jump input { padding-right: 8px; }',to:'.jump-list { min-width: min(360px, calc(100vw - 16px)); }\n .jump input { padding-right: 8px; }',failure:'jump list must not retain viewport-width sizing'},
 {name:'jump-search-cancel-space',file:'app.css',from:'.jump input:placeholder-shown::-webkit-search-cancel-button { display: none; }',to:'',failure:'jump placeholder must fit as whole words'},
 {name:'jump-middle-hint',file:'jump.js',from:'[input.dataset.hint, input.dataset.shortHint, "Jump"]',to:'[input.dataset.hint, "Jump"]',failure:'jump placeholder must fit as whole words'},
 {name:'jump-placeholder-fit',file:'jump.js',from:'input.placeholder = [input.dataset.hint, input.dataset.shortHint, "Jump"].find(fits) || "";',to:'input.placeholder = input.dataset.hint;',failure:'jump placeholder must fit as whole words'},
 {name:'jump-list-width',file:'app.css',from:'.jump-list { position: fixed; top: auto; left: 8px; right: 8px; width: auto; min-width: 0; margin-top: 6px; }',to:'',failure:'open jump list must fit the usable width'},
]);

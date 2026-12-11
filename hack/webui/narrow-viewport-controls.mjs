import {runControls} from './removal-controls.mjs';
await runControls('narrow-viewport',[
 {name:'desktop-header-edge',file:'app.css',from:'@media (min-width: 1000px) and (max-width: 1299px)',to:'@media (min-width: 1000px) and (max-width: 1219px)',failure:'page must fit the usable width with a classic scrollbar'},
 {name:'desktop-compact-spacing',file:'app.css',from:'@media (min-width: 1000px) and (max-width: 1299px)',to:'@media (min-width: 1000px) and (max-width: 1209px)',failure:'compact desktop header spacing must stay unchanged'},
 {name:'status-facts-wrap',file:'status.css',from:'.server-facts .fact-value { height: auto; overflow: visible; text-overflow: clip; white-space: normal; overflow-wrap: anywhere; }',to:'@media (max-width: 599px) { .server-facts .fact-value { height: auto; overflow: visible; text-overflow: clip; white-space: normal; overflow-wrap: anywhere; } }',failure:'Status fact values must be readable whole'},
 {name:'status-facts-height',file:'status.css',from:'block-size: auto; min-block-size: var(--row); white-space: normal;',to:'',failure:'Status fact values must be readable whole'},
 {name:'status-facts-token',file:'status.css',from:'text-overflow: clip; white-space: normal; overflow-wrap: anywhere;',to:'text-overflow: clip; white-space: normal;',failure:'Status fact values must be readable whole'},
 {name:'status-facts-stack',file:'status.css',from:'.server-facts { grid-template-columns: minmax(0, 1fr); }',to:'',failure:'Status fact labels must stack only below 600px'},
 {name:'body-width-floor',file:'app.css',from:'body { margin: 0; background:',to:'body { margin: 0; min-width: 320px; background:',failure:'page must fit the usable width with a classic scrollbar'},
 {name:'phone-header-columns',file:'app.css',from:'@media (max-width: 359px) { header { column-gap: 1px; padding-inline: 4px; } }',to:'@media (max-width: 359px) { header { padding-inline: 4px; } }',failure:'page must fit the usable width with a classic scrollbar'},
 {name:'phone-header-padding',file:'app.css',from:'column-gap: 1px; padding-inline: 4px;',to:'column-gap: 1px;',failure:'page must fit the usable width with a classic scrollbar'},
 {name:'theme-room',file:'app.css',from:'main { padding-block: 40px 72px; }',to:'main { padding-block: 16px 72px; }',failure:'intentional theme room must stay unchanged'},
]);

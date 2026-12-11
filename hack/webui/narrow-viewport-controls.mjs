import {runControls} from './removal-controls.mjs';
await runControls('narrow-viewport',[
 {name:'phone-header-fonts',changes:[
  {"file":"app.css","from":"header { display: grid; grid-template-columns: minmax(44px, 1fr) 8px repeat(3, minmax(0, max-content)); gap: 4px 3px; padding: 4px 8px 8px; }","to":"header { display: grid; grid-template-columns: minmax(44px, 1fr) 8px max-content max-content max-content; gap: 4px 3px; padding: 4px 8px 8px; }"},
  {"file":"app.css","from":"header .brand { grid-column: 1; grid-row: 1; font-size: 13px; margin-right: 0; min-width: 0; white-space: normal; overflow-wrap: anywhere; }","to":"header .brand { grid-column: 1; grid-row: 1; font-size: 13px; }"},
  {"file":"app.css","from":"header nav { grid-column: 2 / -1; grid-row: 1; order: 0; min-width: 0; }","to":"header nav { grid-column: 2 / -1; grid-row: 1; order: 0; }"},
  {"file":"app.css","from":"header nav a, :root[data-theme] header nav a { flex: 1 1 0; min-height: 40px; height: auto; padding-inline: 5px; font-size: 11px; letter-spacing: 0; white-space: normal; overflow-wrap: anywhere; }","to":"header nav a, :root[data-theme] header nav a { flex: 1 0 auto; height: 40px; padding-inline: 5px; font-size: 11px; letter-spacing: 0; }"},
  {"file":"app.css","from":"#upstream-picker { grid-column: 3; grid-row: 2; min-width: 0; }","to":"#upstream-picker { grid-column: 3; grid-row: 2; }"},
  {"file":"app.css","from":"#theme, #signout, #upstream-toggle { min-width: 0; min-height: 32px; height: auto; padding: 6px 5px; font-size: 10px; line-height: 1.2; letter-spacing: 0; white-space: normal; overflow-wrap: anywhere; }","to":"#theme, #signout, #upstream-toggle { padding-inline: 5px; font-size: 10px; letter-spacing: 0; }"},
 ],failure:'narrow header labels must be readable whole'},
 {name:'desktop-header-edge',file:'app.css',from:'@media (min-width: 1000px) and (max-width: 1299px)',to:'@media (min-width: 1000px) and (max-width: 1219px)',failure:'page must fit the usable width with a classic scrollbar'},
 {name:'desktop-compact-spacing',file:'app.css',from:'@media (min-width: 1000px) and (max-width: 1299px)',to:'@media (min-width: 1000px) and (max-width: 1209px)',failure:'compact desktop header spacing must stay unchanged'},
 {name:'status-facts-wrap',file:'status.css',from:'.server-facts .fact-value { height: auto; overflow: visible; text-overflow: clip; white-space: normal; overflow-wrap: anywhere; }',to:'@media (max-width: 599px) { .server-facts .fact-value { height: auto; overflow: visible; text-overflow: clip; white-space: normal; overflow-wrap: anywhere; } }',failure:'Status fact values must be readable whole'},
 {name:'status-facts-height',file:'status.css',from:'block-size: auto; min-block-size: var(--row); white-space: normal;',to:'',failure:'Status fact values must be readable whole'},
 {name:'status-facts-token',file:'status.css',from:'text-overflow: clip; white-space: normal; overflow-wrap: anywhere;',to:'text-overflow: clip; white-space: normal;',failure:'Status fact values must be readable whole'},
 {name:'status-facts-stack',file:'status.css',from:'.server-facts { grid-template-columns: minmax(0, 1fr); }',to:'',failure:'Status fact labels must stack only below 600px'},
 {name:'body-width-floor',file:'app.css',from:'body { margin: 0; background:',to:'body { margin: 0; min-width: 320px; background:',failure:'page must fit the usable width with a classic scrollbar'},
 {name:'phone-header-columns',file:'app.css',from:'@media (max-width: 359px) { header { column-gap: 1px; padding-inline: 4px; } }',to:'@media (max-width: 359px) { header { padding-inline: 4px; } }',failure:'320px must keep compact header spacing'},
 {name:'phone-header-padding',file:'app.css',from:'column-gap: 1px; padding-inline: 4px;',to:'column-gap: 1px;',failure:'320px must keep compact header spacing'},
 {name:'theme-room',file:'app.css',from:'main { padding-block: 40px 72px; }',to:'main { padding-block: 16px 72px; }',failure:'intentional theme room must stay unchanged'},
]);

import {runControls} from './removal-controls.mjs';
await runControls('narrow-viewport',[
 {name:'desktop-header-tracking',changes:[
  {file:'app.css',from:':root[data-theme] header nav a { letter-spacing: 0; }',to:''},
  {file:'app.css',from:':root:is([data-theme="mono"], [data-theme="color"]) header nav a { letter-spacing: clamp(0px, calc(1vw - 13px), .2em); }',to:''},
 ],failure:'page must fit the usable width with a classic scrollbar'},
 {name:'full-header-spare',file:'app.css',from:'padding: 0 10px; border: 0; border-radius: 0; font-size: 13px;',to:'padding: 0 14px; border: 0; border-radius: 0; font-size: 13px;',failure:'full desktop header must keep at least 24px spare'},
 {name:'full-header-tracking-jump',file:'app.css',from:':root:is([data-theme="mono"], [data-theme="color"]) header nav a { letter-spacing: clamp(0px, calc(1vw - 13px), .2em); }',to:'',failure:'desktop nav tracking must stay continuous at 1300px'},
 {"name":"header-midword-wrap","file":"app.css","from":"header nav a, :root[data-theme] header nav a { flex: 1 1 auto; min-height: 40px; height: auto; padding-inline: 5px; font-size: 11px; letter-spacing: 0; white-space: normal; }","to":"header nav a, :root[data-theme] header nav a { flex: 1 1 0; min-height: 40px; height: auto; padding-inline: 5px; font-size: 11px; letter-spacing: 0; white-space: normal; overflow-wrap: anywhere; }","failure":"narrow header labels must be readable whole"},
 {"name":"header-nav-basis","file":"app.css","from":"header nav a, :root[data-theme] header nav a { flex: 1 1 auto; min-height: 40px; height: auto; padding-inline: 5px; font-size: 11px; letter-spacing: 0; white-space: normal; }","to":"header nav a, :root[data-theme] header nav a { flex: 1 1 0; min-height: 40px; height: auto; padding-inline: 5px; font-size: 11px; letter-spacing: 0; white-space: normal; }","failure":"narrow header labels must be readable whole"},
 {"name":"header-brand-min-content","file":"app.css","from":"grid-template-columns: minmax(min-content, 1fr) 24px repeat(3, minmax(0, max-content));","to":"grid-template-columns: minmax(44px, 1fr) 24px repeat(3, minmax(0, max-content));","failure":"narrow header labels must be readable whole"},
 {name:'phone-header-fonts',changes:[
  {"file":"app.css","from":"header { display: grid; grid-template-columns: minmax(min-content, 1fr) 24px repeat(3, minmax(0, max-content)); gap: 4px 3px; padding: 4px 8px 8px; }","to":"header { display: grid; grid-template-columns: minmax(44px, 1fr) 24px max-content max-content max-content; gap: 4px 3px; padding: 4px 8px 8px; }"},
  {"file":"app.css","from":"header .brand { grid-column: 1; grid-row: 1; font-size: 13px; margin-right: 0; min-width: 0; white-space: normal; }","to":"header .brand { grid-column: 1; grid-row: 1; font-size: 13px; }"},
  {"file":"app.css","from":"header nav { grid-column: 2 / -1; grid-row: 1; order: 0; min-width: 0; }","to":"header nav { grid-column: 2 / -1; grid-row: 1; order: 0; }"},
  {"file":"app.css","from":"header nav a, :root[data-theme] header nav a { flex: 1 1 auto; min-height: 40px; height: auto; padding-inline: 5px; font-size: 11px; letter-spacing: 0; white-space: normal; }","to":"header nav a, :root[data-theme] header nav a { flex: 1 0 auto; height: 40px; padding-inline: 5px; font-size: 11px; letter-spacing: 0; }"},
  {"file":"app.css","from":"#upstream-picker { grid-column: 3; grid-row: 2; min-width: 0; }","to":"#upstream-picker { grid-column: 3; grid-row: 2; }"},
  {"file":"app.css","from":"#theme, #signout, #upstream-toggle { min-width: 0; min-height: 32px; height: auto; padding: 6px 5px; font-size: 10px; line-height: 1.2; letter-spacing: 0; white-space: normal; }","to":"#theme, #signout, #upstream-toggle { padding-inline: 5px; font-size: 10px; letter-spacing: 0; }"},
 ],failure:'page must fit the usable width with a classic scrollbar'},
 {name:'desktop-header-edge',file:'app.css',from:'@media (min-width: 1000px) and (max-width: 1299px)',to:'@media (min-width: 1000px) and (max-width: 1219px)',failure:'page must fit the usable width with a classic scrollbar'},
 {name:'desktop-compact-spacing',file:'app.css',from:'@media (min-width: 1000px) and (max-width: 1299px)',to:'@media (min-width: 1000px) and (max-width: 1209px)',failure:'compact desktop header spacing must stay unchanged'},
 {name:'status-facts-single-line',changes:[
  {file:'status.css',from:'.server-facts { display: grid; grid-template-columns: max-content minmax(0, 1fr); }',to:'.server-facts { display: grid; grid-template-columns: max-content minmax(0, 1fr); } @media (max-width: 599px) { .server-facts { grid-template-columns: minmax(0, 1fr); } }'},
  {file:'status.css',from:'block-size: var(--row); white-space: nowrap; font-size: 12px;',to:'block-size: auto; min-block-size: var(--row); white-space: normal; font-size: 12px;'},
  {file:'status.css',from:'.server-facts .fact-value { min-width: 0; height: 22px; overflow: visible; text-overflow: clip; white-space: nowrap; }',to:'.server-facts .fact-value { min-width: 0; height: auto; overflow: visible; text-overflow: clip; white-space: normal; overflow-wrap: anywhere; }'},
 ],failure:'Status facts must remain single-line 37px rows'},
 {name:'status-count-width',file:'status.js',from:'number(repositories.repositories.length))',to:'number(repositories.repositories.length) + " visible")',failure:'Status fact values must be readable whole'},
 {name:'body-width-floor',file:'app.css',from:'body { margin: 0; background:',to:'body { margin: 0; min-width: 320px; background:',failure:'page must fit the usable width with a classic scrollbar'},
 {name:'phone-header-columns',file:'app.css',from:'header { column-gap: 1px; padding-inline: 4px; }',to:'header { padding-inline: 4px; }',failure:'320px must keep compact header spacing'},
 {name:'phone-header-padding',file:'app.css',from:'column-gap: 1px; padding-inline: 4px;',to:'column-gap: 1px;',failure:'320px must keep compact header spacing'},
 {name:'theme-room',file:'app.css',from:'main { padding-block: 40px 72px; }',to:'main { padding-block: 16px 72px; }',failure:'intentional theme room must stay unchanged'},
]);

import {runControls} from './removal-controls.mjs';
const prior=process.env.OBERTH_UI_FONT_SET;
try {
 process.env.OBERTH_UI_FONT_SET='liberation';
 await runControls('narrow-viewport',[
 {name:'tablet-font-growth-room',file:'app.css',from:'header .brand { flex: none; font-size: 13px; margin-right: 0; min-width: 0; white-space: nowrap; }',to:'header .brand { flex: none; font-size: 13px; margin-right: 0; min-width: 0; white-space: nowrap; } @media (width: 700px) { header .brand { margin-right: 230px; } }',failure:'header must reserve at least 16px for wider fonts'},
 {name:'desktop-font-growth-room',file:'app.css',from:':root header .brand { flex: 0 0 auto; }',to:':root header .brand { flex: 0 0 auto; } @media (width: 1100px) { :root header .brand { margin-right: 380px; } }',failure:'header must reserve at least 16px for wider fonts'},
 {name:'desktop-button-padding',file:'app.css',from:':root:has(.repository-workspace) header > button, :root:has(.repository-workspace) #upstream-toggle { padding-inline: 8px; }',to:':root:has(.repository-workspace) header > button, :root:has(.repository-workspace) #upstream-toggle { padding-inline: 1px; }',failure:'phone header buttons must keep padding around glyphs and whole text'},
 {name:'tablet-button-padding',file:'app.css',from:'#signout { padding-inline: 5px; font-size: 11px; }',to:'#signout { padding-inline: 1px; font-size: 11px; }',failure:'phone header buttons must keep padding around glyphs and whole text'},
 {name:'phone-button-width-fit',file:'app.css',from:'width: 26px; padding-inline: 3px;',to:'width: 100px; padding-inline: 3px;',failure:'header button padding must not cause page overflow'},
]);
}finally{if(prior===undefined)delete process.env.OBERTH_UI_FONT_SET;else process.env.OBERTH_UI_FONT_SET=prior;}

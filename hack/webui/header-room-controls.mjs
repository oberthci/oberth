import {runControls} from './removal-controls.mjs';
const prior=process.env.OBERTH_UI_FONT_SET;
try {
 process.env.OBERTH_UI_FONT_SET='liberation';
 await runControls('narrow-viewport',[
 {name:'compact-label-padding-room',file:'app.css',from:'header > button, #upstream-toggle { padding-inline: clamp(1px, calc(4vw - 39px), 6px); }',to:'header > button, #upstream-toggle { padding-inline: 6px; }',failure:'header must reserve at least 16px for wider fonts'},
 {name:'desktop-font-growth-room',changes:[{file:'app.css',from:'header .brand { margin-right: 0; }',to:'header .brand { margin-right: 18px; }'},{file:'app.css',from:'header > button, #upstream-toggle { padding-inline: clamp(1px, calc(4vw - 39px), 6px); }',to:'header > button, #upstream-toggle { padding-inline: 6px; }'}],failure:'header must reserve at least 16px for wider fonts'},
 {name:'desktop-button-padding',file:'app.css',from:'padding-inline: clamp(1px, calc(4vw - 39px), 6px);',to:'padding-inline: 1px;',failure:'header buttons must keep their side padding where room permits'},
 {name:'tablet-button-padding',file:'app.css',from:'padding: 6px clamp(1px, calc(2vw - 9px), 5px);',to:'padding: 6px 1px;',failure:'header buttons must keep their side padding where room permits'},
 {name:'paint-placeholder-fit',file:'app.js',from:'   fitHeaderJump();\n   view.readSucceeded = true;',to:'   view.readSucceeded = true;',failure:'header placeholder must refit before the painted read returns'},
]);
}finally{if(prior===undefined)delete process.env.OBERTH_UI_FONT_SET;else process.env.OBERTH_UI_FONT_SET=prior;}

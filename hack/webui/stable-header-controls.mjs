import {runControls} from './removal-controls.mjs';

const controls=[
 {name:'reserved-reason',file:'app.css',from:'.run-reason { min-height: 22px; }',to:'',failure:'reason line is not reserved'},
 {name:'stable-counts',file:'app.css',from:' .run-summary .run-counts { grid-column: 1 / -1; grid-row: 2; }',to:'',failure:'run header height changes across lifecycle'},
 {name:'single-line',file:'app.css',from:'text-align: left; white-space: nowrap; overflow: hidden;',to:'text-align: left; overflow: hidden;',failure:'reason line is not reserved'},
 {name:'ellipsis',file:'app.css',from:'text-overflow: ellipsis; }\n.summary-text:hover',to:'}\n.summary-text:hover',failure:'summary is not one truncated line'},
 {name:'accessible-text',file:'run.js',from:'class: "summary-text", "data-key": kind, "aria-label": text',to:'class: "summary-text", "data-key": kind, "aria-label": kind',failure:'summary lost full accessible text'},
 {name:'hover',file:'run.js',from:'tip.showPopover(); placeSummary(tip, trigger);',to:'',failure:'summary disclosure .run-reason .summary-tip true'},
 {name:'click',file:'run.js',from:'"aria-haspopup": "dialog", popovertarget: popup.id',to:'"aria-haspopup": "dialog"',failure:'summary disclosure .run-reason .summary-popup true mouse'},
 {name:'close',file:'run.js',from:'popovertargetaction: "hide"',to:'popovertargetaction: "show"',failure:'summary disclosure .run-reason .summary-popup false close'},
 {name:'Escape',file:'app.js',from:'if (event.key === "Escape" && popup) { event.preventDefault(); popup.hidePopover(); return; }\n if (event.target.closest(".summary-popup")) return;',to:'',failure:'summary disclosure .run-reason .summary-popup false Escape'},
 {name:'viewport',file:'app.css',from:'max-width: min(36rem, calc(100vw - 16px));',to:'',failure:'hover lost full summary tooltip'},
 {name:'live-popover',file:'app.js',from:'const expanded = region.querySelector(".summary-popup:popover-open");',to:'const expanded = null;',failure:'summary disclosure .run-reason .summary-popup true refresh'},
 {name:'cleared-reason',file:'app.js',from:'if (expandedKey && popup)',to:'if (expandedKey)',failure:'clearing an open reason broke the run refresh'},
 {name:'refresh-position',changes:[
  {file:'app.css',from:' .run-summary .run-counts { grid-column: 1 / -1; grid-row: 2; }',to:''},
  {file:'run.js',from:'width > row.clientWidth);',to:'matchMedia("(max-width: 759px)").matches || width > row.clientWidth);'},
 ],failure:'refreshed popover covers summary'},
 {name:'refresh-focus',file:'app.js',from:'if (focusPopup) popup.querySelector("button").focus',to:'popup.querySelector("button").focus',failure:'live refresh stole focus outside popover'},
 {name:'refresh-return',file:'app.js',from:'if (focusPopup) trigger.focus({preventScroll: true});',to:'',failure:'live refresh lost summary focus'},
 {name:'native-toggle',file:'run.js',from:'"aria-haspopup": "dialog", popovertarget: popup.id',to:'"aria-haspopup": "dialog", popovertarget: popup.id, popovertargetaction: "show"',failure:'summary disclosure .run-reason .summary-popup false second click'},
 {name:'first-frame',file:'run.js',from:'popup.addEventListener("beforetoggle",',to:'popup.addEventListener("toggle",',failure:'summary popover misplaced in first open frame'},
];
await runControls('stable-header',controls);

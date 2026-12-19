import {inLane,runSelectedControls,runsDirectly} from './removal-controls.mjs';
export const controls=[
 ...inLane('one-line-rows',[
 {name:'heading-line-height',file:'issues.css',from:'font-size: 18px; white-space: normal;',to:'font-size: 18px; line-height: 30px; white-space: normal;',failure:'wrapped issue heading must use the page heading line height'},
 {name:'full-heading-wrap',file:'issues.css',from:'font-size: 18px; white-space: normal; overflow-wrap: anywhere;',to:'font-size: 18px; overflow: hidden; text-overflow: ellipsis;',failure:'full issue heading must wrap readably on phones'},
 {name:'short-list-name',file:'issue-data.js',from:'const issueListTitle = issue => issue.short_title || issue.title;',to:'const issueListTitle = issue => issue.title;',failure:'short title list choice or full hover lost'},
 {name:'desktop-short-name-room',file:'issues.js',from:'   if (innerWidth >= 1280 && title.hasAttribute("data-short-title")) return true;',to:'',failure:'60-character short title and row label must fit at 1280'},
 {name:'short-name-room-step',file:'issues.js',from:'   if (!clipped()) continue;\n   list.classList.remove("name-room");',to:'   list.classList.remove("name-room");',failure:'60-character short title and row label must fit at 1280'},
 {name:'short-name-detail-wrap',file:'issues.css',from:'.issue-detail-workspace .short-title { min-width: 0; white-space: normal; overflow-wrap: anywhere; }',to:'',failure:'detail short title must not cover its label'},
 {name:'short-name-label-room',file:'issues.css',from:'.issues.name-room .labels { display: flex; flex: 1 1 0; }',to:'.issues.name-room .labels { display: none; }',failure:'60-character short title and row label must fit at 1280'},
 {name:'short-name-keeps-repo',file:'issues.css',from:'.issues.name-room .touched { display: none; }',to:'.issues.name-room :is(.touched, .place) { display: none; }',failure:'a 60-character short title must leave Repo, Status and Agent on every row'},
 {name:'milestone-short-name',file:'milestones.js',from:'h("span", {class: "ms-name", title: item.title}, issueListTitle(item))',to:'h("span", {class: "ms-name", title: item.title}, item.title)',failure:'milestone lists must prefer short title and retain full hover'},
 {name:'detail-short-name',file:'issues.js',from:'issue.short_title && issue.short_title !== issue.title ? pageFact("Short title", h("span", {class: "short-title"}, issue.short_title))',to:'false ? pageFact("Short title", h("span", {class: "short-title"}, issue.short_title))',failure:'issue detail must retain full title and separate short name'},
 ]),
];
if(runsDirectly(import.meta.url))await runSelectedControls(controls);

import {runControls} from './removal-controls.mjs';
await runControls('one-line-rows',[
 {name:'short-list-name',file:'issue-data.js',from:'const issueListTitle = issue => issue.short_title || issue.title;',to:'const issueListTitle = issue => issue.title;',failure:'short title list choice or full hover lost'},
 {name:'desktop-short-name-room',file:'issues.js',from:'   if (innerWidth >= 1280 && title.hasAttribute("data-short-title")) return true;',to:'',failure:'60-character short title and row label must fit at 1280'},
 {name:'short-name-label-room',file:'issues.css',from:'@media (min-width: 1280px) { .issues.agent-room .row:has(.title[data-short-title]) .labels { display: flex; flex: 1 1 0; } }',to:'',failure:'60-character short title and row label must fit at 1280'},
 {name:'crowded-short-name-labels',file:'issues.css',from:'.issues.agent-room .row:has(.title[data-short-title]) .labels { display: flex; flex: 1 1 0; }',to:'.issues.agent-room .row:has(.title[data-short-title]) .labels { display: flex; }',failure:'crowded labels must yield without cutting the short name or overflowing'},
 {name:'milestone-short-name',file:'milestones.js',from:'h("span", {class: "ms-name", title: item.title}, issueListTitle(item))',to:'h("span", {class: "ms-name", title: item.title}, item.title)',failure:'milestone lists must prefer short title and retain full hover'},
 {name:'detail-short-name',file:'issues.js',from:'issue.short_title && issue.short_title !== issue.title ? pageFact("Short title", issue.short_title)',to:'false ? pageFact("Short title", issue.short_title)',failure:'issue detail must retain full title and separate short name'},
]);

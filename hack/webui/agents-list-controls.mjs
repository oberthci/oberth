import {runControls} from './removal-controls.mjs';
await runControls('agents-list',[
 {name:'online-link',file:'milestones.js',from:'href: "/issues?agents=online"',to:'href: "/issues?view=working"',failure:'online link count must equal agent rows'},
 {name:'online-rows',file:'issues.js',from:'(page.agents?.rows || []).map',to:'[].map',failure:'online link count must equal agent rows'},
 {name:'responsive-columns',file:'issues.css',from:'@media (max-width: 1000px) {\n .agents-list .row',to:'@media (max-width: 100px) {\n .agents-list .row',failure:'agent rows must fit every width'},
 {name:'group-count',file:'milestones.js',from:'h("span", {class: "group-page"}, " on this page")',to:'h("span", {class: "group-page"}, ", 1 agent on this page")',failure:'group headers retain working count without agent count'},
]);

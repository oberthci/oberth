import {runControls} from './removal-controls.mjs';
await runControls('issue-lease',[
 {name:'previous-home',file:'issues.js',from:'holder(issue, now), touched(issue, now)',to:'holder(issue.last_worker ? {} : issue, now), touched(issue, now)',failure:'previous Agent must have one home in the Agent cell'},
 {name:'hidden-agent',file:'issues.css',from:'.issues .labels, .issues .holder-age { display: none; }',to:'.issues .labels, .issues .holder-age { display: none; } .issues .row > .agent { display: none; }',failure:'Agent column must show at every width'},
 {name:'name-ellipsis',file:'issues.css',from:'.holder-name { flex: none; }',to:'.holder-name { flex: none; text-overflow: ellipsis; }',failure:'Agent names must stay whole'},
 {name:'long-identity-font',file:'issues.js',from:'if (label.length > 32)',to:'if (false)',failure:'issue rows must fit one line'},
 {name:'name-cap',file:'issues.css',from:'.holder-name { flex: none; }',to:'.holder-name { flex: none; max-width: 5ch; overflow: hidden; }',failure:'Agent names must stay whole'},
 {name:'narrow-age',file:'issues.css',from:'.issues .labels, .issues .holder-age { display: none; }',to:'.issues .labels { display: none; } .issues .holder-age { display: inline; }',failure:'Agent ages hide below 820 in lists'},
 {name:'narrow-labels',file:'issues.css',from:'.issues .labels, .issues .holder-age { display: none; }',to:'.issues .holder-age { display: none; }',failure:'issue labels must be whole or hidden'},
 {name:'group-spaces',file:'issues.css',from:'.group-count { display: block; flex: none; }',to:'.group-count { display: inline-flex; flex: none; }',failure:'Agent and group separator spaces must survive layout'},
 {name:'age-spaces',file:'issues.css',from:'.holder-age { flex: none; white-space: pre; }',to:'.holder-age { flex: none; white-space: nowrap; }',failure:'Agent and group separator spaces must survive layout'},
 {name:'previous-space',file:'issues.js',from:'h("span", {class: "holder-name"}, (live ? "" : "was ") + label)',to:'live ? null : "was ", h("span", {class: "holder-name"}, label)',failure:'Agent and group separator spaces must survive layout'},
].filter(control=>!process.argv[2]||process.argv[2]===control.name));

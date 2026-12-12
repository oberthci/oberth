import {runControls} from './removal-controls.mjs';
await runControls('issue-lease',[
 {name:'previous-home',file:'issues.js',from:'const agent = holder(issue, now);',to:'const agent = holder(issue.last_worker ? {} : issue, now);',failure:'row hover must retain the full holder'},
 {name:'hidden-agent',file:'issues.css',from:'.issues .labels, .issues .holder-age, .issues .holder-host { display: none; }',to:'.issues .labels, .issues .holder-age, .issues .holder-host { display: none; } .issues .row > .agent { display: none; }',failure:'Agent must be whole or its column hidden'},
 {name:'name-ellipsis',file:'issues.css',from:'.holder-name { flex: none; }',to:'.holder-name { flex: none; text-overflow: ellipsis; }',failure:'Agent must be whole or its column hidden'},
 {name:'readable-font',changes:[
  {file:'issues.css',from:'font-size: max(11px, 1em);',to:'font-size: min(1em, calc((100cqw - min(40cqw, 320px)) / var(--holder-chars, 1)));'},
  {file:'issues.js',from:' return cell;',to:' cell.style.setProperty("--holder-chars", label.length + 12); return cell;'}
 ],failure:'Agent text must be at least 11 px'},
 {name:'narrow-host',file:'issues.css',from:'.issues .labels, .issues .holder-age, .issues .holder-host { display: none; }',to:'.issues .labels, .issues .holder-age { display: none; }',failure:'Agent must be whole or its column hidden'},
 {name:'room',file:'issue-views.js',from:' fitIssueHolders(root);',to:'',failure:'Issue titles and reasons must stay visible and whole'},
 {name:'title-floor',file:'issues.js',from:' || squeezed();',to:';',failure:'Agent must yield before title falls below 16ch'},
 {name:'reason-room',file:'issues.js',from:'if (clipped()) list.classList.add("agent-hidden");',to:'',failure:'Issue titles and reasons must stay visible and whole'},
 {name:'issue-priority',file:'issues.css',from:'.issues.agent-hidden .agent { display: none; }',to:'.issues.agent-hidden .issue-title { display: none; }',failure:'Issue titles and reasons must stay visible and whole'},
 {name:'row-hover',file:'issues.js',from:'title: [issue.title, agent.title].filter(Boolean).join(" · ")',to:'title: issue.title',failure:'row hover must retain the full holder'},
 {name:'detail-wrap',file:'issues.css',from:'.issue .holder-name { white-space: normal; overflow-wrap: anywhere; }',to:'.issue .holder-name { white-space: nowrap; overflow-wrap: normal; }',failure:'readable Agent facts must fit the detail page'},
 {name:'detail-height',file:'issues.css',from:'.issue .row:has(.holder) { block-size: auto;',to:'.issue .row:has(.holder) { block-size: var(--row);',failure:'readable Agent facts must fit the detail page'},
 {name:'name-cap',file:'issues.css',from:'.holder-name { flex: none; }',to:'.holder-name { flex: none; max-width: 5ch; overflow: hidden; }',failure:'Agent must be whole or its column hidden'},
 {name:'narrow-age',file:'issues.css',from:'.issues .labels, .issues .holder-age, .issues .holder-host { display: none; }',to:'.issues .labels, .issues .holder-host { display: none; } .issues .holder-age { display: inline; }',failure:'Agent ages hide below 820 in lists'},
 {name:'group-spaces',file:'issues.css',from:'.group-count { display: block; flex: none; }',to:'.group-count { display: inline-flex; flex: none; }',failure:'Agent and group separator spaces must survive layout'},
 {name:'age-spaces',file:'issues.css',from:'.holder-age { flex: none; white-space: pre; }',to:'.holder-age { flex: none; white-space: nowrap; }',failure:'Agent and group separator spaces must survive layout'},
 {name:'previous-space',file:'issues.js',from:'h("span", {class: "holder-name"}, (live ? "" : "was ") + name,',to:'live ? null : "was ", h("span", {class: "holder-name"}, name,',failure:'Agent must be whole or its column hidden'},
].filter(control=>!process.argv[2]||process.argv[2]===control.name));

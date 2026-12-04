import {runControls} from './removal-controls.mjs';

const controls=[
 {name:'repository-nowrap',file:'app.css',from:'.repos .row > * { min-width: 0; white-space: nowrap; }',to:'.repos .row > * { min-width: 0; white-space: normal; }',failure:'list row is not one line'},
 {name:'repository-title',file:'lists.js',from:'class: "repo-name", title: repo.repo',to:'class: "repo-name"',failure:'list name cut without its full title'},
 {name:'fingerprint-tooltip',file:'lists.js',from:'title: repo.repo}, repo.repo);',to:'title: repo.repo}, repo.repo, key);',failure:'fingerprint still in repository row'},
 {name:'narrow-columns',file:'app.css',from:'.repos .row > :nth-child(n+4) { display: none; }',to:'.repos .row > :nth-child(n+4) { display: block; }',failure:'list row is not one line'},
 {name:'reason-room',file:'app.css',from:'.runs { grid-template-columns: calc(13ch + 12px) minmax(calc(40ch + 25px), 1fr); overflow-x: auto; }',to:'.runs { grid-template-columns: calc(13ch + 12px) minmax(0, 1fr); overflow-x: auto; }',failure:'status or reason truncated'},
 {name:'joined-run-message',file:'lists.js',from:'runWhen(run), runMessageCell(run)',to:'runWhen(run), h("span", {class: "message", title: runMessage(run)}, runMessage(run))',failure:'list fixture missing or page overflow'},
 {name:'prefix-title',file:'lists.js',from:'class: "message-prefix", title: prefix',to:'class: "message-prefix"',failure:'selected workflow and assist prefix lacks ellipsis or full title'},
 {name:'prefix-ellipsis',file:'app.css',from:'.message-prefix { min-width: 0; overflow: hidden; text-overflow: ellipsis; }',to:'.message-prefix { min-width: 0; overflow: hidden; }',failure:'selected workflow and assist prefix lacks ellipsis or full title'},
 {name:'refusal-text',file:'lists.js',from:'identity.display_reason || h("span", {title: identity.source}',to:'(identity.display_reason ? "!" : "") || h("span", {title: identity.source}',failure:'SSH refusal reason hidden'},
 {name:'identity-legend',file:'lists.js',from:'h("span", {title: identity.source}',to:'h("span", {}',failure:'identity source mark lacks its legend'},
];
await runControls('list-rows',controls);

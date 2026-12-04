import {runControls} from './removal-controls.mjs';

const controls=[
 {name:'repository-nowrap',file:'app.css',from:'.repos .row > * { min-width: 0; white-space: nowrap; }',to:'.repos .row > * { min-width: 0; white-space: normal; }',failure:'list row is not one line'},
 {name:'repository-title',file:'lists.js',from:'class: "repo-name", title: repo.repo',to:'class: "repo-name"',failure:'list name cut without its full title'},
 {name:'fingerprint-tooltip',file:'lists.js',from:'title: repo.repo}, repo.repo);',to:'title: repo.repo}, repo.repo, key);',failure:'fingerprint still in repository row'},
 {name:'narrow-columns',file:'app.css',from:'.repos .row > :nth-child(n+4) { display: none; }',to:'.repos .row > :nth-child(n+4) { display: block; }',failure:'list row is not one line'},
 {name:'reason-room',file:'app.css',from:'.runs { grid-template-columns: calc(13ch + 12px) minmax(calc(40ch + 13px), 1fr); overflow-x: auto; }',to:'.runs { grid-template-columns: calc(13ch + 12px) minmax(0, 1fr); overflow-x: auto; }',failure:'status or reason truncated'},
];
await runControls('list-rows',controls);

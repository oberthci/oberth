import {runControls} from './removal-controls.mjs';

const controls=[
 {name:'repository-reason-home',file:'run-views.js',from:'notice.append(view.repoNotice);',to:'',failure:'attention reason home is missing or clipped'},
 {name:'repository-remedy-home',file:'run-views.js',from:'repository.ssh_identity.remedy : ""',to:'"" : ""',failure:'attention reason home is missing or clipped'},
 {name:'repository-nowrap',file:'app.css',from:'.repos .row > * { min-width: 0; white-space: nowrap; }',to:'.repos .row > * { min-width: 0; white-space: normal; }',failure:'list row is not one line'},
 {name:'repository-title',file:'lists.js',from:'class: "repo-name", title: repo.repo',to:'class: "repo-name"',failure:'list name cut without its full title'},
 {name:'fingerprint-tooltip',file:'lists.js',from:': identity.source);',to:': identity.source + " · " + identity.fingerprint);',failure:'fingerprint still in repository row'},
 {name:'narrow-columns',file:'app.css',from:'.repos .row > :nth-child(n+4) { display: none; }',to:'.repos .row > :nth-child(n+4) { display: block; }',failure:'list row is not one line'},
 {name:'reason-room',file:'runs.css',from:'grid-template-columns: 11px minmax(0, 1fr) minmax(min-content, max-content);',to:'grid-template-columns: 11px minmax(0, 1fr) minmax(0, 1fr);',failure:'list must not scroll horizontally'},
 {name:'joined-run-message',file:'run-views.js',from:'runWhen(run), runMessageCell(run)',to:'runWhen(run), h("span", {class: "message", title: runMessage(run)}, runMessage(run))',failure:'list scrolls horizontally above phone widths'},
 {name:'prefix-title',file:'lists.js',from:'h("span", {class: "message-prefix", title: prefix}, prefix)',to:'h("span", {class: "message-prefix"}, prefix)',failure:'selected workflow prefix lacks ellipsis or full title'},
 {name:'prefix-ellipsis',file:'app.css',from:'max-width: max-content; overflow: hidden; text-overflow: ellipsis;',to:'max-width: max-content; overflow: hidden;',failure:'selected workflow prefix lacks ellipsis or full title'},
 {name:'refusal-text',file:'lists.js',from:'title: why === identity?.display_reason ? key : why}, why));',to:'title: why === identity?.display_reason ? key : why}, why === identity?.display_reason ? "!" : why));',failure:'attention reason or SSH remedy is not visible in its home'},
 {name:'identity-legend',file:'lists.js',from:'h("span", {title: identity.source}',to:'h("span", {}',failure:'identity source mark lacks its legend'},
 {name:'repository-fixed-minimums',file:'status.css',from:'grid-template-columns: minmax(min-content, 1fr) minmax(0, max-content) minmax(min-content, 1.4fr) max-content minmax(0, max-content) max-content;',to:'grid-template-columns: minmax(130px, 1fr) max-content minmax(220px, 1.4fr) max-content max-content;',failure:'list must not scroll horizontally'},
 {name:'assist-gives-way',file:'runs.css',from:'@media (max-width: 899px) {\n /* The status and the 40-character reason',to:'@media (max-width: 599px) {\n /* The status and the 40-character reason',failure:'assist count cut or shown on a phone'},
];
await runControls('list-rows',controls.filter(control=>!process.argv[2]||process.argv[2]===control.name));

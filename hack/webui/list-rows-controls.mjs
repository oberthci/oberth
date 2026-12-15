import {runSelectedControls} from './removal-controls.mjs';
const controls=[
 {"only":"list-rows","name":"repository-reason-home","file":"run-views.js","from":"notice.append(view.repoNotice);","to":"","failure":"attention reason home is missing or clipped"},
 {"only":"list-rows","name":"repository-remedy-home","file":"run-views.js","from":"repository.ssh_identity.remedy : \"\"","to":"\"\" : \"\"","failure":"attention reason home is missing or clipped"},
 {"only":"list-rows","name":"repository-nowrap","file":"app.css","from":".repos .row > * { min-width: 0; white-space: nowrap; }","to":".repos .row > * { min-width: 0; white-space: normal; }","failure":"\"oneLine\":false"},
 {"only":"list-rows","name":"repository-title","file":"lists.js","from":"class: \"repo-name\", title: repo.repo","to":"class: \"repo-name\"","failure":"list name cut without its full title"},
 {"only": "list-rows", "name": "fingerprint-tooltip", "file": "lists.js", "from": ": \"SSH key: \" + identity.source);", "to": ": \"SSH key: \" + identity.source + \" \u00b7 \" + identity.fingerprint);", "failure": "fingerprint still in repository row"},
 {only:"repositories",name:"narrow-columns",file:"status.css",from:".repo-why { white-space: nowrap; }",to:".repo-why { max-width: 20ch; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }",failure:"repository reason must be whole"},
 {"only":"list-rows","name":"reason-room","file":"runs.css","from":"grid-template-columns: 11px fit-content(40%) minmax(3ch, 1fr) max-content;","to":"grid-template-columns: 11px fit-content(40%) minmax(3ch, 1fr) minmax(0, 1fr);","failure":"\"rule\":\"G2\",\"selector\":\"runs\""},
 {"only":"list-rows","name":"joined-run-message","file":"run-views.js","from":"runWhen(run), runMessageCell(run)","to":"runWhen(run), h(\"span\", {class: \"message\", title: runMessage(run)}, runMessage(run))","failure":"40-character reason hidden"},
 {"only":"list-rows","name":"prefix-title","file":"lists.js","from":"h(\"span\", {class: \"message-prefix\", title: prefix}, prefix)","to":"h(\"span\", {class: \"message-prefix\"}, prefix)","failure":"selected workflow prefix lacks ellipsis or full title"},
 {"only":"list-rows","name":"prefix-ellipsis","file":"app.css","from":"max-width: max-content; overflow: hidden; text-overflow: ellipsis;","to":"max-width: max-content; overflow: hidden;","failure":"selected workflow prefix lacks ellipsis or full title"},
 {"only":"list-rows","name":"refusal-text","file":"lists.js","from":"title: why === identity?.display_reason ? key : why}, why));","to":"title: why === identity?.display_reason ? key : why}, why === identity?.display_reason ? \"!\" : why));","failure":"status or reason truncated"},
 {"only":"list-rows","name":"identity-legend","file":"lists.js","from":"h(\"span\", {title: key}","to":"h(\"span\", {}","failure":"identity source mark lacks its legend"},
 {"only":"list-rows","name":"repository-fixed-minimums","file":"status.css","from":"grid-template-columns: minmax(min-content, .45fr) minmax(0, max-content) minmax(min-content, max-content) max-content minmax(var(--run-bar-width), 1.55fr) max-content;","to":"grid-template-columns: minmax(130px, 1fr) max-content minmax(220px, 1.4fr) max-content max-content;","failure":"UI layout rules"},
 {"only":"list-rows","name":"assist-gives-way","file":"runs.css","from":"@media (max-width: 899px) {\n /* The status and the 40-character reason","to":"@media (max-width: 599px) {\n /* The status and the 40-character reason","failure":"assist count cut or shown on a phone"},
];
await runSelectedControls(controls);

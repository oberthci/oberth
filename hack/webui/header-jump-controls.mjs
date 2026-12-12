import {runSelectedControls} from './removal-controls.mjs';
const controls=[
 {"only":"narrow-viewport","name":"jump-phone-hint-space","file":"app.css","from":".jump input { padding-left: 6px; padding-right: 2px; max-width: calc(4.5ch + 16px); }","to":".jump input { padding-left: 24px; padding-right: 2px; max-width: calc(4.5ch + 16px); }","failure":"320px jump hint must stay visible"},
 {"only":"narrow-viewport","name":"jump-dead-viewport-rule","file":"app.css","from":".jump input { padding-right: 8px; }","to":".jump-list { min-width: min(360px, calc(100vw - 16px)); }\n .jump input { padding-right: 8px; }","failure":"jump list must not retain viewport-width sizing"},
 {"only":"narrow-viewport","name":"jump-search-cancel-space","file":"app.css","from":".jump input:placeholder-shown::-webkit-search-cancel-button { display: none; }","to":"","failure":"jump placeholder must fit as whole words"},
 {"only":"narrow-viewport","name":"jump-middle-hint","file":"jump.js","from":"[input.dataset.hint, input.dataset.shortHint, \"Jump\"]","to":"[input.dataset.hint, \"Jump\"]","failure":"jump placeholder must fit as whole words"},
 {"only":"narrow-viewport","name":"jump-placeholder-fit","file":"jump.js","from":"input.placeholder = [input.dataset.hint, input.dataset.shortHint, \"Jump\"].find(fits) || \"\";","to":"input.placeholder = input.dataset.hint;","failure":"jump placeholder must fit as whole words"},
 {"only":"narrow-viewport","name":"jump-list-width","file":"app.css","from":".jump-list { position: fixed; top: auto; left: 8px; right: 8px; width: auto; min-width: 0; margin-top: 6px; }","to":"","failure":"open jump list must fit the usable width"},
];
await runSelectedControls(controls);

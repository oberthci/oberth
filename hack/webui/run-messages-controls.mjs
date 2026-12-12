import {runSelectedControls} from './removal-controls.mjs';
const controls=[
 {"only":"run-messages","name":"message-font-floor","file":"runs.css","from":".runs-workspace .held-message { contain: inline-size; }","to":".runs-workspace .held-message { contain: inline-size; font-size: 10px; }","failure":"rendered run message must be at least 11px"},
 {"only":"run-messages","name":"before-patch-detail","file":"run.js","from":"[\"passed before patch\", \"passed before patch; not predictive\"].includes(reason)","to":"false","failure":"run message repeats state or assistance"},
 {"only":"run-messages","name":"duplicate-assistance","file":"run.js","from":"(run.assist_count > 0 && reason === \"assisted; not evidence\")","to":"false","failure":"run message repeats state or assistance"},
 {"only":"run-messages","name":"whole-assistance","file":"app.css","from":".message-reason { flex: none; white-space: pre; }","to":".message-reason { flex: 1; overflow: hidden; text-overflow: ellipsis; white-space: pre; }","failure":"run message is clipped or separator spaces collapsed"},
 {"only":"run-messages","name":"separator-spaces","file":"app.css","from":".message-reason { flex: none; white-space: pre; }","to":".message-reason { flex: none; }","failure":"workflow separator spaces collapsed"},
 {"only":"run-messages","name":"assisted-reason-room","file":"app.css","from":".message-reason { flex: none; white-space: pre; }","to":".message-reason { flex: 1; overflow: hidden; white-space: pre; }","failure":"run message is clipped or separator spaces collapsed"},
 {only:'run-messages',name:'held-whole-fallback',file:'lists.js',from:'if (needed() > room + .5) cell.classList.add("held-prefix-only");',to:'',failure:'run message is clipped or separator spaces collapsed'},
 {only:'run-messages',name:'held-reason-when-fitting',file:'lists.js',from:'if (needed() > room + .5) cell.classList.add("held-prefix-only");',to:'cell.classList.add("held-prefix-only");',failure:'held reason must show exactly when the full message fits at 11px'},
];
await runSelectedControls(controls);

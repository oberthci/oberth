import {runSelectedControls,runsDirectly} from './removal-controls.mjs';
export const controls=[
 {"only":"narrow-viewport","name":"body-width-floor","file":"app.css","from":"body { margin: 0; background:","to":"body { margin: 0; min-width: 320px; background:","failure":"UI layout rules"},
];
if(runsDirectly(import.meta.url))await runSelectedControls(controls);

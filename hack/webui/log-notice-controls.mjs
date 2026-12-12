import {runSelectedControls} from './removal-controls.mjs';
await runSelectedControls([
 {only:'log-pane',name:'resume-empty-refresh',file:'app.js',from:'if (page.events.length || page.gap || view.runStatus === "running") {',to:'if (page.events.length || page.gap) {',failure:'resumed step stays held after one normal refresh'},
 {only:'log-pane',name:'held-running-notice',file:'log.js',from:'if (view.logStep?.status === "held" && result.meta.follow) return "";',to:'',failure:'held step repeats the running log notice'},
 {only:'log-pane',name:'native-detail-in-notice',file:'run.js',from:'}, reason ? h("p", {}, reason) : null, next ?',to:'}, step.detail ? h("p", {}, step.detail) : null, reason ? h("p", {}, reason) : null, next ?',failure:'notice block must contain only exit reason and next action'},
]);

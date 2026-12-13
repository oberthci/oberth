import {runSelectedControls} from './removal-controls.mjs';
await runSelectedControls([
 {only:'log-pane',name:'failed-step-cause',file:'run.js',from:'diagnosis ? h("p", {}, diagnosis) : null, ',to:'',failure:'failed step lost its cause or remedy'},
 {only:'log-pane',name:'header-readable-font',file:'runs.css',from:' .log-line .log-tools button { padding-inline: 0; border-inline: 0; font-size: 11px; }',to:' .log-line .log-tools button { padding-inline: 0; border-inline: 0; font-size: 10px; }',failure:'log header text falls below the 11px floor'},
 {only:'log-pane',name:'phone-header-padding-room',file:'runs.css',from:' :root main:has(> .run-workspace) { padding-inline: 6px; }',to:' :root main:has(> .run-workspace) { padding-inline: 12px; }',failure:'long step name is cut before secondary facts'},
 {
   "only": "log-pane",
   "name": "long-name-space",
   "changes": [
     {
       "file": "runs.css",
       "from": " .log-line { gap: 4px; }\n .log-tools { gap: 2px; }",
       "to": " .log-line { gap: 6px; }"
     },
     {
       "file": "runs.css",
       "from": " .log-line .step-start { display: none; }\n .log-line > .step-status { font-size: 11px; }",
       "to": " .log-line:has(.log-tools > :nth-child(4)) .step-start { display: none; }"
     },
     {
       "file": "runs.css",
       "from": " .loghead { padding-inline: 6px; }\n .log-line { gap: 0; }",
       "to": " .loghead { padding-inline: 10px; }\n .log-line { gap: 1px; }"
     },
     {
       "file": "runs.css",
       "from": " .log-line .log-tools button { padding-inline: 0; border-inline: 0; font-size: 11px; }\n .log-who { gap: 3px; flex: 0 1 auto; min-width: calc(17px + 4ch); }",
       "to": " .log-line .log-tools button { padding-inline: 0; font-size: 11px; }\n .log-who { gap: 5px; flex: 0 1 auto; min-width: calc(19px + 4ch); }"
     },
     {
       "file": "runs.css",
       "from": " .log-line h2 { font-size: 12px; }\n .log-line > .step-status { font-size: 11px; }",
       "to": " .log-line h2 { font-size: 12px; }\n .log-line > .step-status { font-size: 12px; }"
     },
     {
       "file": "runs.css",
       "from": ".log-line:has(.log-tools > :nth-child(4)) { gap: 3px; }\n.log-line:has(.log-tools > :nth-child(4)) .log-tools button { padding-inline: 2px; font-size: 11px; }",
       "to": ".log-line:has(.log-tools > :nth-child(4)) { gap: 5px; }\n.log-line:has(.log-tools > :nth-child(4)) .log-tools button { padding-inline: 3px; font-size: 11px; }"
     },
     {
       "file": "runs.css",
       "from": " .loghead { padding-inline: 3px; }",
       "to": " .loghead { padding-inline: 7px; }"
     }
   ],
   "failure": "long step name is cut before secondary facts"
 },
 {only:'log-pane',name:'resume-empty-refresh',file:'app.js',from:'if (page.events.length || page.gap || view.runStatus === "running") {',to:'if (page.events.length || page.gap) {',failure:'resumed step stays held after one normal refresh'},
 {only:'log-pane',name:'held-running-notice',file:'log.js',from:'if (view.logStep?.status === "held" && result.meta.follow) return "";',to:'',failure:'held step repeats the running log notice'},
 {only:'log-pane',name:'native-detail-in-notice',file:'run.js',from:'.split("\\nNative timing (observation coverage may be incomplete):")[0]',to:'',failure:'notice block must contain only exit reason and next action'},
]);

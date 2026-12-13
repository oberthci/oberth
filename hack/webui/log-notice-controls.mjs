import {runSelectedControls} from './removal-controls.mjs';
await runSelectedControls([
 {only:'log-pane',name:'step-specific-refusal',file:'run.js',from:'view.run.unarmed_steps?.find(item => item.step === step.plan_path)?.reason || ""',to:'""',failure:'reason source lost or clipped'},
 {only:'log-pane',name:'one-unknown-hold-home',file:'run.js',from:'if (!hold) stepRefusal =',to:'if (true) stepRefusal =',failure:'reason source lost or clipped'},
 {
  "only": "log-pane",
  "name": "failed-step-cause",
  "file": "run.js",
  "from": "diagnosis ? h(\"p\", {}, diagnosis) : null, ",
  "to": "",
  "failure": "failed step lost its cause or remedy"
 },
 {
  "only": "log-pane",
  "name": "header-readable-font",
  "file": "runs.css",
  "from": " .log-line .log-tools button { padding-inline: 0; border-inline: 0; font-size: 11px; }",
  "to": " .log-line .log-tools button { padding-inline: 0; border-inline: 0; font-size: 10px; }",
  "failure": "log header text falls below the 11px floor"
 },
 {
  "only": "log-pane",
  "name": "last-action-reflows",
  "file": "run.js",
  "from": "if (value === \"without-action\") more.prepend(...tools.children);",
  "to": "",
  "failure": "header facts and actions must not touch"
 },
 {
  "only": "log-pane",
  "name": "resume-empty-refresh",
  "file": "app.js",
  "from": "if (page.events.length || page.gap || view.runStatus === \"running\") {",
  "to": "if (page.events.length || page.gap) {",
  "failure": "resumed step stays held after one normal refresh"
 },
 {
  "only": "log-pane",
  "name": "held-running-notice",
  "file": "log.js",
  "from": "if (view.logStep?.status === \"held\" && result.meta.follow) return \"\";",
  "to": "",
  "failure": "held step repeats the running log notice"
 },
 {
  "only": "log-pane",
  "name": "native-detail-in-notice",
  "file": "run.js",
  "from": ".split(\"Native timing (observation coverage may be incomplete):\")[0].trimEnd()",
  "to": "",
  "failure": "notice block must contain only exit reason and next action"
 }
].filter(control=>!process.argv[2]||process.argv.slice(2).includes(control.name)));

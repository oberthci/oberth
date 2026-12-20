import {inLane,runSelectedControls,runsDirectly} from './removal-controls.mjs';

export const controls = inLane('relative-times', [
 {name:'claim-deadline',file:'lists.js',from:'setPageExpiry(view, "list", Math.min(...claims.filter(Number.isFinite)));',to:'',
  failure:'one claim expiry read preserves the current controls'},
 {name:'hidden-deadline',file:'app.js',from:'view.filter || view.dirty ? refresh(view) : refreshTimes()',to:'view.filter || view.dirty ? refresh(view) : undefined',
  failure:'one claim expiry read preserves the current controls'},
 {name:'countdown',file:'app.js',from:'refreshCountdowns(performance.now());',to:'',
  failure:'countdown did not use the page clock'},
 {name:'issue-event',file:'issues.js',from:'issueIDs.has(event.issue_id) ||',to:'',
  failure:'unlinked issue did not follow only its issue events'},
 {name:'status-midnight',file:'status.js',from:'setPageExpiry(view, "today", passed || failed ? midnight : undefined, readToday);',to:'',
  failure:'midnight reads only the runs of today and preserves focus'},
 {name:'hold-deadline',file:'run-views.js',from:'setPageExpiry(view, "holds", Math.min(...holds.holds.map(hold => holdClockEnd(hold, observed)).filter(Number.isFinite)), readExpiredHolds);',to:'',
  failure:'hold deadline rereads holds once'},
]);
if (runsDirectly(import.meta.url)) await runSelectedControls(controls);

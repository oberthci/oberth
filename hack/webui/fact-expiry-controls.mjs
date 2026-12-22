import {inLane,runSelectedControls,runsDirectly} from './removal-controls.mjs';

export const controls = inLane('relative-times', [
 {name:'fixed-page-tick',file:'app.js',from:'const wake = Math.min(limit, ...Array.from(expiries?.values() || [], ({at}) => at));',to:'const wake = limit;',
  failure:'one claim expiry read preserves the current controls {"path":"/issues?q=is:open"'},
 {name:'claim-deadline',file:'lists.js',from:'setPageExpiry(view, "list", Math.min(...claims.filter(Number.isFinite)));',to:'',
  failure:'one claim expiry read preserves the current controls'},
 {name:'agent-filter-deadline',file:'lists.js',from:'if (state.query.fields.has("agent") && page.agents?.next_expiry_s > 0) claims.push(observed + page.agents.next_expiry_s * 1000);',to:'',
  failure:'agent filter follows the booking expiry before the claim ends'},
 {name:'hidden-deadline',file:'app.js',from:'else { const view = screen; await refresh(view); if (view.filter) live(view); }',to:'else { const view = screen; if (view.filter) live(view); }',
  failure:'one claim expiry read preserves the current controls'},
 {name:'countdown',file:'app.js',from:'refreshCountdowns(performance.now());',to:'',
  failure:'countdown did not use the page clock'},
 {name:'issue-event',file:'issues.js',from:'issueIDs.has(event.issue_id) ||',to:'',
  failure:'unlinked issue did not follow only its issue events'},
 {name:'status-midnight',file:'status.js',from:'setPageExpiry(view, "today", page.counts.today || failed ? midnight : undefined, readToday);',to:'',
  failure:'midnight reads only the runs of today and preserves focus'},
 {name:'status-agent-deadline',file:'status.js',from:'setPageExpiry(view, "agents", presence.agents?.next_expiry_s > 0 ? performance.now() + presence.agents.next_expiry_s * 1000 : undefined, readPresence);',to:'',
  failure:'one claim expiry read preserves the current controls {"path":"/status"'},
 {name:'hold-deadline',file:'run-views.js',from:'setPageExpiry(view, "holds", Math.min(...holds.holds.map(hold => holdClockEnd(hold, observed)).filter(Number.isFinite)), readExpiredHolds);',to:'',
  failure:'hold deadline rereads holds once'},
 {name:'moved-focus',file:'run.js',from:' if (active?.isConnected && document.activeElement !== active) active.focus({preventScroll: true});',to:'',
  failure:'hold deadline rereads holds once'},
]);
if (runsDirectly(import.meta.url)) await runSelectedControls(controls);

import {inLane,runSelectedControls,runsDirectly} from './removal-controls.mjs';

export const controls=inLane('design-web',[
 {name:'address-keeps-one-query',file:'lists.js',from:'new URLSearchParams({q: value})',to:'new URLSearchParams({query: value})',failure:'is:open pri:high,medium milestone:#7'},
 {name:'counts-cover-the-loaded-open-set',file:'lists.js',from:'counter.textContent = fmt(count);',to:'counter.textContent = fmt(page?.issues?.length || 0);',failure:'Open194'},
 {name:'open-set-caps-at-four-reads',file:'issue-data.js',from:'const openIssueLimit = 200;',to:'const openIssueLimit = 250;',failure:'Open194'},
 {name:'cursor-refresh-discards-obsolete-snapshot',file:'lists.js',from:'skipped = started !== generation && !skipped;',to:'skipped = false;',failure:'an obsolete cursor snapshot painted between events'},
 {name:'table-arrow-stays-with-the-scroller',file:'app.js',from:'  if (event.target.closest(".scroll")) return;',to:'',failure:'true'},
 {name:'resume-reason-does-not-imply-a-patch',file:'list-filter.js',from:'run.assist_detail === "patched and resumed, passed"',to:'run.display_reason === "resumed; not evidence"',failure:'Resumed: passed, but not evidence'},
 {name:'live-keeps-the-priority-menu',file:'lists.js',from:'  priority?.paint(query, page?.counts?.priorities);',to:'  priority?.paint(query, page?.counts?.priorities); priority?.close();',failure:'open: true'},
 {name:'phone-scroll-stays-in-the-card',file:'issues.css',from:'.scroll { overflow-x: auto; }',to:'.scroll { overflow-x: visible; }',failure:'auto'},
]);
if(runsDirectly(import.meta.url))await runSelectedControls(controls);

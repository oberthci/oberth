import {runSelectedControls,runsDirectly} from './removal-controls.mjs';

const guard='if (request.aborted || signal.aborted) return;';
export const controls=[
 {only:'list-rows',name:'obsolete-query',file:'lists.js',from:guard,to:'if (signal.aborted) return;',
  failure:'late issue response replaced the newer query'},
 {only:'list-rows',name:'obsolete-run-query',file:'lists.js',from:guard,to:'if (kind !== "runs" && request.aborted || signal.aborted) return;',
  failure:'late run response replaced the newer query'},
 {only:'list-rows',name:'typing-pause',file:'lists.js',from:'refresh(view, false, true); }, 180);',to:'refresh(view, false, true); }, 0);',
  failure:'issues ten letters made'},
 {only:'design-web',name:'obsolete-event',file:'lists.js',from:'skipped = started !== generation && !skipped;',to:'skipped = false;',
  failure:'an obsolete cursor snapshot painted between events'},
 {only:'list-rows',name:'obsolete-run-event',file:'lists.js',from:'  invalidate();',
  to:'  if (false) invalidate();',failure:'a Runs snapshot made obsolete by a live event painted'},
 {only:'list-rows',name:'steady-events',file:'lists.js',from:'skipped = started !== generation && !skipped;',to:'skipped = started !== generation;',
  failure:'steady events kept the Runs filter from painting'},
 {only:'design-web',name:'failed-closed-rail',file:'lists.js',from:'  if (rail) rail.hidden = true;\n  return true;',to:'  return true;',
  failure:'Closed failure must clear the previous tab'},
 {only:'design-web',name:'closed-priority-none',file:'issue-data.js',from:'priorities.join(",") || "none"',
  to:'priorities.join(",") || "medium"',failure:'Closed with no priorities must zero its milestone counts'},
 {only:'design-web',name:'unknown-repo-copy',file:'lists.js',from:'page.emptyText || layout.empty',to:'layout.empty',
  failure:'unknown repository must be an ordinary empty list'},
 {only:'design-web',name:'priority-after-refusal',changes:[
  {file:'issues.js',from:'  view.prioritySaving = args.priority;',to:'  let refused = false;\n  view.prioritySaving = args.priority;'},
  {file:'issues.js',from:'  } catch (error) {\n   if (!signal.aborted) showError(error);',
   to:'  } catch (error) {\n   refused = true;\n   if (!signal.aborted) showError(error);'},
  {file:'issues.js',from:'   if (!signal.aborted) await refresh(view);',to:'   if (!signal.aborted && !refused) await refresh(view);'}
 ],failure:'refused priority reads the issue again timed out'},
 {only:'captures',name:'issue-state-word',file:'issues.js',from:'const [, label] = issueStateBadge(view);',
  to:'const label = view === "in-progress" ? "Unexpected state" : issueStateBadge(view)[1];',failure:'issue detail uses the list state wording'},
];
if(runsDirectly(import.meta.url))await runSelectedControls(controls);

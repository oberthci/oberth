import {runUnitControls,runsDirectly} from './removal-controls.mjs';

export const controls=[
 {test:'issue-followup',name:'detail-aggregate-read',file:'issues.js',from:'  const issue = await readWorkspaceIssue(id, signal);',to:'  const issue = await readWorkspaceIssue(id, signal); await readIssuePage({limit: 1}, signal, true);',failure:'detail uses milestone context from the issue without an aggregate read'},
 {test:'issue-followup',name:'dead-helper',file:'upstreams.js',from:'"use strict";',to:'"use strict"; function hasViewFilters() {}',failure:'unused upstream helper functions have no surviving definitions'},
];
if(runsDirectly(import.meta.url))await runUnitControls(controls);

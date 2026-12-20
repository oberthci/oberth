import {runUnitControls,runsDirectly} from './removal-controls.mjs';

export const controlRoot=new URL('./',import.meta.url);
export const controls=[
 {test:'workspace-fixture',name:'disjoint-views',file:'workspace-fixture.mjs',from:'const view = classify(issue);',to:"const view='backlog';",failure:'workspace and title fixtures derive disjoint view counts from their evidence'},
 {test:'workspace-fixture',name:'summary-refresh',file:'workspace-fixture.mjs',from:'  refreshFixtureCounts(data);',to:'',failure:'fixture API recomputes page, parent, detail and unassigned counts after evidence changes'},
];
if(runsDirectly(import.meta.url))await runUnitControls(controls,controlRoot);

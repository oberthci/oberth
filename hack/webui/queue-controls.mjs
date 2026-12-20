import {runUnitControls,runsDirectly} from './removal-controls.mjs';

export const controlRoot=new URL('./',import.meta.url);
export const controls=[
 {test:'check',name:'swallowed-failure',file:'check.mjs',from:'failures.push({name,message:error?.message||String(error),stack:error?.stack});',to:'',failure:'all failed lanes are printed once even when the main lane fails',says:'a failing lane must keep the exit nonzero'},
 {test:'check',name:'audit-union',file:'check.mjs',from:'requests.push(...owned.requests);',to:'',failure:'isolated lanes retain the existing cumulative read-only audit',says:'late mutations from issueTabs reach the audit'},
];
if(runsDirectly(import.meta.url))await runUnitControls(controls,controlRoot);

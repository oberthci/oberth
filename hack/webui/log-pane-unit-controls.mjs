import {readFile,writeFile,mkdir,copyFile} from 'node:fs/promises';
import {resolve} from 'node:path';
import assert from 'node:assert/strict';
import {applyTarget,eachControl,nodeTest,runsDirectly,testFailed,uiRoot} from './removal-controls.mjs';

const failure='missing attempt logs explain the wait, wake on changes, and stop only without a Pod after completion';
export const controls=[
 {name:'ended-run-log-copy',file:'log.js',from:'ended ? copy.unstoredAttemptLog : copy.waitingAttemptLog',to:'copy.waitingAttemptLog',failure},
 {name:'missing-explanation',file:'log.js',from:'regions.status.replaceChildren(empty(message)); regions.update?.({meta: {reason: message[0]}});',to:'',failure},
 {name:'terminal-no-pod-stop',file:'log.js',from:'if (absent) return;',to:'',failure},
 {name:'missing-log-wake',file:'log.js',from:'await waitLogRetry(view, error.retry || 5000, signal); continue;',to:'await waitRetry(error.retry || 5000, signal); continue;',failure},
 {name:'archive-selector-retention',file:'log.js',from:'step?.logs?.some(log => args.node_id === undefined || log.node_id === args.node_id)',to:'step?.logs?.some(log => log.pod_name && (args.node_id === undefined || log.node_id === args.node_id))',failure},
];
if(runsDirectly(import.meta.url)){
const source=new URL('log.js',uiRoot),original=await readFile(source,'utf8');
const root=resolve(process.env.OBERTH_UI_ARTIFACTS||'.cache/webui','log-pane-unit-controls');
await eachControl(controls,async control=>{
 const {name}=control,lane=resolve(root,name),tests=resolve(lane,'hack/webui'),ui=resolve(lane,'internal/api/ui');
 await mkdir(tests,{recursive:true});await mkdir(ui,{recursive:true});
 await copyFile(new URL('./log-pane-unit.mjs',import.meta.url),resolve(tests,'log-pane-unit.mjs'));
 await copyFile(new URL('app.js',uiRoot),resolve(ui,'app.js'));
 await writeFile(resolve(ui,'log.js'),applyTarget(original,control,name));
 const result=nodeTest(resolve(tests,'log-pane-unit.mjs'));
 await writeFile(resolve(lane,'check.log'),result.output);
 assert.equal(result.status,1,'control survived '+name);
 assert.ok(testFailed(result.output,control.failure),'deciding test '+name);
 assert.equal(await readFile(source,'utf8'),original,'source unchanged');
 console.log('Removal control passed: '+name);
});
}

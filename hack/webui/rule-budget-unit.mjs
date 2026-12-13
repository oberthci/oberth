import {readFile} from 'node:fs/promises';
import {execFileSync,spawnSync} from 'node:child_process';
import assert from 'node:assert/strict';
import {test} from 'node:test';

const wrapper=await readFile(new URL('../ui-check.sh',import.meta.url),'utf8');
test('G12 browser wrapper enforces elapsed time before reporting success',()=>{
 assert.match(wrapper,/source hack\/webui\/suite-budget\.sh/);
 assert.match(wrapper,/ui_browser_budget "\$\(\(SECONDS-ui_browser_started\)\)"/);
 assert.ok(wrapper.indexOf('ui_browser_budget "')<wrapper.indexOf("printf 'ui-browser: PASS"));
 assert.match(wrapper,/timeout --signal=KILL/);
});
test('G12 a fake elapsed clock rejects the 600-720s gap without waiting',async()=>{
 const source=await readFile(new URL('./suite-budget.sh',import.meta.url),'utf8');
 for(const seconds of [0,599,600])execFileSync('bash',['-c',source+'\nui_browser_budget "$1"','fixture',String(seconds)]);
 for(const seconds of [601,650,719,720]){
  const result=spawnSync('bash',['-c',source+'\nui_browser_budget "$1"','fixture',String(seconds)],{encoding:'utf8'});
  assert.equal(result.status,1);assert.match(result.stderr,/600s budget/);
 }
});

test('matrix records a fake 120-second elapsed time without a per-check budget',async()=>{
 const {default:vm}=await import('node:vm');
 const source=await readFile(new URL('./rule-checks.mjs',import.meta.url),'utf8');
 const writes=[],logs=[];let tick=0;
 const client={artifacts:'/fixture',cdp:async()=>({identifier:'fixture'}),loaded:async()=>{},evaluate:async()=>{}};
 const context={ruleViews:[],ruleFixtures:async()=>true,performance:{now:()=>tick++*120000},
  writeFile:async(path,text)=>writes.push(JSON.parse(text)),check:assert.ok,step:text=>logs.push(text),console:{log:()=>assert.fail('matrix diagnostics must use scoped progress')}};
 vm.createContext(context);vm.runInContext(source.slice(source.indexOf('export async function ruleChecks')).replace('export ',''),context);
 await assert.doesNotReject(context.ruleChecks(client));
 assert.equal(writes[0].seconds,120);assert.match(logs[0],/120\.00s/);
});

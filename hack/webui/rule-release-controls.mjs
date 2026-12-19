import assert from 'node:assert/strict';
import {readFile,writeFile} from 'node:fs/promises';
import vm from 'node:vm';
import {test} from 'node:test';
import {launch,check,deadline} from './cdp.mjs';
import {ruleGeometry} from './rule-geometry.mjs';
import {ruleCoverage,ruleFailures} from './rule-assertions.mjs';
import {ruleFixtures} from './rule-fixtures.mjs';
import {destinationCount} from './rule-counts.mjs';
import {headerLabel} from './header-labels.mjs';
import {measureRuleLayout} from './rule-layout.mjs';
import {runsDirectly} from './removal-controls.mjs';

// The control injects a clipped Sign out button at run time; it has no source target.
export const controls=[{name:'matrix measures the long release after a real status poll resets it',inject:'clipped Sign out button',run:async()=>{
 const source=await readFile(new URL('./rule-checks.mjs',import.meta.url),'utf8');
 const client=await launch(),evaluate=client.evaluate;let polled,written;
 client.evaluate=async expression=>{
  if(expression.includes('const closed=')){
   polled=await deadline('forced status poll',()=>evaluate(`(async()=>{
   connection.reading?.abort();connection.reading=null;
   const label=document.querySelector('#server .ver');label.textContent='poll pending';
   const ready=new Promise(resolve=>{const observer=new MutationObserver(()=>{if(label.textContent==='poll pending')return;observer.disconnect();resolve();});observer.observe(label,{childList:true,subtree:true,characterData:true});});
   readStatus();await ready;return label.textContent;
  })()`));
   assert.ok(!(await measureRuleLayout(client)).failures.some(f=>f.rule==='G10'&&f.text==='Sign out'));
   await evaluate(`document.querySelector('#signout').style.cssText='width:1px;min-width:0;padding:0;overflow:hidden'`);
  }
  return evaluate(expression);
 };
 try {
  const context={ruleViews:[['/runs?view=all','.runs']],ruleWidths:[1000],ruleFonts:[['Nimbus Sans','Noto Mono']],ruleGutters:[15],ruleThemes:['dark'],
   ruleFixtures,ruleGeometry,ruleCoverage,ruleFailures,destinationCount,headerLabel,performance,step:()=>{},check,console:{log(){}},
   writeFile:async(path,text)=>{written=JSON.parse(text);await writeFile(path,text);}};
  vm.createContext(context);vm.runInContext(source.slice(source.indexOf('export async function ruleChecks')).replace('export ',''),context);
  try {await context.ruleChecks(client);}catch(error){assert.match(error.message,/^UI rules:/,'only owned UI-rule failures may remain');}
  assert.notEqual(polled,'v0.30.100-rc.12','the real server must reset the fixture before measurement');
  assert.equal(written.results.length,1);
  assert.ok(written.results[0].failures.some(f=>f.rule==='G10'&&f.text==='Sign out'),'the long-label regression must still be measured');
  assert.equal(written.results[0].release,'v0.30.100-rc.12');
  assert.ok(!(await measureRuleLayout(client)).failures.some(f=>f.rule==='G10'&&f.text==='Sign out'),'restoring the served page clears the injected clipping');
 } finally {await client.close();}
}}];
if(runsDirectly(import.meta.url))for(const control of controls)await test(control.name,control.run);

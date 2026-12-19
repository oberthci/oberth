import {readFile} from 'node:fs/promises';
import vm from 'node:vm';
import assert from 'node:assert/strict';
import {test} from 'node:test';
const source=(await readFile(new URL('./removal-controls.mjs',import.meta.url),'utf8')).split('export async function runSelectedControls')[1];
async function run(names=[],failure=false,extra=[]) {
 const calls=[],env={UIDETAIL_CASE:'original',OBERTH_UI_FONT_SET:'outer'},box={process:{argv:['node','controls',...names],env},runControls:async(only,controls,results=[])=>{
  results.push(...controls);
  calls.push({only,names:Array.from(results,c=>c.name),fixture:env.UIDETAIL_CASE,font:env.OBERTH_UI_FONT_SET});if(failure)throw Error('refused');
 }};
 vm.createContext(box);vm.runInContext('async function runSelectedControls'+source,box);
 const controls=[{only:'issue-tabs',name:'facts',case:'facts'},{only:'run-views',name:'list'},{only:'narrow-viewport',name:'font',env:{OBERTH_UI_FONT_SET:'nimbus'}},...extra];
 try {await box.runSelectedControls(controls);} finally {assert.deepEqual(env,{UIDETAIL_CASE:'original',OBERTH_UI_FONT_SET:'outer'});}
 return calls;
}
test('removal controls retain each lane and its fixture without leaking the fixture',async()=>{
 assert.deepEqual(await run(),[
  {only:'issue-tabs',names:['facts'],fixture:'facts',font:'outer'},
  {only:'run-views',names:['list'],fixture:undefined,font:'outer'},
  {only:'narrow-viewport',names:['font'],fixture:undefined,font:'nimbus'},
 ]);
});
test('control selection accepts exact names and keeps definition order',async()=>{
 assert.deepEqual((await run(['list','facts'])).map(c=>c.names[0]),['facts','list']);
 assert.deepEqual((await run(['list'])).map(c=>c.only),['run-views']);assert.deepEqual(await run(['absent']),[]);
});
test('a rejected control restores the incoming fixture selection',async()=>{
 await assert.rejects(run([],true),/refused/);
 await assert.rejects(run(['font'],true),/refused/);
});

test('the last results file for each lane retains all its selected controls',async()=>{
 const calls=await run(['facts','list','tabs'],false,[{only:'issue-tabs',name:'tabs'}]);
 assert.deepEqual(calls.map(c=>c.names),[['facts'],['list'],['facts','tabs']]);
});

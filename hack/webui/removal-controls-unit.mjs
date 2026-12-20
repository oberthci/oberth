import {readFile} from 'node:fs/promises';
import vm from 'node:vm';
import assert from 'node:assert/strict';
import {test} from 'node:test';
const text=await readFile(new URL('./removal-controls.mjs',import.meta.url),'utf8');
const part=name=>{const start=text.indexOf('async function '+name+'(');return text.slice(start,text.indexOf('\n}\n',start)+3);};
const source=part('eachControl')+part('runSelectedControls');
async function run(names=[],failure='',extra=[]) {
 const calls=[],red=[],env={UIDETAIL_CASE:'original',OBERTH_UI_FONT_SET:'outer'},box={console:{error:line=>red.push(line)},process:{argv:['node','controls',...names],env},runControls:async(only,controls,results=[])=>{
  results.push(...controls);
  calls.push({only,names:Array.from(results,c=>c.name),fixture:env.UIDETAIL_CASE,font:env.OBERTH_UI_FONT_SET});if(failure.includes(controls[0].name))throw Error('refused');
 }};
 vm.createContext(box);vm.runInContext(source,box);
 const controls=[{only:'issue-tabs',name:'facts',case:'facts'},{only:'run-views',name:'list'},{only:'narrow-viewport',name:'font',env:{OBERTH_UI_FONT_SET:'nimbus'}},...extra];
 try {await box.runSelectedControls(controls);} finally {assert.deepEqual(env,{UIDETAIL_CASE:'original',OBERTH_UI_FONT_SET:'outer'});}
 calls.red=red;calls.exitCode=box.process.exitCode;
 return calls;
}
test('removal controls retain each lane and its fixture without leaking the fixture',async()=>{
 assert.deepEqual([...await run()],[
  {only:'issue-tabs',names:['facts'],fixture:'facts',font:'outer'},
  {only:'run-views',names:['list'],fixture:undefined,font:'outer'},
  {only:'narrow-viewport',names:['font'],fixture:undefined,font:'nimbus'},
 ]);
});
test('control selection accepts exact names and keeps definition order',async()=>{
 assert.deepEqual((await run(['list','facts'])).map(c=>c.names[0]),['facts','list']);
 assert.deepEqual((await run(['list'])).map(c=>c.only),['run-views']);assert.deepEqual([...await run(['absent'])],[]);
});
test('a red control is reported, the rest still run and the file fails',async()=>{
 const calls=await run([],'facts font');
 assert.deepEqual(calls.map(c=>c.only),['issue-tabs','run-views','narrow-viewport']);
 assert.deepEqual(calls.red,['Removal control RED: facts: refused','Removal control RED: font: refused']);
 assert.equal(calls.exitCode,1);assert.equal((await run()).exitCode,undefined);
});

test('the last results file for each lane retains all its selected controls',async()=>{
 const calls=await run(['facts','list','tabs'],'',[{only:'issue-tabs',name:'tabs'}]);
 assert.deepEqual(calls.map(c=>c.names),[['facts'],['list'],['facts','tabs']]);
});

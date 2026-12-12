import {readFile} from 'node:fs/promises';
import vm from 'node:vm';
import assert from 'node:assert/strict';
import {test} from 'node:test';
const source=(await readFile(new URL('./removal-controls.mjs',import.meta.url),'utf8')).split('export async function runSelectedControls')[1];
async function run(names=[],failure=false) {
 const calls=[],env={UIDETAIL_CASE:'original'},box={process:{argv:['node','controls',...names],env},runControls:async(only,controls)=>{
  calls.push({only,names:Array.from(controls,c=>c.name),fixture:env.UIDETAIL_CASE});if(failure)throw Error('refused');
 }};
 vm.createContext(box);vm.runInContext('async function runSelectedControls'+source,box);
 const controls=[{only:'issue-tabs',name:'facts',case:'facts'},{only:'run-views',name:'list'}];
 try {await box.runSelectedControls(controls);} finally {assert.equal(env.UIDETAIL_CASE,'original');}
 return calls;
}
test('removal controls retain each lane and its fixture without leaking the fixture',async()=>{
 assert.deepEqual(await run(),[{only:'issue-tabs',names:['facts'],fixture:'facts'},{only:'run-views',names:['list'],fixture:undefined}]);
});
test('control selection accepts exact names and keeps definition order',async()=>{
 assert.deepEqual((await run(['list','facts'])).map(c=>c.names[0]),['facts','list']);
 assert.deepEqual((await run(['list'])).map(c=>c.only),['run-views']);assert.deepEqual(await run(['absent']),[]);
});
test('a rejected control restores the incoming fixture selection',async()=>{
 await assert.rejects(run([],true),/refused/);
});

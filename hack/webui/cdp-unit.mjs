import assert from 'node:assert/strict';
import {test} from 'node:test';
import {closeBrowser} from './cdp.mjs';

const browser=kill=>({exitCode:null,signalCode:null,kill:kill||(()=>true)});

test('owned browser shutdown needs no DevTools acknowledgment',async t=>{
 t.mock.timers.enable({apis:['setTimeout']});
 for(const outcome of [[0,null],[137,null],[null,'SIGKILL']]){
  const signals=[];let exit;
  const exited=new Promise(resolve=>{exit=resolve;});
  const closing=closeBrowser(browser(signal=>{signals.push(signal);exit(outcome);return true;}),exited).then(()=>true,()=>false);
  await new Promise(setImmediate);t.mock.timers.tick(5000);
  assert.equal(await closing,true);assert.deepEqual(signals,['SIGKILL']);
 }
});

test('an ignored termination request keeps the five-second deadline',async t=>{
 t.mock.timers.enable({apis:['setTimeout']});
 let done=false;
 const result=closeBrowser(browser(),new Promise(()=>{})).then(()=>{done=true;return null;},error=>error);
 await new Promise(setImmediate);
 assert.equal(done,false);
 t.mock.timers.tick(5000);
 assert.match((await result)?.message||'',/close browser timed out/);
});

test('shutdown refuses crashes, failed signals and a process already exited',async()=>{
 for(const exit of [[1,null],[null,'SIGSEGV'],[null,'SIGTERM']])await assert.rejects(closeBrowser(browser(),Promise.resolve(exit)),/browser exited/);
 await assert.rejects(closeBrowser(browser(()=>false),new Promise(()=>{})),/did not accept termination/);
 await assert.rejects(closeBrowser({exitCode:0,signalCode:null},Promise.resolve([0,null])),/before shutdown/);
});

test('shutdown preserves a signal error',async()=>{
 await assert.rejects(closeBrowser(browser(()=>{throw new Error('signal refused');}),new Promise(()=>{})),/signal refused/);
});

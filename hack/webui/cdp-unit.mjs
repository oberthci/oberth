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

test('concurrent lane deadlines restore their own steps and retain both watchdog labels',async()=>{
 const {withStepScope,step,deadline}=await import('./cdp.mjs');
 const {mkdtemp,readFile,rm}=await import('node:fs/promises');
 const {tmpdir}=await import('node:os');
 const {join}=await import('node:path');
 const root=await mkdtemp(join(tmpdir(),'ui-steps-')),previous=process.env.OBERTH_UI_STEP_FILE;
 process.env.OBERTH_UI_STEP_FILE=join(root,'step');
 let releaseA,releaseB;
 const gateA=new Promise(resolve=>{releaseA=resolve;}),gateB=new Promise(resolve=>{releaseB=resolve;});
 const read=()=>readFile(process.env.OBERTH_UI_STEP_FILE,'utf8');
 try {
  const a=withStepScope('alpha',async()=>{
   step('alpha before');await gateA;
   await deadline('alpha inner',async()=>{assert.match(await read(),/alpha: alpha inner/);});
   assert.match(await read(),/alpha: alpha before/);
   throw new Error('alpha fault');
  });
  const failed=a.catch(error=>error);
  const b=withStepScope('beta',async()=>{step('beta waiting');await gateB;});
  assert.match(await read(),/alpha: alpha before.*beta: beta waiting/);
  releaseA();assert.equal((await failed).message,'alpha fault');
  assert.equal(await read(),'beta: beta waiting');
  releaseB();await b;assert.doesNotMatch(await read(),/alpha:|beta:/);
 } finally {
  releaseA();releaseB();
  if(previous===undefined)delete process.env.OBERTH_UI_STEP_FILE;else process.env.OBERTH_UI_STEP_FILE=previous;
  await rm(root,{recursive:true});
 }
});


test('browser event audits retain the original exceptions and per-client origin predicates',async()=>{
 const {assertBrowserEvents}=await import('./cdp.mjs');
 const request=url=>({method:'Network.requestWillBeSent',params:{request:{url}}});
 assert.deepEqual(assertBrowserEvents([request('http://one.example/path'),request('data:text/plain,ok')],'http://one.example'),{errors:[],origins:[]});
 assert.throws(()=>assertBrowserEvents([request('http://two.example/path')],'http://one.example'),/external page request/);
 assert.throws(()=>assertBrowserEvents([{method:'Runtime.exceptionThrown'}],'http://one.example'),/script exceptions/);
});

import assert from 'node:assert/strict';
import {test} from 'node:test';
import {closeBrowser} from './cdp.mjs';

test('only an explicit null deadline uses the outer browser step limit',async t=>{
 const {deadline}=await import('./cdp.mjs');
 t.mock.timers.enable({apis:['setTimeout']});
 let release,done=false;
 const pending=deadline('step-bounded read',()=>new Promise(resolve=>{release=resolve;}),null).then(()=>{done=true;});
 const ordinary=deadline('ordinary read',()=>new Promise(()=>{})).catch(error=>error);
 const custom=deadline('custom read',()=>new Promise(()=>{}),30000).catch(error=>error);
 t.mock.timers.tick(5000);await new Promise(setImmediate);
 assert.match((await ordinary).message,/ordinary read timed out/);assert.equal(done,false);
 t.mock.timers.tick(20000);await new Promise(setImmediate);assert.equal(done,false);
 release();await pending;assert.equal(done,true);
 t.mock.timers.tick(5000);assert.match((await custom).message,/custom read timed out/);
});

test('page loading preserves the default bound and forwards explicit step ownership',async t=>{
 const {readFile}=await import('node:fs/promises'),{default:vm}=await import('node:vm');
 const {deadline}=await import('./cdp.mjs');
 const source=await readFile(new URL('./cdp.mjs',import.meta.url),'utf8');
 const body=source.slice(source.indexOf('  async function loaded('),source.indexOf('  async function close(){'));
 const noop=()=>{};
 t.mock.timers.enable({apis:['setTimeout']});
 for(const {bound,paints,timeout} of [
  {bound:undefined,paints:true,timeout:null},
  {bound:undefined,paints:false,timeout:'wait for selector'},
  {bound:5000,paints:true,timeout:'navigate'},
  {bound:null,paints:true,timeout:null},
 ]){
  let commit,paint,done=false,failure;
  const calls=[],dumps=[],late=[];
  const loaded=vm.runInNewContext(body+'\nloaded',{
   deadline,check:assert.ok,diagnosticURL:()=>'/runs',fatal:new Promise(noop),
   setTimeout,clearTimeout,console:{error:line=>late.push(line)},
   loadDiagnostics:async({phase})=>{dumps.push(phase);return {phase};},
   nextEvent:async method=>calls.push(method),cdp:async method=>{
    calls.push(method);
    await new Promise(resolve=>{commit=resolve;});
    return {};
   },performance,events:[],requestTimes:new WeakMap(),origin:'http://fixture.example',fontSet:null,
   evaluate:()=>new Promise(resolve=>{paint=resolve;}),
  });
  const result=loaded('/runs?secret=fixture-secret','.row',bound).then(()=>{done=true;},error=>{failure=error;});
  t.mock.timers.tick(5000);
  await new Promise(setImmediate);
  assert.equal(Boolean(failure),bound===5000);
  // A default load reports its late document once and keeps waiting for it.
  const reported=bound===undefined?['ui-browser: no document after 5 s from /runs '+JSON.stringify({phase:'navigate'})]:[];
  t.mock.timers.tick(60000);
  await new Promise(setImmediate);
  assert.deepEqual(late,reported);
  assert.deepEqual(dumps.splice(0),bound===null?[]:['navigate']);
  commit();
  await new Promise(setImmediate);
  assert.equal(done,false);
  assert.deepEqual(calls,['Page.loadEventFired','Page.navigate']);
  if(paints&&bound!==null)paint();
  await new Promise(setImmediate);
  t.mock.timers.tick(5000);
  await new Promise(setImmediate);
  assert.equal(Boolean(failure),Boolean(timeout));
  paint?.();
  await result;
  assert.equal(done,!timeout);
  assert.deepEqual(late,reported);
  assert.deepEqual(dumps,timeout&&bound===undefined?[timeout]:[]);
  if(timeout)assert.equal(failure.message,'load /runs timed out '+JSON.stringify({phase:timeout}));
 }
});

test('a refused or interrupted navigation names its cause',async()=>{
 const {readFile}=await import('node:fs/promises'),{default:vm}=await import('node:vm');
 const {deadline}=await import('./cdp.mjs');
 const source=await readFile(new URL('./cdp.mjs',import.meta.url),'utf8');
 const body=source.slice(source.indexOf('  async function loaded('),source.indexOf('  async function close(){'));
 const load=(reply,fatal)=>vm.runInNewContext(body+'\nloaded',{
  deadline,check:assert.ok,diagnosticURL:()=>'/runs',loadDiagnostics:async()=>({}),fatal,setTimeout,clearTimeout,
  nextEvent:()=>new Promise(()=>{}),cdp:()=>reply,performance,events:[],requestTimes:new WeakMap(),origin:'http://fixture.example',
 })('/runs','.row');
 await assert.rejects(load(Promise.resolve({errorText:'net::ERR_CONNECTION_RESET'}),new Promise(()=>{})),/could not navigate to \/runs: net::ERR_CONNECTION_RESET/);
 await assert.rejects(load(new Promise(()=>{}),Promise.reject(new Error('unexpected beforeunload dialog'))),/unexpected beforeunload dialog/);
});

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

test('repository bar check awaits navigation beyond one second and catches synchronous navigation',async t=>{
 const {readFile}=await import('node:fs/promises'),{default:vm}=await import('node:vm');
 const source=await readFile(new URL('./repositories.mjs',import.meta.url),'utf8');
 const start=source.indexOf(' // A bar opens its own run'),end=source.indexOf("\n await client.cdp('Emulation.setDeviceMetricsOverride'",start);
 assert.ok(start>=0&&end>start,'repository navigation check found');
 const body=source.slice(start,end),expected='/runs/'+(0x7704).toString(16).padStart(32,'0')+'?upstreams=*';
 t.mock.timers.enable({apis:['setTimeout']});
 for(const immediate of [false,true]){
  const location={pathname:'/repos',search:'?view=all'};
  let notify,clicked=false,finished=false,failure;
  const navigate=()=>{location.pathname=expected.split('?')[0];location.search='?upstreams=*';notify?.();};
  const document={querySelector:()=>({click(){clicked=true;if(immediate)navigate();}})};
  const client={
   nextEvent:method=>{assert.equal(method,'Page.navigatedWithinDocument');return new Promise(resolve=>{notify=resolve;});},
   evaluate:async expression=>vm.runInNewContext(expression,{document,location,setTimeout}),
  };
  const {deadline}=await import('./cdp.mjs');
  const checking=vm.runInNewContext('(async()=>{'+body+'})()',{client,deadline,check:assert.ok}).then(()=>{finished=true;},error=>{finished=true;failure=error;});
  await new Promise(setImmediate);assert.equal(clicked,true);
  if(!immediate){
   t.mock.timers.tick(1000);await new Promise(setImmediate);
   assert.equal(finished,false,'navigation assertion ran before the navigation event');
   navigate();
  }
  await checking;assert.equal(failure,undefined);assert.equal(finished,true);
 }
});

test('holdRelease waits for the selected log beyond five seconds under the suite deadline',async t=>{
 const {readFile}=await import('node:fs/promises'),{default:vm}=await import('node:vm');
 const {deadline}=await import('./cdp.mjs');
 const source=await readFile(new URL('./cdp.mjs',import.meta.url),'utf8');
 const loader=source.slice(source.indexOf('  async function loaded('),source.indexOf('  async function close(){'));
 const scenario=await readFile(new URL('./hold-release.mjs',import.meta.url),'utf8');
 const start=scenario.indexOf("   await client.cdp('Emulation.setDeviceMetricsOverride'"),end=scenario.indexOf('   const before=',start);
 assert.ok(start>=0&&end>start,'holdRelease readiness check found');
 t.mock.timers.enable({apis:['setTimeout']});
 let pageReady,logReady,finished=false,failure;
 const page=new Promise(resolve=>{pageReady=resolve;}),log=new Promise(resolve=>{logReady=resolve;});
 const calls=[],client={cdp:async method=>calls.push(method)};
 client.loaded=vm.runInNewContext(loader+'\nloaded',{
  performance,events:[],deadline,check:assert.ok,diagnosticURL:()=>'/runs',fatal:new Promise(()=>{}),origin:'http://fixture.example',fontSet:null,
  nextEvent:method=>{assert.equal(method,'Page.loadEventFired');return page;},cdp:client.cdp,
  evaluate:async expression=>{
   if(expression.includes('new MutationObserver')){assert.ok(expression.includes('".log-line"'),'still requires selected log');return log;}
   return {};
  },
 });
 const pending=vm.runInNewContext('(async()=>{'+scenario.slice(start,end)+'})()',{client,width:320})
  .then(()=>{finished=true;},error=>{failure=error;});
 await new Promise(setImmediate);t.mock.timers.tick(6000);await new Promise(setImmediate);
 assert.equal(failure,undefined,'page load must use the suite deadline');assert.equal(finished,false);
 pageReady();await new Promise(setImmediate);t.mock.timers.tick(6000);await new Promise(setImmediate);
 assert.equal(failure,undefined,'log data must use the suite deadline');assert.equal(finished,false);
 logReady();await pending;assert.equal(finished,true);assert.equal(failure,undefined);
 assert.deepEqual(calls,['Emulation.setDeviceMetricsOverride','Page.navigate']);
});

test('holdRelease waits for the completed refresh under the suite deadline',async t=>{
 const {readFile}=await import('node:fs/promises'),{default:vm}=await import('node:vm');
 const {deadline}=await import('./cdp.mjs');
 const source=await readFile(new URL('./hold-release.mjs',import.meta.url),'utf8');
 const start=source.indexOf("   await deadline('UI Release refresh'"),end=source.indexOf('   const after=',start);
 assert.ok(start>=0&&end>start,'holdRelease refresh check found');
 t.mock.timers.enable({apis:['setTimeout']});
 let frame,finished=false,failure;
 const releaseCalls=[],screen={actionPending:true,reading:true,logStep:{status:'held'}};
 const client={evaluate:expression=>vm.runInNewContext(expression,{
  releaseCalls,screen,requestAnimationFrame:callback=>{frame=callback;},
 })};
 const pending=vm.runInNewContext('(async()=>{'+source.slice(start,end)+'})()',{client,deadline})
  .then(()=>{finished=true;},error=>{failure=error;});
 await new Promise(setImmediate);t.mock.timers.tick(10000);await new Promise(setImmediate);
 assert.equal(failure,undefined,'refresh must use the suite deadline');assert.equal(finished,false);
 releaseCalls.push({});frame();await new Promise(setImmediate);assert.equal(finished,false);
 screen.actionPending=false;frame();await new Promise(setImmediate);assert.equal(finished,false);
 screen.reading=false;frame();await new Promise(setImmediate);assert.equal(finished,false);
 screen.logStep.status='failed';frame();await pending;
 assert.equal(finished,true);assert.equal(failure,undefined);
});

test('a browser that exits before its first answer reports its exit and stderr',async()=>{
 const {mkdtemp,rm,writeFile}=await import('node:fs/promises'),{tmpdir}=await import('node:os');
 const {launch}=await import('./cdp.mjs');
 const directory=await mkdtemp(tmpdir()+'/cdp-unit-');
 const saved={binary:process.env.OBERTH_UI_BINARY,browser:process.env.CHROMIUM_BIN};
 try {
  process.env.OBERTH_UI_BINARY=directory+'/server';process.env.CHROMIUM_BIN=directory+'/browser';
  await writeFile(process.env.OBERTH_UI_BINARY,'#!/bin/sh\necho "Fixed examples at http://127.0.0.1:1/"\nexec sleep 60\n',{mode:0o700});
  await writeFile(process.env.CHROMIUM_BIN,'#!/bin/sh\necho "cannot open shared object file" >&2\nexit 127\n',{mode:0o700});
  await assert.rejects(launch({artifacts:directory+'/artifacts'}),/^Error: browser exited before listening: 127 cannot open shared object file$/);
 } finally {
  for(const [key,value] of [['OBERTH_UI_BINARY',saved.binary],['CHROMIUM_BIN',saved.browser]])if(value===undefined)delete process.env[key];else process.env[key]=value;
  await rm(directory,{recursive:true,force:true});
 }
});

import assert from 'node:assert/strict';
import {test} from 'node:test';
import {closeBrowser} from './cdp.mjs';

const browser=()=>({exitCode:null,signalCode:null});

test('clean process exit completes shutdown without a CDP response',async t=>{
 t.mock.timers.enable({apis:['setTimeout']});
 let exit,command;
 const exited=new Promise(resolve=>{exit=resolve;});
 const closing=closeBrowser(browser(),method=>{command=method;return new Promise(()=>{});},exited);
 exit([0,null]);
 const outcome=closing.then(()=>true,()=>false);
 await new Promise(setImmediate);
 t.mock.timers.tick(5000);
 assert.equal(await outcome,true);
 assert.equal(command,'Browser.close');
});

test('shutdown waits for process exit after a CDP response',async t=>{
 t.mock.timers.enable({apis:['setTimeout']});
 let done=false;
 const closing=closeBrowser(browser(),async()=>({}),new Promise(()=>{}));
 const result=closing.then(()=>{done=true;return null;},error=>error);
 await new Promise(setImmediate);
 assert.equal(done,false);
 t.mock.timers.tick(5000);
 assert.match((await result)?.message||'',/close browser timed out/);
});

test('shutdown refuses a crash or a process that already exited',async()=>{
 for(const exit of [[1,null],[null,'SIGSEGV']])await assert.rejects(closeBrowser(browser(),()=>new Promise(()=>{}),Promise.resolve(exit)),/browser exited/);
 await assert.rejects(closeBrowser({exitCode:0,signalCode:null},async()=>({}),Promise.resolve([0,null])),/before shutdown/);
});

test('shutdown preserves a protocol error',async()=>{
 await assert.rejects(closeBrowser(browser(),async()=>{throw new Error('protocol refusal');},new Promise(()=>{})),/protocol refusal/);
});

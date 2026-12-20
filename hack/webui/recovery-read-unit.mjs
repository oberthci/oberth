import {readFile} from 'node:fs/promises';
import vm from 'node:vm';
import assert from 'node:assert/strict';
import {test} from 'node:test';
const app=await readFile(new URL('../../internal/api/ui/app.js',import.meta.url),'utf8');
const pageRead=await readFile(new URL('../../internal/api/ui/page-read.js',import.meta.url),'utf8');
function context() {
 const box={AbortController,AbortSignal,location:{search:""},document:{hidden:false,addEventListener(){},querySelectorAll(){return [];}},performance:{now:()=>40000},server:{dataset:{}},connection:{failures:0,since:0},unreachableAfter:30000,topbar:{hidden:false},paintServer(){},reconnecting(){},readStatus(){box.statusReads++;box.reached(true);},statusReads:0,trouble:()=>true};
 vm.createContext(box);
 vm.runInContext(pageRead,box);
 vm.runInContext(app.slice(app.indexOf('function updateReloadLinks('),app.indexOf('function waitRetry(')),box);
 vm.runInContext(app.slice(app.indexOf('function reached('),app.indexOf('// One Reconnecting notice')),box);
 box.fitTabs=()=>{};box.armPageClock=()=>{};box.main={};return box;
}
test('recovery re-reads the current empty or previously painted screen exactly once without an event',async()=>{
 for(const state of ['reconnecting','unreachable']) for(const succeeded of [false,true]) {
  const box=context();let reads=0;
  box.screen={controller:new AbortController(),readSucceeded:succeeded,read:async()=>{reads++;box.reached(true);}};
  box.server.dataset.state=state;
  box.reached(true);await box.screen.reading;
  assert.equal(reads,1,`${state}: recovery must re-read the screen once`);
  assert.equal(box.statusReads,1,'status response must not start a recovery loop');
  box.reached(true);await Promise.resolve();assert.equal(reads,1,'normal answers must not poll the page');
 }
});
test('failures, absent screens and aborted screens do not read',async()=>{
 const box=context();let reads=0;
 box.screen={controller:new AbortController(),read:async()=>{reads++;}};
 box.reached(false);box.reached(false);assert.equal(reads,0);
 box.screen.controller.abort();box.reached(true);await box.screen.reading;assert.equal(reads,0);
 box.screen=null;box.server.dataset.state='unreachable';box.reached(true);assert.equal(reads,0);
 box.screen={controller:new AbortController()};box.server.dataset.state='reconnecting';box.reached(true);assert.equal(box.screen.reading,undefined,'a route still preparing its screen must not read');
});
test('recovery during an in-flight read schedules only one follow-up read',async()=>{
 const box=context();let reads=0,release;
 box.screen={controller:new AbortController(),read:async()=>{reads++;if(reads===1)await new Promise(resolve=>{release=resolve;});box.reached(true);}};
 const reading=box.refresh(box.screen);box.server.dataset.state='reconnecting';
 box.reached(true);box.reached(true);release();await reading;
 assert.equal(reads,2,'one in-flight read plus one recovery read');
});

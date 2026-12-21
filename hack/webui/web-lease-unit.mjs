import {readFile} from 'node:fs/promises';
import {webcrypto} from 'node:crypto';
import vm from 'node:vm';
import assert from 'node:assert/strict';
import {test} from 'node:test';

const app=await readFile(new URL('../../internal/api/ui/app.js',import.meta.url),'utf8');
function context() {
 const requests=[],listeners={},node={dataset:{},content:'fixture'},random=[];
 const box={
  crypto:{getRandomValues(bytes){random.push(bytes.byteLength);return webcrypto.getRandomValues(bytes);}},
  document:{querySelector:()=>node,documentElement:{dataset:{}}},
  window:{addEventListener(name,handler){listeners[name]=handler;}},
  localStorage:{getItem:()=> 'fixture-token'},
  fetch:async(path,options)=>{
   requests.push({path,...options});
   return {ok:true,status:200,headers:new Headers({'Oberth-Agent-Lease-Id':'fixture-lease'}),json:async()=>({result:{structuredContent:{}}})};
  },
 };
 assert.equal(box.crypto.randomUUID,undefined,'plain HTTP has no randomUUID');
 vm.createContext(box);
 vm.runInContext(app.slice(0,app.indexOf('signin.querySelector("form")')),box);
 return {box,requests,listeners,random};
}

test('plain HTTP books REST, MCP and event reads and closes the same page lease without randomUUID',async()=>{
 const {box,requests,listeners,random}=context();
 await box.exchange('/api/runs',{observe(){}});
 box.reached=()=>{};
 await box.call('run_list',{});
 await box.call('events_wait',{});
 const lease=requests[0].headers['Oberth-Command-Lease'];
 assert.match(lease||'',/^book [a-zA-Z0-9_-]{16,64}$/,'every context sends a valid lease header');
 for(const request of requests) {
  assert.equal(request.headers['Oberth-Command-Lease'],lease);
  assert.equal(request.headers['Oberth-Command-Vendor'],'web');
  assert.equal(request.headers.Authorization,'Bearer fixture-token');
 }
 assert.deepEqual(random,[16],'one random page identifier is reused for every request');
 listeners.pagehide();
 const end=requests.at(-1);
 assert.equal(end.path,'/api/agent-command/end');
 assert.equal(end.headers['Oberth-Command-Lease'],lease.replace('book ','end '));
 assert.equal(end.headers['Oberth-Command-Vendor'],'web');
 assert.equal(end.keepalive,true);
 assert.equal(end.credentials,'same-origin');
 const count=requests.length;listeners.pagehide();assert.equal(requests.length,count,'the page ends its lease once');
});

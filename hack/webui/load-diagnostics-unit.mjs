import assert from 'node:assert/strict';
import {test} from 'node:test';
import vm from 'node:vm';
import * as diagnostics from './load-diagnostics.mjs';

const origin='http://127.0.0.1:1234', secret='fixture-secret';

test('load dump keeps bounded timing and state without request or page content',async()=>{
 const events=[],requestTimes=new WeakMap();
 function request(requestId,type,url,at){
  const event={method:'Network.requestWillBeSent',params:{requestId,type,timestamp:10,request:{
   url,headers:{Authorization:secret,Cookie:secret},postData:secret,
  }}};
  events.push(event);requestTimes.set(event,at);
 }
 request('doc','Document',origin+'/runs?token='+secret,100);
 events.push({method:'Network.responseReceived',params:{requestId:'doc',timestamp:10.1,response:{status:200,headers:{'Set-Cookie':secret}}}});
 events.push({method:'Network.loadingFinished',params:{requestId:'doc'}});
 request('redirect','Script',origin+'/assets/page-read.js',150);
 request('redirect','Script',origin+'/assets/app.js?v='+secret,200);
 request('closed','XHR',origin+'/api/repos',300);
 events.push({method:'Network.loadingFailed',params:{requestId:'closed'}});
 for(let i=0;i<30;i++)request('read'+i,'Fetch',origin+'/api/runs/'+secret+'/containerlog/stream?auth='+secret,400+i);
 request('external','Fetch','https://'+secret+'.example/'+secret,499);
 request('opaque','Fetch','not a URL '+secret,500);
 let snapshots=0;
 const snapshot=async expression=>{
  snapshots++;
  const element={childElementCount:0,textContent:secret};
  return vm.runInNewContext(expression,{
   document:{readyState:'complete',cookie:secret,querySelector:selector=>selector==='main'||selector==='#notice'?element:null},
   location:{href:origin+'/runs/'+secret+'?token='+secret+'#'+secret},
   route(){},copy:{},performance:{timeOrigin:1234,now:()=>55,getEntriesByType:type=>type==='paint'?
    [{name:'first-paint',startTime:33},{name:'first-contentful-paint',startTime:44}]:
    [{name:secret,startTime:0,requestStart:1,responseStart:5,responseEnd:6,domInteractive:20,loadEventEnd:30}]},
  });
 };
 const dump=await diagnostics.loadDiagnostics({
  snapshot,events,requestTimes,origin,selector:'.row',phase:'wait for selector',started:0,now:5000,
  loopStart:performance.eventLoopUtilization(),
 });
 assert.equal(snapshots,1);
 assert.equal(dump.elapsedMS,5000);
 assert.deepEqual(dump.document,{requestMS:100,responseMS:100,status:200});
 assert.equal(dump.pendingCount,33);
 assert.equal(dump.pending.length,12);
 assert.deepEqual(dump.pending[0],{type:'Script',url:origin+'/assets/app.js',ageMS:4800});
 assert.deepEqual(dump.pending[1],{type:'Fetch',url:origin+'/api/runs/:id/containerlog/stream',ageMS:4600});
 assert.equal(dump.page.url,origin+'/runs/:id');
 assert.equal(dump.page.ready,'complete');
 assert.equal(dump.page.appScript,true);
 assert.equal(dump.page.mainChildren,0);
 assert.equal(dump.page.matched,false);
 assert.equal(dump.page.firstPaintMS,33);
 assert.equal(dump.page.firstContentfulPaintMS,44);
 assert.equal(dump.page.navigation.responseStart,5);
 assert.equal(dump.page.navigation.timeOrigin,1234);
 assert.equal(dump.host.load.length,3);
 assert.ok(dump.host.cpus>=1);
 const output=JSON.stringify(dump);
 assert.ok(output.length<2500);
 assert.doesNotMatch(output,/fixture-secret|token|cookie|authorization|\/api\/repos/i);
 assert.equal(diagnostics.diagnosticURL(origin,'https://'+secret+'.example/'),'[external]');
});

test('step CPU pressure reads the unified cgroup without substituting host pressure',()=>{
 const files={
  '/proc/self/cgroup':'2:cpu:/legacy\n0::/work/browser\n',
  '/sys/fs/cgroup/work/browser/cpu.pressure':'some avg10=2.31 avg60=0.49 avg300=0.16 total=28518\nfull avg10=1.47 avg60=0.30 avg300=0.07 total=8915\n',
 };
 const read=path=>{assert.ok(path in files);return files[path];};
 assert.deepEqual(diagnostics.cpuPressure(read),{
  some:{avg10:2.31,avg60:0.49,avg300:0.16,totalUS:28518},
  full:{avg10:1.47,avg60:0.30,avg300:0.07,totalUS:8915},
 });
 assert.equal(diagnostics.cpuPressure(()=>{throw Error(secret);}),null);
 assert.equal(diagnostics.cpuPressure(path=>path==='/proc/self/cgroup'?'0::/':secret),null);
});

test('unavailable page snapshot keeps the current URL and hides the evaluator error',async()=>{
 const events=[
  {method:'Page.frameNavigated',params:{frame:{id:'main',url:origin+'/status?x='+secret}}},
  {method:'Page.navigatedWithinDocument',params:{frameId:'main',url:origin+'/repos?x='+secret}},
  {method:'Page.frameNavigated',params:{frame:{id:'subframe',parentId:'main',url:origin+'/issues'}}},
  {method:'Page.navigatedWithinDocument',params:{frameId:'subframe',url:origin+'/runs'}},
 ];
 const dump=await diagnostics.loadDiagnostics({
  snapshot:async()=>{throw Error(secret);},events,firstEvent:events.length,
  requestTimes:new WeakMap(),origin,selector:'.row',phase:'navigate',started:0,now:5000,
  loopStart:performance.eventLoopUtilization(),
 });
 assert.deepEqual(dump.page,{url:origin+'/repos',snapshotError:'unavailable'});
});

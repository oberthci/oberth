import {readFileSync} from 'node:fs';
import {availableParallelism,loadavg} from 'node:os';

const routes=new Set(['runs','issues','repos','status','agents','tasks','pages','milestones','mcp']);
const assets=new Set([
 'app.css','app.js','issue-data.js','issue-views.js','issues.css','issues.js','list-filter.js',
 'lists.js','log.js','milestones.js','page-read.js','run-views.js','run.js','runs.css',
 'status-glossary.js','status.css','status.js','theme.js','upstreams.js',
]);

// Print fixture route shapes and known asset names. URLs can carry credentials
// and private identifiers in their path, userinfo, query or fragment.
export function diagnosticURL(origin,value) {
 if(value==='about:blank')return value;
 let url;
 try{url=new URL(value,origin);}catch{return '[external]';}
 if(url.origin!==origin)return '[external]';
 if(url.pathname==='/')return origin+'/';
 const [,first,second,id,action,last]=url.pathname.split('/');
 if(first==='assets'&&assets.has(second))return origin+'/assets/'+second;
 if(first==='api'&&second==='runs'&&id==='counts')return origin+'/api/runs/counts';
 if(first==='api'&&second==='events'&&id==='wait')return origin+'/api/events/wait';
 if(first==='api'&&second==='runs'&&id&&action==='containerlog'&&last==='stream')return origin+'/api/runs/:id/containerlog/stream';
 if(first==='api'&&routes.has(second))return origin+'/api/'+second+(id?'/:id':'');
 if(routes.has(first))return origin+'/'+first+(second?'/:id':'');
 return origin+'/[redacted]';
}

export function cpuPressure(read=path=>readFileSync(path,'utf8')) {
 try{
  const group=read('/proc/self/cgroup').split('\n').find(row=>row.startsWith('0::'))?.slice(3);
  if(!group?.startsWith('/'))return null;
  const lines=read('/sys/fs/cgroup'+group.replace(/\/$/,'')+'/cpu.pressure');
  const pressure={};
  for(const [,kind,avg10,avg60,avg300,total] of lines.matchAll(/^(some|full) avg10=(\d+\.\d+) avg60=(\d+\.\d+) avg300=(\d+\.\d+) total=(\d+)$/gm)){
   pressure[kind]={avg10:Number(avg10),avg60:Number(avg60),avg300:Number(avg300),totalUS:Number(total)};
  }
  return pressure.some?pressure:null;
 }catch{return null;}
}

export async function loadDiagnostics({snapshot,events,firstEvent,requestTimes,origin,selector,phase,started,now,loopStart}) {
 const host={load:loadavg(),cpus:availableParallelism(),cpuPressure:cpuPressure(),eventLoop:performance.eventLoopUtilization(loopStart)};
 const pending=new Map();
 let navigation,document=null;
 for(const event of events.slice(firstEvent)){
  const {method,params}=event;
  if(method==='Network.requestWillBeSent'){
   const at=requestTimes.get(event);
   pending.set(params.requestId,{type:params.type,url:diagnosticURL(origin,params.request.url),ageMS:Math.round(now-at)});
   if(params.type==='Document'){
    navigation=params;
    document={requestMS:Math.round(at-started),responseMS:null,status:null};
   }
  }else if(method==='Network.responseReceived'&&params.requestId===navigation?.requestId){
   document.responseMS=Math.round(1000*(params.timestamp-navigation.timestamp));
   document.status=params.response.status;
  }else if(method==='Network.loadingFinished'||method==='Network.loadingFailed'){
   pending.delete(params.requestId);
  }
 }
 const frameAt=events.findLastIndex(({method,params})=>method==='Page.frameNavigated'&&!params.frame.parentId);
 const frame=events[frameAt]?.params.frame;
 const sameDocument=frame&&events.slice(frameAt+1).findLast(({method,params})=>
  method==='Page.navigatedWithinDocument'&&params.frameId===frame.id);
 const committedURL=sameDocument?.params.url??frame?.url??'about:blank';
 const page=await snapshot(`(() => {
  const nav=performance.getEntriesByType('navigation')[0];
  const paints=performance.getEntriesByType('paint');
  return {
   url:location.href, ready:document.readyState, matched:!!document.querySelector(${JSON.stringify(selector)}),
   appScript:typeof route==='function'&&typeof copy==='object',
   noticeChildren:document.querySelector('#notice')?.childElementCount??null,
   mainChildren:document.querySelector('main')?.childElementCount??null,
   signin:document.querySelector('#signin')?.checkVisibility()??null,
   now:performance.now(),
   navigation:nav?{timeOrigin:performance.timeOrigin,startTime:nav.startTime,requestStart:nav.requestStart,
    responseStart:nav.responseStart,responseEnd:nav.responseEnd,domInteractive:nav.domInteractive,loadEventEnd:nav.loadEventEnd}:null,
   firstPaintMS:paints.find(entry=>entry.name==='first-paint')?.startTime??null,
   firstContentfulPaintMS:paints.find(entry=>entry.name==='first-contentful-paint')?.startTime??null,
  };
 })()`).catch(()=>({url:committedURL,snapshotError:'unavailable'}));
 page.url=diagnosticURL(origin,page.url);
 return {phase,elapsedMS:Math.round(now-started),host,document,pendingCount:pending.size,pending:[...pending.values()].slice(0,12),page};
}

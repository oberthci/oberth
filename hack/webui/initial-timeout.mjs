import {writeFile} from 'node:fs/promises';
import {check,deadline,launch} from './cdp.mjs';

const pages=[
 ['runs','/runs?q=is:running','/api/runs','.runs-table a.row'],
 ['issues','/issues?q=is:open','/api/issues','.issues-table a.row'],
 ['repositories','/repos?q=is:all','/api/repos','.repos-table a.row'],
 ['run','/runs/22222222','/api/runs/22222222','.run-head h1'],
 ['issue','/issues/42?tab=activity','/api/issues/42','.issue-head h1'],
 ['status','/status','/api/runs','.server-facts .kv'],
];

export async function initialTimeout() {
 const client=await launch({artifacts:process.env.OBERTH_UI_ARTIFACTS+'/initial-timeout',env:{OBERTH_UI_INITIAL_READ:'1'}});
 const results=[],failures=[];
 for(const [name,path,endpoint,content] of pages) {
  const descriptor=JSON.stringify({name,endpoint});
  const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:`
   const firstRead = ${descriptor};
   const initialDeadline = new AbortController();
   AbortSignal.timeout = () => initialDeadline.signal;
   window.expireInitialRead = () => initialDeadline.abort(new DOMException('Timed out','TimeoutError'));
   window.initialReadRequests = 0;
   window.delayedRead = null;
   const pageFetch = fetch;
   window.fetch = async (target,options={}) => {
    const url = new URL(target,location.href);
    const matches = url.pathname===firstRead.endpoint
     && (firstRead.name!=='repositories' || url.searchParams.has('recent_runs'));
    if(!matches)return pageFetch(target,options);
    initialReadRequests++;
    const response=await pageFetch(target,{...options,headers:{...options.headers,'X-Example-Initial-Read':firstRead.name}});
    if(response.headers.has('X-Example-Delayed'))delayedRead=options.signal;
    return response;
   };
  `});
  try { results.push(await retryPage(client,name,path,content)); }
  catch(error) {failures.push(error);}
  finally {await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});}
 }
 check(!failures.length,failures.map(error=>error.message).join("\n"));
 return results;
}

async function retryPage(client,name,path,content) {
 const expected = name === 'status' ? 2 : 1;
 const link='#notice button';
 const ready=client.nextEvent('Page.loadEventFired');
 const loaded=client.loaded(path,link);loaded.catch(()=>{});
 await deadline('document loaded for '+name,()=>ready);
 await deadline('first response is pending on '+name,()=>client.evaluate(`new Promise(resolve=>{
  const id=setInterval(()=>{if(delayedRead){clearInterval(id);resolve();}},10);
 })`));
 await client.evaluate('expireInitialRead()');
 await loaded;
 const before=await client.evaluate(`({url:location.href,count:initialReadRequests,cancelled:delayedRead.aborted})`);
 check(before.count===expected&&before.cancelled,'initial requests must be cancelled without repeating on '+name+' '+JSON.stringify(before));
 await client.evaluate(`(async()=>{
  reached(false);reached(false);
  await get('/api/status');
  document.dispatchEvent(new Event('visibilitychange'));
 })()`);
 const failed=await client.evaluate(`({message:notice.textContent,count:initialReadRequests,loaded:!!document.querySelector(${JSON.stringify(content)}),live:uiFetches.some(read=>read.path==='/api/events/wait')})`);
 check(failed.message==='Page load timed out. Try again'&&failed.count===expected&&!failed.loaded&&!failed.live,'timeout must wait for a click on '+name+' '+JSON.stringify(failed));
 if(name==='runs'||name==='issues')await captureTimeout(client,name,link);
 const reloaded=client.nextEvent('Page.loadEventFired');
 await client.evaluate(`setTimeout(()=>document.querySelector(${JSON.stringify(link)}).click(),0)`);
 await deadline('reload '+name,()=>reloaded);
 await deadline('render after retry '+name,()=>waitFor(client,content));
 const after=await client.evaluate('({url:location.href,notice:notice.textContent,count:initialReadRequests})');
 check(after.url===before.url&&!after.notice&&after.count===expected,'retry must load the same page once on '+name+' '+JSON.stringify(after));
 return {name,...failed,recovered:true};
}

async function captureTimeout(client,name,link) {
 for(const width of [360,1440]) {
  await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false});
  const line=await client.evaluate(`(()=>{
   const action=document.querySelector(${JSON.stringify(link)}), text=document.createRange();
   text.selectNode(notice.firstElementChild.firstChild);
   const oneLine=text.getClientRects().length===1;
   const a=action.getBoundingClientRect(),t=text.getBoundingClientRect();
   return oneLine&&action.checkVisibility()&&t.top>=a.top&&t.bottom<=a.bottom&&a.right<=innerWidth;
  })()`);
  check(line,'timeout message and action must fit on one line on '+name+' at '+width);
  const image=await client.cdp('Page.captureScreenshot',{format:'png'});
  await writeFile(client.artifacts+'/'+name+'-'+width+'.png',Buffer.from(image.data,'base64'));
 }
}

function waitFor(client,selector) {
 return client.evaluate(`new Promise(resolve=>{
  const check=()=>{if(document.querySelector(${JSON.stringify(selector)})){observer.disconnect();resolve();}};
  const observer=new MutationObserver(check);observer.observe(document,{subtree:true,childList:true});check();
 })`);
}

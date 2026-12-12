import {logNotice} from './log-notice.mjs';
import {writeFile} from 'node:fs/promises';
import {check,deadline,launch,assertBrowserEvents} from './cdp.mjs';

const id='23420005234200052342000523420005';
const until=(client,predicate)=>deadline('live command output',()=>client.evaluate(`new Promise(resolve=>{const test=()=>{if(${predicate})resolve();else requestAnimationFrame(test);};test();})`));
const output=client=>client.evaluate(`({text:screen.logRegions.output.textContent,status:screen.logStep.status,attempt:screen.logAttempt,node:screen.logNode,notice:notice.textContent,labels:[...document.querySelectorAll('.step-attempt option')].map(n=>n.textContent)})`);
async function advance(client,kind) {await client.evaluate(`fetch('/example/log-pane-live/'+${JSON.stringify(kind)},{method:'POST'})`);}
async function rawCopy(client) {
 return client.evaluate(`(()=>{
  Object.defineProperty(navigator,'clipboard',{configurable:true,value:{writeText:async text=>{window.liveCopied=text;}}});
  [...document.querySelectorAll('.log-tools button')].find(n=>n.textContent==='Copy').click();
  [...document.querySelectorAll('.log-tools button')].find(n=>n.textContent==='Raw').click();
  const dialog=document.querySelector('dialog.raw-log'),text=screen.logRegions.output.textContent;
  const result={text,copy:window.liveCopied,raw:dialog.lastChild.textContent};dialog.close();return result;
 })()`);
}

export async function logPaneLive(artifacts) {
 const client=await launch({env:{OBERTH_UI_LOG_PANE_LIVE:'1'},artifacts}),results=[];
 try {
  await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:`window.liveStatuses=[];const liveFetch=fetch;window.fetch=async(path,options)=>{const response=await liveFetch(path,options);if(new URL(path,location.href).pathname.endsWith('/containerlog'))liveStatuses.push(response.status);return response;};`});
  await logNotice(client);await advance(client,'running');
  for(const kind of ['running','assisted','held']) {
   // Reset through the fixture's control route; every UI read still uses the real API transport.
   if(kind==='running')await client.loaded('/runs/'+id,'.log-line');
   else {await advance(client,kind);await client.loaded('/runs/'+id,'.log-line');}
   await until(client,`screen.logRegions.output.textContent.includes('live attempt 1')||liveStatuses.includes(409)`);
   const live=await output(client);
   check(live.text.includes('live attempt 1')&&['running','held'].includes(live.status)&&!live.notice,'running command lines did not arrive '+JSON.stringify({kind,live}));
   const raw=await rawCopy(client);check(raw.text&&raw.copy===raw.text&&raw.raw===raw.text,'live Raw/Copy lost command output '+JSON.stringify({kind,raw}));
   const refusal=await client.evaluate(`get('/api/runs/${id}/containerlog?node_id=live-1&container=main').then(()=>({status:200})).catch(error=>({status:error.status,reason:error.reason}))`);
   const helper=await client.evaluate(`get('/api/runs/${id}/containerlog?node_id=live-1&container=oberth-hold-install').then(value=>({status:200,text:value.content||''})).catch(error=>({status:error.status}))`);
   const step=await client.evaluate(`get('/api/runs/${id}/logs?step=x-test&raw=true')`);
   check(refusal.status===409&&refusal.reason==='step is running'&&(kind==='running'?helper.status===404:helper.status===200&&!helper.text)&&step.meta.follow&&step.containers[0].container==='main','live fixture did not reproduce production transport '+JSON.stringify({kind,refusal,step}));
   await advance(client,'append');await until(client,`screen.logRegions.output.textContent.includes('repair output')`);
   const appended=await output(client);check(appended.status===live.status,'lines only appeared after completion '+JSON.stringify(appended));
   if(kind==='assisted') {
    await advance(client,'finish');await client.evaluate('screen.read()');
    await until(client,`screen.logStep.status==='passed'&&!screen.logBusy`);
    const finished=await output(client);check(finished.text===appended.text,'finishing the live step lost its lines '+JSON.stringify(finished));
   }
   results.push({kind,live,raw,appended});
  }
  for(const kind of ['queued','queued-bound']) {
  await advance(client,kind);await client.loaded('/runs/'+id,'.log-line');
  await until(client,`!screen.logBusy`);
  const queued=await client.evaluate(`({text:document.querySelector('.log-status').textContent,hidden:document.querySelector('.terminal').hidden,reads:uiFetches.filter(r=>r.path.endsWith('/logs')||r.path.endsWith('/containerlog')).length})`);
  check(kind==='queued'?queued.text.includes('has not started')&&queued.hidden&&queued.reads===0:queued.text.includes('step waiting to start')&&!queued.hidden&&queued.reads===1,'queued step did not explain its absent log '+JSON.stringify({kind,queued}));results.push({kind,queued});
  if(kind==='queued') {await advance(client,'unmapped');await client.evaluate('screen.read()');await until(client,`screen.logRegions.output.textContent.includes('live attempt 1')&&!document.querySelector('.terminal').hidden`);}
  }
  await advance(client,'finished');await client.loaded('/runs/'+id,'.log-line');
  await until(client,`!screen.logBusy`);const finished=await output(client);
  check(finished.status==='passed'&&finished.text.includes('live attempt 1'),'finished step lost its log '+JSON.stringify(finished));results.push({finished});
  await advance(client,'assisted');await client.loaded('/runs/'+id,'.log-line');await until(client,`screen.logRegions.output.textContent.includes('live attempt 1')`);
  await advance(client,'retry');await client.evaluate('screen.read()');await until(client,`screen.logRegions.output.textContent.includes('live attempt 2')`);
  const newest=await output(client);check(newest.attempt===1&&newest.labels.join(',')==='1 of 2,2 of 2','newest attempt or attempt labels are wrong '+JSON.stringify(newest));
  await advance(client,'finish');await client.evaluate('screen.read()');await until(client,`!screen.logBusy&&screen.logStep.status==='passed'`);
  const completed=await output(client),completedRaw=await rawCopy(client);
  check(completed.text.includes('live attempt 2')&&!completed.text.includes('live attempt 1')&&completedRaw.copy===completed.text&&completedRaw.raw===completed.text,'finished newest attempt mixed earlier output '+JSON.stringify({completed,completedRaw}));
  const combined=await client.evaluate(`get('/api/runs/${id}/logs?step=x-test&raw=true')`);
  check(combined.content.includes('live attempt 1')&&combined.content.includes('live attempt 2'),'finished fixture must retain both attempts without a node filter');
  const pick=async index=>{await client.evaluate(`document.querySelector('.step-attempt select').value='${index}';document.querySelector('.step-attempt select').dispatchEvent(new Event('change'));`);};
  await pick(0);await until(client,`!screen.logBusy`);const older=await output(client);
  check(older.attempt===0&&older.text.includes('live attempt 1'),'older command attempt did not load '+JSON.stringify(older));
  await advance(client,'retry');await client.evaluate('screen.read()');await client.evaluate('screen.logReload()');
  const retained=await output(client);check(retained.attempt===0&&retained.text===older.text,'retry overrode the picked older attempt '+JSON.stringify(retained));
  await pick(2);await until(client,`screen.logRegions.output.textContent.includes('live attempt 3')`);
  await advance(client,'retry');await client.evaluate('screen.read()');await until(client,`!screen.logBusy||screen.logRegions.output.textContent.includes('live attempt 4')`);
  const pinned=await output(client);check(pinned.attempt===2&&pinned.text.includes('live attempt 3')&&!pinned.text.includes('live attempt 4'),'picked newest attempt followed its successor '+JSON.stringify(pinned));
  const raw=await rawCopy(client);check(raw.copy===pinned.text&&raw.raw===pinned.text,'picked Raw/Copy changed source '+JSON.stringify(raw));
  check(client.requests.some(r=>r.path.endsWith('/logs')&&new URL(r.url).searchParams.get('node_id')==='live-3'&&new URL(r.url).searchParams.get('step')==='x-test'),'picked attempt lost its node-scoped step read');
  results.push({newest,completed,completedRaw,older,retained,pinned,raw});
  await advance(client,'carried');await advance(client,'retry');await advance(client,'finish');await client.loaded('/runs/'+id,'.log-line');await until(client,`!screen.logBusy`);
  const carried=await output(client),carriedRaw=await rawCopy(client);
  check(carried.text.includes('live attempt 2')&&!carried.text.includes('live attempt 1')&&carriedRaw.copy===carried.text&&carriedRaw.raw===carried.text,'carried newest attempt lost its scope '+JSON.stringify({carried,carriedRaw}));
  await pick(0);await until(client,`!screen.logBusy||screen.logRegions.status.textContent.includes('no log matches')`);const carriedOlder=await output(client);
  check(carriedOlder.text.includes('live attempt 1')&&!carriedOlder.text.includes('live attempt 2'),'carried older attempt lost its step selector '+JSON.stringify(carriedOlder));
  const nativeCarry=await client.evaluate(`get('/api/runs/${id}/containerlog?node_id=live-1&container=main').then(()=>200).catch(error=>error.status)`);
  check(nativeCarry===404,'carried fixture must reject a native read without its step');results.push({carried,carriedRaw,carriedOlder});
  await writeFile(artifacts+'/live-cases.json',JSON.stringify(results,null,2)+'\n');
  return results;
 } finally {await client.close();client.checkFatal();assertBrowserEvents(client.events,client.origin);}
}

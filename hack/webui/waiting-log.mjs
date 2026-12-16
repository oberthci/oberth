import {launch,check,deadline} from './cdp.mjs';
import {writeFile} from 'node:fs/promises';

export async function waitingLog() {
 const results=[],path='/runs/'+'c'.repeat(32);
 for(const finish of [false,true]) {
  const client=await launch({env:{OBERTH_UI_PROGRESS:'1',OBERTH_UI_LATE_LOG:'1'},artifacts:process.env.OBERTH_UI_ARTIFACTS+'/waiting-log-'+finish});
  const started=Date.now(),phases=[];
  const mark=phase=>phases.push({phase,seconds:(Date.now()-started)/1000});
  try {
   await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:`
    const waitingFetch=fetch;window.waitLog={logs:0,runs:0};
    window.fetch=async(path,options)=>{
     const url=new URL(path,location.href);
     if(url.pathname.endsWith('/logs'))waitLog.logs++;
     if(url.pathname===${JSON.stringify('/api'+path)})waitLog.runs++;
     return waitingFetch(path,options);
    };`});
   // Readiness shares the full browser step's hard limit, including slow assets and API reads.
   mark('navigate');await client.loaded(path,'.log h2',null);mark('queued step rendered');
   check((await client.evaluate('waitLog.logs'))===0,'queued step read a waiting log');
   const post=url=>client.evaluate(`fetch(${JSON.stringify(url)},{method:'POST'}).then(response=>{if(!response.ok)throw new Error('fixture refused');})`);
   await post('/example/progress?phase=running');
   await deadline('running log reaches waiting',()=>client.evaluate(`new Promise(resolve=>{const test=()=>{if(screen.logBusy&&waitLog.logs>0&&document.querySelector('.log').textContent.includes('waiting for output'))resolve();else setTimeout(test,10);};test();})`),null);
   mark('waiting output rendered');
   const before=await client.evaluate(`(()=>{return {...waitLog,projection:JSON.stringify(screen.logStep)};})()`);
   await post(finish?'/example/progress?phase=passed':'/example/log-ready');
   await deadline(finish?'terminal log stops waiting':'late log appears without a projection',()=>client.evaluate(`new Promise(resolve=>{const test=()=>{if(!screen.logBusy&&${finish?"screen.runStatus==='passed'":"document.querySelector('.terminal pre').textContent.includes('prepare live output')"})resolve();else setTimeout(test,10);};test();})`),null);
   mark(finish?'terminal log settled':'late output rendered');
   const inspect=()=>client.evaluate(`(()=>{const output=document.querySelector('.terminal pre'),box=output.getBoundingClientRect();return {...waitLog,projection:JSON.stringify(screen.logStep),text:output.textContent,width:box.width,height:box.height,notice:document.querySelector('#notice').textContent};})()`);
   const after=await inspect();
   check(after.notice===''&&after.logs>before.logs,'waiting log lost panel state or failed to reread '+JSON.stringify({finish,before,after}));
   if(!finish)check(after.projection===before.projection&&after.runs===before.runs&&after.width>0&&after.height>0&&after.text.includes('prepare live output'),'late log needed a step projection change '+JSON.stringify({before,after}));
   const advanced=client.nextEvent('Emulation.virtualTimeBudgetExpired');
   await client.cdp('Emulation.setVirtualTimePolicy',{policy:'advance',budget:600});await advanced;
   const settled=await inspect();
   check(settled.logs===after.logs,'settled or terminal log kept polling '+JSON.stringify({finish,after,settled}));
   client.checkFatal();results.push({finish,before,after,settled});
  } finally {
   try {
    const trace=client.events.filter(event=>/^(Network\.(requestWillBeSent|responseReceived|loadingFinished|loadingFailed)|Page\.(domContentEventFired|loadEventFired))$/.test(event.method)).map(({method,params})=>({event:method,at:params.timestamp,id:params.requestId,path:params.request?new URL(params.request.url).pathname:undefined,status:params.response?.status,error:params.errorText}));
    await writeFile(client.artifacts+'/trace.json',JSON.stringify({seconds:(Date.now()-started)/1000,phases,events:trace},null,2)+'\n');
   } finally {await client.close();}
  }
 }
 return results;
}

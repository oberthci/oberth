import {launch,check} from './cdp.mjs';

// Drive the production log loop and wake/visibility handlers with a controlled
// retry clock. Network scheduling and overlapping lanes cannot change a delay.
export async function waitingPace() {
 const client=await launch({artifacts:process.env.OBERTH_UI_ARTIFACTS+'/waiting-pace'});
 try {
  await client.loaded('/runs/22222222','.log-line');await client.evaluate('screen.reading');
  const result=await client.evaluate(`(async()=>{
   screen.logs?.abort();
   const originalGet=get,originalWait=waitRetry,pending=[],delays=[];
   const view={logs:new AbortController(),runStatus:'running',logStep:{status:'running',detail:'Source delivery did not complete for this admitted step.'}},regions={output:h('pre'),status:h('div'),controls:h('div')};
   let reads=0,ready=false;
   get=async(path,signal)=>path.startsWith('/pacing/logs?')?(reads++,{content:ready?'prepare live output\\n':'',meta:{waiting:!ready,follow:false}}):originalGet(path,signal);
   waitRetry=(milliseconds,signal)=>new Promise(resolve=>{
    const timer={milliseconds,finish:()=>{signal.removeEventListener('abort',timer.finish);const index=pending.indexOf(timer);if(index>=0)pending.splice(index,1);resolve();}};
    pending.push(timer);delays.push(milliseconds);signal.addEventListener('abort',timer.finish,{once:true});if(signal.aborted)timer.finish();
   });
   const settle=()=>new Promise(resolve=>setTimeout(resolve,0)),advance=async()=>{if(!pending.length)throw Error('missing retry timer');pending[0].finish();await settle();};
   try {
    const reading=loadLog(view,'/pacing',{},regions,false);await settle();
    for(let i=0;i<6;i++)await advance();
    const backoff=[...delays],beforeProgress=reads;
    updateSelectedStep(view,{status:'running',display_reason:'progress',detail:view.logStep.detail});await settle();
    const woke=reads===beforeProgress+1,reset=delays.at(-1);await advance();const next=delays.at(-1);
    Object.defineProperty(document,'hidden',{configurable:true,get:()=>true});document.dispatchEvent(new Event('visibilitychange'));
    const hidden=reads;await advance();const paused=reads===hidden&&!pending.length;
    delete document.hidden;document.dispatchEvent(new Event('visibilitychange'));await settle();const visible=reads===hidden+1;
    ready=true;await advance();await reading;
    const stopped=reads;await settle();
    return {backoff,woke,reset,next,paused,visible,output:regions.output.textContent,notice:document.querySelector('#notice').textContent,detail:view.logStep.detail,stopped:reads===stopped&&!pending.length,busy:view.logBusy};
   } finally {view.logs.abort();delete document.hidden;get=originalGet;waitRetry=originalWait;}
  })()`);
  check(JSON.stringify(result.backoff)===JSON.stringify([250,500,1000,2000,4000,5000,5000]),'waiting log did not back off to its cap '+JSON.stringify(result));
  check(result.woke&&result.reset===250&&result.next===500,'waiting log did not reset its delay '+JSON.stringify(result));
  check(result.paused&&result.visible,'waiting log visibility pacing failed '+JSON.stringify(result));
  check(result.notice===''&&result.detail==='Source delivery did not complete for this admitted step.','paced waiting log lost its panel '+JSON.stringify(result));
  check(result.output==='prepare live output\n'&&result.stopped&&!result.busy,'resolved paced log kept polling '+JSON.stringify(result));
  client.checkFatal();return result;
 } finally {await client.close();}
}

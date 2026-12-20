import {check,deadline} from './cdp.mjs';

export async function liveEvents(client) {
 const path='/runs/33333333';
 const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:`
  const liveFetch=fetch,reply=value=>new Response(JSON.stringify(value));
  window.liveEvents={status:'running',events:[],cursor:0,reads:[],waits:[],mode:'events',next:null,
   emit(status,kind){this.status=status;this.events.push({id:++this.cursor,kind});this.published??={};this.published[kind]=performance.now();this.next?.();}
  };
  window.fetch=async(path,options={})=>{
   const url=new URL(path,location.href),state=liveEvents;
   if(url.pathname==='/api/events/wait'){
    state.waits.push({at:performance.now(),mode:state.mode});
    return new Promise((resolve,reject)=>{
     const abort=()=>{if(state.next===send)state.next=null;reject(new DOMException('Aborted','AbortError'));};
     const send=()=>{
      if(state.mode==='events'&&!state.events.length)return;
      state.next=null;options.signal.removeEventListener('abort',abort);
      if(state.mode==='network')reject(new TypeError('Failed to fetch'));
      else if(state.mode==='error')resolve(new Response(JSON.stringify({error:{reason:'Temporary read failure',remedy:'Retry the read'}}),{status:503,headers:{'Retry-After':'0'}}));
      else resolve(reply({events:state.events.splice(0),next_after_id:state.cursor,gap:state.mode==='gap'}));
     };
     state.next=send;options.signal.addEventListener('abort',abort,{once:true});send();
    });
   }
   if(url.pathname===${JSON.stringify('/api'+path)}){
    state.page||=await(await liveFetch(path,options)).json();
    const page=structuredClone(state.page);page.status=state.status;
    state.reads.push({at:performance.now(),status:state.status});
    const response=reply(page);
    if(state.finishAfterRead){state.finishAfterRead=false;setTimeout(()=>state.emit('failed','run.finished'),5);}
    return response;
   }
   return liveFetch(path,options);
  };`});
 const wait=(label,condition)=>deadline(label,()=>client.evaluate(`new Promise(resolve=>{const test=()=>{if(${condition})resolve();else setTimeout(test,5);};test();})`));
 try {
  await client.loaded(path,'.run-head .state');
  await wait('live subscription ready','liveEvents.next&&!screen.reading');
  const terminal=await deadline('updated then finished renders promptly',()=>client.evaluate(`(async()=>{
   const state=liveEvents,before=state.reads.length;
   const rendered=new Promise(resolve=>{
    const test=()=>{if(!document.querySelector('.run-head .state').textContent.includes('failed'))return;observer.disconnect();resolve(performance.now());};
    const observer=new MutationObserver(test);observer.observe(main,{subtree:true,childList:true,characterData:true});
   });
   state.finishAfterRead=true;state.emit('running','run.updated');
   const at=await rendered;
   return {elapsedMS:at-state.published['run.finished'],eventGapMS:state.published['run.finished']-state.published['run.updated'],reads:state.reads.slice(before)};
  })()`),2500);
  check(terminal.elapsedMS<100,'terminal event waited behind another read '+JSON.stringify(terminal));
  check(terminal.reads.length===2&&terminal.reads[0].status==='running'&&terminal.reads[1].status==='failed','terminal burst lost its two snapshots '+JSON.stringify(terminal));
  const pacing=[];
  for(const mode of ['empty','gap','error','network']) {
   const result=await deadline('bounded '+mode+' replies',()=>client.evaluate(`(async()=>{
    const state=liveEvents;state.mode=${JSON.stringify(mode)};state.waits=[];state.next?.();
    await new Promise(resolve=>{const test=()=>{if(state.waits.length>=2)resolve();else setTimeout(test,10);};test();});
    return {mode:state.mode,waits:state.waits.slice(0,2)};
   })()`),3500);
   const gap=result.waits[1].at-result.waits[0].at;
   check(gap>=950,'empty or failed event wait busy-looped '+JSON.stringify(result));
   pacing.push({...result,gapMS:gap});
  }
  await client.loaded('/status?since=24h','.stats-details');
  await wait('status live subscription ready','liveEvents.next&&!screen.reading');
  const disclosure=[];
  for(const open of [true,false]) {
   const result=await deadline('status disclosure survives live event',()=>client.evaluate(`(async()=>{
    const panel=main.querySelector('.stats-details');panel.open=${open};
    const reads=()=>uiFetches.filter(read=>read.path==='/api/status').length,before=reads();
    await new Promise(resolve=>{
     const observer=new MutationObserver(()=>{if(reads()>before){observer.disconnect();resolve();}});
     observer.observe(main,{subtree:true,childList:true});
     liveEvents.emit('running','run.updated');
    });
    const current=main.querySelector('.stats-details');
    return {open:current.open,reads:reads()-before};
   })()`));
   check(result.reads>0&&result.open===open,'live status refresh changed disclosure state '+JSON.stringify(result));
   disclosure.push(result);
   await wait('status live refresh settled','liveEvents.next&&!screen.reading');
  }
  client.checkFatal();return {terminal,pacing,disclosure};
 } finally {
  await client.evaluate('screen.controller.abort()');
  await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});
 }
}

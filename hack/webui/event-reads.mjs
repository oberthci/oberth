import {check,deadline,pause} from './cdp.mjs';

// Hold one snapshot while events arrive, then observe the latest page after release.
export async function eventReads(client) {
 await detailRefusals(client);
 await refusedThenVisible(client);
 const results=[];
 for(const path of ["/runs", "/runs/33333333"])results.push({path,...await viewEvents(client,path)});
 return results;
}

async function refusedThenVisible(client) {
 const injection = await client.cdp('Page.addScriptToEvaluateOnNewDocument', {source:`
  const visibleFetch=fetch;
  window.lateIssue={reads:0,wait:null,visible:false};
  window.fetch=(path,options)=>{
   const url=new URL(path,location.href);
   if(url.pathname==='/api/events/wait')return new Promise(resolve=>{lateIssue.wait=events=>{lateIssue.wait=null;resolve(Response.json({events,next_after_id:1}));};});
   if(url.pathname!=='/api/issues/77')return visibleFetch(path,options);
   lateIssue.reads++;
   return Promise.resolve(lateIssue.visible ? Response.json({id:77,title:'Now visible',body:'Text',kind:'manual',state:'open',view:'todo',priority:'medium',occurrences:1}) :
    Response.json({reason:'The requested item is unavailable.'},{status:404}));
  };
 `});
 const ready = (name, value) => deadline(name, () => client.evaluate(`new Promise(resolve=>{const tick=()=>(${value})?resolve():requestAnimationFrame(tick);tick();})`));
 try {
  await client.loaded('/issues/77','#notice p');
  await ready('a refused issue waits for events','lateIssue.wait');
  await client.evaluate('lateIssue.visible=true;lateIssue.wait([{id:1,kind:"issue.updated",issue_id:77}])');
  await ready('a refused issue appears after its event','document.querySelector(".issue h1")?.textContent.includes("Now visible")');
  check(await client.evaluate('!notice.textContent&&lateIssue.reads===2'),'the refusal leaves the page with one more read');
 } finally { await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier}); }
}

async function detailRefusals(client) {
 const advice = 'Select a visible <b>issue</b>.';
 const injection = await client.cdp('Page.addScriptToEvaluateOnNewDocument', {source:`
  const refusalFetch=fetch, query=new URLSearchParams(location.search);
  const reason='The requested item is unavailable.';
  const remedies={structured:{name:'issue_list',arguments:{},message:${JSON.stringify(advice)}},plain:'Choose another item.'};
  const refusal=()=>Response.json({reason,remedy:remedies[query.get('remedy')]},{status:404});
  window.refusalWaits=0;
  window.fetch=(path,options)=>{
   const url=new URL(path,location.href);
   if(url.pathname==='/api/events/wait'){refusalWaits++;return Promise.resolve(refusal());}
   if(/^\\/api\\/(issues|runs)\\/missing$/.test(url.pathname))return Promise.resolve(refusal());
   return refusalFetch(path,options);
  };
 `});
 try {
  for (const [view, kind, expected, width] of [
   ['issues','structured',advice,390], ['runs','plain','Choose another item.',1280], ['issues','none',null,980]
  ]) {
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false});
   await client.loaded('/'+view+'/missing?remedy='+kind,'#notice p');
   await client.evaluate('screen.reading');
   const result = await client.evaluate(`({
    paragraphs:[...notice.querySelectorAll('p')].map(p=>p.textContent), markup:!!notice.querySelector('b'),
    waits:refusalWaits, left:notice.getBoundingClientRect().left,
    contentEdge:main.getBoundingClientRect().left+parseFloat(getComputedStyle(main).paddingLeft)
   })`);
   const paragraphs = ['The requested item is unavailable.', ...(expected ? [expected] : [])];
   check(JSON.stringify(result.paragraphs)===JSON.stringify(paragraphs)&&!result.markup&&result.waits<=1&&result.left===result.contentEdge,
    'one escaped refusal with the page margin '+JSON.stringify({view,kind,result}));
  }
  await client.loaded('/issues/missing?remedy=structured','#notice p');
  await client.evaluate(`main.append(action('Try this item', () => get('/api/issues/missing'), screen)); notice.replaceChildren(); main.lastElementChild.click()`);
  await deadline('button shows the same structured remedy as text',()=>client.evaluate(`new Promise(resolve=>{
   const test=()=>{if(notice.querySelector('p:last-child')?.textContent!==${JSON.stringify(advice)}||notice.querySelector('b'))return;observer.disconnect();resolve();};
   const observer=new MutationObserver(test);observer.observe(notice,{childList:true,subtree:true});test();
  })`));
 } finally {
  await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});
  await client.cdp('Emulation.clearDeviceMetricsOverride');
 }
}

async function viewEvents(client,path) {
 // The reason container also contains tooltip/popover copies and a Close button.
 // Observe the visible summary text so hidden disclosure content cannot mask an update.
 const list=path==="/runs",selector=list?".runs-table a.row":".run-head",message=list?'.cell:last-child':'.run-trigger';
 const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:`
  const eventFetch=fetch;
  const eventReply=value=>new Response(JSON.stringify(value));
  window.uiEventReads={status:'queued',message:'before events',reads:[],pending:[],events:[],cursor:0,hold:false,next:null,deliveries:[],
   emit(status,message){this.status=status;this.message=message;this.events.push({id:++this.cursor,kind:'run.updated',at:performance.now()});this.next?.();}
  };
  window.fetch=async(path,options={})=>{
   const url=new URL(path,location.href),state=uiEventReads;
   if(url.pathname==='/api/events/wait')return new Promise((resolve,reject)=>{
    const abort=()=>{if(state.next===send)state.next=null;reject(new DOMException('Aborted','AbortError'));};
    const send=()=>{if(!state.events.length)return;state.next=null;options.signal.removeEventListener('abort',abort);const events=state.events.splice(0);state.deliveries.push(...events.map(event=>performance.now()-event.at));resolve(eventReply({events,next_after_id:state.cursor}));};
    state.next=send;options.signal.addEventListener('abort',abort,{once:true});send();
   });
   if(url.pathname===${JSON.stringify('/api'+path)}){
    state.page||=await (await eventFetch(path,options)).json();
    const page=structuredClone(state.page);
    Object.assign(${list?"page.runs[0]":"page"},{status:state.status,display_reason:state.message,actor:state.message});
    state.reads.push({at:performance.now(),status:state.status,message:state.message});
    const response=eventReply(page);
    if(state.hold)return new Promise(resolve=>state.pending.push(()=>resolve(response)));
    return response;
   }
   return eventFetch(path,options);
  };`});
 const wait=(label,condition)=>deadline(label,()=>client.evaluate(`new Promise(resolve=>{const test=()=>{if(${condition})resolve();else setTimeout(test,10);};test();})`));
 try {
  await client.loaded(path,selector);
  await wait('initial event subscription','uiEventReads.next&&!screen.reading');
  if (!list) check(await client.evaluate('document.title')==='web feature/search queued · oberth','run tab starts with repository, branch and state');
  const single=await deadline('single event is read immediately',()=>client.evaluate(`(async()=>{
   const state=uiEventReads,start=performance.now(),before=state.reads.length;
   state.emit('running','first event');
   await new Promise(resolve=>{const test=()=>{const row=document.querySelector(${JSON.stringify(selector)});if(row.querySelector('.state,.badge').textContent.trim()!=='running'||row.querySelector(${JSON.stringify(message)}).textContent.endsWith('first event')===false)return;observer.disconnect();resolve();};const observer=new MutationObserver(test);observer.observe(main,{subtree:true,childList:true,characterData:true});test();});
   return {elapsedMS:performance.now()-start,reads:state.reads.length-before};
  })()`),750);
  check(single.reads===1,'single event made extra reads '+JSON.stringify(single));
  if (!list) check(await client.evaluate('document.title')==='web feature/search running · oberth','run tab follows its state on a live event');
  await wait('single event read settles','uiEventReads.next&&!screen.reading');
  await client.evaluate(`uiEventReads.burstStart=uiEventReads.reads.length;uiEventReads.hold=true;uiEventReads.emit('running','burst 0')`);
  await wait('burst first read is held','uiEventReads.pending.length===1');
  const events=8;
  for(let index=1;index<events;index++) {
   await client.evaluate(`uiEventReads.emit(${JSON.stringify(index===events-1?'passed':'running')},${JSON.stringify('burst '+index)})`);
   await wait('event reaches cursor during held refresh '+index,`screen.cursor===${index+2}&&uiEventReads.next`);
  }
  const held=await client.evaluate(`({reads:uiEventReads.reads.length-uiEventReads.burstStart,pending:uiEventReads.pending.length,cursor:screen.cursor,notificationMS:Math.max(...uiEventReads.deliveries)})`);
  check(held.notificationMS<100,'event notification waited behind refresh '+JSON.stringify(held));
  check(held.reads===1&&held.pending===1&&held.cursor===events+1,'burst started overlapping reads '+JSON.stringify(held));
  await client.evaluate(`uiEventReads.hold=false;uiEventReads.pending.splice(0).forEach(release=>release())`);
  await wait('burst latest state is reflected',`document.querySelector(${JSON.stringify(selector+(list?' .badge':' .state'))}).textContent.trim()==='passed'&&document.querySelector(${JSON.stringify(selector+' '+message)}).textContent.endsWith('burst ${events-1}')&&!screen.reading`);
  const burst=await client.evaluate(`({reads:uiEventReads.reads.length-uiEventReads.burstStart,notice:notice.textContent})`);
  check(burst.reads<=2&&burst.notice==='','burst made more than two reads or showed an error '+JSON.stringify(burst));
  if (!list) check(await client.evaluate('document.title')==='web feature/search passed · oberth','run tab follows its terminal state');
  await wait('held burst subscription resumes','uiEventReads.next&&!screen.reading');
  await client.evaluate(`uiEventReads.burstStart=uiEventReads.reads.length`);
  for(let index=0;index<events;index++) {
   await client.evaluate(`uiEventReads.emit(${JSON.stringify(index===events-1?'passed':'running')},${JSON.stringify('fast burst '+index)})`);
   await pause(10);
  }
  await wait('fast burst latest state is reflected',`document.querySelector(${JSON.stringify(selector+(list?' .badge':' .state'))}).textContent.trim()==='passed'&&document.querySelector(${JSON.stringify(selector+' '+message)}).textContent.endsWith('fast burst ${events-1}')&&!screen.reading`);
  const fastBurst=await client.evaluate(`({reads:uiEventReads.reads.length-uiEventReads.burstStart,notice:notice.textContent})`);
  check(fastBurst.reads<=2&&fastBurst.notice==='','fast burst made more than two refreshes or showed an error '+JSON.stringify(fastBurst));
  const settling=await client.evaluate(`(async()=>{
   const view=screen,read=view.read,state=uiEventReads,before=state.reads.length;
   let first=true;
   view.read=async()=>{
    await read();
    if(first){first=false;queueMicrotask(()=>queueMicrotask(()=>{
     state.status='failed';state.message='settled event';refresh(view);
    }));}
   };
   state.status='running';state.message='settling';await refresh(view);
   return {before};
  })()`);
  await wait('refresh arriving as a read settles is rendered',`document.querySelector(${JSON.stringify(selector+(list?' .badge':' .state'))}).textContent.trim()==='failed'&&document.querySelector(${JSON.stringify(selector+' '+message)}).textContent.endsWith('settled event')&&!screen.reading`);
  settling.reads=await client.evaluate(`uiEventReads.reads.length-${settling.before}`);
  check(settling.reads===2,'settling refresh was lost or repeated '+JSON.stringify(settling));
  return {single,held,burst:{events,...burst},fastBurst:{events,...fastBurst},settling};
 } finally {await client.evaluate('screen.controller.abort()');await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});}
}

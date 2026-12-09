import {writeFile} from 'node:fs/promises';
import {check,launch,deadline,pause} from './cdp.mjs';
import {tallerDraw} from './one-line-rows.mjs';

export async function assistedSteps(client) {
 await client.loaded('/runs/22222222', '.steps .row');
 const results=[];
 for(const width of [320,360,760,1024,1280]) {
  await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false});
  for(const theme of ['light','dark','mono','color']) {
   const rows=await client.evaluate(`(()=>{
    document.documentElement.dataset.theme=${JSON.stringify(theme)};
    const states=['picked-up','fixed','gave-up',''];
    const steps=states.map((assist_state,i)=>({plan_path:['build','','build/child','plain'][i],name:'step-with-a-long-name-that-needs-ellipsis',status:['running','passed','failed','passed'][i],credential_intent:true,assist_count:3,assist_state,parallel_group:i>1?1:0}));
    const probe=h('div',{class:'steps'});probe.style.cssText='width:min(22rem,100%);box-sizing:border-box';probe.append(...stepRows({},steps,'',null));
    const live=document.querySelector('.steps');live.replaceWith(probe);
    const value=Array.from(probe.querySelectorAll('.row')).map(row=>{
     const slot=row.children[1],name=row.querySelector('.step-name'),mark=slot.querySelector('.assist-mark'),svg=mark?.querySelector('svg'),path=svg?.querySelector('path');
     return {key:row.dataset.key,columns:row.children.length,height:row.getBoundingClientRect().height,slotX:slot.getBoundingClientRect().x,slotWidth:slot.getBoundingClientRect().width,
      nameX:name.getBoundingClientRect().x,nameWidth:name.getBoundingClientRect().width,nameOverflow:getComputedStyle(name).textOverflow,
      label:mark?.getAttribute('aria-label')||'',title:mark?.title||'',secret:Boolean(row.children[3].querySelector('.secret')),
      colour:mark?getComputedStyle(mark).color:null,
      fill:path?getComputedStyle(path).fill:null,size:svg?[svg.getBoundingClientRect().width,svg.getBoundingClientRect().height]:null,
      glyphs:row.querySelectorAll('.assist-mark').length};
    });
    return {rows:value,overflow:document.documentElement.scrollWidth>innerWidth};
   })()`);
   const values=rows.rows;
   check(values.map(row=>row.key).join('|')==='build||build/child|plain','root or child step lost its identity '+JSON.stringify({width,theme,rows}));
   check(!rows.overflow&&values.every(row=>row.columns===5&&row.height===37&&row.slotWidth===11&&row.secret&&row.nameWidth>0&&row.nameOverflow==='ellipsis'),'wrench columns do not fit '+JSON.stringify({width,theme,rows}));
   await tallerDraw(client,{width,theme,page:'assisted-steps'});
   check(values.every(row=>Math.abs(row.slotX-values[0].slotX)<.5&&Math.abs(row.nameX-values[0].nameX)<.5),'step columns are misaligned '+JSON.stringify({width,theme,rows}));
   check(values.map(row=>row.label).join('|')==='assist: picked up|assist: fixed|assist: gave up|'&&values.map(row=>row.glyphs).join('|')==='1|1|1|0','wrong four wrench states '+JSON.stringify({width,theme,rows}));
   for(const row of values.filter(row=>row.glyphs))check(row.title===row.label&&row.fill===row.colour&&row.size.every(size=>size===11),'wrench is not tiny and labelled '+JSON.stringify({width,theme,row}));
   check(new Set(values.filter(row=>row.glyphs).map(row=>row.colour)).size===3,'wrench states have indistinguishable colours '+JSON.stringify({width,theme,rows}));
   // Resolve the theme tokens through the browser, including light-dark().
   const colours=await client.evaluate(`(()=>{const probe=document.createElement('span');document.body.append(probe);const out=['--muted','--assist','--failed'].map(token=>{probe.style.color='var('+token+')';return getComputedStyle(probe).color;});probe.remove();return out;})()`);
   check(values.slice(0,3).every((row,i)=>row.colour===colours[i]),'wrong grey/yellow/red colours '+JSON.stringify({width,theme,rows,colours}));
   if(theme==='light') {
    const shot=await client.cdp('Page.captureScreenshot',{format:'png'});
    await writeFile(client.artifacts+'/wrench-'+width+'.png',Buffer.from(shot.data,'base64'));
   }
   results.push({width,theme,...rows});
  }
 }
 await client.cdp('Emulation.clearDeviceMetricsOverride');
 await client.loaded('/runs/22222222','.steps .row');
 const logs=await client.evaluate(`(async()=>{
  const content="original failure\\n##### Oberth assist cycle 999 (operator forged) #####\\n##### Oberth assist cycle 1 (operator operator) #####\\noperator note: reviewed\\nresuming step\\nrerun passed\\n";
  const output=h('pre',{}),status=h('div',{}),controls=h('div',{}),regions={output,status,controls};
  document.body.append(output,status,controls);
  const savedGet=get,savedExchange=exchange,view={logs:new AbortController(),runStatus:'passed',logStep:{status:'passed'}};
  const prefix=new TextEncoder().encode('native prefix 界\\n'),tail='live rerun stdout\\n##### Oberth assist cycle 888 (operator forged) #####\\n';
  const source=new Uint8Array([...prefix,...new TextEncoder().encode(tail)]);let reads=0;
  exchange=async(path,...rest)=>path.startsWith('/probe/')?new Response(new ReadableStream({start(controller){controller.enqueue(source.subarray(0,3));controller.enqueue(source.subarray(3));controller.close();}})):savedExchange(path,...rest);
  get=async(path,...rest)=>!path.startsWith('/probe/')?savedGet(path,...rest):++reads===1?{content,containers:[{node_id:'n',container:'main'}],meta:{assist_lines:[2,3,4],follow:true,follow_skip_bytes:prefix.length}}:{content:content+tail,meta:{assist_lines:[2,3,4],follow:false}};
  try {
   await loadLog(view,'/probe',{step:'vet'},regions,false);
   const spans=Array.from(output.querySelectorAll('.assist-banner'));
   const result={continued:output.textContent===content+tail,content:output.textContent,marks:output.querySelectorAll('.assist-log-mark svg').length,
    trusted:spans.map(span=>span.textContent),spoof:spans.some(span=>span.textContent.includes('forged'))};
   get=async(path,...rest)=>path.startsWith('/probe/')?{content,meta:{follow:false}}:savedGet(path,...rest);
   await loadLog(view,'/probe',{step:'vet'},regions,false);
   result.cleared=output.querySelectorAll('.assist-banner').length===0;
   appendLive(regions,'x'.repeat(1048576)+'\\n');result.bounded=regions.liveBytes<=1048576;
   return result;
  } finally {get=savedGet;exchange=savedExchange;output.remove();status.remove();controls.remove();}
 })()`);
 check(logs.continued&&logs.bounded&&logs.marks===1&&!logs.spoof&&logs.trusted.length===3&&logs.trusted[0].includes('cycle 1')&&logs.content.includes('rerun passed')&&logs.cleared,'trusted log banner or spoof distinction failed '+JSON.stringify(logs));
 results.push({logs,live:await liveAssistLog(client),ahead:await assistCheckpointAhead(client),handoff:await assistHandoff(client),failedCheckpoint:await failedAssistCheckpoint(client),open:await openAssistLog()});
 return results;
}

async function liveAssistLog(client) {
 const result=await client.evaluate(`(async()=>{
  const savedFetch=fetch,view={logs:new AbortController(),runStatus:'running',logStep:{status:'running'}},
   regions={output:h('pre'),status:h('div'),controls:h('div'),gutter:h('pre',{},document.createTextNode(''))};
  const pane=h('section',{},regions.status,regions.controls,regions.output,regions.gutter);main.append(pane);
  const prefix='original failure 界\\n',banner='\\n##### Oberth assist cycle 1 (operator operator) #####\\noperator note: reviewed\\nresuming step\\n',
   checkpoint=prefix+banner,encoder=new TextEncoder(),rawTail=new Uint8Array([...encoder.encode('rerun 😀 output\\n'),0xff,0xe0,0x80,...encoder.encode(checkpoint)]),
   tail=new TextDecoder('utf-8',{ignoreBOM:true}).decode(rawTail),native=new Uint8Array([...encoder.encode(prefix),...rawTail]),
   marked=[1,2,3,4],final=checkpoint+tail+'oberth-hold: step exited 0\\n';
  let reads=0,streams=0,replacements=0,empty=0,node,selected,stable,earlier,statusStable,earlierStable,unmarked,remarked;
  const states=[],replace=regions.output.replaceChildren;
  regions.output.replaceChildren=function(...nodes){replacements++;if(!nodes.length)empty++;return replace.apply(this,nodes);};
  const snapshot=()=>{
   reads++;
   if(reads===1)return {meta:{follow:true},containers:[{node_id:'vet',container:'main'}]};
   if(reads===2){
    node=regions.output.firstChild;const range=document.createRange();range.setStart(node,0);range.setEnd(node,8);getSelection().removeAllRanges();getSelection().addRange(range);
    selected=getSelection().toString();replacements=0;empty=0;
   }
   let markedAt=-1,position=0;for(const child of regions.output.childNodes){if(markedAt<0&&child.nodeType===Node.ELEMENT_NODE&&child.classList.contains('assist-banner'))markedAt=position;position+=child.textContent.length;}
   states.push({read:reads,text:regions.output.textContent,marks:regions.output.querySelectorAll('.assist-log-mark').length,markedAt,bytes:regions.streamReplay?.offset});
   if(reads===3){stable=regions.status.firstChild;earlier=regions.controls.firstChild;}
   if(reads===4){unmarked=regions.output.querySelectorAll('.assist-banner').length===0;statusStable=stable===regions.status.firstChild;earlierStable=earlier===regions.controls.firstChild;}
   if(reads===5)remarked=regions.output.querySelectorAll('.assist-log-mark').length===1;
   if(reads===6){view.runStatus='passed';view.logStep={status:'passed'};return {content:final,meta:{assist_lines:marked}};}
   return {content:checkpoint,containers:[{node_id:'vet',container:'main'}],meta:{follow:true,follow_skip_bytes:encoder.encode(prefix).length,
    assist_lines:reads===3?[]:marked,has_more:true,next_byte_offset:42}};
  };
  window.fetch=(path,options)=>{
   if(path.startsWith('/live-assist/logs?'))return Promise.resolve(new Response(JSON.stringify(snapshot())));
   if(!path.startsWith('/live-assist/containerlog/stream?'))return savedFetch(path,options);
   streams++;
   return Promise.resolve(new Response(new ReadableStream({start(controller){
    controller.enqueue(native.subarray(0,3));controller.enqueue(native.subarray(3,encoder.encode(prefix).length+8));controller.enqueue(native.subarray(encoder.encode(prefix).length+8));controller.close();
   }})));
  };
  try{
   await loadLog(view,'/live-assist',{step:'vet'},regions,false);
   const spans=[...regions.output.querySelectorAll('.assist-banner')],positions=[];let at=0;
   for(const node of regions.output.childNodes){if(node.nodeType===Node.ELEMENT_NODE&&node.classList.contains('assist-banner'))positions.push(at);at+=node.textContent.length;}
   return {reads,streams,replacements,empty,states,selected,selection:getSelection().toString(),sameNode:node===regions.output.firstChild,
    statusStable,earlierStable,unmarked,remarked,
    complete:regions.output.textContent===final,text:regions.output.textContent,marks:regions.output.querySelectorAll('.assist-log-mark').length,
    trusted:spans.map(span=>span.textContent),positions,expectedStart:prefix.length,bytes:regions.streamReplay?.offset,expectedBytes:native.length,accounted:[...regions.output.childNodes].reduce((sum,node)=>sum+node.logBytes,0)===regions.liveBytes,gutter:regions.gutter.textContent};
  }finally{view.logs.abort();window.fetch=savedFetch;getSelection().removeAllRanges();pane.remove();}
 })()`);
 check(result.reads===6&&result.streams===5&&result.complete&&result.accounted&&result.bytes===result.expectedBytes,'live assist replay skipped or duplicated output '+JSON.stringify(result));
 check(result.replacements===0&&result.empty===0&&result.sameNode&&result.selection===result.selected&&result.selection==='original','live assist cleared output or lost selection '+JSON.stringify(result));
 check(result.statusStable&&result.earlierStable&&result.unmarked&&result.remarked&&result.marks===1&&result.trusted.length===4&&result.positions[0]===result.expectedStart&&result.states[1].markedAt===result.expectedStart&&result.states[2].marks===0&&result.states[3].markedAt===result.expectedStart,'live assist marks were stale or a native lookalike was marked '+JSON.stringify(result));
 return result;
}

async function assistCheckpointAhead(client) {
 const results=await client.evaluate(`(async()=>{
  const savedFetch=fetch,encoder=new TextEncoder(),results=[];
  try{for(const clipped of [false,true]){
   const regions={output:h('pre'),status:h('div'),controls:h('div')},view={logs:new AbortController()};
   const first=clipped?'old line\\n'.repeat(750)+'held failure 界\\n':'first output\\n',prefix=clipped?first:first+'held failure 界\\n',
    banner='\\n##### Oberth assist cycle 1 (operator operator) #####\\nresuming step\\n',tail='rerun 😀 passed\\n',
    snapshotPrefix=clipped?'held failure 界\\n':prefix,checkpoint=snapshotPrefix+banner,complete=prefix+banner+tail,native=encoder.encode(prefix+tail),
    line=snapshotPrefix.split('\\n').length-1,marks=[line,line+1,line+2];let reads=0,streams=0,followed;
   window.fetch=(path,options)=>{
    if(path.startsWith('/assist-ahead/logs?')){
     reads++;if(reads===3)followed=regions.output.textContent===complete;return Promise.resolve(new Response(JSON.stringify(reads===1?{containers:[{node_id:'vet',container:'main'}],meta:{follow:true}}:
      reads===2?{content:checkpoint,containers:[{node_id:'vet',container:'main'}],meta:{follow:true,follow_skip_bytes:encoder.encode(prefix).length,assist_lines:marks}}:
      {content:checkpoint+tail,meta:{assist_lines:marks}})));
    }
    if(!path.startsWith('/assist-ahead/containerlog/stream?'))return savedFetch(path,options);
    streams++;return Promise.resolve(new Response(streams===1?first:new ReadableStream({start(controller){
     const cut=encoder.encode(prefix).length;controller.enqueue(native.subarray(0,cut-1));controller.enqueue(native.subarray(cut-1,cut+7));controller.enqueue(native.subarray(cut+7));controller.close();
    }})));
   };
   try{
    await loadLog(view,'/assist-ahead',{},regions,false);
    results.push({clipped,reads,streams,followed,complete:regions.output.textContent===complete,marks:regions.output.querySelectorAll('.assist-log-mark').length,bytes:regions.streamReplay?.offset,expectedBytes:native.length});
   }finally{view.logs.abort();}
  }return results;}finally{window.fetch=savedFetch;}
 })()`);
 check(results.every(result=>result.reads===3&&result.streams===2&&result.followed&&result.complete&&result.marks===1&&result.bytes===result.expectedBytes),'retained checkpoint advanced the replay cursor twice or lost growth '+JSON.stringify(results));
 return results;
}

async function assistHandoff(client) {
 const result=await client.evaluate(`(async()=>{
  const savedFetch=fetch,regions={output:h('pre'),status:h('div'),controls:h('div')},view={logs:new AbortController(),runStatus:'running',logStep:{status:'running'}};
  const pane=h('section',{},regions.output);main.append(pane);
  const first='original failure 界\\n'+Array.from({length:749},(_,i)=>'build line '+i+'\\n').join(''),one='rerun one failed\\n',two='rerun two passed\\n',
   banner=n=>'##### Oberth assist cycle '+n+' (operator operator) #####\\nresuming step\\n',
   complete=first+banner(1)+one+banner(2)+two+'##### Oberth step exited 0\\n',
   lines=complete.split('\\n').slice(0,-1),cut=lines.length-500,tail=lines.slice(cut).join('\\n')+'\\n',marks=[750,751,753,754,756];
  let reads=0,node,selected,removed=0,mutations=0,observer;
  window.fetch=(path,options)=>{
   if(path.startsWith('/assist-handoff/logs?')) {
    if(++reads===1)return Promise.resolve(new Response(JSON.stringify({meta:{follow:true},containers:[{node_id:'vet',container:'main'}]})));
    if(reads===2){
     updateSelectedStep(view,{status:'passed'});
     node=regions.output.firstChild;const range=document.createRange();range.setStart(node,0);range.setEnd(node,8);getSelection().removeAllRanges();getSelection().addRange(range);selected=getSelection().toString();
     observer=new MutationObserver(records=>{mutations+=records.length;removed+=records.filter(record=>[...record.removedNodes].includes(node)).length;});observer.observe(regions.output,{childList:true,characterData:true,subtree:true});
    }
    return Promise.resolve(new Response(JSON.stringify({content:reads===2?complete:tail,meta:{assist_lines:reads===2?marks:marks.filter(line=>line>=cut).map(line=>line-cut)}})));
   }
   if(path.startsWith('/assist-handoff/containerlog/stream?'))return Promise.resolve(new Response(first+one+two));
   return savedFetch(path,options);
  };
  try{await loadLog(view,'/assist-handoff',{},regions,false);await new Promise(resolve=>{const test=()=>{if(!view.logBusy)resolve();else setTimeout(test,10);};test();});await loadLog(view,'/assist-handoff',{},regions,false);await Promise.resolve();return {reads,removed,mutations,complete:regions.output.textContent===complete,text:regions.output.textContent,sameNode:node===regions.output.firstChild,selection:getSelection().toString(),selected,marks:regions.output.querySelectorAll('.assist-log-mark').length};}
  finally{observer?.disconnect();view.logs.abort();window.fetch=savedFetch;getSelection().removeAllRanges();pane.remove();}
 })()`);
 check(result.reads===4&&result.complete&&result.marks===2&&result.removed===0&&result.mutations>0&&result.sameNode&&result.selection===result.selected&&result.selection==='original','assist handoff cleared native output or lost server segments '+JSON.stringify(result));
 return result;
}

async function openAssistLog() {
 const client=await launch({env:{OBERTH_UI_HELD_LOG:'1'},artifacts:process.env.OBERTH_UI_ARTIFACTS+'/assist-open'});
 try {
  await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:`
   const originalFetch=fetch;window.assistReads={logs:0,streams:0};window.fetch=(path,options)=>{const url=new URL(path,location.href);if(url.pathname.endsWith('/logs'))assistReads.logs++;if(url.pathname.endsWith('/containerlog/stream'))assistReads.streams++;return originalFetch(path,options);};`});
  await client.loaded('/runs/'+'d'.repeat(32),'.terminal pre');
  const wait=condition=>deadline('open assist stream',()=>client.evaluate(`new Promise(resolve=>{const check=()=>{if(${condition})resolve();else setTimeout(check,10);};check();})`));
  await wait(`document.querySelector('.terminal pre').textContent.includes('oberth-hold')`);
  await client.evaluate(`(()=>{
   const output=document.querySelector('.terminal pre');window.assistNode=output.firstChild;window.assistObserved={removed:0,mutations:0};
   const range=document.createRange();range.setStart(assistNode,0);range.setEnd(assistNode,8);getSelection().removeAllRanges();getSelection().addRange(range);
   window.assistObserver=new MutationObserver(records=>{assistObserved.mutations+=records.length;assistObserved.removed+=records.filter(record=>[...record.removedNodes].includes(assistNode)).length;});assistObserver.observe(output,{childList:true,characterData:true,subtree:true});
  })()`);
  await pause(1200);
  const held=await client.evaluate(`({...assistReads,...assistObserved})`);
  check(held.logs===2&&held.streams===1&&held.mutations===0,'native stream ended before assist checkpoint '+JSON.stringify(held));
  await client.evaluate(`fetch('/example/held-log/assist',{method:'POST'}).then(response=>{if(!response.ok)throw Error('assist refused');})`);
  await pause(3500);
  const inspect=()=>client.evaluate(`({...assistReads,...assistObserved,text:document.querySelector('.terminal pre').textContent,sameNode:assistNode===document.querySelector('.terminal pre').firstChild,selection:getSelection().toString(),marks:document.querySelectorAll('.terminal pre .assist-log-mark').length})`);
  const live=await inspect();
  check(live.streams===2&&live.logs===3&&live.marks===1&&live.sameNode&&live.selection==='stats.go'&&live.removed===0,'open native stream hid assist banner or lost selection '+JSON.stringify(live));
  await client.evaluate(`fetch('/example/held-log/exit',{method:'POST'}).then(response=>{if(!response.ok)throw Error('exit refused');})`);
  await wait(`document.querySelector('.terminal pre').textContent.endsWith('##### Oberth step exited 0\\n')`);
  const final=await inspect();
  check(final.removed===0&&final.sameNode&&final.selection==='stats.go'&&final.marks===1&&final.text===live.text+'##### Oberth step exited 0\n','assist exit cleared or refilled log '+JSON.stringify(final));
  await client.evaluate('assistObserver.disconnect();getSelection().removeAllRanges()');client.checkFatal();return {held,live,final};
 }finally{await client.close();}
}

async function failedAssistCheckpoint(client) {
 const result=await client.evaluate(`(async()=>{
  const savedFetch=fetch,regions={output:h('pre'),status:h('div'),controls:h('div')},view={logs:new AbortController(),runStatus:'running',logStep:{status:'running'}};
  const pane=h('section',{},regions.output);main.append(pane);
  const first='original failure\\n',native=first+first,banner='##### Oberth assist cycle 1\\nresuming step\\ncheckpoint output unavailable\\n',
   checkpoint=first+banner,complete=checkpoint+first+'##### Oberth step exited 0\\n';
  let reads=0,streams=0,node,selected,removed=0,replacements=0,observer;const states=[];
  const replace=regions.output.replaceChildren;regions.output.replaceChildren=function(...nodes){if(node)replacements++;return replace.apply(this,nodes);};
  window.fetch=(path,options)=>{
   if(path.startsWith('/failed-assist/logs?')) {
    reads++;
    if(reads===1)return Promise.resolve(new Response(JSON.stringify({meta:{follow:true},containers:[{node_id:'vet',container:'main'}]})));
    if(reads===2){
     node=regions.output.firstChild;const range=document.createRange();range.setStart(node,0);range.setEnd(node,8);getSelection().removeAllRanges();getSelection().addRange(range);selected=getSelection().toString();
     observer=new MutationObserver(records=>{removed+=records.filter(record=>[...record.removedNodes].includes(node)).length;});observer.observe(regions.output,{childList:true,subtree:true});
    }
    states.push(regions.output.textContent);
    const meta={assist_lines:[1,2,3],...(reads===2?{follow:true,follow_skip_bytes:first.length}:reads===3?{waiting:true}:reads===4?{copying:true}:{assist_lines:[1,2,3,5]})};
    return Promise.resolve(new Response(JSON.stringify({content:reads<5?checkpoint:complete,meta,containers:[{node_id:'vet',container:'main'}]})));
   }
   if(path.startsWith('/failed-assist/containerlog/stream?')){streams++;return Promise.resolve(new Response(native));}
   return savedFetch(path,options);
  };
  try{
   await loadLog(view,'/failed-assist',{},regions,false);await Promise.resolve();
   const exact=regions.output.textContent===complete,emptyRegions={output:h('pre'),status:h('div'),controls:h('div')};appendLive(emptyRegions,native);
   const emptyMerged=mergeSnapshot(emptyRegions,banner,[0,1,2]);await Promise.resolve();
   return {reads,streams,states,removed,replacements,exact,emptyMerged,unchanged:regions.output.textContent===complete&&emptyRegions.output.textContent===native,sameNode:node.parentNode===regions.output,selection:getSelection().toString(),selected,marks:regions.output.querySelectorAll('.assist-log-mark').length};
  }finally{observer?.disconnect();view.logs.abort();window.fetch=savedFetch;getSelection().removeAllRanges();pane.remove();}
 })()`);
 check(result.reads===5&&result.streams===2&&result.exact&&result.unchanged&&!result.emptyMerged&&result.replacements===0&&result.removed===0&&result.sameNode&&result.selection===result.selected&&result.selection==='original'&&result.marks===1&&result.states.slice(1).every(text=>text===result.states[1]),'failed assist checkpoint refilled native output during waiting, copying or final capture '+JSON.stringify(result));
 return result;
}

import {check,deadline} from './cdp.mjs';

export async function logHandoff(client) {
 await client.loaded('/runs/33333333','.terminal pre');
 const finished=await finishedLog(client),reconnect=await reconnectLog(client),checkpointRotation=await rotatedCheckpoint(client),rotationReplays=await rotatedReplays(client),replayIdentity=await replaySources(client),unicode=await unicodeReconnect(client);
 const multipleRotations=await uncapturedRotations(client);
 return {finished,reconnect,checkpointRotation,rotationReplays,replayIdentity,unicode,multipleRotations};
}

async function finishedLog(client) {
 const result=await deadline('finishing live log',()=>client.evaluate(`(async()=>{
  const original=fetch,view={logs:new AbortController(),runStatus:'running',logStep:{status:'running'}},regions={output:h('pre'),status:h('div'),controls:h('div')};
  const pane=h('section',{},regions.status,regions.output);main.append(pane);
  const lines=Array.from({length:750},(_,i)=>'build line '+i+'\\n'),content=lines.join(''),tail=lines.slice(-500).join('');
  const snapshots=[{meta:{follow:true},containers:[{node_id:'build',container:'main'}]},
   {content:'',meta:{waiting:true}},
   {content:lines.slice(0,40).join(''),meta:{copying:true}},
   {content:lines.slice(100,600).join(''),meta:{copying:true}},
   {content:tail,meta:{copying:true}},{content:tail,meta:{}},{content:tail,meta:{}}];
  let reads=0,streams=0,removals=0,empty=0,shrinks=0,minimum=content.length;
  const states=[],observer=new MutationObserver(records=>{removals+=records.reduce((n,r)=>n+r.removedNodes.length,0);minimum=Math.min(minimum,regions.output.textContent.length);});
  window.fetch=(path,options)=>{
   if(path.startsWith('/example/finish/logs?')){
    if(reads===2){view.runStatus='passed';updateSelectedStep(view,{status:'passed'});}
    if(reads>0)states.push({source:regions.streamSource,text:regions.output.textContent.length});
    return Promise.resolve(new Response(JSON.stringify(snapshots[reads++])));
   }
   if(path.startsWith('/example/finish/containerlog/stream?')){streams++;return Promise.resolve(new Response(content));}
   return original(path,options);
  };
  try{
   const loading=loadLog(view,'/example/finish',{},regions,false);
   await new Promise(resolve=>{const test=()=>{if(regions.output.textContent===content)resolve();else setTimeout(test,10);};test();});
   const node=regions.output.firstChild,range=document.createRange();range.setStart(node,0);range.setEnd(node,10);getSelection().removeAllRanges();getSelection().addRange(range);
   const replace=regions.output.replaceChildren;
   regions.output.replaceChildren=function(...nodes){const before=this.textContent.length;replace.apply(this,nodes);if(!this.textContent)empty++;if(this.textContent.length<before)shrinks++;};
   observer.observe(regions.output,{childList:true,characterData:true,subtree:true});
   await loading;
   await new Promise(resolve=>{const test=()=>{if(!view.logBusy)resolve();else setTimeout(test,10);};test();});
   return {reads,streams,status:view.logStep.status,removals,empty,shrinks,minimum,expected:content.length,complete:regions.output.textContent===content,sameNode:node===regions.output.firstChild,selection:getSelection().toString(),source:regions.streamSource,states};
  }finally{view.logs.abort();observer.disconnect();window.fetch=original;pane.remove();}
 })()`));
 check(result.reads===7&&result.streams===1&&result.status==='passed'&&result.complete&&result.minimum===result.expected&&result.shrinks===0&&result.empty===0&&result.removals===0&&result.sameNode&&result.selection==='build line','finishing log shrank or lost its selection '+JSON.stringify(result));
 check(result.states.every(state=>state.source)&&result.source,'stream continuity retired before the completion refresh '+JSON.stringify(result));
 return result;
}

async function reconnectLog(client) {
 const result=await client.evaluate(`(async()=>{
  const original=fetch,regions={output:h('pre'),status:h('div')},signal=new AbortController().signal,target={node_id:'build',container:'main'};
  const old='old output\\n'.repeat(750),fresh='rotated output\\n',rotation='source log rotated; earlier rerun output may be missing\\n';let content=old,resets=0,removals=0,calls=0;
  window.fetch=(path,options)=>path.startsWith('/example/rotate/')?(calls++,Promise.resolve(new Response(content))):original(path,options);
  try{
   await streamLog('/example/rotate',target,{regions,signal});
   const before={text:regions.output.textContent.length,bytes:regions.streamReplay?.offset};
   const replace=regions.output.replaceChildren;regions.output.replaceChildren=function(...nodes){resets++;removals+=this.childNodes.length;return replace.apply(this,nodes);};
   content=fresh;await streamLog('/example/rotate',target,{regions,signal});
   const rotated={text:regions.output.textContent,bytes:regions.streamReplay?.offset,resets};
   await streamLog('/example/rotate',target,{regions,signal});
   const node=regions.output.firstChild;
   await streamLog('/example/rotate',target,{regions,signal});
   return {before,rotated,calls,resets,removals,expected:old+rotation+fresh,text:regions.output.textContent,bytes:regions.streamReplay?.offset,sameNode:node===regions.output.firstChild};
  }finally{window.fetch=original;}
 })()`);
 check(result.before.bytes===result.before.text&&result.rotated.text.startsWith('old output\n')&&result.rotated.text.endsWith('source log rotated; earlier rerun output may be missing\n')&&result.rotated.bytes===0&&result.resets===0&&result.removals===0&&result.text===result.expected&&result.bytes===15&&result.sameNode&&result.calls===4,'short reconnect hid rotated output or reset repeatedly '+JSON.stringify(result));
 return result;
}

async function rotatedCheckpoint(client) {
 const result=await deadline('rotated assist checkpoint',()=>client.evaluate(`(async()=>{
  const savedFetch=fetch,savedWait=waitRetry,regions={output:h('pre'),status:h('div'),controls:h('div')},view={logs:new AbortController(),runStatus:'running',logStep:{status:'running'}};
  const pane=h('section',{},regions.output);main.append(pane);
  const prefix='old failed log\\n',banner='##### Oberth assist cycle 1\\nresuming step\\n',checkpoint=prefix+banner,
   rotation='source log rotated; earlier rerun output may be missing\\n',latest=checkpoint+'##### Oberth assist cycle 2\\nresuming step\\n',complete=latest+rotation+'new\\nagain\\n';
  let reads=0,streams=0,replacements=0,node,selected;const states=[];
  waitRetry=async()=>{};
  const replace=regions.output.replaceChildren;regions.output.replaceChildren=function(...nodes){if(node)replacements++;return replace.apply(this,nodes);};
  window.fetch=(path,options)=>{
   if(path.startsWith('/checkpoint-rotation/logs?')) {
    reads++;states.push(regions.output.textContent);
    if(reads===2){
     node=regions.output.firstChild;const range=document.createRange();range.setStart(node,0);range.setEnd(node,3);getSelection().removeAllRanges();getSelection().addRange(range);selected=getSelection().toString();
    }
    return Promise.resolve(new Response(JSON.stringify(reads<=3?
     {content:reads<3?checkpoint:latest,containers:[{node_id:'vet',container:'main'}],meta:{follow:true,follow_skip_bytes:15,assist_lines:reads<3?[1,2]:[1,2,3,4]}}:
     {content:complete,meta:{assist_lines:[1,2,3,4,5]}})));
   }
   if(path.startsWith('/checkpoint-rotation/containerlog/stream?'))return Promise.resolve(new Response(++streams<3?'new\\n':'new\\nagain\\n'));
   return savedFetch(path,options);
  };
  try{
   await loadLog(view,'/checkpoint-rotation',{},regions,false);
   const checkpoint=regions.streamCheckpoint,followed=streams,cancelled=new AbortController();cancelled.abort();
   await streamLog('/checkpoint-rotation',{node_id:'vet',container:'main'},{regions,signal:cancelled.signal,snapshot:{content:'stale checkpoint',skip:999,marked:[]}});
   return {reads,streams:followed,abortedStable:checkpoint===regions.streamCheckpoint,states,replacements,text:regions.output.textContent,complete:regions.output.textContent===complete,bytes:regions.streamReplay?.offset,
    sameNode:node===regions.output.firstChild,selection:getSelection().toString(),selected,marks:regions.output.querySelectorAll('.assist-log-mark').length};
  }finally{view.logs.abort();window.fetch=savedFetch;waitRetry=savedWait;getSelection().removeAllRanges();pane.remove();}
 })()`));
 check(result.reads===4&&result.streams===3&&result.abortedStable&&result.complete&&result.bytes===10&&result.replacements===0&&result.sameNode&&result.selection===result.selected&&result.selection==='old'&&result.marks===2,'rotation lost the assist checkpoint or reapplied its obsolete native offset '+JSON.stringify(result));
 check(result.states.slice(1).every(text=>text.startsWith('old failed log\n##### Oberth assist cycle 1\nresuming step\n')),'rotation erased retained history '+JSON.stringify(result));
 return result;
}

async function rotatedReplays(client) {
 const results=await deadline('rotation checkpoint identities',()=>client.evaluate(`(async()=>{
  const savedFetch=fetch,savedWait=waitRetry,results=[];
  waitRetry=async()=>{};
  try{for(const scenario of ['displayed-rerun','equal-offset','changed-offset','early-changed-offset','early-equal-offset','metadata-first']){
   const regions={output:h('pre'),status:h('div'),controls:h('div')},view={logs:new AbortController()},pane=h('section',{},regions.output);main.append(pane);
   const prefix='old failed log\\n',banner=n=>'##### Oberth assist cycle '+n+'\\nresuming step\\n',checkpoint=prefix+banner(1),
    rotation='source log rotated; earlier rerun output may be missing\\n',rerun='rerun before cut\\n',fresh=scenario==='early-changed-offset'?'new\\n':scenario==='changed-offset'?'new\\nagain\\n':'new\\nmore lines\\n',
    early=scenario.startsWith('early-'),metadataFirst=scenario==='metadata-first',generation=metadataFirst?3:1,
    latest=checkpoint+(metadataFirst?rerun:'')+rotation+fresh+banner(2),tail='cycle 2 output\\n',displayed=scenario==='displayed-rerun',
    cycle2Line=latest.slice(0,latest.indexOf(banner(2))).split('\\n').length-1,
    complete=displayed?checkpoint+rerun+rotation+'new\\n':latest+tail;
   let reads=0,streams=0,replacements=0,node,selected;const states=[];
   const replace=regions.output.replaceChildren;regions.output.replaceChildren=function(...nodes){if(node)replacements++;return replace.apply(this,nodes);};
   window.fetch=(path,options)=>{
    if(path.startsWith('/rotation-identity/logs?')){
     reads++;states.push({text:regions.output.textContent,replay:{...regions.streamReplay},checkpoint:regions.streamCheckpoint&&{...regions.streamCheckpoint}});
     if(reads===2){node=regions.output.firstChild;const range=document.createRange();range.setStart(node,0);range.setEnd(node,3);getSelection().removeAllRanges();getSelection().addRange(range);selected=getSelection().toString();}
     const done=reads===((displayed||early||metadataFirst)?5:6),captured=!displayed&&reads>=((early||metadataFirst)?2:4);
     return Promise.resolve(new Response(JSON.stringify({content:done?complete:captured?latest:checkpoint,
      containers:[{node_id:'vet',container:'main'}],meta:{follow:!done,follow_skip_bytes:captured?fresh.length:15,follow_generation:captured?generation:0,
       assist_lines:captured?[1,2,cycle2Line,cycle2Line+1]:[1,2]}})));
    }
    if(path.startsWith('/rotation-identity/containerlog/stream?')){
     streams++;
     const content=displayed?(streams===1?prefix+rerun:'new\\n'):
      metadataFirst?(streams===1?prefix+rerun:fresh+tail):
      early?(streams===1?'new\\n':fresh+tail):streams<=2?'new\\n':streams===3?fresh:fresh+tail;
     return Promise.resolve(new Response(content));
    }
    return savedFetch(path,options);
   };
   try{
    await loadLog(view,'/rotation-identity',{},regions,false);
    results.push({scenario,reads,streams,states,complete:regions.output.textContent===complete,text:regions.output.textContent,expected:complete,
     replacements,sameNode:node===regions.output.firstChild,selection:getSelection().toString(),selected,marks:regions.output.querySelectorAll('.assist-log-mark').length,
     replay:regions.streamReplay,checkpoint:regions.streamCheckpoint,freshBytes:fresh.length,generation,
     trusted:[...regions.output.querySelectorAll('.assist-banner')].map(node=>node.textContent)});
   }finally{view.logs.abort();getSelection().removeAllRanges();pane.remove();}
  }return results;}finally{window.fetch=savedFetch;waitRetry=savedWait;}
 })()`));
 check(results.every(result=>result.complete&&result.replacements===0&&result.sameNode&&result.selection===result.selected&&result.selection==='old'&&result.marks===(result.scenario==='displayed-rerun'?1:2)),
  'rotation duplicated a displayed checkpoint or captured native output '+JSON.stringify(results));
 check(results.every(result=>result.replay.source===JSON.stringify(['/rotation-identity','vet','main'])&&result.replay.generation===(result.scenario==='displayed-rerun'?0:result.generation)&&result.replay.rotated===(result.scenario==='displayed-rerun')&&result.replay.offset===(result.scenario==='displayed-rerun'?4:result.freshBytes+15)&&result.checkpoint.generation===(result.scenario==='displayed-rerun'?0:result.generation)),
  'rotation reused a cursor from another source or generation '+JSON.stringify(results));
 check(results.every(result=>result.trusted.every(text=>text.startsWith('##### Oberth assist cycle ')||text==='resuming step\n')),
  'rotation gave native output server provenance '+JSON.stringify(results));
 check(results.filter(result=>result.scenario.startsWith('early-')||result.scenario==='metadata-first').every(result=>result.states.slice(2).every(state=>state.text===result.expected)),
  'early checkpoint duplicated native output before terminal refresh '+JSON.stringify(results));
 return results;
}

async function replaySources(client) {
 const result=await client.evaluate(`(async()=>{
  const savedFetch=fetch,regions={output:h('pre'),status:h('div')},signal=new AbortController().signal,target={node_id:'vet',container:'main'},
   checkpoint='old failed log\\n##### Oberth assist cycle 1\\nresuming step\\n',snapshot={content:checkpoint,skip:15,generation:0,marked:[1,2]},
   rotation='source log rotated; earlier rerun output may be missing\\n',fresh='new\\n',other='other\\n',sidecar='sidecar\\n';
  let content='old failed log\\n'+'history\\n'.repeat(140000);const states=[];
  resetLog(regions,checkpoint);
  window.fetch=(path,options)=>path.startsWith('/source-identity/')?Promise.resolve(new Response(content)):savedFetch(path,options);
  const follow=async(target,snapshot)=>{await streamLog('/source-identity',target,{regions,signal,snapshot});states.push({...regions.streamReplay});};
  try{
   await follow(target,snapshot);const trimmed=regions.streamCheckpoint.end<0;
   content=fresh;await follow(target,snapshot);await follow(target,snapshot);await follow(target,snapshot);
   const retired={...regions.streamCheckpoint};
   content=other;await follow({...target,node_id:'build'});
   content=sidecar;await follow({...target,node_id:'build',container:'sidecar'});
   return {trimmed,states,retired,bounded:regions.liveBytes<=1048576,complete:regions.output.textContent.endsWith(rotation+fresh+other+sidecar),rotations:regions.output.textContent.split(rotation).length-1};
  }finally{window.fetch=savedFetch;}
 })()`);
 check(result.trimmed&&result.bounded&&result.complete&&result.rotations===1&&result.retired.generation===0&&result.retired.offset===15&&
  result.states.every(state=>state.generation===0)&&result.states.map(state=>state.rotated).join(',')==='false,true,true,true,false,false'&&result.states.map(state=>state.offset).join(',')==='1120015,0,4,4,6,8'&&
  result.states[4].source===JSON.stringify(['/source-identity','build','main'])&&result.states[5].source===JSON.stringify(['/source-identity','build','sidecar']),
  'replay reused a trimmed checkpoint or another container cursor '+JSON.stringify(result));
 return result;
}

export async function uncapturedRotations(client) {
 const results=await deadline('uncaptured native rotations',()=>client.evaluate(`(async()=>{
  const savedFetch=fetch,savedWait=waitRetry,results=[],path='/api/runs/19561956195619561956195619561956';
  const initial=await get(path+'/logs?step=0&raw=true'),captured=await get(path+'/logs?step=1&raw=true'),archived=await get(path+'/logs?step=2&raw=true');
  waitRetry=async()=>{};
  try{for(const scenario of ['early','displayed','displayed-tail','three','terminal-first','terminal-early','terminal-partial-tail']){
   const regions={output:h('pre'),status:h('div'),controls:h('div')},view={logs:new AbortController()},pane=h('section',{},regions.output);main.append(pane);
   const rotation='source log rotated; earlier rerun output may be missing\\n',middle='middle\\n',fresh='new\\n',tail='cycle 2 output\\n',
    native=scenario==='three'?[middle,middle,'short\\n','short\\n',fresh]:[middle,middle,fresh],
    terminal=scenario.startsWith('terminal'),captureAt=native.length+(scenario.startsWith('displayed')||terminal&&scenario!=='terminal-early'?2:1),doneAt=terminal?captureAt:captureAt+3,
    history=initial.content+rotation+middle+rotation+(scenario==='three'?'short\\n'+rotation:''),
    expected=history+fresh+'##### Oberth assist cycle 2\\nresuming step\\n'+tail;
   let reads=0,streams=0,replacements=0,node;const states=[];
   const replace=regions.output.replaceChildren;regions.output.replaceChildren=function(...nodes){if(node)replacements++;return replace.apply(this,nodes);};
   window.fetch=(url,options)=>{
    if(url.startsWith('/uncaptured-rotation/logs?')){
     reads++;states.push({text:regions.output.textContent,replay:{...regions.streamReplay},marks:regions.output.querySelectorAll('.assist-log-mark').length});
     if(reads===2){node=regions.output.firstChild;const range=document.createRange();range.setStart(node,0);range.setEnd(node,3);getSelection().removeAllRanges();getSelection().addRange(range);}
     const snapshot=reads===captureAt+1?{...captured,meta:{...captured.meta,assist_lines:[]}}:reads>=captureAt?captured:initial;
     return Promise.resolve(new Response(JSON.stringify(reads>=doneAt?archived:snapshot)));
    }
    if(url.startsWith('/uncaptured-rotation/containerlog/stream?')){
     const content=streams<native.length?native[streams]:scenario==='terminal-partial-tail'?fresh+tail.slice(0,7):reads<captureAt&&scenario!=='displayed-tail'&&scenario!=='terminal-first'?fresh:fresh+tail;streams++;
     return Promise.resolve(new Response(content));
    }
    return savedFetch(url,options);
   };
   try{
    await loadLog(view,'/uncaptured-rotation',{},regions,false);
    // Queued completion reads must keep the same sparse retained pieces.
    if(terminal)for(let i=0;i<2;i++)await loadLog(view,'/uncaptured-rotation',{},regions,false);
    results.push({scenario,reads,streams,captureAt,states,text:regions.output.textContent,expected,replacements,sameNode:node===regions.output.firstChild,
     selection:getSelection().toString(),replay:regions.streamReplay,checkpoint:regions.streamCheckpoint,initial:initial.meta,captured:captured.meta,archived:archived.meta,
     marks:regions.output.querySelectorAll('.assist-log-mark').length,trusted:[...regions.output.querySelectorAll('.assist-banner')].map(node=>node.textContent)});
   }finally{view.logs.abort();getSelection().removeAllRanges();pane.remove();}
  }return results;}finally{window.fetch=savedFetch;waitRetry=savedWait;}
 })()`));
 check(results.every(r=>r.initial.follow_skip_bytes===15&&!r.initial.follow_generation&&r.captured.follow_generation===1&&r.captured.follow_skip_bytes===4),
  'rotation example did not use persisted capture metadata '+JSON.stringify(results));
 check(results.every(r=>!r.archived.follow&&r.archived.follow_generation===1&&r.archived.follow_skip_bytes===19),
  'archived rotation did not retain the server source cursor '+JSON.stringify(results));
 check(results.filter(r=>r.scenario.startsWith('terminal')).every(r=>r.reads===r.captureAt+2&&r.streams===r.captureAt-1&&r.text===r.expected),
  'terminal-first archive duplicated or reordered native output '+JSON.stringify(results));
 check(results.every(r=>r.replacements===0&&r.sameNode&&r.selection==='old'&&r.text===r.expected&&r.marks===2&&
  (r.scenario.startsWith('terminal')||r.states[r.captureAt+1].marks===0&&r.states[r.captureAt+2].marks===2)&&r.states.slice(r.captureAt).every(state=>state.text===r.expected)),
  'uncaptured rotations duplicated output or lost displayed history '+JSON.stringify(results));
 check(results.every(r=>r.checkpoint.generation===1&&r.checkpoint.offset===19&&
  (r.scenario.startsWith('terminal')||r.replay.generation===1&&!r.replay.rotated&&r.replay.offset===19)&&r.trusted.every(text=>text.startsWith('##### Oberth assist cycle ')||text==='resuming step\n'||text==='source log rotated; earlier rerun output may be missing\n')),
  'uncaptured rotations confused native and captured generations '+JSON.stringify(results));
 return results;
}

async function unicodeReconnect(client) {
 const result=await client.evaluate(`(async()=>{
  const original=fetch,encoder=new TextEncoder(),target={node_id:'build',container:'main'},signal=new AbortController().signal,results=[];
  try{
   for(const fail of [false,true])for(const character of ['é','€','😀'])for(let split=1;split<encoder.encode(character).length;split++){
    const regions={output:h('pre'),status:h('div')},bytes=encoder.encode('prefix '+character+' done\\n');let opening=0;
    window.fetch=(path,options)=>{
     if(!path.startsWith('/example/unicode/'))return original(path,options);
     const first=opening++===0;let sent=false;
     return Promise.resolve(new Response(new ReadableStream({pull(controller){
      if(sent){if(first&&fail)controller.error(new Error('broken connection'));else controller.close();return;}
      sent=true;controller.enqueue(first?bytes.slice(0,7+split):bytes);
     }})));
    };
    try{await streamLog('/example/unicode',target,{regions,signal});}catch(error){if(!fail)throw error;}
    const partial={text:regions.output.textContent,bytes:regions.streamReplay?.offset};
    await streamLog('/example/unicode',target,{regions,signal});
    await streamLog('/example/unicode',target,{regions,signal});
    results.push({fail,character,split,partial,text:regions.output.textContent,bytes:regions.streamReplay?.offset,expected:bytes.length});
   }
   const raw=[];
   for(const bytes of [new Uint8Array([0xef,0xbb,0xbf,0xff,0xe0,0x80,0x61]),new Uint8Array([0xc2,0xe2,0x82,0xac])]){
    const regions={output:h('pre'),status:h('div')};let opening=0,partial;
    window.fetch=()=>{
     const first=opening++===0;let sent=false;
     return Promise.resolve(new Response(new ReadableStream({pull(controller){
      if(sent){controller.close();return;}sent=true;controller.enqueue(first?bytes.slice(0,2):bytes);
     }})));
    };
    await streamLog('/example/unicode',target,{regions,signal});partial={text:regions.output.textContent,bytes:regions.streamReplay?.offset};
    await streamLog('/example/unicode',target,{regions,signal});const text=regions.output.textContent;
    await streamLog('/example/unicode',target,{regions,signal});
    raw.push({bytes:regions.streamReplay?.offset,expected:bytes.length,stable:regions.output.textContent===text,complete:text===new TextDecoder('utf-8',{ignoreBOM:true}).decode(bytes),partial});
   }
   return {results,raw};
  }finally{window.fetch=original;}
 })()`);
 check(result.results.every(item=>item.partial.text==='prefix '&&item.partial.bytes===7&&item.text==='prefix '+item.character+' done\n'&&item.bytes===item.expected),'reconnect lost or duplicated a split UTF-8 character '+JSON.stringify(result));
 check(result.raw.every(item=>item.bytes===item.expected&&item.stable&&item.complete)&&result.raw[0].partial.bytes===0&&result.raw[1].partial.bytes===1&&result.raw[1].partial.text==='�','replay cursor counted bytes before they were shown '+JSON.stringify(result.raw));
 return result;
}

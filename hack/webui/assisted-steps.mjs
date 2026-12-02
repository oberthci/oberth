import {check} from './cdp.mjs';

export async function assistedSteps(client) {
 await client.loaded('/runs/22222222', '.steps .row');
 const results=[];
 for(const theme of ['light','dark','mono','color']) {
  await client.evaluate(`document.documentElement.dataset.theme=${JSON.stringify(theme)}`);
  const rows=await client.evaluate(`(()=>{
   const steps=[{plan_path:'build',name:'build',status:'passed',credential_intent:true,assist_count:3},
    {plan_path:'',name:'root',status:'failed',assist_count:2},{plan_path:'build/child',name:'build',status:'passed',assist_count:0},
    {plan_path:'plain',name:'plain',status:'passed'}];
   const probe=h('div',{class:'steps'});probe.append(...stepRows({},steps,'',null));document.body.append(probe);
   const value=Array.from(probe.querySelectorAll('.row')).map(row=>{
    const mark=row.querySelector('.assist-mark'),svg=mark?.querySelector('svg'),path=svg?.querySelector('path');
    return {key:row.dataset.key,columns:row.children.length,height:row.getBoundingClientRect().height,
     count:mark?.title||'',label:mark?.getAttribute('aria-label')||'',secret:Boolean(row.querySelector('.secret')),
     status:row.querySelector('.state').textContent.trim(),marksInSlot:row.children[2].querySelectorAll('.assist-mark').length,
     colour:mark?getComputedStyle(mark).color:null,fill:path?getComputedStyle(path).fill:null,
     size:svg?[svg.getBoundingClientRect().width,svg.getBoundingClientRect().height]:null,
     path:path?.getAttribute('d')||'',glyphs:row.querySelectorAll('.assist-mark').length};
   });probe.remove();return value;
  })()`);
  check(rows.map(row=>row.count).join('|')==='assisted ×3|assisted ×2||','wrong per-step assistance counts '+JSON.stringify({theme,rows}));
  check(rows.every(row=>row.columns===4&&row.height===37)&&rows[0].secret&&rows[0].marksInSlot===1,'assistance changed the step layout or secret mark '+JSON.stringify({theme,rows}));
  check(rows.map(row=>row.status).join('|')==='passed|failed|passed|passed'&&rows.map(row=>row.glyphs).join('|')==='1|1|0|0','assistance changed statuses or marked zero cycles '+JSON.stringify({theme,rows}));
  for(const row of rows.filter(row=>row.glyphs)) {
   const rgb=row.colour.match(/[\d.]+/g).slice(0,3).map(Number);
   check(row.label===row.count&&row.path&&row.fill===row.colour&&row.size.every(size=>size===11)&&rgb[0]>rgb[2]&&rgb[1]>rgb[2],'wrench is not tiny, yellow and labelled '+JSON.stringify({theme,row}));
  }
  results.push({theme,rows});
 }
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
 results.push({logs,live:await liveAssistLog(client),ahead:await assistCheckpointAhead(client)});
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
   states.push({read:reads,text:regions.output.textContent,marks:regions.output.querySelectorAll('.assist-log-mark').length,markedAt,bytes:regions.streamBytes});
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
    trusted:spans.map(span=>span.textContent),positions,expectedStart:prefix.length,bytes:regions.streamBytes,expectedBytes:native.length,accounted:[...regions.output.childNodes].reduce((sum,node)=>sum+node.logBytes,0)===regions.liveBytes,gutter:regions.gutter.textContent};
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
    results.push({clipped,reads,streams,followed,complete:regions.output.textContent===complete,marks:regions.output.querySelectorAll('.assist-log-mark').length,bytes:regions.streamBytes,expectedBytes:native.length});
   }finally{view.logs.abort();}
  }return results;}finally{window.fetch=savedFetch;}
 })()`);
 check(results.every(result=>result.reads===3&&result.streams===2&&result.followed&&result.complete&&result.marks===1&&result.bytes===result.expectedBytes),'retained checkpoint advanced the replay cursor twice or lost growth '+JSON.stringify(results));
 return results;
}

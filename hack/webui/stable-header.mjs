import {writeFile} from 'node:fs/promises';
import {check,deadline} from './cdp.mjs';

const summary='assisted ×3 · assisted after live fixes in vet, unit and integration; not evidence';
const workflow='Workflow: workflows/'+ 'nested/'.repeat(14)+'checks.yaml';
const stepReason='credential withheld: default unverified · '+ 'step context '.repeat(16);

async function mouse(client,selector,type='click') {
 await client.evaluate(`(()=>{const node=document.querySelector(${JSON.stringify(selector)});node.scrollIntoView({block:'nearest'});const box=node.getBoundingClientRect(),edge=document.querySelector('header').getBoundingClientRect().bottom;if(box.top<edge)scrollBy(0,box.top-edge-8);})()`);
 const point=await client.evaluate(`(()=>{const box=document.querySelector(${JSON.stringify(selector)}).getBoundingClientRect();return {x:box.x+box.width/2,y:box.y+box.height/2};})()`);
 check(await client.evaluate(`(()=>{const target=document.querySelector(${JSON.stringify(selector)}),hit=document.elementFromPoint(${point.x},${point.y});return target===hit||target.contains(hit);})()`),'summary mouse target obscured '+selector);
 await client.cdp('Input.dispatchMouseEvent',{type:'mouseMoved',...point});
 if(type==='click')for(const event of ['mousePressed','mouseReleased'])await client.cdp('Input.dispatchMouseEvent',{type:event,...point,button:'left',clickCount:1});
 return point;
}
async function key(client,key,code,number) {
 for(const type of ['keyDown','keyUp'])await client.cdp('Input.dispatchKeyEvent',{type,key,code,windowsVirtualKeyCode:number,...(type==='keyDown'&&key==='Enter'?{text:'\r',unmodifiedText:'\r'}:{})});
}
async function opened(client,selector,value,action='') {
 await deadline('summary disclosure '+selector+' '+value+' '+action,()=>client.evaluate(`new Promise(resolve=>{const test=()=>{if(document.querySelector(${JSON.stringify(selector)})?.matches(':popover-open')===${value})resolve();else requestAnimationFrame(test);};test();})`));
}
async function expanded(client,selector) {
 const {result}=await client.cdp('Runtime.evaluate',{expression:`document.querySelector(${JSON.stringify(selector)})`});
 try {
  const {nodes}=await client.cdp('Accessibility.getPartialAXTree',{objectId:result.objectId,fetchRelatives:false});
  return nodes[0].properties.find(property=>property.name==='expanded')?.value.value;
 } finally {await client.cdp('Runtime.releaseObject',{objectId:result.objectId});}
}

async function firstOpenFrames(client,width) {
 const selector='.run-reason .summary-text',results=[];
 await client.evaluate('screen.read()');
 await client.evaluate(`document.querySelector('.run-head').style.marginTop='320px';document.body.style.paddingBottom='900px';scrollTo(0,0)`);
 try {
  for(const scroll of [0,160]) {
   await client.evaluate(`scrollTo(0,${scroll});window.summaryFirstFrame=new Promise(resolve=>{
    const trigger=document.querySelector(${JSON.stringify(selector)}),popup=trigger.parentElement.querySelector('.summary-popup');
    trigger.addEventListener('click',()=>requestAnimationFrame(()=>{
     const box=popup.getBoundingClientRect();
     resolve({open:popup.matches(':popover-open'),top:box.top,left:box.left,right:box.right,triggerBottom:trigger.getBoundingClientRect().bottom,scroll:scrollY});
    }),{once:true});
   });true`);
   await mouse(client,selector);
   const frame=await deadline('first open summary frame',()=>client.evaluate('summaryFirstFrame'));
   check(frame.open&&Math.abs(frame.top-frame.triggerBottom-4)<.5&&frame.left>=0&&frame.right<=width,'summary popover misplaced in first open frame '+JSON.stringify({width,scroll,frame}));
   check(frame.scroll===scroll,'summary first-frame scroll fixture did not scroll '+JSON.stringify(frame));
   results.push(frame);
   await mouse(client,selector);
   await opened(client,'.run-reason .summary-popup',false,'first frame close');
  }
  check(results[0].triggerBottom-results[1].triggerBottom===160,'summary trigger did not move after scroll');
  return results;
 } finally {
  await client.evaluate(`document.querySelector('.run-head').style.marginTop='';document.body.style.paddingBottom='';scrollTo(0,0)`);
 }
}

async function disclosures(client,width,theme) {
 const results=[];
 for(const [kind,text] of [['run-reason',summary],['run-file',workflow],['step-reason',stepReason]]) {
  const selector='.'+kind+' .summary-text',popup='.'+kind+' .summary-popup',tip='.'+kind+' .summary-tip';
  const metrics=await client.evaluate(`(()=>{
   const node=document.querySelector(${JSON.stringify(selector)}),box=node.getBoundingClientRect(),style=getComputedStyle(node);
   return {text:node.textContent,label:node.getAttribute('aria-label'),role:node.tagName,tab:node.tabIndex,whiteSpace:style.whiteSpace,ellipsis:style.textOverflow,
    height:box.height,lineHeight:parseFloat(style.lineHeight),truncated:node.scrollWidth>node.clientWidth};
  })()`);
  check(metrics.text===text&&metrics.label===text&&metrics.role==='BUTTON'&&metrics.tab>=0,'summary lost full accessible text '+JSON.stringify({kind,width,metrics}));
  check(Math.abs(metrics.height-metrics.lineHeight)<.5&&metrics.whiteSpace==='nowrap'&&metrics.ellipsis==='ellipsis'&&(width!==320||metrics.truncated),'summary is not one truncated line '+JSON.stringify({kind,width,metrics}));
  await mouse(client,selector,'hover');
  await opened(client,tip,true);
  const hover=await client.evaluate(`(()=>{const node=document.querySelector(${JSON.stringify(tip)}),box=node.getBoundingClientRect();return {text:node.textContent,role:node.getAttribute('role'),visible:node.checkVisibility(),left:box.left,right:box.right};})()`);
  check(hover.visible&&hover.text===text&&hover.role==='tooltip'&&hover.left>=0&&hover.right<=width,'hover lost full summary tooltip '+JSON.stringify({kind,width,hover}));
  await mouse(client,selector);
  await opened(client,popup,true,'mouse');
  const click=await client.evaluate(`(()=>{const node=document.querySelector(${JSON.stringify(popup)}),box=node.getBoundingClientRect();return {text:node.firstElementChild.textContent,role:node.getAttribute('role'),close:node.lastElementChild.textContent,focused:document.activeElement===document.querySelector(${JSON.stringify(selector)}),left:box.left,right:box.right};})()`);
  click.expanded=await expanded(client,selector);
  check(click.text===text&&click.role==='dialog'&&click.close==='×'&&click.focused&&click.expanded===true&&click.left>=0&&click.right<=width,'click lost full summary popover '+JSON.stringify({kind,width,click}));
  if(kind==='run-reason'&&theme==='light') {
   const shot=await client.cdp('Page.captureScreenshot',{format:'png'});
   await writeFile(`${client.artifacts}/summary-popover-${width}.png`,Buffer.from(shot.data,'base64'));
  }
  if(kind==='run-reason') {
   await mouse(client,selector);
   await opened(client,popup,false,'second click');
   check(await expanded(client,selector)===false,'second click did not collapse accessible summary '+kind);
   await mouse(client,selector);
   await opened(client,popup,true,'reopen');
  }
  await mouse(client,popup+' button');
  await opened(client,popup,false,'close');
  const closed=await client.evaluate(`document.activeElement===document.querySelector(${JSON.stringify(selector)})`)&&await expanded(client,selector)===false;
  check(closed,'close did not restore summary focus '+kind);
  await key(client,'Enter','Enter',13);
  await opened(client,popup,true,'Enter');
  await key(client,'Escape','Escape',27);
  await opened(client,popup,false,'Escape');
  check(await client.evaluate(`document.activeElement===document.querySelector(${JSON.stringify(selector)})`),'Escape did not restore summary focus '+kind);
  results.push({kind,...metrics,hover,click,closed});
 }
 const shot=await client.cdp('Page.captureScreenshot',{format:'png'});
 await writeFile(`${client.artifacts}/stable-header-${width}-${theme}.png`,Buffer.from(shot.data,'base64'));
 return results;
}

export async function stableHeader(client) {
 const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:`window.stablePhase=0;
  const original=fetch;window.fetch=async(path,options)=>{
   if(new URL(path,location.href).pathname==='/api/events/wait')return new Promise((resolve,reject)=>options.signal.addEventListener('abort',()=>reject(new DOMException('Aborted','AbortError')),{once:true}));
   if(new URL(path,location.href).pathname!=='/api/runs/33333333')return original(path,options);
   const stableRun=await (await original(path,options)).json();
   const phase=stablePhase,status=['queued','running','running','running','held','passed','failed','cancelled'][phase];
   return new Response(JSON.stringify({...stableRun,status,selected_file:${JSON.stringify(workflow.slice(10))},display_reason:phase===1?'starting containers':phase===3||phase===4?'held for assistance':phase>=5?'assisted after live fixes in vet, unit and integration; not evidence':'',
    started_at:phase?stableRun.created_at:null,finished_at:phase>=5?stableRun.created_at:null,passed:phase>=5?13:0,failed:phase===6?1:0,pending:phase===0?14:0,step_count:14,steps_planned_exact:true,
    assist_count:phase>=5?3:0,assist_steps:['[1].vet','[3].unit','[4].integration'],assist_cycles:[],failure:null}));
  };
 `});
 try {
  await client.loaded('/runs/33333333','.run-summary');
  const results=[];
  for(const width of [320,760,1280]) {
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false});
   for(const theme of ['light','dark','mono','color']) {
    await client.evaluate(`document.documentElement.dataset.theme=${JSON.stringify(theme)}`);
    const phases=[];
    for(let phase=0;phase<8;phase++) {
     await client.evaluate(`stablePhase=${phase};screen.read()`);
     const metrics=await client.evaluate(`(()=>{
      const header=document.querySelector('.run-head'),reason=header.querySelector('.run-reason'),meta=header.querySelector('.run-meta'),row=header.querySelector('.run-summary');
      return {height:header.getBoundingClientRect().height,reasonHeight:reason.getBoundingClientRect().height,reason:reason.querySelector('.summary-text')?.textContent||'',
       metadataTop:meta.getBoundingClientRect().top-header.getBoundingClientRect().top,summaryHeight:row.getBoundingClientRect().height,overflow:document.documentElement.scrollWidth>innerWidth};
     })()`);
     check(metrics.reasonHeight===22,'reason line is not reserved '+JSON.stringify({width,theme,phase,metrics}));
     check(!metrics.overflow,'run page scrolls horizontally '+JSON.stringify({width,theme,phase,metrics}));
     phases.push({phase,...metrics});
    }
    check(new Set(phases.map(item=>item.height)).size===1&&new Set(phases.map(item=>item.metadataTop)).size===1,'run header height changes across lifecycle '+JSON.stringify({width,theme,phases}));
    check(phases[0].reason===''&&phases[1].reason==='starting containers'&&phases[2].reason===''&&phases[5].reason===summary,'lifecycle reason fixture changed '+JSON.stringify(phases));
    await client.evaluate(`(async()=>{stablePhase=5;await screen.read();replace(screen.logHeader,stepHeader({name:'test',status:'passed',display_reason:${JSON.stringify(stepReason)}},false));})()`);
    const disclosure=await disclosures(client,width,theme);
    // Refresh preserves placement and focus both inside and outside the popover.
    await mouse(client,'.run-reason .summary-text');
    await key(client,'Tab','Tab',9);
    check(await client.evaluate(`document.activeElement.matches('.run-reason .summary-popup button')`),'Tab did not enter summary popover');
    const refresh=await client.evaluate(`(async()=>{await screen.read();const popup=document.querySelector('.run-reason .summary-popup'),trigger=document.querySelector('.run-reason .summary-text');return {top:popup.getBoundingClientRect().top,triggerBottom:trigger.getBoundingClientRect().bottom,focused:popup.contains(document.activeElement)};})()`);
    await opened(client,'.run-reason .summary-popup',true,'refresh');
    check(refresh.top>=refresh.triggerBottom,'refreshed popover covers summary '+JSON.stringify({width,theme,refresh}));
    check(refresh.focused,'live refresh lost popover focus');
    await key(client,'Escape','Escape',27);
    await opened(client,'.run-reason .summary-popup',false,'refresh Escape');
    await client.evaluate(`screen.read()`);
    check(await client.evaluate(`document.activeElement.matches('.run-reason .summary-text')`),'live refresh lost summary focus');
    await mouse(client,'.run-reason .summary-text');
    for(let tabs=0;tabs<20&&!await client.evaluate(`document.activeElement.matches('.terminal pre')`);tabs++)await key(client,'Tab','Tab',9);
    check(await client.evaluate(`document.activeElement.matches('.terminal pre')`),'Tab did not leave summary popover');
    const outside=await client.evaluate(`(async()=>{const focused=document.activeElement;await screen.read();return {preserved:document.activeElement===focused,open:document.querySelector('.run-reason .summary-popup').matches(':popover-open')};})()`);
    check(outside.preserved&&outside.open,'live refresh stole focus outside popover '+JSON.stringify({width,theme,outside}));
    await key(client,'Escape','Escape',27);
    await opened(client,'.run-reason .summary-popup',false,'outside Escape');
    check(await client.evaluate(`document.activeElement.matches('.terminal pre')`),'closing popover stole outside focus');
    if(width===320&&theme==='light') {
     await client.evaluate(`stablePhase=1;screen.read()`);
     await mouse(client,'.run-reason .summary-text');
     const cleared=await client.evaluate(`(async()=>{try {stablePhase=2;await screen.read();return {height:document.querySelector('.run-reason').getBoundingClientRect().height,empty:!document.querySelector('.run-reason .summary-text')};}catch(error){return {error:error.message,path:location.pathname,scroll:scrollY,header:document.querySelector('header').getBoundingClientRect().bottom};}})()`);
     check(cleared.empty&&cleared.height===22,'clearing an open reason broke the run refresh '+JSON.stringify(cleared));
     await client.evaluate(`stablePhase=5;screen.read()`);
     const point=await mouse(client,'.run-reason .summary-text','hover');
     await client.cdp('Emulation.setTouchEmulationEnabled',{enabled:true,maxTouchPoints:1});
     await client.cdp('Input.dispatchTouchEvent',{type:'touchStart',touchPoints:[{...point,radiusX:2,radiusY:2}]});
     await client.cdp('Input.dispatchTouchEvent',{type:'touchEnd',touchPoints:[]});
     await opened(client,'.run-reason .summary-popup',true,'tap');
     await mouse(client,'.run-reason .summary-popup button');
     await opened(client,'.run-reason .summary-popup',false,'tap close');
     await client.cdp('Emulation.setTouchEmulationEnabled',{enabled:false});
    }
    const firstFrames=theme==='light'&&width!==760?await firstOpenFrames(client,width):[];
    results.push({width,theme,phases,firstFrames,disclosure,refresh,outside});
   }
  }
  return results;
 } finally {await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});}
}

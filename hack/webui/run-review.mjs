import {check,deadline} from './cdp.mjs';
import {classicScrollbar} from './narrow-viewport.mjs';

// Round 3: exercise the first read, neutral notices, and detail without a selected step.
export async function runReview(client) {
 const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:`
  window.reviewScene='attempt';window.reviewReads=[];const reviewFetch=fetch;
  window.fetch=async(path,options)=>{
   const url=new URL(path,location.href);
   if(url.pathname==='/api/runs/22222222/containerlog'||url.pathname==='/api/runs/22222222/logs'){
    reviewReads.push({path:url.pathname,node:url.searchParams.get('node_id')});
    return new Response(JSON.stringify({content:reviewScene==='attempt'?'selected native output\\n':'',display_reason:reviewScene==='running'?'step is running':'',meta:{follow:false}}));
   }
   const response=await reviewFetch(path,options);
   if(url.pathname==='/api/runs'){const page=await response.json();page.runs=[{...page.runs[0],held:true,display_reason:'test failed: exit 2',selected_file:'',assist_count:0}];return new Response(JSON.stringify(page));}
   if(url.pathname!=='/api/runs/22222222')return response;
   const run=await response.json();run.display_reason='';run.assistance_header=null;run.next='';run.advisory='';run.findings=[];run.detail='';
   if(reviewScene==='empty'){run.steps=[];run.detail='DETAIL-ONLY: plan could not be prepared because the workflow input was refused. Read the input and try again.';}
   else if(reviewScene==='long'){
    const failed={plan_path:'p201',name:'failed after first page',status:'failed',display_reason:'exit 2',attempts:[{node_id:'n201'}]};
    run.failed=1;run.steps=url.searchParams.get('view')==='failed'?[failed]:Array.from({length:100},(_,i)=>({plan_path:'p'+i,name:'p'+i,status:'passed',started_at:run.started_at}));run.step_count=250;
   }else{
    run.steps=[{plan_path:'review',name:'test',status:reviewScene==='running'?'running':'passed',started_at:run.started_at,attempt_count:2,attempts:[{node_id:'review-one',pod_name:'first-pod'},{node_id:'review-two',pod_name:'last-pod'}],logs:[{node_id:'review-one',container:'main'},{node_id:'review-two',container:'main'}]}];
   }
   return new Response(JSON.stringify(run));
  };`});
 const results=[];
 try {
  await client.loaded('/runs/22222222','.log-line');
  const first=await deadline('first native read',()=>client.evaluate(`new Promise(resolve=>{const test=()=>{if(reviewReads.length&&!screen.logBusy)resolve({reads:reviewReads,attempt:document.querySelector('.step-attempt select').value,pod:document.querySelector('.step-pod').textContent});else requestAnimationFrame(test);};test();})`));
  check(first.attempt==='1'&&first.pod==='pod last-pod'&&first.reads[0].node==='review-two'&&first.reads[0].path.endsWith('/containerlog'),'default attempt header does not describe its first log read '+JSON.stringify(first));
  for(const width of [1440,1000,899,700,375,320])for(const theme of ['auto','light','dark','mono','color']) {
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false});await classicScrollbar(client,17);
   const attempt=await client.evaluate(`(async()=>{theme(${JSON.stringify(theme)});await new Promise(r=>requestAnimationFrame(r));const select=document.querySelector('.step-attempt select'),line=document.querySelector('.log-line'),box=line.getBoundingClientRect();return {visible:select.checkVisibility(),height:box.height,tools:[...line.querySelectorAll('button')].filter(n=>n.checkVisibility()).every(n=>{const b=n.getBoundingClientRect();return b.right<=box.right+.5&&b.left>=box.left;}),overflow:document.documentElement.scrollWidth>document.documentElement.clientWidth};})()`);
   check((width<700||attempt.visible)&&attempt.height===42&&attempt.tools&&!attempt.overflow,'attempt selector hidden or header clipped '+JSON.stringify({width,theme,attempt}));
   for(const scene of ['passed','running','empty']) {
    await client.evaluate(`(async()=>{reviewScene=${JSON.stringify(scene)};await route();})()`);
    if(scene!=='empty')await deadline('neutral log notice',()=>client.evaluate(`new Promise(resolve=>{const test=()=>{if(!screen.logBusy&&document.querySelector('.log-line'))resolve();else requestAnimationFrame(test);};test();})`));
    const info=await client.evaluate(`(()=>{const detail=document.querySelector('.run-notice'),status=document.querySelector('.log-status'),range=document.createRange();if(detail)range.selectNodeContents(detail);const box=detail?.getBoundingClientRect();return {reason:document.querySelector('.step-reason')?.textContent,status:status?.textContent,detail:detail?.textContent,whole:detail&&[...range.getClientRects()].filter(r=>r.width).every(r=>r.left>=box.left-.5&&r.right<=box.right+.5),steps:document.querySelectorAll('.steps a.row').length};})()`);
    if(scene==='empty')check(info.detail?.includes('DETAIL-ONLY:')&&info.whole&&info.steps===0,'no-step run detail is unreachable or clipped '+JSON.stringify({width,theme,info}));
    else check(!info.reason&&info.status===(scene==='running'?'step is running':'This step wrote no output.'),'informational log notice styled as failure '+JSON.stringify({width,theme,scene,info}));
   }
   await client.evaluate(`(async()=>{reviewScene='attempt';await route();})()`);
   results.push({width,theme});
  }
  await client.evaluate(`(async()=>{reviewScene='long';await route();})()`);
  const selected=await client.evaluate(`screen.selected`);check(selected==='p201','failed step past page 100 was not selected '+selected);
  const messages=[];
  for(const view of ['all','held','failed']) {
   await client.loaded('/runs?view='+view,'.runs .held-message');
   for(const width of [320,375])for(const font of ['Nimbus Sans,Noto Mono','Liberation Sans,Liberation Mono'])for(const gutter of [15,17])for(const palette of ['auto','light','dark','mono','color']) {
    await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false});await classicScrollbar(client,gutter);
    const message=await client.evaluate(`(async()=>{theme(${JSON.stringify(palette)});const [sans,mono]=${JSON.stringify(font)}.split(',');main.style.fontFamily=sans;main.style.setProperty('--mono',mono);await document.fonts.ready;dispatchEvent(new Event('resize'));await new Promise(r=>requestAnimationFrame(r));const cell=document.querySelector('.held-message'),list=cell.closest('.runs'),range=document.createRange();range.selectNodeContents(cell.querySelector('.message-reason'));const box=list.getBoundingClientRect();return {text:cell.textContent,whole:[...range.getClientRects()].filter(r=>r.width).every(r=>r.left>=box.left-.5&&r.right<=box.left+list.clientWidth+.5),row:cell.closest('.row').getBoundingClientRect().height};})()`);
    check(message.text==='held for a fix · test failed: exit 2'&&message.whole&&message.row===37,'held message leaves the visible list at phone width '+JSON.stringify({view,width,font,gutter,palette,message}));messages.push({view,width,font,gutter,palette});
   }
  }
  return {first,results,selected,messages};
 } finally {await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});}
}

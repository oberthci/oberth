import {check,deadline} from './cdp.mjs';
import {classicScrollbar} from './narrow-viewport.mjs';

// Round 3: exercise the first read, neutral notices, and detail without a selected step.
export async function runReview(client) {
 const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:`
  window.reviewScene='attempt';window.reviewReads=[];const reviewFetch=fetch;
  window.fetch=async(path,options)=>{
   const url=new URL(path,location.href);
   if(url.pathname==='/mcp'&&JSON.parse(options.body).params?.name==='run_hold_list')return new Response(JSON.stringify({result:{structuredContent:{holds:[]}}}));
   if(url.pathname==='/api/runs/22222222/containerlog'||url.pathname==='/api/runs/22222222/logs'){
    reviewReads.push({path:url.pathname,node:url.searchParams.get('node_id')});
    return new Response(JSON.stringify({content:reviewScene==='attempt'?'selected native output\\n':'',display_reason:['running','held'].includes(reviewScene)?'step is running':'',meta:{follow:false}}));
   }
   const response=await reviewFetch(path,options);
   if(url.pathname==='/api/runs'){const page=await response.json();page.runs=[{...page.runs[0],held:true,display_reason:'test failed: exit 2',selected_file:'',assist_count:0}];return new Response(JSON.stringify(page));}
   if(url.pathname!=='/api/runs/22222222')return response;
   if(reviewScene==='long')(window.reviewPlanReads||=[]).push({view:url.searchParams.get('view'),limit:url.searchParams.get('step_limit')});
   const run=await response.json();run.failed=0;run.held=false;run.display_reason='';run.assistance_header=null;run.next='';run.advisory='';run.findings=[];run.detail='';
   if(reviewScene==='empty'){run.steps=[];run.status='failed';run.failure=null;run.display_reason='workflow input refused';run.detail='DETAIL-ONLY: obsolete paragraph';}
   else if(reviewScene==='long'){
    const failed={plan_path:'p201',name:'failed after first page',status:'failed',display_reason:'exit 2',attempts:[{node_id:'n201'}]};
    run.failed=1;run.failure=null;run.display_reason='step failed outside first page';run.steps=url.searchParams.get('view')==='failed'?[failed]:Array.from({length:100},(_,i)=>({plan_path:'p'+i,name:'p'+i,status:'passed',started_at:run.started_at}));run.step_count=250;
   }else{
    run.steps=[{plan_path:'review',name:'test',status:reviewScene==='held'?'held':['attempt','running'].includes(reviewScene)?'running':reviewScene==='failed'?'failed':'passed',display_reason:reviewScene==='failed'?'exit 2':'',started_at:run.started_at,attempt_count:2,attempts:[{node_id:'review-one',pod_name:'first-pod'},{node_id:'review-two',pod_name:'last-pod'}],logs:[{node_id:'review-one',container:'main'},{node_id:'review-two',container:'main'}]}];
   }
   if(reviewScene==='all'){run.steps[0].attempts=[];run.steps[0].logs=[];}
   if(reviewScene==='attempt'){run.status='running';run.running=1;}
   if(window.reviewExtraAttempt&&reviewScene==='attempt'){run.steps[0].attempt_count=3;run.steps[0].attempts.push({node_id:'review-three',pod_name:'third-pod'});}
   if(window.reviewFourthAttempt&&reviewScene==='attempt'){run.steps[0].attempt_count=4;run.steps[0].attempts.push({node_id:'review-four',pod_name:'fourth-pod'});}
   if(window.reviewFifthAttempt&&reviewScene==='attempt'){run.steps[0].attempt_count=5;run.steps[0].attempts.push({node_id:'review-five',pod_name:'fifth-pod'});}
   return new Response(JSON.stringify(run));
  };`});
 const results=[];
 try {
  await client.loaded('/runs/22222222','.log-line');
  const first=await deadline('first native read',()=>client.evaluate(`new Promise(resolve=>{const test=()=>{if(reviewReads.length&&!screen.logBusy)resolve({reads:reviewReads,attempt:document.querySelector('.step-attempt select').value,pod:document.querySelector('.step-pod').textContent,node:screen.logNode});else requestAnimationFrame(test);};test();})`));
  check(first.attempt==='1'&&first.pod==='pod last-pod'&&first.node==='review-two'&&first.reads[0].node==='review-two'&&first.reads[0].path.endsWith('/logs'),'default attempt header does not describe its first log read '+JSON.stringify(first));
  const followed=await deadline('follow newest native attempt',()=>client.evaluate(`(async()=>{reviewExtraAttempt=true;await screen.read();await new Promise(resolve=>{const test=()=>{if(!screen.logBusy)resolve();else requestAnimationFrame(test);};test();});return {attempt:document.querySelector('.step-attempt select').value,pod:document.querySelector('.step-pod').textContent,node:screen.logNode};})()`));
  check(followed.attempt==='2'&&followed.pod==='pod third-pod'&&followed.node==='review-three','live attempt did not follow newest source '+JSON.stringify(followed));
  const followedAgain=await deadline('follow another native attempt',()=>client.evaluate(`(async()=>{reviewFourthAttempt=true;await screen.read();await new Promise(resolve=>{const test=()=>{if(!screen.logBusy)resolve();else requestAnimationFrame(test);};test();});return {attempt:document.querySelector('.step-attempt select').value,pod:document.querySelector('.step-pod').textContent,node:screen.logNode};})()`));
  check(followedAgain.attempt==='3'&&followedAgain.pod==='pod fourth-pod'&&followedAgain.node==='review-four','automatic attempt switch pinned the next retry '+JSON.stringify(followedAgain));
  const retained=await deadline('retain manually picked native attempt',()=>client.evaluate(`(async()=>{const select=document.querySelector('.step-attempt select');select.value='0';select.dispatchEvent(new Event('change'));await new Promise(resolve=>{const test=()=>{if(!screen.logBusy)resolve();else requestAnimationFrame(test);};test();});reviewFifthAttempt=true;await screen.read();await new Promise(resolve=>{const test=()=>{if(!screen.logBusy)resolve();else requestAnimationFrame(test);};test();});const result={attempt:document.querySelector('.step-attempt select').value,pod:document.querySelector('.step-pod').textContent,node:screen.logNode};reviewExtraAttempt=false;reviewFourthAttempt=false;reviewFifthAttempt=false;await route();return result;})()`));
  check(retained.attempt==='0'&&retained.pod==='pod first-pod'&&retained.node==='review-one','live refresh overrode a manually picked attempt '+JSON.stringify(retained));
  const fallback=await client.evaluate(`(async()=>{reviewScene='all';reviewReads=[];await route();await new Promise(resolve=>{const test=()=>{if(!screen.logBusy)resolve();else requestAnimationFrame(test);};test();});const result={read:reviewReads[0],label:document.querySelector('.step-attempt').textContent,select:!!document.querySelector('.step-attempt select')};reviewScene='attempt';await route();return result;})()`);
  check(fallback.read.path.endsWith('/logs')&&!fallback.read.node&&fallback.label==='attempt All attempts'&&!fallback.select,'unbound log read has a named attempt '+JSON.stringify(fallback));
  for(const width of [1440,1000,899,700,375,320])for(const theme of ['auto','light','dark','mono','color']) {
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false});await classicScrollbar(client,17);
   const attempt=await client.evaluate(`(async()=>{theme(${JSON.stringify(theme)});await new Promise(r=>requestAnimationFrame(r));const select=document.querySelector('.step-attempt select'),line=document.querySelector('.log-line'),box=line.getBoundingClientRect();return {visible:select.checkVisibility(),fitted:line.classList.contains('without-attempt'),height:box.height,tools:[...line.querySelectorAll('button')].filter(n=>n.checkVisibility()).every(n=>{const b=n.getBoundingClientRect();return b.right<=box.right+.5&&b.left>=box.left;}),overflow:document.documentElement.scrollWidth>document.documentElement.clientWidth};})()`);
   check(attempt.visible===!attempt.fitted&&attempt.height===42&&attempt.tools&&!attempt.overflow,'attempt selector hidden or header clipped '+JSON.stringify({width,theme,attempt}));
   for(const scene of ['passed','running','failed','held','empty']) {
    await client.evaluate(`(async()=>{reviewScene=${JSON.stringify(scene)};await route();})()`);
    if(scene!=='empty')await deadline('neutral log notice',()=>client.evaluate(`new Promise(resolve=>{const test=()=>{if(!screen.logBusy&&document.querySelector('.log-line'))resolve();else requestAnimationFrame(test);};test();})`));
    const info=await client.evaluate(`(()=>{const detail=document.querySelector('.run-notice'),status=document.querySelector('.log-status'),range=document.createRange();if(detail)range.selectNodeContents(detail);const box=detail?.getBoundingClientRect();return {banners:document.querySelectorAll('.loghead > .step-action-status').length,blocks:document.querySelectorAll('.loghead > p,.loghead > .step-reason').length,reason:document.querySelector('.step-reason')?.textContent,status:status?.textContent,detail:detail?.textContent,whole:detail&&[...range.getClientRects()].filter(r=>r.width).every(r=>r.left>=box.left-.5&&r.right<=box.right+.5),steps:document.querySelectorAll('.steps a.row').length};})()`);
    check(!info.banners&&info.blocks<=1,'hold-free step header adds a generic block '+JSON.stringify({width,theme,scene,info}));
    if(scene==='empty')check(info.detail==='workflow input refused'&&info.whole&&info.steps===0,'no-step run detail is unreachable or clipped '+JSON.stringify({width,theme,info}));
    else check((scene==='failed'?info.reason?.includes('exit 2'):scene==='held'?info.reason&&!info.reason.includes('step is running')&&!info.reason.includes('This step wrote no output.'):!info.reason)&&info.status===(['running','held'].includes(scene)?'step is running':'This step wrote no output.'),'informational log notice styled as failure '+JSON.stringify({width,theme,scene,info}));
   }
   await client.evaluate(`(async()=>{reviewScene='attempt';await route();})()`);
   results.push({width,theme});
  }
  await client.evaluate(`(async()=>{reviewScene='long';reviewPlanReads=[];await route();})()`);
  const plan=await client.evaluate(`({selected:screen.selected,reads:reviewPlanReads,notice:!!document.querySelector('.run-notice')})`),selected=plan.selected;check(selected==='p201','failed step past page 100 was not selected '+selected);
  check(!plan.notice,'paged failed step repeated a run-level cause');
  check(JSON.stringify(plan.reads)===JSON.stringify([{view:'dashboard',limit:'100'},{view:'failed',limit:'1'}]),'failure selection read undisplayed plan pages '+JSON.stringify(plan));
  const manual=await client.evaluate(`(async()=>{document.querySelector('.steps [data-key="p0"]').click();await screen.read();return {selected:screen.selected,reads:reviewPlanReads};})()`);
  check(manual.selected==='p0'&&manual.reads.length===3,'long-plan refresh overrode a manual step selection '+JSON.stringify(manual));
  const guidance=await client.evaluate(`(()=>{
   const step={plan_path:'held',name:'held command',status:'held',display_reason:'held for a fix'},run={...screen.run,held:true,display_reason:'held for a fix',detail:'An admitted Pod is held for a fix.',steps:[step],assistance_header:{reason:'held',step:'held'}};
   const results=[];
   for(const actionable of [true,false])for(const unknown of [false,true])for(const status of ["held","failed"]){
    step.status=status;
    const hold={step:'held',pod_uid:'uid',hold_generation:7,actionable,availability_unknown:unknown,ttl_seconds:120,remaining_seconds:120},view={run,holds:[hold],controller:new AbortController()},probe=h('section',{},runHeader(run,h('div')),h('div',{class:'loghead'},stepHeader(step,view)));main.append(probe);
    const primary=probe.querySelector('.log-tools .primary'),text=probe.textContent,reason=probe.querySelector('.step-reason').textContent;
    results.push({actionable,unknown,disabled:primary.disabled,label:primary.textContent,held:(text.match(/held for a fix/gi)||[]).length,invites:reason.includes('or resume from here'),visible:reason.includes(unknown?'hold availability unknown':!actionable?'cannot resume':'120s left')});probe.remove();
   }
   return results;
  })()`);
  check(guidance.every(item=>item.label==='Resume from here'&&item.disabled===(!item.actionable||item.unknown)&&item.held===1&&item.visible&&item.invites===!item.disabled),'held action invitation or single fact home is wrong '+JSON.stringify(guidance));
  const refusals=await client.evaluate(`(()=>{
   const results=[];
   for(const status of ['passed','failed'])for(const live of [false,true]){
    const step={plan_path:'producer',name:'producer',status,display_reason:status==='failed'?'exit 2':''},held={plan_path:'live',name:'live',status:'held'},run={...screen.run,steps:[step,held],unarmed_steps:[{step:'producer',reason:'credential route'}]},view={run,holds:live?[{step:'live',actionable:true,pod_uid:'uid',hold_generation:1}]:[],controller:new AbortController()},probe=h('div',{class:'loghead'},stepHeader(step,view));main.append(probe);
    results.push({status,live,banners:probe.querySelectorAll(':scope > p').length,blocks:probe.querySelectorAll(':scope > p,:scope > .step-reason').length,text:probe.textContent,title:probe.querySelector('.primary').title});probe.remove();
   }return results;
  })()`);
  check(refusals.every(item=>item.blocks===(item.status==='failed'||item.live?1:0)&&item.banners===(item.status==='passed'&&item.live?1:0)&&(item.live?item.text.includes('credential route'):!item.text.includes('actionable live hold'))),'step-specific refusal did not share the one reason block '+JSON.stringify(refusals));
  const messages=[];
  for(const view of ['all','held','failed']) {
   await client.loaded('/runs?view='+view,'.runs .held-message');
   for(const width of [320,375])for(const font of ['Nimbus Sans,Noto Mono','Liberation Sans,Liberation Mono'])for(const gutter of [15,17])for(const palette of ['auto','light','dark','mono','color']) {
    await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false});await classicScrollbar(client,gutter);
    const message=await client.evaluate(`(async()=>{theme(${JSON.stringify(palette)});const [sans,mono]=${JSON.stringify(font)}.split(',');main.style.fontFamily=sans;main.style.setProperty('--mono',mono);await document.fonts.ready;dispatchEvent(new Event('resize'));await new Promise(r=>requestAnimationFrame(r));const cell=document.querySelector('.held-message'),list=cell.closest('.runs'),range=document.createRange();range.selectNodeContents(cell.querySelector('.message-reason'));const box=list.getBoundingClientRect();return {text:cell.textContent,whole:[...range.getClientRects()].filter(r=>r.width).every(r=>r.left>=box.left-.5&&r.right<=box.left+list.clientWidth+.5),row:cell.closest('.row').getBoundingClientRect().height};})()`);
    check(message.text==='held for a fix · test failed: exit 2'&&message.whole&&message.row===37,'held message leaves the visible list at phone width '+JSON.stringify({view,width,font,gutter,palette,message}));messages.push({view,width,font,gutter,palette});
   }
  }
  return {first,followed,followedAgain,retained,fallback,results,selected,guidance,refusals,messages};
 } finally {await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});}
}

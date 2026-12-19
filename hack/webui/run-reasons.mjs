import {repairedRunPromotion} from './hint-ui.mjs';
import {check} from './cdp.mjs';
import {classicScrollbar} from './narrow-viewport.mjs';

export async function runReasons(client) {
 await repairedRunPromotion(client);
 await unknownHoldMessage(client);
 const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:`
  window.reasonScene='failed';const reasonFetch=fetch;
  window.fetch=async(path,options)=>{const response=await reasonFetch(path,options);
   if(reasonScene==='lost'&&new URL(path,location.href).pathname==='/mcp'&&JSON.parse(options.body).params.name==='run_hold_list'){const reply=await response.json();reply.result.structuredContent={holds:[]};return new Response(JSON.stringify(reply));}
   if(new URL(path,location.href).pathname!=='/api/runs/22222222')return response;
   const run=await response.json();run.status=reasonScene==='failed'?'failed':'running';run.held=reasonScene==='held';run.assist_requested=false;
   run.display_reason=reasonScene==='failed'?'test failed: exit 2':reasonScene==='held'?'held for a fix':'waiting for an available build node soon';
   run.next={name:'run_logs',arguments:{id:run.id},message:'Read the complete step output and check the authored command before trying this run again.'};
   run.advisory='No hold recorded. Fix and push with -o oberth.resume=1 to retry about 2 of 3 steps.';
   run.findings=[{advisory:true,path:'.oberth/build.yaml',reason:'CPU request exceeds typical use',remedy:'Check the measured use, then adjust the authored request.'}];
   run.assistance_header={reason:'hold state unknown',step:'test'};
   if(reasonScene==='stopped'){run.status='cancelled';run.failed=1;run.display_reason='run cancelled';run.detail='Cancelled by coordinator-with-a-name-of-35-letters.\\nPush a new commit or request a rerun to run again.';run.steps.forEach((step,i)=>{step.status=i?'skipped':'failed';step.display_reason=i?'':'stopped';step.detail='';});}
   if(reasonScene==='lost'){run.status='failed';run.failed=0;run.display_reason='unknown';run.failure={failed_step:'lost-step',failed_step_name:'lost-step'};run.steps.forEach((step,i)=>{step.status='passed';step.display_reason='';step.detail='';step.started_at=run.started_at;if(!i)Object.assign(step,{plan_path:'lost-step',name:'lost-step',status:'unknown',display_reason:'execution evidence unavailable'});});}
   return new Response(JSON.stringify(run));};`});
 const results=[];
 try {
  await client.loaded('/runs/22222222','.log-line');
  const reasons=await client.evaluate(`['refused','timed out waiting for CPU','cancelled by operator','lost'].map(display_reason=>runNotice({status:'failed',display_reason})?.textContent)`);
  check(JSON.stringify(reasons)===JSON.stringify(['refused','timed out waiting for CPU','cancelled by operator','lost']),'terminal run without a failed step lost its short cause '+JSON.stringify(reasons));
  for(const width of [1440,1000,700,375,320])for(const theme of ['dark','light'])for(const scene of ['failed','running','held']) {
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false});
   await client.loaded('/runs/22222222','.log-line');
   await client.evaluate(`(async()=>{reasonScene=${JSON.stringify(scene)};theme(${JSON.stringify(theme)});await route();})()`);
   await classicScrollbar(client,17);
   const metrics=await client.evaluate(`(()=>{
    const messages=[...document.querySelectorAll('.summary-line,.step-reason')].filter(node=>node.checkVisibility());
    return {overflow:document.documentElement.scrollWidth>document.documentElement.clientWidth,popups:document.querySelectorAll('.summary-popup,.summary-tip').length,messages:messages.map(node=>{
     const box=node.getBoundingClientRect(),walker=document.createTreeWalker(node,NodeFilter.SHOW_TEXT),rects=[];let text;
     while((text=walker.nextNode()))if(text.textContent.trim()&&text.parentElement.checkVisibility()){const range=document.createRange();range.selectNodeContents(text);rects.push(...[...range.getClientRects()].filter(rect=>rect.width&&rect.height));}
     return {text:node.textContent,whole:rects.every(rect=>rect.left>=box.left-.5&&rect.right<=box.right+.5&&rect.top>=box.top-.5&&rect.bottom<=box.bottom+.5),ellipsis:[node,...node.querySelectorAll('*')].some(child=>child.checkVisibility()&&getComputedStyle(child).textOverflow==='ellipsis')};
    })};
   })()`);
   check(!metrics.overflow&&!metrics.popups&&metrics.messages.length>0&&metrics.messages.every(message=>message.whole&&!message.ellipsis),'run reason is cut or hidden behind a popover '+JSON.stringify({width,theme,scene,metrics}));
   check(await client.evaluate(`document.querySelector('.run-next')?.textContent||''`) === (scene==='failed'?'No hold recorded. Fix and push with -o oberth.resume=1 to retry about 2 of 3 steps.':''),'failed-run advice must appear once in the header');
   check(!await client.evaluate(`!!document.querySelector('.run-notice')`),'run header repeats the step diagnosis');
   check(!metrics.messages.some(message=>message.text.includes('CPU request exceeds typical use')),'CPU advice remains on run page '+JSON.stringify(metrics));
   results.push({width,theme,scene,...metrics});
  }
  for(const width of [1440,320])for(const scene of ['stopped','lost']) {
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false});
   await client.evaluate(`(async()=>{reasonScene=${JSON.stringify(scene)};await route();await screen.reading;})()`);
   const cause=await client.evaluate(`({notice:document.querySelector('.run-notice')?.textContent,step:document.querySelector('.log-line h2').textContent,reason:document.querySelector('.step-reason')?.textContent||'',overflow:document.documentElement.scrollWidth>document.documentElement.clientWidth})`);
   if(scene==='stopped')check(cause.notice==='Cancelled by coordinator-with-a-name-of-35-letters.'&&cause.reason.includes('stopped')&&!cause.overflow,'a cancelled run must name who stopped it '+JSON.stringify({width,cause}));
   else check(cause.step==='lost-step'&&cause.reason.includes('evidence unavailable'),'a lost step must be selected with its reason '+JSON.stringify({width,cause}));
  }
 } finally {await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});}
 return results;
}

async function unknownHoldMessage(client) {
 const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:`
  const unknownFetch=fetch;window.fetch=(path,options)=>{
   if(new URL(path,location.href).pathname==='/mcp'&&JSON.parse(options.body).params.name==='run_hold_list')return Promise.resolve(new Response(JSON.stringify({reason:'hold read unavailable'}),{status:500}));
   return unknownFetch(path,options).then(async response=>{
    if(new URL(path,location.href).pathname!=='/api/runs/33333333')return response;
    const run=await response.json();run.held=true;run.display_reason='held for a fix';
    run.steps.forEach((step,i)=>{step.status=i===0?'held':'passed';step.display_reason=i===0?'held for a fix':'';step.detail='';});
    return new Response(JSON.stringify(run));
   });
  };`});
 try {
  await client.loaded('/runs/33333333','.log-line');await client.evaluate('screen.reading');
  const text=await client.evaluate('main.textContent');
  check((text.match(/availability unknown/gi)||[]).length===1&&text.includes('List holds or retry.'),'unknown hold availability must have one visible home '+JSON.stringify(text));
  check(await client.evaluate('!document.querySelector(".log-tools .primary")'),'unknown hold must not offer a resume action');
  const returned=await client.evaluate(`(()=>{
   const results=[];
   for(const kind of ['unknown row','unknown list with row','actionable']) {
    screen.holdsUnknown=kind==='unknown list with row';
    screen.holds=[{step:screen.logStep.plan_path,actionable:kind!=='unknown row',availability_unknown:kind==='unknown row',reason:kind==='unknown row'?'availability unknown':'',remaining_seconds:120}];
    replace(screen.logHeader,stepHeader(screen.logStep,screen));
    const button=screen.logHeader.querySelector('.primary');
    results.push({kind,text:screen.logHeader.textContent,offered:!!button,disabled:button?.disabled});
   }
   return results;
  })()`);
  for(const row of returned) {
   if(row.kind==='actionable')check(row.offered&&!row.disabled,'actionable selected hold must keep resume '+JSON.stringify(row));
   else {
    check(row.text.split('availability unknown').length===2,'unknown selected hold must keep one explanation '+JSON.stringify(row));
    check(!row.offered,'unknown selected hold must not offer a resume action '+JSON.stringify(row));
   }
  }
 } finally {await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});}
}

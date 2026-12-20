import {wholeStepNames} from './whole-step-names.mjs';
import {writeFile} from 'node:fs/promises';
import {classicScrollbar} from './narrow-viewport.mjs';
import {check,deadline} from './cdp.mjs';

const id='23420005234200052342000523420005';
export const advanceNotice=(client,kind)=>client.evaluate(`fetch('/example/log-pane-live/'+${JSON.stringify(kind)},{method:'POST'})`);
export const noticeReady=client=>deadline('notice command output',()=>client.evaluate(`new Promise(resolve=>{const test=()=>{if(screen.logRegions?.output.textContent.includes('live attempt 1'))resolve();else requestAnimationFrame(test);};test();})`));
export async function noticeShot(client,state,width) {
 await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false});
 const info=await client.evaluate(`(async()=>{
  theme('dark');dispatchEvent(new Event('resize'));await document.fonts.ready;await new Promise(r=>requestAnimationFrame(()=>requestAnimationFrame(r)));
  document.querySelector('.log-line').scrollIntoView({block:'center'});
  const block=document.querySelector('.step-reason'),box=block?.getBoundingClientRect(),range=document.createRange();if(block)range.selectNodeContents(block);
  return {state:screen.logStep.status,blocks:document.querySelectorAll('.step-reason').length,reason:block?.textContent||'',whole:!!block?.querySelector('.hold-timeline')||!block||[...range.getClientRects()].filter(r=>r.width).every(r=>r.left>=box.left-.5&&r.right<=box.right+.5),detail:screen.logStep.detail,notice:document.querySelector('.log-status').textContent,output:screen.logRegions.output.textContent,sources:screen.logStep.logs};
 })()`);
 const shot=await client.cdp('Page.captureScreenshot',{format:'png'});
 await writeFile(`${client.artifacts}/notice-${state}-${width}.png`,Buffer.from(shot.data,'base64'));
 return {state,width,...info};
}
export async function logNotice(client) {
 const results=[];
 await client.loaded('/runs/'+id,'.log-line');
 for(const state of ['held','running','failed','resumed']) {
  await advanceNotice(client,'notice-'+state);await client.loaded('/runs/'+id,'.log-line');await noticeReady(client);
  for(const width of [1440,375])results.push(await noticeShot(client,state,width));
 }
 await writeFile(client.artifacts+'/notice-cases.json',JSON.stringify(results,null,2)+'\n');
 check(results.every(r=>!r.detail.includes('native detail restricted')&&r.detail.includes('Native timing')&&r.sources.some(s=>s.container==='oberth-hold-install')),'notice fixture lacks production detail or hold container');
 check(results.every(r=>!r.reason.includes('native detail restricted')&&!r.reason.includes('Native timing')&&r.whole&&(r.state==='held'?r.reason.includes('resume from here')&&r.reason.includes('now'):r.state==='failed'?r.reason.includes('exited with code 2'):!r.reason&&!r.blocks)),'notice block must contain only exit reason and next action '+JSON.stringify(results));
 check(results.filter(r=>r.state==='failed').every(r=>r.notice==='exited with code 2'),'failed log metadata reason disappeared '+JSON.stringify(results));
 check(results.filter(r=>r.state==='held').every(r=>!r.notice),'held step repeats the running log notice '+JSON.stringify(results));
 await causeNotice(client);
 await advanceNotice(client,'notice-empty');await client.loaded('/runs/'+id,'.log-line');
 await deadline('empty running notice',()=>client.evaluate(`new Promise(resolve=>{const test=()=>{if(document.querySelector('.log-status').textContent)resolve();else requestAnimationFrame(test);};test();})`));
 const waiting=await client.evaluate(`({status:screen.logStep.status,text:screen.logRegions.output.textContent,notice:document.querySelector('.log-status').textContent,detail:screen.logStep.detail})`);
 check(waiting.status==='running'&&!waiting.text&&waiting.notice==='step is running'&&waiting.detail.includes('Native timing'),'running step without output lost its notice '+JSON.stringify(waiting));
 const sources=[];
 for(const width of [1440,375]) {
  await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false});
  sources.push(...await client.evaluate(`(()=>{
  const results=[],original=screen.logStep;
  const probe=(step,holds=[],extra={})=>{const view={...screen,run:{...screen.run,held:false,steps:[step]},holds,...extra},node=h('div',{class:'loghead'},stepHeader(step,view));main.append(node);const block=node.querySelector('.step-reason,.step-action-status'),box=block?.getBoundingClientRect(),range=document.createRange();if(block)range.selectNodeContents(block);const result={text:block?.textContent||'',whole:!!block?.querySelector('.hold-timeline')||!block||[...range.getClientRects()].filter(r=>r.width).every(r=>r.left>=box.left-.5&&r.right<=box.right+.5)};node.remove();return result;};
  for(const status of ['failed','held','cancelled','skipped','unknown','queued','running']) {
   const reason='exited with code 2147483647',step={...original,status,display_reason:reason};results.push({source:'step.display_reason/'+status,want:reason,...probe(step)});
  }
  for(const [status,reason,detail] of [
   ['failed','Scratch volume full','A scratch volume exceeded its sizeLimit.\\nRaise its sizeLimit in the pipeline YAML, or write less to it.'],
   ['failed','PriorityClass not found','PriorityClass "oberth-batch-low-production-shard" not found.\\nCorrect the workflow reference or ask an operator to restore the missing object before starting a new run.'],
   ['failed','secret delivery failed','A required secret could not be delivered to this admitted step.'],
   ['queued','waiting for a node','The scheduler reports that this Pod cannot currently be placed.\\nThe scheduler reports insufficient memory.'],
   ['passed','credential withheld: default unverified','Check the forge connection and default branch, then request a rerun.'],
   ['running','hold closed','Wait for this command to finish, or cancel the run.'],
   ['passed','','Passed before patch. This check did not validate the patched source.'],
  ]) {
   const step={...original,status,display_reason:reason,detail:detail+'\\n'+original.detail.slice(original.detail.indexOf('Native timing'))};
   results.push({source:'step.detail/'+(reason||'passed before patch'),want:detail,...probe(step)});
  }
  results.push({source:'skipped fallback',want:'Not run: a required step did not pass.',...probe({...original,status:'skipped',display_reason:''})});
  for(const [field,value] of [['reason','hold result reporting unavailable'],['detail','The command exited with code 137.'],['remedy','Read the current hold, then resume.']]) {
   const step={...original,status:'held',display_reason:'',...(field==='detail'?{detail:value}:{})},hold={step:step.plan_path,remaining_seconds:120,actionable:true,[field]:value};results.push({source:'hold.'+field,want:value,...probe(step,[hold])});
  }
  results.push({source:'held without a current hold',want:'Held for a fix; availability unknown. Read the current hold before resuming.',...probe({...original,status:'held',display_reason:''})});
  results.push({source:'hold without a live clock',want:'now',...probe({...original,status:'held',display_reason:''},[{step:original.plan_path,actionable:true}])});
  for(const [label,extra,hold,want] of [
   ['unknown list',{holdsUnknown:true},{actionable:true},'hold availability unknown. List holds or retry.'],
   ['unknown hold',{}, {availability_unknown:true},'hold availability unknown. List holds or retry.'],
   ['unavailable hold',{}, {actionable:false},'This hold cannot resume. List holds or retry.']]) {
   const step={...original,status:'held',display_reason:''};results.push({source:label,want,...probe(step,[{step:step.plan_path,...hold}],extra)});
  }
  for(const status of ['failed','passed']) {
   const producer={...original,status,display_reason:status==='failed'?'exited with code 2':'',detail:''},held={plan_path:'next',status:'held'};
   results.push({source:'step-specific refusal/'+status,want:'credential route',...probe(producer,[{step:'next',actionable:true}],{run:{...screen.run,steps:[producer,held],unarmed_steps:[{step:producer.plan_path,reason:'credential route'}]}})});
  }
  return results;
 })()`));
 }
 check(sources.every(r=>r.whole&&r.text.split(r.want).length===2),'reason source lost or clipped '+JSON.stringify(sources));
 await writeFile(client.artifacts+'/reason-sources.json',JSON.stringify(sources,null,2)+'\n');
 await resumeNotice(client);
 await headerNotice(client);
 for (const state of ["held","resumed"]) {
  await advanceNotice(client,"notice-"+state);await client.loaded("/runs/"+id,".log-line");await noticeReady(client);
  await wholeStepNames(client,state);
 }
 return results;
}



export async function causeNotice(client) {
 await advanceNotice(client,'notice-cpu');await client.loaded('/runs/'+id,'.log-line');
 await deadline('failed step cause',()=>client.evaluate(`new Promise(resolve=>{const test=()=>{if(!screen.logBusy)resolve();else requestAnimationFrame(test);};test();})`));
 const results=[];
 for(const width of [1440,375])results.push(await noticeShot(client,'failed-cpu',width));
 await writeFile(client.artifacts+'/cause-cases.json',JSON.stringify(results,null,2)+'\n');
 check(results.every(r=>r.state==='failed'&&r.whole&&!r.output&&r.notice==='no log: step never ran'&&r.reason.includes('The scheduler reports insufficient CPU.')&&r.reason.includes('Waited 57 min for scheduling.')&&r.reason.includes('Pod requested 4 CPU (including the Argo sidecar).')&&r.reason.includes('Lower the CPU request in YAML to typical use if appropriate.')&&!r.reason.includes('Native timing')&&r.detail.includes('Native timing')),'failed step lost its cause or remedy '+JSON.stringify(results));
}

async function resumeNotice(client) {
 const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:`
  window.noticeReads=0;window.noticeReplies=0;window.noticeWaiting=false;const noticeFetch=fetch;
  window.fetch=async(path,options)=>{
   const url=new URL(path,location.href);if(url.pathname==='/api/runs/${id}')noticeReads++;
   if(url.pathname!=='/api/events/wait')return noticeFetch(path,options);
   noticeWaiting=true;const response=await noticeFetch(path,options),json=response.json.bind(response);
   response.json=async()=>{const page=await json();noticeWaiting=false;noticeReplies++;return page;};return response;
  };`});
 const until=condition=>deadline('one empty event refresh',()=>client.evaluate(`new Promise(resolve=>{const test=()=>{if(${condition})resolve();else requestAnimationFrame(test);};test();})`));
 try {
  await advanceNotice(client,'notice-held');await client.loaded('/runs/'+id,'.log-line');await noticeReady(client);
  await until('noticeWaiting&&!screen.reading');
  const before=await client.evaluate(`({reads:noticeReads,replies:noticeReplies,node:screen.logNode})`),navigations=client.events.filter(e=>e.method==='Page.frameNavigated').length;
  await advanceNotice(client,'notice-resume');
  await until(`screen.logRegions.output.textContent.includes('repair output')`);
  await advanceNotice(client,'refresh');
  await until(`noticeReplies===${before.replies+1}&&!screen.reading`);
  const results=[];
  for(const width of [1440,375])results.push(await noticeShot(client,'resumed-in-place',width));
  const after=await client.evaluate(`({reads:noticeReads,replies:noticeReplies,node:screen.logNode,status:screen.logStep.status,runHeld:screen.run.held,holds:screen.holds,release:!!document.querySelector('.hold-release'),primary:document.querySelector('.log-tools .primary').textContent,text:screen.logRegions.output.textContent})`);
  await writeFile(client.artifacts+'/resume-cases.json',JSON.stringify({before,after,results},null,2)+'\n');
  check(after.reads===before.reads+1&&after.node===before.node&&after.status==='running'&&!after.runHeld&&!after.holds.length&&!after.release&&after.primary==='Rerun from here'&&after.text.includes('repair output')&&client.events.filter(e=>e.method==='Page.frameNavigated').length===navigations,'resumed step stays held after one normal refresh '+JSON.stringify({before,after}));
  await advanceNotice(client,'finished');await client.loaded('/runs/'+id,'.log-line');await noticeReady(client);await until('noticeWaiting&&!screen.reading');
  const finished=await client.evaluate('({reads:noticeReads,replies:noticeReplies})');await advanceNotice(client,'refresh');await until(`noticeReplies===${finished.replies+1}&&!screen.reading`);
  check(await client.evaluate('noticeReads')===finished.reads,'empty event reply reread a finished run');
 } finally {await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});}
}


async function headerNotice(client) {
 const results=[];
 for(const state of ['held','running','failed','resumed']) {
  await advanceNotice(client,'notice-'+state);await client.loaded('/runs/'+id,'.log-line');await noticeReady(client);
  for(const width of [1440,1100,700,375,320]) {
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false});
   for(const gutter of [15,17]) {
    await classicScrollbar(client,gutter);
    for(const font of ['Noto Mono','Liberation Mono'])for(const palette of ['dark','light']) {
     const metrics=await client.evaluate(`(async()=>{
      theme(${JSON.stringify(palette)});main.style.setProperty('--mono',${JSON.stringify(font)});await document.fonts.ready;dispatchEvent(new Event('resize'));await new Promise(r=>requestAnimationFrame(r));
      const original=screen.logStep,result=[];
      for(const name of ['store-0','compile','unit-tests']) {
       replace(screen.logHeader,stepHeader({...original,name},screen));await Promise.resolve();const line=document.querySelector('.log-line');line.scrollIntoView({block:'center'});
       const heading=line.querySelector('h2'),range=document.createRange();range.selectNodeContents(heading);const box=line.getBoundingClientRect(),hr=heading.getBoundingClientRect();
       const facts=['.step-pod','.step-start'].map(s=>{const n=line.querySelector(s);return n.checkVisibility()&&n.getBoundingClientRect().width>0;});
       const actions=[...document.querySelectorAll('.loghead button')].filter(n=>n.checkVisibility()||n.matches('.log-tools button:first-child')).map(n=>{const r=n.getBoundingClientRect(),hit=document.elementFromPoint(r.left+r.width/2,r.top+r.height/2);return n.checkVisibility()&&r.left>=box.left-.5&&r.right<=box.right+.5&&(hit===n||n.contains(hit));});
       result.push({name,shown:hr.width,needs:range.getBoundingClientRect().width,height:box.height,smallText:[...line.querySelectorAll('.step-status,button')].map(n=>parseFloat(getComputedStyle(n).fontSize)),facts,actions:actions.every(Boolean),overflow:document.documentElement.scrollWidth>document.documentElement.clientWidth});
      }
      replace(screen.logHeader,stepHeader(original,screen));return result;
     })()`);
     results.push({state,width,gutter,font,palette,metrics});
    }
   }
  }
 }
 await writeFile(client.artifacts+'/notice-header-cases.json',JSON.stringify(results,null,2)+'\n');
 check(results.every(r=>r.metrics.every(m=>m.smallText.every(size=>size>=11))),'log header text falls below the 11px floor '+JSON.stringify(results.filter(r=>r.metrics.some(m=>m.smallText.some(size=>size<11)))));
 check(results.every(r=>r.metrics.every(m=>m.shown>=m.needs-.5&&m.height===42&&m.actions&&!m.overflow)),'long step name is cut before secondary facts '+JSON.stringify(results.filter(r=>r.metrics.some(m=>m.shown<m.needs-.5||!m.actions||m.overflow))));
}

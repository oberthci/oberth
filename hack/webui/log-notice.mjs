import {writeFile} from 'node:fs/promises';
import {check,deadline} from './cdp.mjs';

const id='23420005234200052342000523420005';
export const advanceNotice=(client,kind)=>client.evaluate(`fetch('/example/log-pane-live/'+${JSON.stringify(kind)},{method:'POST'})`);
export const noticeReady=client=>deadline('notice command output',()=>client.evaluate(`new Promise(resolve=>{const test=()=>{if(screen.logRegions?.output.textContent.includes('live attempt 1'))resolve();else requestAnimationFrame(test);};test();})`));
export async function noticeShot(client,state,width) {
 await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false});
 const info=await client.evaluate(`(async()=>{
  theme('auto');dispatchEvent(new Event('resize'));await document.fonts.ready;await new Promise(r=>requestAnimationFrame(()=>requestAnimationFrame(r)));
  document.querySelector('.log-line').scrollIntoView({block:'center'});
  const block=document.querySelector('.step-reason'),box=block?.getBoundingClientRect(),range=document.createRange();if(block)range.selectNodeContents(block);
  return {state:screen.logStep.status,reason:block?.textContent||'',whole:!block||[...range.getClientRects()].filter(r=>r.width).every(r=>r.left>=box.left-.5&&r.right<=box.right+.5),detail:screen.logStep.detail,notice:document.querySelector('.log-status').textContent,output:screen.logRegions.output.textContent,sources:screen.logStep.logs};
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
 check(results.every(r=>r.detail.includes('native detail restricted\nNative timing')&&r.sources.some(s=>s.container==='oberth-hold-install')),'notice fixture lacks production detail or hold container');
 check(results.every(r=>!r.reason.includes('native detail restricted')&&!r.reason.includes('Native timing')&&r.whole&&(r.state==='held'?r.reason.includes('resume from here'):r.state==='failed'?r.reason.includes('exited with code 2'):!r.reason)),'notice block must contain only exit reason and next action '+JSON.stringify(results));
 check(results.filter(r=>r.state==='held').every(r=>!r.notice),'held step repeats the running log notice '+JSON.stringify(results));
 await advanceNotice(client,'notice-empty');await client.loaded('/runs/'+id,'.log-line');
 await deadline('empty running notice',()=>client.evaluate(`new Promise(resolve=>{const test=()=>{if(document.querySelector('.log-status').textContent)resolve();else requestAnimationFrame(test);};test();})`));
 const waiting=await client.evaluate(`({status:screen.logStep.status,text:screen.logRegions.output.textContent,notice:document.querySelector('.log-status').textContent,detail:screen.logStep.detail})`);
 check(waiting.status==='running'&&!waiting.text&&waiting.notice==='step is running'&&waiting.detail.includes('Native timing'),'running step without output lost its notice '+JSON.stringify(waiting));
 const sources=await client.evaluate(`(()=>{
  const results=[],original=screen.logStep;
  const probe=(step,holds=[],extra={})=>{const view={...screen,run:{...screen.run,held:false,steps:[step]},holds,...extra},node=h('div',{class:'loghead'},stepHeader(step,view));main.append(node);const block=node.querySelector('.step-reason'),box=block?.getBoundingClientRect(),range=document.createRange();if(block)range.selectNodeContents(block);const result={text:block?.textContent||'',whole:!block||[...range.getClientRects()].filter(r=>r.width).every(r=>r.left>=box.left-.5&&r.right<=box.right+.5)};node.remove();return result;};
  for(const status of ['failed','held','cancelled','skipped','unknown','queued','running']) {
   const reason='exited with code 2147483647',step={...original,status,display_reason:reason};results.push({source:'step.display_reason/'+status,want:reason,...probe(step)});
  }
  results.push({source:'skipped fallback',want:'Not run: a required step did not pass.',...probe({...original,status:'skipped',display_reason:''})});
  for(const [field,value] of [['reason','hold result reporting unavailable'],['detail','The command exited with code 137.'],['clock_reason','hold clock unavailable'],['remedy','Read the current hold, then resume.']]) {
   const step={...original,status:'held',display_reason:''},hold={step:step.plan_path,remaining_seconds:120,actionable:true,[field]:value};results.push({source:'hold.'+field,want:value,...probe(step,[hold])});
  }
  for(const [label,extra,hold,want] of [
   ['unknown list',{holdsUnknown:true},{actionable:true},'hold availability unknown. List holds or retry.'],
   ['unknown hold',{}, {availability_unknown:true},'hold availability unknown. List holds or retry.'],
   ['unavailable hold',{}, {actionable:false},'This hold cannot resume. List holds or retry.']]) {
   const step={...original,status:'held',display_reason:''};results.push({source:label,want,...probe(step,[{step:step.plan_path,...hold}],extra)});
  }
  const producer={...original,status:'failed',display_reason:'exited with code 2'},held={plan_path:'next',status:'held'};
  results.push({source:'step-specific refusal',want:'credential route',...probe(producer,[{step:'next',actionable:true}],{run:{...screen.run,steps:[producer,held],unarmed_steps:[{step:producer.plan_path,reason:'credential route'}]}})});
  return results;
 })()`);
 check(sources.every(r=>r.whole&&r.text.includes(r.want)),'reason source lost or clipped '+JSON.stringify(sources));
 await writeFile(client.artifacts+'/reason-sources.json',JSON.stringify(sources,null,2)+'\n');
 await resumeNotice(client);
 return results;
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

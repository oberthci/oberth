import {writeFile} from 'node:fs/promises';
import {check} from './cdp.mjs';

// Exercise the shared run renderer in lists/headers and the step renderer in rail/log.
export async function statusCircles(client) {
 const states=['passed','failed','running','pending','skipped'],results=[];
 const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:`
  const circleFetch=fetch;
  window.fetch=async(path,options)=>{
   const response=await circleFetch(path,options),url=new URL(path,location.href);
   if(url.pathname!=='/api/runs/22222222')return response;
   const run=await response.json();
   run.status='running';run.held=false;run.display_reason='';run.assist_count=0;
   run.steps=${JSON.stringify(states)}.map((status,i)=>({plan_path:status,name:status,status,started_at:i<3?'2026-11-16T20:20:00Z':null,finished_at:i<2?'2026-11-16T20:21:00Z':null,attempts:[],logs:[],display_reason:''}));
   run.step_count=5;delete run.next_step_offset;return new Response(JSON.stringify(run));
  };`});
 try {
  for(const width of [1440,375])for(const palette of ['auto','light','dark','mono','color']) {
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false});
   for(const [path,selector] of [['/runs','.runs .mark.running'],['/issues/42','.issue-detail-workspace .mark.working']]) {
    await client.loaded(path,selector);
    await client.evaluate(`theme(${JSON.stringify(palette)});screen.controller.abort()`);
    const marks=await client.evaluate(`Array.from(document.querySelectorAll(${JSON.stringify(selector)})).map(node=>{const s=getComputedStyle(node),d=getComputedStyle(node,'::after');return {ring:s.borderTopStyle,radius:s.borderRadius,color:s.color,dot:d.content,dotWidth:parseFloat(d.width),dotColor:d.borderTopColor,dotBorder:d.borderTopStyle};})`);
    check(marks.length>0&&marks.every(m=>m.ring==='solid'&&m.radius==='50%'&&m.dot==='""'&&m.dotWidth>=3&&m.dotBorder==='solid'&&m.dotColor===m.color),'running circle needs an inner dot in every theme '+JSON.stringify({path,width,palette,marks}));
   }
   await client.loaded('/runs/22222222','.log-line');
   await client.evaluate(`document.querySelector('.steps [data-key="running"]').click()`);
   await client.evaluate(`theme(${JSON.stringify(palette)});screen.controller.abort()`);
   for(const forced of [false,true]) {
    await client.cdp('Emulation.setEmulatedMedia',{features:[{name:'forced-colors',value:forced?'active':'none'}]});
    const marks=await client.evaluate(`(()=>{
     const read=node=>{const s=getComputedStyle(node),d=getComputedStyle(node,'::after');return {kind:node.className,ring:s.borderTopStyle,radius:s.borderRadius,color:s.color,dot:d.content,dotBorder:d.borderTopStyle,dotColor:d.borderTopColor,dotWidth:parseFloat(d.width),background:s.backgroundColor,animation:d.animationName};};
     return {steps:[...document.querySelectorAll('.steps .step-icon')].map(read),running:[...document.querySelectorAll('.run-head .mark.running,.loghead .step-icon.running')].map(read),overflow:document.documentElement.scrollWidth>innerWidth};
    })()`);
    check(marks.steps.length===5&&marks.running.length===2&&!marks.overflow&&[...marks.running,marks.steps[2]].every(m=>m.ring==='solid'&&m.radius==='50%'&&m.dot==='""'&&m.dotBorder==='solid'&&m.dotWidth>=3&&m.dotColor===m.color&&m.background.endsWith(', 0)')&&m.animation==='none')&&marks.steps.slice(3).every(m=>m.ring==='dotted'&&m.dotWidth===0),'running circle needs an inner dot in every theme '+JSON.stringify({width,palette,forced,marks}));
    results.push({width,palette,forced,marks});
   }
   await client.cdp('Emulation.setEmulatedMedia',{features:[{name:'forced-colors',value:'none'}]});
   if(['light','dark','mono'].includes(palette))for(const status of states) {
    await client.evaluate(`document.querySelector('.steps [data-key="${status}"]').click()`);
    const shot=await client.cdp('Page.captureScreenshot',{format:'png',captureBeyondViewport:false});
    await writeFile(`${client.artifacts}/circles-${width}-${palette}-${status}.png`,Buffer.from(shot.data,'base64'));
   }
  }
  return results;
 } finally {
  await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});
  await client.cdp('Emulation.setEmulatedMedia',{features:[]});
 }
}

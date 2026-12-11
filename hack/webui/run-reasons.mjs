import {check} from './cdp.mjs';
import {classicScrollbar} from './narrow-viewport.mjs';

export async function runReasons(client) {
 const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:`
  window.reasonScene='failed';const reasonFetch=fetch;
  window.fetch=async(path,options)=>{const response=await reasonFetch(path,options);if(new URL(path,location.href).pathname!=='/api/runs/22222222')return response;
   const run=await response.json();run.status=reasonScene==='failed'?'failed':'running';run.held=reasonScene==='held';run.assist_requested=false;
   run.display_reason=reasonScene==='failed'?'test failed: exit 2':reasonScene==='held'?'held for a fix':'waiting for an available build node soon';
   run.next='Read the complete step output and check the authored command before trying this run again.';
   run.advisory='Fix locally; push with -o oberth.resume=1 to try failed steps. Assisted; finish with a full unassisted run.';
   run.findings=[{advisory:true,path:'.oberth/build.yaml',reason:'CPU request exceeds typical use',remedy:'Check the measured use, then adjust the authored request.'}];
   run.assistance_header={reason:'hold state unknown',step:'test'};return new Response(JSON.stringify(run));};`});
 const results=[];
 try {
  await client.loaded('/runs/22222222','.log-line');
  const reasons=await client.evaluate(`['build failed: exit 2','build: exit 2','build-image failed','builder failed'].map(display_reason=>runNotice({display_reason,failure:{failed_step_name:'build'}}).textContent)`);
  check(JSON.stringify(reasons)===JSON.stringify(['build failed: exit 2','build: exit 2','build · build-image failed','build · builder failed']),'run reason treats a partial step name as an exact prefix '+JSON.stringify(reasons));
  for(const width of [1440,1000,700,375,320])for(const theme of ['auto','dark','light','mono','color'])for(const scene of ['failed','running','held']) {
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
   check(metrics.messages.some(message=>message.text.includes('CPU request exceeds typical use')&&message.text.includes('hold state unknown')&&message.text.includes('-o oberth.resume=1')),'run advice or exclusion was lost '+JSON.stringify(metrics));
   results.push({width,theme,scene,...metrics});
  }
 } finally {await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});}
 return results;
}

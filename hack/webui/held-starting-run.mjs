import {writeFile} from 'node:fs/promises';
import {check} from './cdp.mjs';

export async function heldStartingRun(client) {
 const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:`
  const heldFetch=fetch;
  const heldFixture={status:'running',held:true,display_reason:'held for a fix',detail:'starting containers',started_at:null,finished_at:null,selected_file:'',assist_count:0,steps:[],step_count:0,failed:0,running:0,passed:0};
  window.fetch=async(path,options)=>{
   const response=await heldFetch(path,options),route=new URL(path,location.href).pathname;
   if(route==='/api/runs'){
    const page=await response.json(),template=page.runs[0];
    page.runs=[{...template,...heldFixture,id:'33333333'},
     {...template,...heldFixture,id:'queued-example',status:'queued',held:false,display_reason:'',detail:''}];
    return new Response(JSON.stringify(page));
   }
   if(route==='/api/runs/33333333')return new Response(JSON.stringify({...await response.json(),...heldFixture,...(location.search.includes('plain=1')?{held:false,display_reason:''}:{})}));
   return response;
  };`});
 const results=[];
 try {
  for(const width of [360,390,430,1280,1440])for(const palette of ['light','dark']) {
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false});
   await client.loaded('/runs?view=all','.runs a.row');
   await client.evaluate(`(async()=>{theme(${JSON.stringify(palette)});await document.fonts.ready;})()`);
   const rows=await client.evaluate(`(()=>{
    const whole=node=>{const box=node.getBoundingClientRect(),range=document.createRange();range.selectNodeContents(node);return [...range.getClientRects()].filter(r=>r.width).every(r=>r.top>=box.top-.5&&r.bottom<=box.bottom+.5);};
    return {overflow:document.documentElement.scrollWidth>innerWidth,rows:[...document.querySelectorAll('.runs a.row')].map(row=>({id:row.dataset.key,when:row.querySelector('.when').textContent,visibleWhen:row.querySelector('.when').checkVisibility()?row.querySelector('.when').innerText:null,age:row.querySelector('time').textContent,message:row.querySelector('.message').textContent,title:row.querySelector('.message').title,whole:whole(row),height:row.getBoundingClientRect().height}))};
   })()`);
   const context=JSON.stringify({width,palette,rows}),held=rows.rows.find(row=>row.id==='33333333'),queued=rows.rows.find(row=>row.id==='queued-example');
   check(held?.when===held?.age,'running row without start says queued '+context);
   check(queued?.when==='queued '+queued?.age,'queued row lost queued wording '+context);
   check(width===1280?held.visibleWhen===null&&queued.visibleWhen===null:held.visibleWhen===held.age&&queued.visibleWhen===(width>=1400?'queued ':'')+queued.age,'visible run ages changed released responsive wording '+context);
   check(held.message==='held for a fix'&&held.title===held.message,'held row repeats reason or starting detail '+context);
   check(!rows.overflow&&rows.rows.length===2&&rows.rows.every(row=>row.whole&&row.height===37),'held/queued rows wrap or overflow '+context);
   let shot=await client.cdp('Page.captureScreenshot',{format:'png'});
   await writeFile(`${client.artifacts}/held-rows-${width}-${palette}.png`,Buffer.from(shot.data,'base64'));
   await client.loaded('/runs/33333333','.run-identity .state');
   await client.evaluate(`(async()=>{theme(${JSON.stringify(palette)});await document.fonts.ready;})()`);
   const page=await client.evaluate(`(()=>{
    const state=document.querySelector('.run-identity .state'),range=document.createRange();range.selectNodeContents(state);
    return {text:document.querySelector('.run-head').textContent,status:state.textContent,lines:[...range.getClientRects()].filter(r=>r.width).length,overflow:document.documentElement.scrollWidth>innerWidth};
   })()`);
   check(page.status==='held for a fix'&&page.lines===1&&(page.text.match(/held for a fix/g)||[]).length===1&&!page.text.includes('queued')&&!page.text.includes('starting containers')&&!page.overflow,'held run header duplicates reason or infers queued '+JSON.stringify({width,palette,page}));
   shot=await client.cdp('Page.captureScreenshot',{format:'png'});
   await writeFile(`${client.artifacts}/held-page-${width}-${palette}.png`,Buffer.from(shot.data,'base64'));
   await client.loaded('/runs/33333333?plain=1','.run-identity .state');
   const plain=await client.evaluate(`({status:document.querySelector('.run-identity .state').textContent.trim(),text:document.querySelector('.run-head').textContent})`);
   check(plain.status==='running'&&!plain.text.includes('queued'),'running run page infers queued from missing start '+JSON.stringify({width,palette,plain}));
   results.push({width,palette,...rows,page,plain});
  }
  return results;
 } finally {
  await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});
  await client.cdp('Emulation.clearDeviceMetricsOverride');
  await client.evaluate(`theme('dark')`);
 }
}

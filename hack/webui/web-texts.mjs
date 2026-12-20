import {writeFile} from 'node:fs/promises';
import {check} from './cdp.mjs';

export async function webTexts(client) {
 const results=[];
 const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:`
  const textFetch=fetch;
  window.fetch=async(path,options)=>{
   const response=await textFetch(path,options),url=new URL(path,location.href);
   if(!response.ok||!['/api/repos','/mcp'].includes(url.pathname))return response;
   const page=await response.json();
   if(url.pathname==='/api/repos'){
    page.repositories=page.repositories.slice(0,1);
    page.upstreams=[{name:'origin'}];
    if(page.repositories[0])page.repositories[0].ssh_identity={source:'upstream'};
   }else if(JSON.parse(options.body).params.name==='run_hold_stats'){
    const stats=page.result.structuredContent;
    for(const key of ['window_run_count','run_count','resumes','resumed_passed_runs','steps_continued'])stats.totals[key]=1;
    stats.totals.patches_captured=0;
   }
   return new Response(JSON.stringify(page),{status:response.status,headers:response.headers});
  };`});
 try {
  for(const width of [1440,375])for(const palette of ['light','dark'])for(const [path,selector] of [['/status','.server-facts'],['/repos?view=all&upstreams=*','.repos a.row']]){
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false});
   await client.evaluate(`localStorage.setItem('oberth.theme',${JSON.stringify(palette)})`);
   await client.loaded(path,selector);await client.evaluate('screen.reading');
   await client.evaluate('document.fonts.ready.then(()=>new Promise(resolve=>requestAnimationFrame(()=>requestAnimationFrame(resolve))))');
   const metrics=await client.evaluate(`(()=>{
    const row=document.querySelector('.repos a.row'),mark=row?.querySelector('.key-source');
    const fact=[...document.querySelectorAll('.page-fact')].find(n=>n.firstElementChild.textContent==='Repositories');
    return {overflow:document.documentElement.scrollWidth>innerWidth,fact:fact?.querySelector('.fact-value').textContent,summary:document.querySelector('.stats-details summary')?.textContent,
     mark:mark&&{text:mark.textContent,title:mark.title,label:mark.getAttribute('aria-label'),legend:mark.firstElementChild.title,visible:mark.checkVisibility()},rowHeight:row?.getBoundingClientRect().height,cells:row&&[...row.children].map(n=>n.getBoundingClientRect().height)};
   })()`);
   check(!metrics.overflow,'web texts page overflow '+JSON.stringify(metrics));
   if(path==='/status'){
    check(metrics.fact==='1, 1 upstream','Status singular upstream missing '+JSON.stringify(metrics));
    check(metrics.summary==='Fix-resume · last 24h: 1 run, 1 resume, 1 passed after resume, 1 step continued','Status singular summary missing '+JSON.stringify(metrics));
   }else{
    check(metrics.mark?.text==='U'&&metrics.mark.visible&&[metrics.mark.title,metrics.mark.label,metrics.mark.legend].every(s=>s==='SSH key: upstream'),'repository key meaning missing '+JSON.stringify(metrics));
    check(metrics.rowHeight<=44&&metrics.cells.length===6&&metrics.cells.every(h=>h<=24),'repository row changed layout '+JSON.stringify(metrics));
   }
   results.push({width,palette,path,...metrics});
   const shot=await client.cdp('Page.captureScreenshot',{format:'png'});
   await writeFile(`${client.artifacts}/web-texts-${path==='/status'?'status':'repos'}-${palette}-${width}.png`,Buffer.from(shot.data,'base64'));
  }
  await writeFile(client.artifacts+'/web-texts.json',JSON.stringify(results,null,2)+'\n');
 }finally{await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});}
 return results;
}

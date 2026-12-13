import {writeFile} from 'node:fs/promises';
import {check} from './cdp.mjs';
import {classicScrollbar} from './narrow-viewport.mjs';

export async function phoneRunRows(client) {
 const results=[];
 const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:`
  const phoneFetch=fetch,phoneLongRepo='origin/team/'+'long-repository-'.repeat(6),phoneMediumRepo='origin/team/oberth-colors';window.phoneLong=false;window.phoneMedium=false;
  window.fetch=async(path,options)=>{
   const response=await phoneFetch(path,options);
   const route=new URL(path,location.href).pathname;
   if(route==='/api/repos'&&response.ok){const page=await response.json();page.repositories.push(...[phoneLongRepo,phoneMediumRepo].map(repo=>({...page.repositories[0],repo})));return new Response(JSON.stringify(page));}
   if(route!=='/api/runs'||!response.ok)return response;
   const page=await response.json(),template=page.runs[0];
   page.runs=[1439,10].map((minutes,index)=>{
    const started=new Date(Date.now()-minutes*60000).toISOString();
    return {...template,id:'e'.repeat(31)+(index+1),repo:phoneLong?(phoneMedium?phoneMediumRepo:phoneLongRepo):template.repo,status:index?'running':'passed',held:false,
     ref:'refs/heads/'+(phoneLong?'feature/'+ 'long-branch-'.repeat(12):'fix/phone-'+index),
     started_at:started,created_at:started,finished_at:index?null:new Date(Date.parse(started)+602*60000).toISOString()};
   });
   return new Response(JSON.stringify(page),{status:response.status,headers:response.headers});
  };`});
 try {
  for(const width of [320,375,399,400,599,600,768,1280,1440])for(const palette of ['light','dark'])for(const long of [false,true])for(const gutter of [0,17]) {
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false});
   await client.loaded('/runs?view=all','.runs a.row');await client.evaluate('screen.reading');
   if(gutter)await classicScrollbar(client,gutter);
   await client.evaluate(`(async()=>{phoneLong=${long};phoneMedium=${width===375};theme(${JSON.stringify(palette)});await screen.read();await document.fonts.ready;})()`);
   const metrics=await client.evaluate(`(()=>{
    const root=document.documentElement,list=document.querySelector('.runs');
    return {client:root.clientWidth,scroll:root.scrollWidth,listClient:list.clientWidth,listScroll:list.scrollWidth,rows:[...list.querySelectorAll('a.row')].map(row=>{
     const when=row.querySelector('.when'),range=document.createRange();range.selectNodeContents(when);
     const box=when.getBoundingClientRect(),repo=row.querySelector('.repo'),ref=row.querySelector('.ref'),elapsed=when.querySelector('.duration');
     const canvas=document.createElement('canvas'),context=canvas.getContext('2d');context.font=getComputedStyle(ref).font;
     const available=ref.clientWidth-(ref.scrollWidth>ref.clientWidth?context.measureText('…').width:0);
     let characters=0;for(let count=1;count<=ref.textContent.length;count++){const prefix=document.createRange();prefix.setStart(ref.firstChild,0);prefix.setEnd(ref.firstChild,count);if(prefix.getBoundingClientRect().width>available+.01)break;characters=count;}
     return {height:row.getBoundingClientRect().height,client:row.clientWidth,scroll:row.scrollWidth,repo:repo.textContent,repoWidth:repo.getBoundingClientRect().width,
      columns:[...row.children].filter(n=>n.checkVisibility()).map(n=>n.classList[0]),
      visibleCharacters:characters,visiblePrefix:ref.textContent.slice(0,characters),duration:elapsed?.textContent,durationShown:elapsed?.checkVisibility(),visibleWhen:when.innerText,running:row.querySelector('.state.running .mark')?.checkVisibility()||false,
      ref:ref.textContent,refWidth:ref.clientWidth,refScroll:ref.scrollWidth,ellipsis:getComputedStyle(ref).textOverflow,
      age:when.querySelector('time').textContent,whole:[...range.getClientRects()].filter(r=>r.width).every(r=>r.left>=box.left-.5&&r.right<=box.right+.5),
      aria:row.getAttribute('aria-label'),href:row.getAttribute('href')};
    })};
   })()`);
   const context=JSON.stringify({width,palette,long,gutter,metrics});
   check(metrics.scroll<=metrics.client&&metrics.listScroll<=metrics.listClient&&metrics.rows.every(row=>row.scroll<=row.client&&row.height===37),'phone run rows must fit one line without overflow '+context);
   check(metrics.rows.length===2&&new Set(metrics.rows.map(row=>row.repo)).size===1&&new Set(metrics.rows.map(row=>row.age)).size===2,'phone fixture must distinguish two runs of one repository '+context);
   check(metrics.rows.every(row=>row.aria.includes(row.ref)&&row.href.startsWith('/runs/')),'full branch must remain in row name and run link '+context);
   check(metrics.rows.every(row=>row.duration&&row.aria.includes(row.duration)),'run duration must remain in row accessible name '+context);
   check(metrics.rows[1].running&&metrics.rows[1].aria.includes('running'),'running phone row must keep its live status mark '+context);
   if(width<600) {
    check(metrics.rows.every(row=>row.durationShown===(width>=400)&&(width>=400||row.visibleWhen===row.age)),'below 400px time cell must show only age '+context);
    if(long&&width===320)check(metrics.rows.every(row=>row.visibleCharacters>=9),'320px long repository must leave at least 9 branch characters '+context);
    if(long&&width===375)check(metrics.rows.every(row=>row.repo==='oberth-colors'&&row.visibleCharacters>=18),'375px oberth-colors must leave at least 18 branch characters '+context);
    check(metrics.rows.every(row=>row.columns.join(',')==='state,repo,ref,when'),'phone runs must show status repository branch and age '+context);
    check(metrics.rows.every(row=>row.whole&&row.repoWidth<=row.client*.4+.5&&row.refWidth>0),'phone age must be whole and repository capped '+context);
    check(metrics.rows.every(row=>row.ellipsis==='ellipsis'&&(!long||row.refScroll>row.refWidth)),'long phone branch must ellipsize '+context);
    check(new Set(metrics.rows.map(row=>row.repo+' '+row.ref+' '+row.age)).size===2,'visible phone run facts must differ '+context);
   }
   if(width<=375&&!gutter) {
    const shot=await client.cdp('Page.captureScreenshot',{format:'png'});
    await writeFile(client.artifacts+'/phone-runs-'+width+'-'+palette+(long?'-long':'-short')+'.png',Buffer.from(shot.data,'base64'));
   }
   results.push({width,palette,long,gutter,...metrics});
  }
  return results;
 } finally {
  await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});
  await client.cdp('Emulation.clearDeviceMetricsOverride');await client.evaluate('theme("dark")');
 }
}

import {writeFile} from 'node:fs/promises';
import {check} from './cdp.mjs';
import {headerLabel} from './header-labels.mjs';
import {workspaceFixture,workspaceInjection} from './workspace-fixture.mjs';

export async function emptyIssueHeaders(client) {
 const fixture=workspaceFixture();fixture.issues=[];fixture.milestones=[];
 const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:workspaceInjection(fixture)}),results=[];
 try {
  for(const width of [1440,375])for(const palette of ['light','dark'])for(const view of ['all','working','review','blocked','idle','merged','backlog','closed']) {
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false});
   await client.loaded('/issues?view='+view,'.issues .empty');await client.evaluate(`screen.reading`);
   await client.evaluate(`theme(${JSON.stringify(palette)});fitTabs(main)`);
   await client.evaluate('document.fonts.ready.then(()=>new Promise(resolve=>requestAnimationFrame(()=>requestAnimationFrame(resolve))))');
   const metrics=await client.evaluate(`(()=>{
    const label=${headerLabel.toString()};
    const list=document.querySelector('.issues'),head=list.querySelector('.head'),columns=[...head.children].filter(n=>n.checkVisibility()).map(n=>{
     const box=n.getBoundingClientRect(),range=document.createRange();range.selectNodeContents(n);const text=range.getBoundingClientRect();
     return {name:n.textContent,width:box.width,whole:label(n,head,innerWidth).whole&&text.left>=box.left-.5&&text.right<=box.right+.5};
    });
    return {overflow:document.documentElement.scrollWidth>innerWidth,columns,rows:list.querySelectorAll('a.row').length,empty:list.querySelector('.empty').textContent};
   })()`);
   check(!metrics.overflow&&!metrics.rows&&metrics.empty.includes('No issues'),'empty issues changed contents or overflowed '+JSON.stringify({width,palette,view,metrics}));
   if(width===1440){
    check(metrics.columns.every(c=>c.whole),'empty heading escaped its column '+JSON.stringify(metrics));
    for(const [name,min] of [['Repo',100],['Status',84],['Agent',150]]){
     const column=metrics.columns.find(c=>c.name===name);if(column)check(column.width>=min,'empty issue column collapsed: '+JSON.stringify({name,min,metrics}));
    }
   }else check(!metrics.columns.length,'phone must retain its existing hidden headings');
   results.push({width,palette,view,...metrics});
   if(view==='all'){const shot=await client.cdp('Page.captureScreenshot',{format:'png'});await writeFile(`${client.artifacts}/empty-issues-${palette}-${width}.png`,Buffer.from(shot.data,'base64'));}
  }
  await writeFile(client.artifacts+'/empty-issues.json',JSON.stringify(results,null,2)+'\n');
 }finally{await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});}
 return results;
}

export async function repairedRunPromotion(client) {
 const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:`
  window.hintScene='repaired';const hintFetch=fetch;
  window.fetch=async(path,options)=>{
   const url=new URL(path,location.href);
   if(url.pathname==='/mcp'&&JSON.parse(options.body).params.name==='run_hold_list')return new Response(JSON.stringify({result:{structuredContent:{holds:[]}}}));
   const response=await hintFetch(path,options);if(new URL(path,location.href).pathname!=='/api/runs/22222222')return response;
   const run=await response.json();Object.assign(run,{status:'passed',held:false,failed:0,display_reason:'',detail:'',next:{name:'promote',arguments:{repo:run.repo,sha:run.commit_sha}},assistance_header:null,assist_requested:hintScene==='unused',assist_count:hintScene==='repaired'?1:0,assistance_exclusion:hintScene==='resumed'?{reason:'resumed',step:'test'}:hintScene==='repaired'?{reason:'held',step:'test'}:undefined});
   for(const step of run.steps)Object.assign(step,{status:'passed',display_reason:'',detail:''});
   return new Response(JSON.stringify(run));
  };`}),results=[];
 try {
  for(const width of [1440,375])for(const palette of ['light','dark'])for(const scene of ['repaired','resumed','ordinary','unused']){
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false});
   await client.loaded('/runs/22222222','.log-line');
   await client.evaluate(`(async()=>{hintScene=${JSON.stringify(scene)};theme(${JSON.stringify(palette)});await route();await screen.reading;})()`);
   await client.evaluate('document.fonts.ready.then(()=>new Promise(resolve=>requestAnimationFrame(()=>requestAnimationFrame(resolve))))');
   const metrics=await client.evaluate(`(()=>{
    const notice=document.querySelector('.run-notice'),box=notice?.getBoundingClientRect(),range=document.createRange();if(notice)range.selectNodeContents(notice);
    const rects=notice?[...range.getClientRects()]:[];
    return {notice:notice?.textContent||'',whole:rects.every(r=>r.left>=box.left-.5&&r.right<=box.right+.5),buttons:[...document.querySelectorAll('.run-actions button')].map(n=>n.textContent),overflow:document.documentElement.scrollWidth>innerWidth};
   })()`);
   const excluded=['repaired','resumed'].includes(scene);
   check(metrics.buttons.includes('Promote')!==excluded&&metrics.buttons.includes('Rerun'),'run actions differ from assistance eligibility '+JSON.stringify({scene,metrics}));
   check(metrics.notice===(excluded?'Cannot promote: needs an unassisted pass':'')&&metrics.whole&&!metrics.overflow,'run reason missing or cut '+JSON.stringify({width,palette,scene,metrics}));
   results.push({width,palette,scene,...metrics});
   if(scene==='repaired'||scene==='ordinary'){const shot=await client.cdp('Page.captureScreenshot',{format:'png'});await writeFile(`${client.artifacts}/${scene}-run-${palette}-${width}.png`,Buffer.from(shot.data,'base64'));}
  }
  await writeFile(client.artifacts+'/promotion-hint.json',JSON.stringify(results,null,2)+'\n');
 }finally{await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});}
 return results;
}

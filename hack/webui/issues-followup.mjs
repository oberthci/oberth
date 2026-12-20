import {writeFile} from 'node:fs/promises';
import {pathToFileURL} from 'node:url';
import {launch,check,deadline} from './cdp.mjs';
import {statusFacts} from './status-facts.mjs';
import {workspaceFixture,workspaceInjection} from './workspace-fixture.mjs';
export async function issuesFollowup(client,only) {
 const fixture=workspaceFixture(),results={};
 const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:workspaceInjection(fixture)+`
 const discoveryFetch=fetch;
 if(new URLSearchParams(location.search).has('discovery_probe')){
  window.discoveryReads=0;
  window.fetch=(path,options)=>{
   if(new URL(path,location.href).pathname!=='/api/repos')return discoveryFetch(path,options);
   window.discoveryReads++;
   if(discoveryReads===1&&new URLSearchParams(location.search).get('discovery_probe')==='failed')return Promise.resolve(Response.json({reason:'names unavailable'},{status:500}));
   return new Promise(resolve=>{window.releaseDiscovery=()=>resolve(Response.json({upstreams:[{name:'example'}],repositories:[]}));});
  };
 }
 const followupFetch=fetch;window.issueReads=[];window.fetch=async(path,options)=>{const u=new URL(path,location.href);if(u.pathname==='/api/issues')issueReads.push(Object.fromEntries(u.searchParams));const reply=await followupFetch(path,options);if(!u.searchParams.has('workspace_milestone'))return reply;const page=await reply.json(),id=Number(u.searchParams.get('workspace_milestone')),parent=workspaceData.milestones.find(m=>m.id===id)?.milestone;page.workspace.milestones=page.workspace.milestones.filter(m=>m.id===id||m.id===parent);return new Response(JSON.stringify(page));};`});
 const load=async path=>{await client.loaded(path,path.startsWith('/issues/')?'.issue h1':'.lens-tabs');await client.evaluate('screen.reading');};
 const settle=()=>client.evaluate('screen.reading');
 try{
  if(!only||only==='discovery')results.discovery=await issueDiscovery(client);
  if(!only||only==='scope'){
   for(const width of [1440,1100,400]){
    await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:1000,deviceScaleFactor:1,mobile:false});
    await load('/issues?view=all&label=security%20review&repo=origin%2Fteam%2Fapi');
    check(await client.evaluate(`[...document.querySelectorAll('.issue-filter')].every(n=>{const r=n.getBoundingClientRect();return r.x>=0&&r.right<=innerWidth&&r.bottom<=document.querySelector('.issues').getBoundingClientRect().top;})`),'scope names and clear links must be visible without horizontal scrolling');
    const shot=await client.cdp('Page.captureScreenshot',{format:'png'});await writeFile(client.artifacts+'/scope-'+width+'.png',Buffer.from(shot.data,'base64'));
   }results.scope=true;
  }
  if(!only||only==='detail'){await load('/issues/12154');check(await client.evaluate(`!document.querySelector('.list-filter')&&issueReads.length===0`),'detail must not read list metadata');results.detail=true;}
  if(!only||only==='budget'){
   await load('/issues');
   const reads=await client.evaluate('issueReads');
   check(reads.length<=2,'landing must reuse complete first snapshot '+JSON.stringify(reads));results.reads=reads;
  }
  if(!only||only==='header'){
   results.header=[];
   for(const width of [1440,1100,760,400])for(const path of ['/issues?view=working','/runs','/repos','/status']){
    await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:1000,deviceScaleFactor:1,mobile:false});
    await client.loaded(path,path.startsWith('/issues')?'.lens-tabs':path==='/status'?'.server-facts':path==='\/repos'?'.repos a.row':'.runs a.row');await settle();
    if(path!=='/status')await client.evaluate(`document.querySelector('#upstream-toggle').click()`);
    const m=await client.evaluate(`(()=>{const rect=n=>{const r=n.getBoundingClientRect();return {x:r.x,y:r.y,right:r.right,bottom:r.bottom,height:r.height};};return {pickerVisible:document.querySelector('#upstream-picker').checkVisibility(),nav:[...document.querySelectorAll('header nav a')].map(rect),toggle:rect(document.querySelector('#upstream-toggle')),menu:rect(document.querySelector('#upstream-options')),overflow:document.documentElement.scrollWidth>innerWidth,rows:[...document.querySelectorAll('.issues a.row,.ms-row')].filter(n=>n.checkVisibility()&&!n.closest('.server-facts')).map(n=>n.getBoundingClientRect().height)};})()`);
    check(m.nav.every(r=>r.height>=30),'phone navigation touch height '+JSON.stringify({width,path,...m}));
    check(path==='/status'?!m.pickerVisible:m.pickerVisible&&Math.abs(m.menu.y-m.toggle.bottom-4)<1&&m.menu.x>=0&&m.menu.right<=width,'upstream menu must follow button '+JSON.stringify({width,path,...m}));
    check(!m.overflow&&m.rows.every(h=>h===37),'rows/header overflow '+JSON.stringify({width,path,...m}));
    if(path==='/status')await statusFacts(client,{width,path});
    const shot=await client.cdp('Page.captureScreenshot',{format:'png'});await writeFile(`${client.artifacts}/followup-${path.split('?')[0].slice(1)}-${width}.png`,Buffer.from(shot.data,'base64'));
    await client.evaluate('closeUpstreams()');results.header.push({width,path,...m});
   }
  }
 }finally{await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});await client.cdp('Emulation.setDeviceMetricsOverride',{width:1280,height:900,deviceScaleFactor:1,mobile:false});}
 return results;
}
async function issueDiscovery(client) {
 const results=[];
 for(const width of [400,1440])for(const palette of ['light','dark']){
  await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false});
  await client.loaded('/issues?view=all&discovery_probe=1','.issues a.row');
  const result=await client.evaluate(`(async()=>{
   theme(${JSON.stringify(palette)});
   const rows=[...document.querySelectorAll('.issues a.row')];
   const before=!!document.querySelector('#upstream-options [data-key="example"]');
   releaseDiscovery();
   for(let frame=0;frame<4&&!document.querySelector('#upstream-options [data-key="example"]');frame++)await new Promise(requestAnimationFrame);
   return {before,after:!!document.querySelector('#upstream-options [data-key="example"]'),reads:discoveryReads,
    sameRows:rows.every(row=>row.isConnected&&row.getBoundingClientRect().height===37)};
  })()`);
  check(!result.before&&result.after&&result.reads===1&&result.sameRows,'issue rows waited for repository names or were repainted '+JSON.stringify({width,palette,result}));
  results.push({width,palette,...result});
 }
 // A failed early names read keeps the one later read that fills the chooser.
 await client.loaded('/issues?view=all&discovery_probe=failed','.issues a.row');
 const retried=await client.evaluate(`(async()=>{
  for(let frame=0;frame<60&&!window.releaseDiscovery;frame++)await new Promise(requestAnimationFrame);
  window.releaseDiscovery?.();
  for(let frame=0;frame<60&&!document.querySelector('#upstream-options [data-key="example"]');frame++)await new Promise(requestAnimationFrame);
  return {names:!!document.querySelector('#upstream-options [data-key="example"]'),reads:discoveryReads};
 })()`);
 check(retried.names&&retried.reads===2,'failed names read left the upstream chooser empty '+JSON.stringify(retried));
 await client.evaluate('theme("dark")');
 return results;
}
if(import.meta.url===pathToFileURL(process.argv[1]).href){let client;try{client=await launch();const result=await issuesFollowup(client,process.argv[2]);await writeFile(client.artifacts+'/followup.json',JSON.stringify(result,null,2));console.log('Followup PASS '+(process.argv[2]||'all'));}finally{await client?.close();}}

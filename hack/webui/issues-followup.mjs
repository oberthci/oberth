import {writeFile} from 'node:fs/promises';
import {pathToFileURL} from 'node:url';
import {launch,check,deadline} from './cdp.mjs';
import {statusFacts} from './status-facts.mjs';
import {workspaceFixture,workspaceInjection} from './workspace-fixture.mjs';
export async function issuesFollowup(client,only) {
 const fixture=workspaceFixture(),results={};
 const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:workspaceInjection(fixture)+`
 const followupFetch=fetch;window.issueReads=[];window.fetch=async(path,options)=>{const u=new URL(path,location.href);if(u.pathname==='/api/issues')issueReads.push(Object.fromEntries(u.searchParams));const reply=await followupFetch(path,options);if(!u.searchParams.has('workspace_milestone'))return reply;const page=await reply.json(),id=Number(u.searchParams.get('workspace_milestone')),parent=workspaceData.milestones.find(m=>m.id===id)?.milestone;page.workspace.milestones=page.workspace.milestones.filter(m=>m.id===id||m.id===parent);return new Response(JSON.stringify(page));};`});
 const load=async path=>{await client.loaded(path,path.startsWith('/issues/')?'.issue h1':'.lens-tabs');await client.evaluate('screen.reading');};
 const type=text=>client.evaluate(`(()=>{const n=document.querySelector('#header-jump input');n.focus();n.value=${JSON.stringify(text)};n.dispatchEvent(new Event('input',{bubbles:true}));})()`);
 const settle=()=>client.evaluate('screen.reading');
 const choose=kind=>client.evaluate(`[...document.querySelectorAll('.jump-option')].find(n=>n.lastChild.textContent===${JSON.stringify(kind)}).dispatchEvent(new MouseEvent('mousedown',{bubbles:true}))`);
 try{
  if(!only||only==='search'){
   await load('/issues?view=working');await type('flaky');await choose('search');await settle();
   check(await client.evaluate(`new URLSearchParams(location.search).get('view')==='all'&&document.querySelectorAll('.issues a.row').length===1`),'search must show matches across all open issues');
   await type('');await settle();
   check(await client.evaluate(`new URLSearchParams(location.search).get('view')==='working'&&!new URLSearchParams(location.search).has('returnView')&&document.activeElement===document.querySelector('#header-jump input')`),'clear must restore view and focus');results.search=true;
  }
  if(!only||only==='scope'){
   for(const [kind,text,key] of [['label','security','label']]){
    await load('/issues?view=all&milestone=102');await type(text);await choose(kind);await settle();
    check(await client.evaluate(`(()=>{const q=new URLSearchParams(location.search),n=document.querySelector('.issue-filter[data-filter="${key}"]');return n&&n.textContent.includes(q.get('${key}'))&&n.querySelector('a').textContent==='Show all';})()`),'jump filter must be named and removable '+kind);
    await client.evaluate(`document.querySelector('.issue-filter[data-filter="${key}"] a').click()`);await settle();
    check(await client.evaluate(`!new URLSearchParams(location.search).has('${key}')&&new URLSearchParams(location.search).get('milestone')==='102'`),'clearing filter lost milestone');
   }
   for(const width of [1440,1100,400]){
    await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:1000,deviceScaleFactor:1,mobile:false});
    await load('/issues?view=all&label=security%20review&repo=origin%2Fteam%2Fapi');
    check(await client.evaluate(`[...document.querySelectorAll('.issue-filter')].every(n=>{const r=n.getBoundingClientRect();return r.x>=0&&r.right<=innerWidth&&r.bottom<=document.querySelector('.issues').getBoundingClientRect().top;})`),'scope names and clear links must be visible without horizontal scrolling');
    const shot=await client.cdp('Page.captureScreenshot',{format:'png'});await writeFile(client.artifacts+'/scope-'+width+'.png',Buffer.from(shot.data,'base64'));
   }results.scope=true;
  }
  if(!only||only==='detail'){
   await load('/issues/12154?view=all&query=flaky');await type('');
   check(await client.evaluate(`location.pathname==='/issues/12154'&&!!document.querySelector('.issue h1')`),'empty detail jump navigated away');
   check(await client.evaluate(`issueReads.length===0`),'detail refresh must not read workspace metadata');
   await type('Upgrade');
   await deadline('detail milestone discovery',()=>client.evaluate(`[...document.querySelectorAll('.jump-label')].some(n=>n.textContent==='Upgrade without downtime')`));
   check(await client.evaluate(`[...document.querySelectorAll('.jump-label')].some(n=>n.textContent==='Upgrade without downtime')`),'detail jump must discover unrelated milestones');
   check(await client.evaluate(`issueReads.length===1&&!issueReads[0].workspace_milestone`),'explicit detail search must discover milestones once');results.detail=true;
  }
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
    const m=await client.evaluate(`(()=>{const rect=n=>{const r=n.getBoundingClientRect();return {x:r.x,y:r.y,right:r.right,bottom:r.bottom,height:r.height};};const input=document.querySelector('#header-jump input');return {pickerVisible:document.querySelector('#upstream-picker').checkVisibility(),nav:[...document.querySelectorAll('header nav a')].map(rect),toggle:rect(document.querySelector('#upstream-toggle')),menu:rect(document.querySelector('#upstream-options')),placeholder:input.placeholder,placeholderFits:input.clientWidth>0,overflow:document.documentElement.scrollWidth>innerWidth,rows:[...document.querySelectorAll('.issues a.row,.issue-group,.ms-row')].filter(n=>n.checkVisibility()&&!n.closest('.server-facts')).map(n=>n.getBoundingClientRect().height)};})()`);
    check(m.nav.every(r=>r.height>=30),'phone navigation touch height '+JSON.stringify({width,path,...m}));
    check(path==='/status'?!m.pickerVisible:m.pickerVisible&&Math.abs(m.menu.y-m.toggle.bottom-6)<1&&m.menu.x>=0&&m.menu.right<=width,'upstream menu must follow button '+JSON.stringify({width,path,...m}));
    if(path.startsWith('/issues'))check(['Jump or search','Search'].includes(m.placeholder)&&m.placeholderFits,'jump placeholder must fit');
    check(!m.overflow&&m.rows.every(h=>h===37),'rows/header overflow '+JSON.stringify({width,path,...m}));
    if(path==='/status')await statusFacts(client,{width,path});
    const shot=await client.cdp('Page.captureScreenshot',{format:'png'});await writeFile(`${client.artifacts}/followup-${path.split('?')[0].slice(1)}-${width}.png`,Buffer.from(shot.data,'base64'));
    await client.evaluate('closeUpstreams()');results.header.push({width,path,...m});
   }
  }
 }finally{await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});await client.cdp('Emulation.setDeviceMetricsOverride',{width:1280,height:900,deviceScaleFactor:1,mobile:false});}
 return results;
}
if(import.meta.url===pathToFileURL(process.argv[1]).href){let client;try{client=await launch();const result=await issuesFollowup(client,process.argv[2]);await writeFile(client.artifacts+'/followup.json',JSON.stringify(result,null,2));console.log('Followup PASS '+(process.argv[2]||'all'));}finally{await client?.close();}}

import {writeFile} from 'node:fs/promises';
import {pathToFileURL} from 'node:url';
import {launch,check,deadline} from './cdp.mjs';
import {workspaceFixture,workspaceInjection} from './workspace-fixture.mjs';

export async function issueR2(client, only) {
 const results={};
 const load=async(path,selector='.issues a.row')=>{await client.loaded(path,selector);await client.evaluate('screen.reading');};
 const settle=()=>client.evaluate('screen.reading');
 const type=async text=>client.evaluate(`(()=>{const n=document.querySelector('#header-jump input');n.focus();n.value=${JSON.stringify(text)};n.dispatchEvent(new Event('input',{bubbles:true}));})()`);
 const key=key=>client.cdp('Input.dispatchKeyEvent',{type:'keyDown',key});
 const shot=async name=>{const s=await client.cdp('Page.captureScreenshot',{format:'png'});await writeFile(client.artifacts+'/'+name+'.png',Buffer.from(s.data,'base64'));};
 if(!only||only==='prefix'){
  await load('/issues?view=all');await client.evaluate(`screen.jumpMilestones=[{id:999,title:'Demo project'}]`);await type('pr');
  check(await client.evaluate(`[...document.querySelectorAll('.jump-label')].some(n=>n.textContent==='Demo project')`),'F1: short word-prefix pr is missing');results.prefix=true;
 }
 if(!only||only==='clear'){
  await load('/issues?view=all&query=flaky');
  const before=await client.evaluate(`document.querySelectorAll('.issues a.row').length`);
  await type('');await key('Enter');await settle();
  check(await client.evaluate(`!new URLSearchParams(location.search).has('query')&&document.querySelector('#header-jump input').value===''&&document.querySelectorAll('.issues a.row').length>${before}`),'F2: blank search retained applied filter');
  await load('/issues?view=all&query=flaky&repo=origin%2Fteam%2Fapi&label=ready&before=99999','.lens-tabs');
  await type('');await settle();
  check(await client.evaluate(`(()=>{const q=new URLSearchParams(location.search);return !q.has('query')&&!q.has('before')&&!q.has('after')&&q.get('view')==='all'&&q.get('repo')==='origin/team/api'&&q.get('label')==='ready';})()`),'F2: clearing lost scope or retained cursors');
  await load('/issues?view=all&query=flaky&unassigned=true&after=1','.lens-tabs');await type('');await settle();
  check(await client.evaluate(`(()=>{const q=new URLSearchParams(location.search);return !q.has('query')&&!q.has('before')&&!q.has('after')&&q.get('view')==='all'&&q.get('unassigned')==='true';})()`),'F2: clearing lost unassigned scope or after cursor');
  await load('/issues?view=all&query=flaky');await type('temporary');await key('Escape');
  check(await client.evaluate(`document.querySelector('#header-jump input').value==='flaky'&&new URLSearchParams(location.search).get('query')==='flaky'&&document.querySelector('.jump-list').hidden`),'F2: Escape hides an applied query');results.clear=true;
 }
 if(!only||only==='repos'){
  await load('/issues?view=all');
  await client.evaluate(`navigate('/runs/22222222')`);await settle();
  check(await client.evaluate(`screen.repositories.then(p=>p.repositories.length===1)`),'F4: fixture must honor run repository filter');
  await type('cli');check(await client.evaluate(`[...document.querySelectorAll('.jump-label')].some(n=>n.textContent==='mirror/tools/cli')`),'F4: run facts discarded discovery');
  await client.evaluate(`navigate('/status')`);await settle();await type('cli');
  check(await client.evaluate(`[...document.querySelectorAll('.jump-label')].some(n=>n.textContent==='mirror/tools/cli')`),'F4: Status lost discovery after run');
  const directStart=client.requests.length;await load('/runs/22222222','.steps a.row');
  await deadline('direct run discovery',()=>client.evaluate(`new Promise(resolve=>{const test=()=>{if(jumpRepos!==null)resolve();else requestAnimationFrame(test);};test();})`));
  await type('cli');check(await client.evaluate(`[...document.querySelectorAll('.jump-label')].some(n=>n.textContent==='mirror/tools/cli')`),'F4: direct run lacks global discovery');
  const direct=client.requests.slice(directStart).filter(r=>r.path==='/api/repos');
  check(direct.filter(r=>new URL(r.url).searchParams.get('names_only')==='true').length===1&&direct.filter(r=>new URL(r.url).searchParams.has('repo')).length===1,'F4: direct run must read scoped facts and global names once');
  const repoStart=client.requests.length;await load('/repos','.repos a.row');await type('cli');
  check(await client.evaluate(`[...document.querySelectorAll('.jump-label')].some(n=>n.textContent==='mirror/tools/cli')`),'F4: complete repository list must supply jump names');
  check(client.requests.slice(repoStart).filter(r=>r.path==='/api/repos').length===1,'F4: complete repository list must reuse discovery');results.repos={directReads:direct.length,repositoryReads:1};
 }
 if(!only||['width','visual'].includes(only)){
  const fixture=workspaceFixture(true);fixture.issues.forEach(i=>{if(i.lock)i.lock.host='work laptop';});
  const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:workspaceInjection(fixture)});
  try{
   results.layout=[];
   for(const width of (only==='width'?[1100]:[1440,1100,400]))for(const palette of ['dark','light']){
    await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:1000,deviceScaleFactor:1,mobile:false});await load('/issues?view=all');await client.evaluate(`theme(${JSON.stringify(palette)})`);
    const m=await client.evaluate(`(()=>{const css=n=>getComputedStyle(n),rect=n=>{const r=n.getBoundingClientRect();return {x:r.x,y:r.y,right:r.right,bottom:r.bottom,height:r.height};};const list=document.querySelector('.issues'),panel=document.querySelector('.list-panel'),title=document.querySelector('.issues .title'),nav=document.querySelector('header nav'),jump=document.querySelector('#header-jump');return {width:innerWidth,sidebar:document.querySelector('.milestones').checkVisibility(),fit:title.scrollWidth<=title.clientWidth,agent:!!title.closest(".row").querySelector(".holder-name"),fullTitle:title.title===title.textContent&&css(title).textOverflow==="ellipsis",innerBorder:css(list).borderTopWidth,radius:css(list).borderRadius,shadow:css(list).boxShadow,fg:css(document.body).color,count:css(document.querySelector('.ltab.all b')).color,msTitle:css(document.querySelector('.ms-title')).fontSize,msBackground:css(document.querySelector('.ms-title')).backgroundColor,panelBackground:css(panel).backgroundColor,bold:!!document.querySelector('.group-count b'),bar:css(document.querySelector('.done-bar')).borderRadius,keycap:css(document.querySelector('.jump kbd')).borderTopWidth,nav:rect(nav),jump:rect(jump),header:rect(document.querySelector('header')),navFit:[...nav.children].every(n=>n.scrollWidth<=n.clientWidth),overflow:document.documentElement.scrollWidth>innerWidth};})()`);
    check(m.fit||m.agent&&m.fullTitle||width>=1100&&width<1340,'F3: title must fit or disclose its whole text beside Agent '+JSON.stringify(m));check(m.sidebar===(width>=1100),'F3: sidebar breakpoint '+JSON.stringify(m));
    if(only!=='width'){
     check(m.innerBorder==='0px'&&m.radius==='0px'&&m.shadow==='none','P3 frame '+JSON.stringify(m));
     check(m.count===m.fg&&m.bold&&m.msTitle==='12px'&&m.msBackground!==m.panelBackground&&m.bar==='2px','P3 emphasis '+JSON.stringify(m));
     check(m.keycap==='1px','P3 slash keycap');check(!m.overflow&&m.navFit,'P3 header overflow or overlapping nav labels '+JSON.stringify(m));
     check(width===1440?m.nav.x===250:width===1100?m.header.height<=49:m.header.height<=101,'P3 header geometry '+JSON.stringify(m));
     await type('wo');check(await client.evaluate(`document.querySelector('.jump-label mark')?.textContent.toLowerCase()==='wo'&&getComputedStyle(document.querySelector('.jump-option')).backgroundColor!==getComputedStyle(document.querySelector('.list-panel')).backgroundColor`),'P3 jump highlighting');
     await shot(`r2-jump-${width}-${palette}`);await key('Escape');
     await load('/issues?view=working');await client.evaluate(`theme(${JSON.stringify(palette)})`);
     if(width>=1100)check(await client.evaluate(`[...document.querySelectorAll('.holder-host')].filter(n=>n.checkVisibility()).every(n=>n.scrollWidth<=n.clientWidth)`),'P3 short host clipped');
     await shot(`r2-working-${width}-${palette}`);
    }
    results.layout.push({palette,...m});
   }
  }finally{await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});}
 }
 await client.cdp('Emulation.setDeviceMetricsOverride',{width:1280,height:900,deviceScaleFactor:1,mobile:false});
 return results;
}
if(import.meta.url===pathToFileURL(process.argv[1]).href){let client;try{client=await launch();const result=await issueR2(client,process.argv[2]);await writeFile(client.artifacts+'/r2.json',JSON.stringify(result,null,2));console.log('R2 PASS '+(process.argv[2]||'all'));}finally{await client?.close();}}

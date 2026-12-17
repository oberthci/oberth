import {check,deadline} from './cdp.mjs';
import {workspaceFixture,workspaceInjection} from './workspace-fixture.mjs';

export async function milestonePanel(client) {
 const fixture=workspaceFixture(),base=fixture.issues[0];
 fixture.milestones=Array.from({length:64},(_,i)=>({id:300+i,title:'Example stage '+String(i).padStart(2,'0'),state:i<8?'closed':'open',kind:'milestone',due:'2027-01-19',body:'Prepare the release.\nVerify recovery.\nCheck installation.\nThen broaden client coverage.'}));
 fixture.milestones[55].title='Hybrid connection rollout';
 fixture.issues=fixture.milestones.slice(0,56).map((m,i)=>({...base,id:900-i,title:'Example member '+i,milestone:null,milestones:[m.id],lock:null,last_worker:null,labels:[],state:'open',delivery:'none'}));
 fixture.issues[0].milestones=[300,301];fixture.issues[0].title='Connection rollout keeps existing clients available';fixture.issues[0].labels=['security review'];fixture.issues[0].lock=base.lock;
 const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:workspaceInjection(fixture)+`
 window.panelRequests=[];const panelFetch=fetch;window.fetch=(path,options)=>{if(new URL(path,location.href).pathname==='/api/issues')panelRequests.push(Object.fromEntries(new URL(path,location.href).searchParams));return panelFetch(path,options);};
 Object.defineProperty(navigator,'clipboard',{value:{writeText:async text=>{window.copiedMilestone=text;}}});`});
 const rows=()=>client.evaluate(`[...document.querySelectorAll('.milestones .ms-row')].map(n=>Number(n.dataset.key))`);
 const settled=()=>deadline('server milestone panel read',()=>client.evaluate(`new Promise(resolve=>{const frame=()=>{if(screen.readSucceeded&&!screen.reading)resolve();else requestAnimationFrame(frame);};frame();})`));
 const results=[];
 try {
  for(const width of [1280,390])for(const palette of ['light','dark']) {
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false});
   await client.loaded('/issues?view=all&before=9999','.milestone-pages');await client.evaluate('screen.reading');
   await client.evaluate(`theme(${JSON.stringify(palette)});document.fonts.ready`);
   const first=await rows();check(first.length===20&&first.every(id=>id>=308&&id<356),'server filters before paging');
   if(width===1280)check(await client.evaluate(`(()=>{const n=document.querySelector('.ms-row[data-key="355"] .ms-name');return n.scrollWidth<=n.clientWidth})()`),'measured 24-character milestone name must fit at 1280');
   const older=await client.evaluate(`document.querySelector('.milestone-pages a:last-child').getAttribute('href')`);
   check(new URL(older,client.origin).searchParams.get('before')==='9999','panel cursor retains issue cursor');
   await client.loaded(older,'.milestone-pages');await client.evaluate('screen.reading');
   const second=await rows();check(second.length===20&&!second.some(id=>first.includes(id)),'Older uses an independent panel page');
   const newer=await client.evaluate(`document.querySelector('.milestone-pages a:first-child').getAttribute('href')`);
   await client.loaded(newer,'.milestone-pages');await client.evaluate('screen.reading');check(JSON.stringify(await rows())===JSON.stringify(first),'Newer returns the server page');
   await client.evaluate(`(()=>{const n=document.querySelector('.milestone-search');n.focus();n.value='stage 50';n.setSelectionRange(3,3);n.dispatchEvent(new Event('input',{bubbles:true}));})()`);
   await deadline('milestone search reaches server',async()=>{while(!await client.evaluate(`panelRequests.some(q=>q.milestone_query==='stage 50')`)){};});await settled();
   check(JSON.stringify(await rows())==='[350]','search finds matches beyond the loaded page');
   check(await client.evaluate(`document.activeElement===document.querySelector('.milestone-search')&&document.activeElement.selectionStart===3&&!new URLSearchParams(location.search).has('milestone_before')`),'search preserves focus and resets panel paging');
   await client.loaded('/issues?milestone=300&view=all&milestone_query=stage%2050','.milestone-summary');await client.evaluate('screen.reading');
   const summary=await client.evaluate(`document.querySelector('.milestone-summary').textContent`);
   check(summary.includes('Example stage 00')&&summary.includes('2027-01-19')&&summary.includes('1 open')&&summary.includes('0 closed'),'selected summary is independent of panel search and archive state');
   check(await client.evaluate(`(()=>{const p=document.querySelector('.milestone-pages').getBoundingClientRect(),a=document.querySelector('.milestone-archive').getBoundingClientRect();return Math.abs(p.y+p.height/2-a.y-a.height/2)<1})()`),'panel paging stays beside Archived');
   check(await client.evaluate(`document.querySelector('.milestone-summary details').open===false`),'intent initially collapses');
   await client.evaluate(`document.querySelector('.milestone-summary summary').click();document.querySelector('.milestone-summary button').click();`);
   check(await client.evaluate(`document.querySelector('.milestone-summary details').open&&document.querySelector('.milestone-summary details').textContent.includes('broaden')&&copiedMilestone===location.origin+'/issues?milestone=300'`),'More and Copy link operate on the selected milestone');
   await client.evaluate('refresh(screen)');check(await client.evaluate(`document.querySelector('.milestone-summary details').open`),'live refresh retains expanded intent');
   check(await client.evaluate(`document.querySelector('.issues .issue-milestones').textContent==='#300 · #301'&&document.querySelector('.issues .issue-milestones').scrollWidth<=document.querySelector('.issues .issue-milestones').clientWidth&&[...document.querySelectorAll('.issues a.row')].every(n=>n.getBoundingClientRect().height===37)&&document.documentElement.scrollWidth<=innerWidth`),'all memberships fit one-line rows');
   await client.evaluate(`workspaceData.milestones.find(m=>m.id===300).body='Prepare installation and recovery before the release demonstration. '.repeat(14);document.querySelector('.milestone-summary details').open=false;refresh(screen)`);
   check(await client.evaluate(`(()=>{const n=document.querySelector('.milestone-summary');return n.getBoundingClientRect().height<300&&!n.querySelector('details').open})()`),'long single-paragraph intent keeps a compact summary');
   await client.evaluate(`document.querySelector('.milestone-summary summary').click()`);
   check(await client.evaluate(`[...document.querySelectorAll('.milestone-summary .milestone-intent')].map(n=>n.textContent).join('')===workspaceData.milestones.find(m=>m.id===300).body`),'More reveals the complete long paragraph');
   await client.evaluate(`document.querySelector('.milestone-clear').click();screen.reading`);check(await client.evaluate(`!new URLSearchParams(location.search).has('milestone')&&!document.querySelector('.milestone-summary')`),'off-page selection remains clearable');
   await client.loaded('/issues/900','.issue-body');await client.evaluate('screen.reading');
   const links=await client.evaluate(`[...document.querySelectorAll('.detail-milestone a')].map(n=>n.textContent)`);
   check(JSON.stringify(links)==='["Example stage 00","Example stage 01"]','detail lists both milestone names');
   check(await client.evaluate(`!document.querySelector('main').textContent.includes('[object ')&&document.documentElement.scrollWidth<=innerWidth`),'detail renders DOM facts without overflow');
   results.push({width,palette,first,second,summary,links});
  }
 }finally{await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});await client.cdp('Emulation.clearDeviceMetricsOverride');}
 return results;
}

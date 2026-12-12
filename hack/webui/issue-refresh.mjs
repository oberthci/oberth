import {writeFile} from 'node:fs/promises';
import {check,step,deadline} from './cdp.mjs';
import {workspaceFixture,workspaceInjection} from './workspace-fixture.mjs';

function progressFixture() {
 const fixture=workspaceFixture(),base=fixture.issues[0];
 fixture.milestones=[{id:7,title:'G1',state:'open',kind:'milestone',counts:{open:25,closed:0,landed:3,released:0,review:5,active:4,waiting:6,todo:7,stale:0,stale_active:0}},{id:8,title:'Other work',state:'open',kind:'milestone',counts:{open:400,closed:0,active:340,todo:60,stale:340,stale_active:340}}];
 fixture.issues=['landed','landed','landed',...Array(5).fill('review'),...Array(4).fill('active'),...Array(6).fill('waiting'),...Array(7).fill('todo'), ...Array(340).fill('active'),...Array(60).fill('todo')].map((status,k)=>({...base,id:1000-k,title:'Delivery task '+k,milestone:k<25?7:8,work_status:['landed','released'].includes(status)?'todo':status,delivery:['landed','released'].includes(status)?status:'none',stale:k>=25&&k<365,lock:status==='active'?base.lock:null}));
 for(const milestone of fixture.milestones){milestone.counts.working=milestone.counts.open;milestone.counts.agents=1;}
 fixture.counts={working:425,agents:1,open:425,closed:0,landed:3,released:0,review:5,active:344,waiting:6,todo:67,stale:340,stale_active:340};fixture.unassigned={};
 return fixture;
}
const breakdown='3 Merged · 5 Review · 4 Working · 6 Blocked · 7 Backlog';
export async function issueRefresh(client) {
 step('issue refresh request and round-trip budgets');
 const fixture=progressFixture(),results=[];
 const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:workspaceInjection(fixture)+`
 const refreshFetch=fetch;window.issueReads=[];window.issueDetailReads=0;window.issueRound=0;window.issuePending=[];
 window.fetch=async(path,options)=>{
  const u=new URL(path,location.href);if(u.pathname.startsWith('/api/issues/'))issueDetailReads++;if(u.pathname!=='/api/issues')return refreshFetch(path,options);
  const round=issueRound+1,q=Object.fromEntries(u.searchParams);issueReads.push({q,round});
  const pending={};issuePending.push(pending);
  const reply=await refreshFetch(path,options),page=await reply.json();
  if(q.workspace!=='true')delete page.workspace;
  page.delivery_incomplete=new URLSearchParams(location.search).has('incomplete');
  const response=new Response(JSON.stringify(page));response.json=async()=>page;
  return new Promise(resolve=>{pending.deliver=()=>resolve(response);});
 };`});
 // Deliver each prepared batch together, then let all resulting microtasks settle.
 // This fake network clock counts dependent rounds without host-speed timing windows.
 const load=async(path,selector)=>deadline('clocked issue refresh',async()=>{
  const ready=client.nextEvent('Page.loadEventFired');await client.cdp('Page.navigate',{url:client.origin+path});await ready;
  while(!await client.evaluate(`(()=>{if(issuePending.length&&issuePending.every(p=>p.deliver)){issueRound++;const batch=issuePending.splice(0);batch.forEach(p=>p.deliver());}if(screen?.reading&&!window.clockRead){window.clockRead=screen.reading;clockRead.then(()=>window.clockDone=true);}return !!document.querySelector(${JSON.stringify(selector)})&&window.clockDone;})()`)){}
  await client.evaluate('screen.reading');
 });
 try {
  for(const view of ['working','idle','merged','blocked','review','all','closed'])for(const scope of ['', '&milestone=7'])for(let refresh=0;refresh<2;refresh++) {
   const start=performance.now();await load('/issues?view='+view+scope,'.lens-tabs [aria-current="page"]');await client.evaluate('screen.reading');
   results.push({view,scope,refresh,wallMs:Math.round(performance.now()-start),...await client.evaluate(`({requests:issueReads.length,workspace:issueReads.filter(r=>r.q.workspace==='true').length,rounds:issueRound,simulatedMs:issueRound*250,reads:issueReads})`)});
  }
  await writeFile(client.artifacts+'/issue-refresh-budget.json',JSON.stringify(results,null,2)+'\n');
  const expected={working:2,idle:2,merged:2,blocked:2,review:2,all:1,closed:1};
  for(const result of results){
   check(result.workspace===1,'refresh workspace aggregate budget '+JSON.stringify(result));
   check(result.rounds<=1,'refresh sequential round-trip budget '+JSON.stringify(result));
   check(result.requests===expected[result.view],'refresh fixed request count '+JSON.stringify(result));
   check(result.simulatedMs<=1000,'refresh simulated wall-time budget '+JSON.stringify(result));
  }
  await load('/issues?view=working','.ms-row');
  await client.evaluate('window.plainDone=false;window.plainStart=issueReads.length;window.plainRound=issueRound;refresh(screen).then(()=>window.plainDone=true);void 0');
  while(!await client.evaluate(`(()=>{if(issuePending.length&&issuePending.every(p=>p.deliver)){issueRound++;issuePending.splice(0).forEach(p=>p.deliver());}return plainDone;})()`)){}
  const plain=await client.evaluate(`({reads:issueReads.slice(plainStart),rounds:issueRound-plainRound})`);
  check(plain.reads.filter(r=>r.q.workspace==='true').length===1&&plain.rounds<=2,'plain refresh must read one workspace within two rounds '+JSON.stringify(plain));
  await writeFile(client.artifacts+'/issue-refresh-plain.json',JSON.stringify(plain,null,2)+'\n');
  const cursors=[];
  for(const cursor of ['before=999','after=990'])for(const scope of ['', '&milestone=7']) {
   await load('/issues?view=working&'+cursor+scope,'.lens-tabs [aria-current="page"]');await client.evaluate('screen.reading');
   cursors.push({cursor,scope,...await client.evaluate(`({requests:issueReads.length,workspace:issueReads.filter(r=>r.q.workspace==='true').length,rounds:issueRound,reads:issueReads})`)});
  }
  await writeFile(client.artifacts+'/issue-refresh-cursors.json',JSON.stringify(cursors,null,2)+'\n');
  for(const result of cursors)check(result.workspace===1&&result.requests===2&&result.rounds<=1,'cursor refresh round-trip budget '+JSON.stringify(result));
  // Metadata disappears from row-only replies. Counts, sidebar and jump must retain the first read.
  await load('/issues?view=working','.ms-row');
  check(await client.evaluate(`document.querySelector('.ms-row').firstChild.textContent==='Other work'&&document.querySelector('.ltab.all b').textContent==='425'&&document.querySelector('.ltab.working b').textContent==='344'`),'refresh lost initial workspace or counts');
  await client.loaded('/issues/1000','.issue h1');await client.evaluate('screen.reading');
  check(await client.evaluate(`issueReads.length===0&&issueDetailReads===1&&document.querySelector('.issue-detail-workspace aside').textContent.includes('G1')`),'issue detail must use one detail read without a workspace read');
  for(const width of [1440,1100,400])for(const palette of ['dark','light']) {
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:1000,deviceScaleFactor:1,mobile:false});
   await load('/issues?view=all&incomplete=true','.ms-row');await client.evaluate(`theme(${JSON.stringify(palette)})`);
   const geometry=await client.evaluate(`(()=>{const workspace=document.querySelector('.workspace'),title=document.querySelector('.ms-title').checkVisibility()?document.querySelector('.ms-title'):document.querySelector('[aria-label="Issue views"]'),agents=[...title.querySelectorAll('.workspace-stat')].find(n=>n.checkVisibility()),notice=[...document.querySelectorAll('.workspace-stat')].find(n=>n.textContent==='Delivery evidence unavailable');return {outside:[...document.querySelector('main').children].filter(n=>n!==workspace&&!n.matches('.issue-scope')).length,agents:agents?.innerText,vendors:agents?.title,right:agents&&agents.getBoundingClientRect().right<=title.getBoundingClientRect().right,notice:!!notice?.closest('.issue-scope'),finished:document.querySelector('main').textContent.includes('finished, not closed'),overflow:document.documentElement.scrollWidth>innerWidth,rows:[...document.querySelectorAll('.issues a.row,.issue-group,.ms-row')].filter(n=>n.checkVisibility()).map(n=>n.getBoundingClientRect().height)};})()`);
   check(geometry.outside===0&&(geometry.agents===(width===400?'3 online':'3 agents online')&&geometry.vendors.includes('Claude 1')&&geometry.right)&&!geometry.finished&&geometry.notice,'workspace stats placement '+JSON.stringify({width,palette,...geometry}));
   check(!geometry.overflow&&geometry.rows.every(h=>h===37),'refresh one-line row geometry '+JSON.stringify({width,palette,...geometry}));
   const shot=await client.cdp('Page.captureScreenshot',{format:'png'});await writeFile(`${client.artifacts}/refresh-${width}-${palette}.png`,Buffer.from(shot.data,'base64'));
  }
 }finally{await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});await client.cdp('Emulation.setDeviceMetricsOverride',{width:1280,height:900,deviceScaleFactor:1,mobile:false});}
 return results;
}
export async function issueProgress(client) {
 step('milestone delivery progress');
 const fixture=progressFixture(),injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:workspaceInjection(fixture)}),results=[];
 try {
  for(const width of [1440,1100,400])for(const palette of ['dark','light']) {
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:1000,deviceScaleFactor:1,mobile:false});await client.loaded('/issues?view=all&milestone=7','.ms-row');await client.evaluate(`theme(${JSON.stringify(palette)})`);
   const state=await client.evaluate(`(()=>{const row=[...document.querySelectorAll('.ms-row')].find(r=>r.firstChild.textContent==='G1'),group=[...document.querySelectorAll('.issue-group')].find(n=>n.querySelector('.group-name')?.textContent==='G1'),bar=row.querySelector('.done-bar'),figure=row.querySelector('.ms-progress');return {title:row.title,group:group?.title,text:row.querySelector('.ms-done').textContent,segments:[...bar.children].map(n=>({name:n.className,width:n.getBoundingClientRect().width,percent:n.style.width,color:getComputedStyle(n).backgroundColor})),figure:figure?.checkVisibility(),overflow:document.documentElement.scrollWidth>innerWidth,rows:[...document.querySelectorAll('.issues a.row,.issue-group,.ms-row')].filter(n=>n.checkVisibility()).map(n=>n.getBoundingClientRect().height)};})()`);
   check(state.title.includes(breakdown)&&state.group==='','milestone full progress breakdown '+JSON.stringify(state));
   check(state.text==='3/25'&&state.title.includes('3 Merged')&&state.segments.some(s=>s.name==='segment-merged'&&(width<1100||s.width>0)),'milestone landed progress '+JSON.stringify(state));
   check(JSON.stringify(state.segments.map(s=>[s.name,s.percent]))===JSON.stringify([['segment-merged','12%'],['segment-review','20%'],['segment-working','16%'],['segment-blocked','24%'],['segment-backlog','28%']]),'milestone segment proportions '+JSON.stringify(state));
   check(!state.figure,'milestone responsive progress figure');
   check(!state.overflow&&state.rows.every(h=>h===37),'milestone progress rows wrap '+JSON.stringify({width,palette,...state}));
   const shot=await client.cdp('Page.captureScreenshot',{format:'png'});await writeFile(`${client.artifacts}/progress-${width}-${palette}.png`,Buffer.from(shot.data,'base64'));results.push({width,palette,...state});
  }
 }finally{await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});await client.cdp('Emulation.setDeviceMetricsOverride',{width:1280,height:900,deviceScaleFactor:1,mobile:false});}
 return results;
}

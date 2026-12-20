import {issueHolder} from './issue-holder.mjs';
import {writeFile} from 'node:fs/promises';
import {check,step} from './cdp.mjs';
import {workspaceFixture,workspaceInjection} from './workspace-fixture.mjs';
import {cellOverlap} from './layout-checks.mjs';
export async function issueLease(client) {
 await issueHolder(client);
 await leaseCoverage(client);
 const stuck = await stuckRowsFit(client);
 await leaseMilestoneWidth(client);
 step('live issue lease and working view');
 const data=workspaceFixture(),live={...data.issues[0],milestone:7,lock:{agent:'lane-1',host:'builder',vendor:'other',owner:'shared',expires_at:'2026-11-16T21:22:00Z',run_live:true,run_id:'22222222abcdef',run_state:'held'}},
 expired={...data.issues[1],id:99,milestone:8,delivery:'none',lock:null,last_worker:{agent:'lane-2',expires_at:'2026-11-16T20:20:00Z'}};
 data.issues=[live,expired];data.counts={working:1,open:2};data.unassigned={working:0,open:0};data.milestones=[{id:7,title:'Live work',state:'open',counts:{working:1,agents:1,open:1}},{id:8,title:'Idle work',state:'open',counts:{working:0,open:1}}];
 const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:workspaceInjection(data)}),results=[];
 try {
  for(const width of [1920,1600,1280,820,430,360]) {
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false});
   await client.loaded('/issues?view=working','.issues a.row');
   const metrics=await client.evaluate(`(()=>{const row=document.querySelector('.issues a.row'),worker=row.querySelector('.holder');return {width:innerWidth,overflow:document.documentElement.scrollWidth>innerWidth,rows:[...document.querySelectorAll('.issues a.row')].map(r=>r.getBoundingClientRect().height),text:worker.textContent,title:worker.title,clipped:[...worker.children].filter(n=>n.tagName==='SPAN').some(n=>n.scrollWidth>n.clientWidth),online:document.querySelector('.ltab.agents').getAttribute('href')};})()`);
   check(!metrics.overflow&&metrics.rows.every(h=>h===37),'lease rows wrapped '+JSON.stringify(metrics));
   check(metrics.text.includes('lane-1@builder')&&metrics.title.includes('22222222abcdef')&&metrics.text.includes('live run'),'lease fields missing '+JSON.stringify(metrics));
   if(width>=1280)check(!metrics.clipped,'desktop lease fields clipped '+JSON.stringify(metrics));
   check(metrics.online.includes('agents=online'),'online link missing '+JSON.stringify(metrics));
   const filtered=await client.evaluate(`({rows:document.querySelectorAll('.issues a.row').length,sidebar:document.querySelector('.milestones').textContent,fraction:document.querySelector('.ms-row .ms-fraction').textContent,picker:document.querySelector('.milestone-picker').textContent,tab:document.querySelector('.ltab[aria-current="page"]')?.textContent,tabs:document.querySelectorAll('.ltab').length})`);
   check(filtered.rows===1&&filtered.tab==='Working1'&&filtered.tabs===9&&filtered.sidebar.includes('Live work')&&!filtered.sidebar.includes('Progress')&&filtered.fraction==='0/1'&&filtered.picker.includes('Live work 1')&&!filtered.sidebar.includes('1 · 1 agents')&&!filtered.sidebar.includes('Idle work')&&!filtered.picker.includes('Idle work'),'working view wrong '+JSON.stringify(filtered));
   if([1600,430].includes(width)){const shot=await client.cdp('Page.captureScreenshot',{format:'png'});await writeFile(client.artifacts+'/lease-'+width+'.png',Buffer.from(shot.data,'base64'));}
   await client.loaded('/issues/99','.issue h1');
   check(await client.evaluate(`document.querySelectorAll('.issue .holder').length===1&&document.querySelector('.issue .holder').textContent.includes('was lane-2, 2m')`),'detail lost prior worker');
   results.push({...metrics,filtered});
  }
 } finally {await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});}
 await client.cdp('Emulation.setDeviceMetricsOverride',{width:1440,height:1000,deviceScaleFactor:1,mobile:false});
 for(const view of ['all','working']){
  await client.loaded('/issues?view='+view+'&upstreams=*','.issues a.row');
  const agent=await client.evaluate(`(()=>{const n=document.querySelector('.issues [data-key="71"] > .holder');return {text:n?.textContent,title:n?.title,visible:n?.checkVisibility()};})()`);
  check(agent.visible&&agent.text==='agent-b@builder · 3m left'&&agent.title.includes('dev*@ex*.com'),'#71 must share the complete Agent identity on Open and Working '+JSON.stringify({view,agent}));
 }
 await client.loaded('/issues/71?upstreams=*','.issue h1');
 check(await client.evaluate(`document.querySelectorAll('.issue .holder').length===1&&document.querySelector('.issue .holder').textContent==='agent-b@builder · 3m left'`),'#71 detail must draw Agent once');
 return {stuck,live:results};
}

async function leaseCoverage(client) {
 step('Agent run details follow visible issue coverage');
 const data=workspaceFixture(),base=data.issues[0];
 const lock={...base.lock,agent:'lane-1',host:'builder',expires_at:'2026-11-16T20:20:00Z',run_live:true};
 data.issues=[
  {...base,id:1021,lock:{...lock,run_id:'covering-run',run_state:'held'}},
  {...base,id:1020,lock},
 ];
 for(const scoped of [false,true]) {
  const snapshot=scoped?{...data,issues:[{...data.issues[0],lock},data.issues[1]]}:data;
  const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:workspaceInjection(snapshot)});
  try {
   for(const width of [1440,390]) {
    await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false});
    await client.loaded('/issues?view=working','.issues a.row');
    for(const id of [1021,1020]){
     const selector='.issues [data-key="'+id+'"] > .holder';
     await checkLeaseCoverage(client,selector,id===1021&&!scoped);
    }
    for(const id of [1021,1020]){
     await client.loaded('/issues/'+id,'.issue .holder');
     await checkLeaseCoverage(client,'.issue .holder',id===1021&&!scoped);
    }
   }
  } finally {await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});}
 }
}

async function checkLeaseCoverage(client,selector,covering) {
 const info=await client.evaluate(`(()=>{
  const holder=document.querySelector(${JSON.stringify(selector)});
  return holder&&{title:holder.title,text:holder.textContent,live:!holder.classList.contains('muted')};
 })()`);
 const want=covering?'lane-1@builder · live run':'lane-1@builder';
 check(info?.live&&info.text===want&&info.title.includes('live run')===covering&&info.title.includes('covering-run')===covering,
  'holder must show only visible covering run '+JSON.stringify({selector,covering,info}));
}

async function leaseMilestoneWidth(client) {
 const fixture=workspaceFixture();
 fixture.milestones[0].title='G11';fixture.milestones[1].title='G2';fixture.milestones[2].title='G1';
 const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:workspaceInjection(fixture)}),results=[];
 try {
  for(const width of [1440,1600]) {
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:1000,deviceScaleFactor:1,mobile:false});
   await client.loaded('/issues?view=working','.ms-row');await client.evaluate('screen.reading');
   const geometry=await client.evaluate(`({overflow:document.documentElement.scrollWidth>innerWidth,rows:[...document.querySelectorAll('.ms-row')].map(row=>{const name=row.querySelector('.ms-name'),count=row.querySelector('.ms-fraction'),done=row.querySelector('.ms-done');return {name:name.textContent,available:name.clientWidth,needed:name.scrollWidth,height:row.getBoundingClientRect().height,space:getComputedStyle(count).whiteSpace,count:count.textContent,countFits:count.scrollWidth<=count.clientWidth,bar:!!row.querySelector('.done-bar .segment-progress'),tooltip:row.title,done:done.textContent};})})`);
   results.push({width,...geometry});
   await writeFile(client.artifacts+'/lease-milestone-width.json',JSON.stringify(results,null,2)+'\n');
   const shot=await client.cdp('Page.captureScreenshot',{format:'png'});await writeFile(client.artifacts+'/lease-milestone-'+width+'.png',Buffer.from(shot.data,'base64'));
   check(!geometry.overflow&&geometry.rows.every(r=>r.height===37&&r.space==='nowrap'&&r.countFits),'combined lease/delivery row must stay one line '+JSON.stringify(geometry));
   check(geometry.rows.filter(r=>/^G\d+$/.test(r.name)).every(r=>r.available>=r.needed),'even two/three-character milestone names must remain readable '+JSON.stringify(geometry));
   check(geometry.rows.every(r=>r.available>=r.needed),'lease column must leave fixture milestone names readable '+JSON.stringify(geometry));
   check(geometry.rows.some(r=>r.bar&&r.tooltip.includes('Working')&&!r.tooltip.includes('Closed')&&!r.tooltip.includes('agents')),'combined lease/delivery counts and segments must survive');
  }
 } finally {await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});}
}

// Prior holders are real cells: page overflow alone misses ink drawn over the quiet age.
async function stuckRowsFit(client) {
 step('Idle rows and holder facts at 400 px and up');
 const data=workspaceFixture(),base=data.issues[0],failures=[],results=[];
 const ended={agent:'worker-01',host:'node-1',expires_at:'2026-11-16T04:22:00Z',ended_at:'2026-11-16T04:22:00Z'};
 data.issues=[
  {last_worker:ended},
  {last_worker:{...ended,agent:'worker-'.repeat(3)+'xyz',host:'host-'.repeat(7)+'node1'}},
  {lock:{agent:'lane-1',host:'builder',run_live:true,expires_at:'2026-11-16T21:22:00Z'}},
  {lock:ended},
  {work_status:'waiting'},
 ].map((worker,i)=>({...base,lock:null,last_worker:null,assignment:null,id:2267-i,milestone:7,title:'Holder facts keep this issue on one line',
  state:'open',work_status:'',delivery:'none',updated_at:'2026-11-16T04:22:00Z',...worker}));
 data.milestones=[{id:7,title:'Fit rows',state:'open',counts:{open:5,blocked:5,working:1,agents:1}}];
 data.counts=data.milestones[0].counts;data.unassigned={};
 const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:workspaceInjection(data)});
 const pin=(ok,message,state)=>{if(!ok)failures.push(message+' '+JSON.stringify(state));};
 try {
  for(const width of [400,411,430,519,680,1100,1440]) {
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:1000,deviceScaleFactor:1,mobile:false});
   for(const view of ['idle','all','blocked','working']) {
    await client.loaded('/issues?view='+view,'.issues a.row');
    for(const palette of ['dark','light']) {
     await client.evaluate(`theme(${JSON.stringify(palette)})`);
     const metrics=await client.evaluate(`({page:document.documentElement.scrollWidth<=innerWidth,room:document.querySelector('.issues').classList.contains('agent-room'),hidden:document.querySelector('.issues').classList.contains('agent-hidden'),rows:[...document.querySelectorAll('.issues a.row')].map(row=>{
      const box=row.getBoundingClientRect(),state=row.querySelector('.state'),quiet=row.querySelector('.touched'),holder=row.querySelector('.holder');
      return {id:row.dataset.key,height:box.height,scroll:row.scrollWidth,client:row.clientWidth,
       oneLine:[...row.children].filter(c=>c.checkVisibility()).every(c=>getComputedStyle(c).whiteSpace==='nowrap'&&c.getBoundingClientRect().height<=22),
       holder:holder?.checkVisibility()||false,quiet:quiet?.checkVisibility()||false,
       statusFits:!state||state.getBoundingClientRect().right<=box.right};
     }),count:String(screen.listData.page.milestones.find(m=>m.id===7)?.counts?.views?.working||0),progress:document.querySelector('.ms-row .ms-fraction')?.textContent})`);
     const context={width,view,palette,...metrics};results.push(context);
     pin(metrics.page&&metrics.rows.every(r=>r.height===37&&r.oneLine&&r.scroll<=r.client&&r.statusFits),'issue rows must fit one line',context);
     // Last activity also yields when a whole Agent needs its column.
     if(view==='idle')pin(metrics.rows.length===3&&metrics.rows.every(r=>r.quiet===(width>=1100&&!metrics.room)&&r.holder===!metrics.hidden),'Idle must show holders and preserve responsive activity ages',context);
     if(view==='working')pin(metrics.count==='1'&&metrics.progress==='0/5','milestone must count working issues and show complete progress',context);
     // Record all failures before stopping, so the baseline proves every regression.
     try {await cellOverlap(client,{width,view,palette},'.issues a.row');} catch(error) {failures.push(error.message);}
     if(view==='idle') {
      const shot=await client.cdp('Page.captureScreenshot',{format:'png'});
      await writeFile(`${client.artifacts}/stuck-${width}-${palette}.png`,Buffer.from(shot.data,'base64'));
     }
    }
   }
   for(const id of [2267,2266,2265,2264]) {
    await client.loaded('/issues/'+id,'.issue-detail-workspace .page-fact .holder');
    for(const palette of ['dark','light']) {
     await client.evaluate(`theme(${JSON.stringify(palette)})`);
     const fact=await client.evaluate(`(()=>{const holder=document.querySelector('.issue-detail-workspace .page-fact .holder'),row=holder.closest('.page-fact');return {text:holder.textContent,title:holder.title,
      font:parseFloat(getComputedStyle(holder).fontSize),page:document.documentElement.scrollWidth<=document.documentElement.clientWidth,height:row.getBoundingClientRect().height,scroll:row.scrollWidth,client:row.clientWidth};})()`);
     const context={width,palette,id,...fact};results.push(context);
     pin(fact.page&&fact.height>=37&&fact.font>=11&&fact.scroll<=fact.client,'detail holder fact must stay readable and whole',context);
     pin(fact.title&&(id===2265?fact.title.includes('lane-1@builder'):fact.title===fact.text),'holder fact must disclose full text on hover',context);
     await cellOverlap(client,{width,palette,id},'.issue-detail-workspace .page-fact');
    }
   }
  }
  await writeFile(client.artifacts+'/stuck400.json',JSON.stringify({results,failures},null,2)+'\n');
  check(!failures.length,failures.join('\n'));
 } finally {
  await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});
  await client.evaluate(`theme('dark')`);
  await client.cdp('Emulation.setDeviceMetricsOverride',{width:1280,height:900,deviceScaleFactor:1,mobile:false});
 }
 return results;
}

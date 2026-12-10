import {writeFile} from 'node:fs/promises';
import {check,step} from './cdp.mjs';
import {workspaceFixture,workspaceInjection} from './workspace-fixture.mjs';
export async function issueLease(client) {
 await leaseMilestoneWidth(client);
 step('live issue lease and working view');
 const data=workspaceFixture(),live={...data.issues[0],milestone:7,lock:{agent:'lane-1',host:'builder',vendor:'other',owner:'shared',expires_at:'2026-11-16T21:22:00Z',run_live:true,run_id:'22222222abcdef',run_state:'held'}},
 expired={...data.issues[1],id:99,milestone:8,lock:null,last_worker:{agent:'lane-2',expires_at:'2026-11-16T20:20:00Z'}};
 data.issues=[live,expired];data.counts={working:1,open:2};data.unassigned={working:0,open:0};data.milestones=[{id:7,title:'Live work',state:'open',counts:{working:1,agents:1,open:1}},{id:8,title:'Idle work',state:'open',counts:{working:0,open:1}}];
 const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:workspaceInjection(data)}),results=[];
 try {
  for(const width of [1920,1600,1280,820,430,360]) {
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false});
   await client.loaded('/issues?view=moving','.issues a.row');
   const metrics=await client.evaluate(`(()=>{const row=document.querySelector('.issues a.row'),worker=row.querySelector('.holder');return {width:innerWidth,overflow:document.documentElement.scrollWidth>innerWidth,rows:[...document.querySelectorAll('.issues a.row')].map(r=>r.getBoundingClientRect().height),text:worker.textContent,title:worker.title,clipped:[...worker.children].filter(n=>n.tagName==='SPAN').some(n=>n.scrollWidth>n.clientWidth),online:document.querySelector('.workspace-stat').getAttribute('href')};})()`);
   check(!metrics.overflow&&metrics.rows.every(h=>h===37),'lease rows wrapped '+JSON.stringify(metrics));
   check(metrics.text.includes('lane-1@builder')&&metrics.title.includes('22222222abcdef')&&metrics.text.includes('held')&&metrics.text.includes('live run'),'lease fields missing '+JSON.stringify(metrics));
   if(width>=1280)check(!metrics.clipped,'desktop lease fields clipped '+JSON.stringify(metrics));
   check(metrics.online.includes('view=moving'),'online link missing '+JSON.stringify(metrics));
   const filtered=await client.evaluate(`({rows:document.querySelectorAll('.issues a.row').length,sidebar:document.querySelector('.milestones').textContent,picker:document.querySelector('.milestone-picker').textContent,tab:document.querySelector('.ltab[aria-current="page"]')?.textContent,tabs:document.querySelectorAll('.ltab').length})`);
   check(filtered.rows===1&&filtered.tab==='In progress1'&&filtered.tabs===7&&filtered.sidebar.includes('Live work')&&filtered.sidebar.includes('1 · 1 agents')&&!filtered.sidebar.includes('Idle work')&&!filtered.picker.includes('Idle work'),'working view wrong '+JSON.stringify(filtered));
   if([1600,430].includes(width)){const shot=await client.cdp('Page.captureScreenshot',{format:'png'});await writeFile(client.artifacts+'/lease-'+width+'.png',Buffer.from(shot.data,'base64'));}
   if(width>=1280){
    await client.evaluate(`document.querySelector('.milestones input[type=checkbox]').click()`);
    await client.evaluate(`screen.read()`);
    const shown=await client.evaluate(`({sidebar:document.querySelector('.milestones').textContent,checked:document.querySelector('.milestones input[type=checkbox]').checked})`);
    check(!shown.checked&&shown.sidebar.includes('Idle work'),'show idle toggle failed '+JSON.stringify(shown));
   }
   await client.loaded('/issues/99','.issue h1');
   check(await client.evaluate(`[...document.querySelectorAll('.page-fact')].find(n=>n.firstChild.textContent==='Holder').textContent.includes('was lane-2, 2m')`),'detail lost prior worker');
   results.push({...metrics,filtered});
  }
 } finally {await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});}
 return results;
}

async function leaseMilestoneWidth(client) {
 const fixture=workspaceFixture();
 fixture.milestones[0].title='G11';fixture.milestones[1].title='G2';fixture.milestones[2].title='G1';
 const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:workspaceInjection(fixture)}),results=[];
 try {
  for(const width of [1440,1600]) {
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:1000,deviceScaleFactor:1,mobile:false});
   await client.loaded('/issues?view=moving','.ms-row');await client.evaluate('screen.reading');
   const geometry=await client.evaluate(`({overflow:document.documentElement.scrollWidth>innerWidth,rows:[...document.querySelectorAll('.ms-row')].map(row=>{const name=row.querySelector('.ms-name'),count=row.querySelector('.ms-count'),done=row.querySelector('.ms-done');return {name:name.textContent,available:name.clientWidth,needed:name.scrollWidth,height:row.getBoundingClientRect().height,space:getComputedStyle(count).whiteSpace,count:count.textContent,countFits:count.scrollWidth<=count.clientWidth,bar:!!row.querySelector('.done-bar .segment-landed')&&!!row.querySelector('.done-bar .segment-released'),tooltip:row.title,done:done.textContent};})})`);
   results.push({width,...geometry});
   await writeFile(client.artifacts+'/lease-milestone-width.json',JSON.stringify(results,null,2)+'\n');
   const shot=await client.cdp('Page.captureScreenshot',{format:'png'});await writeFile(client.artifacts+'/lease-milestone-'+width+'.png',Buffer.from(shot.data,'base64'));
   check(!geometry.overflow&&geometry.rows.every(r=>r.height===37&&r.space==='nowrap'&&r.countFits),'combined lease/delivery row must stay one line '+JSON.stringify(geometry));
   check(geometry.rows.filter(r=>/^G\d+$/.test(r.name)).every(r=>r.available>=r.needed),'even two/three-character milestone names must remain readable '+JSON.stringify(geometry));
   check(geometry.rows.every(r=>r.available>=r.needed),'lease column must leave fixture milestone names readable '+JSON.stringify(geometry));
   check(geometry.rows.some(r=>r.bar&&r.tooltip.includes('landed')&&r.tooltip.includes('released')&&r.tooltip.includes('moving')&&r.tooltip.includes('agents')),'combined lease/delivery counts and segments must survive');
  }
 } finally {await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});}
}

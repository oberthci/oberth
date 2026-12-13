import {writeFile} from 'node:fs/promises';
import {milestonePending} from './milestone-pending.mjs';
import {milestoneFocus} from './milestone-focus.mjs';
import {check,step} from './cdp.mjs';
import {workspaceFixture,workspaceInjection} from './workspace-fixture.mjs';
export async function milestoneView(client) {
 step('milestone table and selected group');
 const fixture=workspaceFixture(),at='2026-11-16T20:20:00Z';
 fixture.milestones=[{id:7,title:'Release <ready>',state:'open',kind:'milestone',updated_at:at,counts:{open:0,closed:2}},{id:8,title:'Next release',state:'open',kind:'milestone',updated_at:at,counts:{open:1,closed:0}}];
 fixture.issues=fixture.issues.slice(0,3).map((i,k)=>({...i,milestone:k<2?7:8,state:k<2?'closed':'open'}));
 const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:workspaceInjection(fixture)}),results=[];
 try {
  await client.cdp('Emulation.setDeviceMetricsOverride',{width:1440,height:1000,deviceScaleFactor:1,mobile:false});
  for(const path of ['/issues?milestone=7','/issues?milestone=7&view=closed']) {
   await client.loaded(path,'.lens-tabs [aria-current="page"]');
   const state=await client.evaluate(`({view:new URLSearchParams(location.search).get('view'),count:document.querySelectorAll('.issues a.row').length,title:document.querySelector('.issue-group').textContent,clear:!!document.querySelector('.issue-group.scoped .unscope'),heading:document.querySelector('main h1')?.textContent})`);
   check(state.view==='closed'&&state.count===2&&state.title.includes('Release <ready>')&&!state.clear&&!state.heading,'selected finished milestone lost its identity '+JSON.stringify(state));results.push(state);
  }
  await client.loaded('/issues?milestone=7&view=all','.lens-tabs [aria-current="page"]');
  check(await client.evaluate(`new URLSearchParams(location.search).get('view')==='all'&&document.querySelectorAll('.issues a.row').length===0&&!!document.querySelector('.issue-group.scoped')`),'explicit All milestone changed');
  await client.loaded('/issues?view=closed','.lens-tabs [aria-current="page"]');
  check(await client.evaluate(`document.querySelector('.milestones .head').textContent==='MilestoneClosedDone'&&document.querySelector('.ms-row').firstChild.textContent==='Release <ready>'&&document.querySelector('.ms-row:last-child').firstChild.textContent==='No milestone'`),'milestone table or ordering wrong');
  for(const palette of ['light','dark','mono','color']){await client.evaluate(`theme(${JSON.stringify(palette)})`);check(await client.evaluate(`[...document.querySelectorAll('.ms-row')].every(r=>r.getBoundingClientRect().height===37)&&document.documentElement.scrollWidth<=innerWidth`),'milestone row wraps');}
  const shot=await client.cdp('Page.captureScreenshot',{format:'png'});await writeFile(client.artifacts+'/milestone-table.png',Buffer.from(shot.data,'base64'));
 }finally{await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});await client.cdp('Emulation.setDeviceMetricsOverride',{width:1280,height:900,deviceScaleFactor:1,mobile:false});}
 results.push({pages:await milestonePageCounts(client)});
 results.push({focus:await milestoneFocus(client)});
 results.push({pending:await milestonePending(client)});
 return results;
}

async function milestonePageCounts(client) {
 const fixture=workspaceFixture(),base=fixture.issues[0];
 fixture.issues=Array.from({length:137},(_,i)=>({...base,id:3000-i,milestone:i<120?7:8,state:i>=130?'closed':'open',work_status:i<90&&i>=80?'review':i<100&&i>=90?'waiting':'',delivery:i>=100&&i<110?'released':'none',
  lock:i<80?base.lock:null,last_worker:i>=110&&i<120?{agent:'previous',ended_at:'2026-11-16T17:22:00Z'}:null}));
 fixture.milestones=[7,8].map(id=>({id,title:'Milestone '+id,state:'open',counts:{open:fixture.issues.filter(i=>i.milestone===id&&i.state==='open').length,closed:fixture.issues.filter(i=>i.milestone===id&&i.state==='closed').length}}));
 const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:workspaceInjection(fixture)}),results=[];
 try {
  await client.cdp('Emulation.setDeviceMetricsOverride',{width:1440,height:1000,deviceScaleFactor:1,mobile:false});
  for(const view of ['all','working','review','blocked','idle','merged','backlog','closed'])for(const id of [7,8]){
   let path='/issues?view='+view+'&milestone='+id,total=0,expected,pages=0;
   do {
    await client.loaded(path,'.issues .head');await client.evaluate('screen.reading');
    const page=await client.evaluate(`({count:Number(document.querySelector('.ms-row[aria-current="true"] .ms-count').textContent),rows:document.querySelectorAll('.issues a.row').length,older:[...document.querySelectorAll('.pages a')].find(n=>n.textContent==='Older >')?.getAttribute('href')})`);
    expected??=page.count;check(expected===page.count,'milestone count must stay stable across pages');
    total+=page.rows;path=page.older;pages++;
   }while(path);
   check(expected===total,'milestone side count must equal rows across pages '+JSON.stringify({view,id,expected,total,pages}));
   results.push({view,id,expected,total,pages});
  }
 }finally{await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});}
 return results;
}

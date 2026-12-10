import {writeFile} from 'node:fs/promises';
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
   check(state.view===(path.includes('view=closed')?'closed':'all')&&state.count===(path.includes('view=closed')?2:0)&&state.title.includes('Release <ready>')&&state.clear&&!state.heading,'selected finished milestone lost its identity '+JSON.stringify(state));results.push(state);
  }
  await client.loaded('/issues?milestone=7&view=all','.lens-tabs [aria-current="page"]');
  check(await client.evaluate(`new URLSearchParams(location.search).get('view')==='all'&&document.querySelectorAll('.issues a.row').length===0&&!!document.querySelector('.issue-group.scoped')`),'explicit All milestone changed');
  await client.loaded('/issues?view=closed','.lens-tabs [aria-current="page"]');
  check(await client.evaluate(`document.querySelector('.milestones .head').textContent==='MilestoneClosedClosed'&&document.querySelector('.ms-row').firstChild.textContent==='Release <ready>'&&document.querySelector('.ms-row:last-child').firstChild.textContent==='No milestone'`),'milestone table or ordering wrong');
  for(const palette of ['light','dark','mono','color']){await client.evaluate(`theme(${JSON.stringify(palette)})`);check(await client.evaluate(`[...document.querySelectorAll('.ms-row')].every(r=>r.getBoundingClientRect().height===37)&&document.documentElement.scrollWidth<=innerWidth`),'milestone row wraps');}
  const shot=await client.cdp('Page.captureScreenshot',{format:'png'});await writeFile(client.artifacts+'/milestone-table.png',Buffer.from(shot.data,'base64'));
 }finally{await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});await client.cdp('Emulation.setDeviceMetricsOverride',{width:1280,height:900,deviceScaleFactor:1,mobile:false});}
 return results;
}

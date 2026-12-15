import {writeFile} from 'node:fs/promises';
import {milestonePending} from './milestone-pending.mjs';
import {milestoneFocus} from './milestone-focus.mjs';
import {check,step} from './cdp.mjs';
import {workspaceFixture,workspaceInjection} from './workspace-fixture.mjs';
export async function milestoneView(client) {
 step('milestone table and selection');
 const fixture=workspaceFixture(),at='2026-11-16T20:20:00Z';
 fixture.milestones=[{id:7,title:'Release <ready>',state:'open',kind:'milestone',updated_at:at,counts:{open:0,closed:2}},{id:8,title:'Next release',state:'open',kind:'milestone',updated_at:at,counts:{open:1,closed:0}}];
 fixture.issues=fixture.issues.slice(0,3).map((i,k)=>({...i,milestone:k<2?7:8,state:k<2?'closed':'open'}));
 const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:workspaceInjection(fixture)}),results=[];
 try {
  await client.cdp('Emulation.setDeviceMetricsOverride',{width:1440,height:1000,deviceScaleFactor:1,mobile:false});
  for(const path of ['/issues?milestone=7','/issues?milestone=7&view=closed']) {
   await client.loaded(path,'.lens-tabs [aria-current="page"]');
   const state=await client.evaluate(`({view:new URLSearchParams(location.search).get('view'),count:document.querySelectorAll('.issues a.row').length,title:document.querySelector('.ms-row:not(.priority-row)[aria-current=true] .ms-name').textContent,groups:document.querySelectorAll('.issue-group').length,heading:document.querySelector('main h1')?.textContent})`);
   check(state.view==='closed'&&state.count===2&&state.title.includes('Release <ready>')&&state.groups===0&&!state.heading,'selected finished milestone lost its identity '+JSON.stringify(state));results.push(state);
  }
  await client.loaded('/issues?milestone=7&view=all','.lens-tabs [aria-current="page"]');
  check(await client.evaluate(`new URLSearchParams(location.search).get('view')==='all'&&document.querySelectorAll('.issues a.row').length===0&&!document.querySelector('.issue-group')`),'explicit All milestone changed');
  await client.loaded('/issues?view=closed','.lens-tabs [aria-current="page"]');
  check(await client.evaluate(`document.querySelector('.milestones .head').textContent==='MilestoneClosedDone'&&document.querySelector('.ms-row:not(.priority-row)').firstChild.textContent==='Release <ready>'&&document.querySelectorAll('.ms-row:not(.priority-row)').length===2`),'milestone table or ordering wrong');
  for(const palette of ['light','dark']){await client.evaluate(`theme(${JSON.stringify(palette)})`);check(await client.evaluate(`[...document.querySelectorAll('.ms-row:not(.priority-row)')].every(r=>r.getBoundingClientRect().height===37)&&document.documentElement.scrollWidth<=innerWidth`),'milestone row wraps');}
  const shot=await client.cdp('Page.captureScreenshot',{format:'png'});await writeFile(client.artifacts+'/milestone-table.png',Buffer.from(shot.data,'base64'));
 }finally{await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});await client.cdp('Emulation.setDeviceMetricsOverride',{width:1280,height:900,deviceScaleFactor:1,mobile:false});}
 results.push({plain:await plainIssueList(client)});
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
    const page=await client.evaluate(`({count:Number(document.querySelector('.ms-row:not(.priority-row)[aria-current="true"] .ms-count').textContent),rows:document.querySelectorAll('.issues a.row').length,older:[...document.querySelectorAll('.pages a')].find(n=>n.textContent==='Older >')?.getAttribute('href')})`);
    expected??=page.count;check(expected===page.count,'milestone count must stay stable across pages');
    total+=page.rows;path=page.older;pages++;
   }while(path);
   check(expected===total,'milestone side count must equal rows across pages '+JSON.stringify({view,id,expected,total,pages}));
   results.push({view,id,expected,total,pages});
  }
 }finally{await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});}
 return results;
}


async function plainIssueList(client) {
 const fixture=workspaceFixture(),base=fixture.issues[0];
 fixture.milestones=[7,8].map(id=>({id,title:'Plan '+id,state:'open',kind:'milestone'}));
 fixture.issues=Array.from({length:137},(_,i)=>({...base,id:3000-i,milestone:[8,7,null,7][i%4],delivery:'none',work_status:'',state:'open'}));
 const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:workspaceInjection(fixture)}),results=[];
 const ids=()=>client.evaluate(`[...document.querySelectorAll('.issues a.row')].map(n=>Number(n.dataset.key))`);
 const key=async key=>{await client.cdp('Input.dispatchKeyEvent',{type:'keyDown',key});await client.cdp('Input.dispatchKeyEvent',{type:'keyUp',key});};
 try {
  await client.cdp('Emulation.setDeviceMetricsOverride',{width:1440,height:900,deviceScaleFactor:1,mobile:false});
  for(const scope of ['', '&milestone=7','&milestones=7,8']){
   let path='/issues?view=all'+scope,actual=[],firstPage;
   do {
    await client.loaded(path,'.issues .head');await client.evaluate('screen.reading');
    const page=await ids();firstPage??=page;actual.push(...page);
    check(await client.evaluate(`!document.querySelector('.issue-group')`),'plain list has no milestone headings');
    check(await client.evaluate(`![...document.querySelectorAll('.ms-name,.milestone-picker option')].some(n=>n.textContent.startsWith('No milestone'))`),'milestone filters offer only actual milestones');
    await client.evaluate('refresh(screen)');check(JSON.stringify(await ids())===JSON.stringify(page),'live refresh must keep server order');
    path=await client.evaluate(`[...document.querySelectorAll('.pages a')].find(n=>n.textContent==='Older >')?.getAttribute('href')`);
   }while(path);
   const expected=fixture.issues.filter(i=>scope.includes('milestones=')?[7,8].includes(i.milestone):scope?i.milestone===7:true).map(i=>i.id);
   check(JSON.stringify(actual)===JSON.stringify(expected),'plain list preserves server order across pages '+scope);
   if(actual.length>50){
    await client.evaluate(`document.querySelector('.pages a[aria-keyshortcuts=ArrowLeft]').click();void 0`);await client.evaluate('screen.reading');
    check(JSON.stringify(await ids())===JSON.stringify(expected.slice(actual.length>100?50:0,actual.length>100?100:50)),'Newer page preserves server order');
   }
   results.push({scope,rows:actual.length,firstPage});
  }
  await client.loaded('/issues?view=all','.issues a.row');await client.evaluate('screen.reading');
  await client.evaluate(`document.querySelector('.issues a.row').focus()`);
  for(const keyName of ['j','k','Tab']){
   await key(keyName);
   check(await client.evaluate(`document.activeElement===document.querySelectorAll('.issues a.row')[${keyName==='k'?0:1}]`),'keyboard follows adjacent issue rows without empty stops');
  }
  await client.evaluate(`document.querySelector('.ms-row:not(.priority-row)[data-key="7"]').click();void 0`);await client.evaluate('screen.reading');
  await client.evaluate(`document.querySelector('.ms-row:not(.priority-row)[data-key="8"]').click();void 0`);await client.evaluate('screen.reading');
  check(await client.evaluate(`new URLSearchParams(location.search).get('milestones')==='7,8'&&document.querySelectorAll('.ms-row:not(.priority-row)[aria-current=true]').length===2`),'two milestones remain independently selected');
  await client.cdp('Emulation.setDeviceMetricsOverride',{width:390,height:900,deviceScaleFactor:1,mobile:false});
  check(await client.evaluate(`document.querySelector('.milestone-picker').checkVisibility()&&document.querySelector('.milestone-picker').selectedOptions[0].textContent==='2 milestones'&&[...document.querySelectorAll('.ms-row:not(.priority-row)[aria-current=true]')].every(n=>n.checkVisibility())`),'selected milestones stay visible on narrow screens');
  await client.evaluate(`document.querySelector('.milestones .repo-reset').click();void 0`);await client.evaluate('screen.reading');
  check(await client.evaluate(`!new URLSearchParams(location.search).has('milestone')&&!new URLSearchParams(location.search).has('milestones')&&!document.querySelector('.ms-row:not(.priority-row)[aria-current=true]')`),'Reset clears milestone selections');
  for(const name of ['all','working','review','closed','merged','blocked','idle','backlog']){
   await client.loaded('/issues?view='+name+'&milestones=7,8','.issues .head');await client.evaluate('screen.reading');
   await client.evaluate(`document.querySelector('.milestones .repo-reset').click();void 0`);await client.evaluate('screen.reading');
   check(await client.evaluate(`new URLSearchParams(location.search).get('view')===${JSON.stringify(name)}&&!new URLSearchParams(location.search).has('milestone')&&!new URLSearchParams(location.search).has('milestones')`),'Reset returns to the current unfiltered view');
  }
  await client.loaded('/issues?view=all&unassigned=true','.issues .head');await client.evaluate('screen.reading');
  check(JSON.stringify(await ids())===JSON.stringify(fixture.issues.slice(0,50).map(i=>i.id)),'old unassigned address shows the default list');
  check(await client.evaluate(`!new URLSearchParams(location.search).has('unassigned')`),'removed unassigned filter disappears from the address');
  await client.evaluate(`workspaceData.milestones=[];refresh(screen)`);
  check(await client.evaluate(`!document.querySelector('.milestone-picker').checkVisibility()&&!document.querySelector('.milestones .head')&&!document.querySelector('.ms-row:not(.priority-row)')&&document.querySelectorAll('.priority-row').length===3`),'empty milestone filters leave no heading or keyboard stop beside priority');
 }finally{await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});}
 return results;
}

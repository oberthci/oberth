import {writeFile} from 'node:fs/promises';
import {check,step,deadline} from './cdp.mjs';
import {workspaceFixture,workspaceInjection,fixtureIssueView} from './workspace-fixture.mjs';
export async function issueViews(client) {
 const fixture=workspaceFixture();fixture.milestones[0].title='G11';fixture.milestones[1].title='G2';fixture.milestones[2].title='G1';
 fixture.issues[0].work_status='active';fixture.issues[0].stale=true;fixture.issues[0].lock=null;fixture.issues[0].last_worker={agent:'idle-worker',ended_at:'2026-11-16T16:00:00Z',expires_at:'2026-11-16T17:00:00Z'};
 fixture.milestones[0].counts.stale++;fixture.milestones[1].counts.stale++;fixture.milestones[0].counts.stale_active++;fixture.milestones[1].counts.stale_active++;
 fixture.milestones[0].counts.active++;fixture.milestones[0].counts.todo--;fixture.milestones[1].counts.active++;fixture.milestones[1].counts.todo--;
 fixture.counts.active++;fixture.counts.todo--;fixture.counts.stale++;fixture.counts.stale_active++;
 fixture.issues[6].work_status='review';fixture.issues[6].lock=null;fixture.counts.todo--;fixture.counts.review=1;fixture.milestones[0].counts.todo--;fixture.milestones[0].counts.review=1;fixture.milestones[3].counts.todo--;fixture.milestones[3].counts.review=1;
 fixture.issues[3].work_status='waiting';fixture.issues[3].lock=null;fixture.issues[3].waiting_reason='W'.repeat(40);fixture.issues[3].waiting_detail='Longer detail is separate from the compact row.';fixture.milestones[0].counts.todo--;fixture.milestones[2].counts.todo--;fixture.counts.todo--;fixture.counts.waiting=1;fixture.milestones[0].counts.waiting=1;fixture.milestones[2].counts.waiting=1;
 // Keep the selected milestone nonempty when delivery takes precedence over a claim.
 fixture.issues[5].milestone=102;
 for(const m of fixture.milestones) m.counts.working=fixture.issues.filter(i=>i.state==='open'&&i.lock&&(i.milestone===m.id||fixture.milestones.find(x=>x.id===i.milestone)?.milestone===m.id)).length;
 const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:workspaceInjection(fixture)}),results=[];
 const load=(path,selector='.lens-tabs [aria-current="page"]')=>client.loaded(path,selector);
 const settle=expression=>deadline('issue view update',()=>client.evaluate(`new Promise(resolve=>{const test=()=>{if(${expression}){observer.disconnect();resolve();}};const observer=new MutationObserver(test);observer.observe(document,{subtree:true,childList:true});test();})`));
 try {
  await load('/issues');check(await client.evaluate(`new URLSearchParams(location.search).get('view')==='all'&&document.querySelector('.issues [data-key=\"12154\"] .status-word')?.textContent==='Idle'&&!document.querySelector('main h1')`),'All default must include the ended-claim issue classified Idle');
  for(const key of ['working','review','blocked','idle','merged','backlog','all','closed']) {
   await load('/issues?view='+key);const state=await client.evaluate(`({view:new URLSearchParams(location.search).get('view'),count:document.querySelectorAll('.issues a.row').length,rows:[...document.querySelectorAll('.issues a.row')].map(r=>r.dataset.key),tabs:document.querySelectorAll('.ltab').length,zero:[...document.querySelectorAll('.ltab.none')].every(t=>t.tagName==='SPAN'),head:[...document.querySelectorAll('.column-heading')].map(c=>c.textContent)})`);
   check(state.view===key&&state.tabs===8&&state.zero,'view address or zero links wrong');
   const selector={working:'working',idle:'idle',merged:'merged',blocked:'blocked',review:'review',backlog:'backlog',closed:'closed'}[key];
   const expected=fixture.issues.filter(i=>key==='all'?i.state==='open':fixtureIssueView(i)===selector).map(i=>String(i.id)).sort();
   check(JSON.stringify([...state.rows].sort())===JSON.stringify(expected),'view rows wrong '+key+' '+JSON.stringify(state));
   check(!state.head.includes('Run'),'premature run column');results.push(state);
  }
  await load('/issues?view=blocked');
  check(await client.evaluate(`document.querySelector('.issues a.row .blocked-reason').textContent==='W'.repeat(40)&&!document.querySelector('.issues').textContent.includes('Longer detail')`),'Blocked row must keep its complete reason separate from detail');
  for(const width of [320,360,400,760,1024,1440]) {
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:1000,deviceScaleFactor:1,mobile:false});await load('/issues?view=blocked');
   const geometry=await client.evaluate(`(()=>{const row=document.querySelector('.issues a.row'),reason=row.querySelector('.blocked-reason');return {height:row.getBoundingClientRect().height,overflow:document.documentElement.scrollWidth>innerWidth,reason:reason.textContent,whole:reason.getBoundingClientRect().right<=row.getBoundingClientRect().right};})()`);
   check(geometry.height===37&&!geometry.overflow&&geometry.whole&&geometry.reason.length===40,'Blocked reason must fit one row '+JSON.stringify({width,...geometry}));
  }
  await client.cdp('Emulation.setDeviceMetricsOverride',{width:1440,height:1000,deviceScaleFactor:1,mobile:false});
  await load('/issues?view=working');
  const ordered=await client.evaluate(`[...document.querySelectorAll('.ms-row')].filter(n=>n.querySelector('.ms-name').textContent!=='No milestone').map(n=>Number(n.querySelector('.ms-count').textContent))`);
  check(ordered.every((count,i)=>!i||count<=ordered[i-1]),'milestone work order wrong '+JSON.stringify(ordered));
  check(await client.evaluate(`[...document.querySelectorAll('.ms-row')].filter(r=>r.getAttribute('aria-current')!=='true').length>0`),'milestone work order wrong');const before=await client.evaluate(`[...document.querySelectorAll('.ms-row')].map(r=>r.querySelector('.ms-count').textContent)`);
  await load('/issues?view=working&milestone=102');check(await client.evaluate(`document.querySelectorAll('.issue-group').length===1&&!document.querySelector('.issue-group.scoped .unscope')&&document.querySelector('.ms-row[aria-current="true"]')`),'selected milestone scope missing');
  check(JSON.stringify(before)===JSON.stringify(await client.evaluate(`[...document.querySelectorAll('.ms-row')].map(r=>r.querySelector('.ms-count').textContent)`)),'sidebar counts follow selected milestone');
  await load('/issues?view=all');
  await client.cdp('Input.dispatchKeyEvent',{type:'keyDown',key:'/',text:'/'});await client.cdp('Input.dispatchKeyEvent',{type:'keyUp',key:'/'});
  check(await client.evaluate(`document.activeElement===document.querySelector('#header-jump input')`),'slash does not focus jump');
  await client.evaluate(`document.activeElement.value='G';document.activeElement.dispatchEvent(new Event('input',{bubbles:true}))`);
  check(await client.evaluate(`[...document.querySelectorAll('.jump-option')].slice(0,3).map(n=>n.firstChild.textContent).join()==='G1,G2,G11'`),'natural jump order');
  for(const key of ['ArrowDown','ArrowUp','Escape'])await client.cdp('Input.dispatchKeyEvent',{type:'keyDown',key});
  check(await client.evaluate(`document.querySelector('.jump-list').hidden&&document.activeElement!==document.querySelector('#header-jump input')`),'escape leaves jump open');
  await client.evaluate(`const jump=document.querySelector('#header-jump input');jump.focus();jump.value='#12154';jump.dispatchEvent(new Event('input',{bubbles:true}));`);
  await client.cdp('Input.dispatchKeyEvent',{type:'keyDown',key:'Enter'});await settle(`location.pathname==='/issues/12154'&&document.querySelector('.issue h1')`);
  await load('/issues?view=all');await client.evaluate(`const jump=document.querySelector('#header-jump input');jump.focus();jump.value='share';jump.dispatchEvent(new Event('input',{bubbles:true}));document.querySelector('.jump-option:last-child').dispatchEvent(new MouseEvent('mousedown',{bubbles:true}));`);
  await settle(`new URLSearchParams(location.search).get('query')==='share'&&document.querySelector('.lens-tabs')`);
  for(const width of [1440,1100,400])for(const palette of ['light','dark','mono','color'])for(const key of ['working','idle','blocked','all']) {
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:1000,deviceScaleFactor:1,mobile:false});await load('/issues?view='+key);await client.evaluate(`theme(${JSON.stringify(palette)})`);
   const metrics=await client.evaluate(`({overflow:document.documentElement.scrollWidth>innerWidth,rows:[...document.querySelectorAll('.issues a.row,.issue-group,.ms-row')].filter(n=>n.checkVisibility()).map(n=>({height:n.getBoundingClientRect().height,space:getComputedStyle(n).whiteSpace})),buttonWrap:[...document.querySelectorAll('header button')].some(n=>n.scrollHeight>n.clientHeight),offenders:[...document.querySelectorAll('body *')].filter(n=>n.getBoundingClientRect().right>innerWidth+1&&n.checkVisibility()).map(n=>n.className||n.tagName).slice(0,20),navWeight:getComputedStyle(document.querySelector('header nav a[aria-current]')).fontWeight,zeroDim:[...document.querySelectorAll('.ltab.none')].every(n=>getComputedStyle(n).color===getComputedStyle(n.querySelector('b')).color),nav:getComputedStyle(document.querySelector('header nav a[aria-current]')).boxShadow})`);
   if(metrics.overflow){const shot=await client.cdp('Page.captureScreenshot',{format:'png'});await writeFile(client.artifacts+'/overflow.png',Buffer.from(shot.data,'base64'));}
   check(metrics.nav!=='none'&&metrics.navWeight==='700'&&metrics.zeroDim,'selected navigation lost its inset edge');
   check(!metrics.overflow&&metrics.rows.every(r=>r.height===37)&&!metrics.buttonWrap,'responsive rows/header failed '+JSON.stringify({width,palette,key,...metrics}));
   const shot=await client.cdp('Page.captureScreenshot',{format:'png'});await writeFile(`${client.artifacts}/issues-${key}-${width}-${palette}.png`,Buffer.from(shot.data,'base64'));results.push({width,palette,key,...metrics});
  }
  await client.cdp('Emulation.setDeviceMetricsOverride',{width:1440,height:1000,deviceScaleFactor:1,mobile:false});await load('/issues?view=working&milestone=102');
  const shot=await client.cdp('Page.captureScreenshot',{format:'png'});await writeFile(client.artifacts+'/issues-scoped.png',Buffer.from(shot.data,'base64'));
  for(const [path,selector] of [['/runs','.runs a.row'],['/repos','.repos a.row'],['/status','.server-facts']]){await client.loaded(path,selector);check(await client.evaluate(`!document.querySelector('main h1')&&!!document.querySelector('#header-jump input')`),'list title or header jump wrong '+path);}
  // All remains the default with or without stale work.
  for(const [stale,expected] of [[2,'all'],[0,'all']]){const change=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:`workspaceData.issues=workspaceData.issues.filter(i=>i.work_status!=='active');workspaceData.issues.forEach((i,k)=>i.stale=${stale}>0&&k===0);`});try{await load('/issues');check(await client.evaluate(`new URLSearchParams(location.search).get('view')===${JSON.stringify(expected)}`),'All default '+expected);}finally{await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:change.identifier});}}
 }finally{await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});await client.cdp('Emulation.setDeviceMetricsOverride',{width:1280,height:900,deviceScaleFactor:1,mobile:false});}
 return results;
}

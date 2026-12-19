import {writeFile} from 'node:fs/promises';
import {check} from './cdp.mjs';
import {workspaceFixture,workspaceInjection} from './workspace-fixture.mjs';
import {headerLabel} from './header-labels.mjs';
import {classicScrollbar} from './narrow-viewport.mjs';

export async function agentsList(client) {
 const fixture=workspaceFixture(),results=[];
 fixture.agents={count:3,by_vendor:{chatgpt:1,claude:1,gemini:1},rows:[
  {agent:'runner',host:'build-host',vendor:'chatgpt',issues:[12154,12153],state:'connected',last_action:{operation:'run_wait',at:'2026-11-16T20:20:00Z'},run_id:'22222222abcdef',run_state:'held',step:'verify'},
  {agent:'lane-2',host:'test-host',vendor:'claude',issues:[12152,12151,12150,12149,12148],state:'gone',last_action:{operation:'git push',at:'2026-11-16T20:08:00Z'}},
  {agent:'lane-3',host:'local',vendor:'gemini',issues:[],state:'connected'},
 ]};
 const bookings=[{agent:'worker-a',host:'runner',vendor:'claude'},{agent:'worker-b',host:'runner',vendor:'claude'}];
 fixture.issues[0].agents={count:2,by_vendor:{claude:2},rows:bookings};
 const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:workspaceInjection(fixture)});
 try {
  await client.loaded('/issues?view=working','.ltab.agents');await client.evaluate('screen.reading');
  const expected=await client.evaluate(`Number(document.querySelector('a.ltab.agents').textContent.match(/\\d+/)[0])`);
  await client.evaluate(`document.querySelector('a.ltab.agents').click()`);
  await client.evaluate('screen.reading');
  const opened=await client.evaluate(`({agents:document.querySelectorAll('.online-agent').length,issues:document.querySelectorAll('.issues a.row').length})`);
  check(opened.agents===expected,'online link count must equal agent rows '+JSON.stringify({expected,...opened}));
  for(const width of [320,375,380,381,600,601,700,760,761,1000,1001,1440]) {
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:800,deviceScaleFactor:1,mobile:false});
   for(const palette of ['dark','light']) {
    await client.evaluate(`theme(${JSON.stringify(palette)})`);await classicScrollbar(client);
    const geometry=await client.evaluate(`(()=>{
     const headerLabel=${headerLabel.toString()},head=document.querySelector('.agents-list .head');
     const rows=[...document.querySelectorAll('.online-agent')],list=document.querySelector('.agents-list');
     return {headers:[...head.children].filter(n=>n.checkVisibility()).map(n=>headerLabel(n,head,document.documentElement.clientWidth)),count:Number(document.querySelector('.ltab.agents b').textContent),rows:rows.length,
      overflow:document.documentElement.scrollWidth>document.documentElement.clientWidth||list.scrollWidth>list.clientWidth,
      oneLine:rows.every(r=>r.getBoundingClientRect().height===37&&r.scrollWidth<=r.clientWidth&&[...r.children].filter(n=>n.checkVisibility()).every(n=>getComputedStyle(n).whiteSpace==='nowrap')),
      names:rows.map(r=>r.querySelector('.agent-identity').textContent),glyphs:rows.every(r=>r.querySelector('.vendor-glyph')),
      columns:[...rows[0].children].filter(n=>n.checkVisibility()).length,whole:[...rows[0].children].filter(n=>n.checkVisibility()).every(n=>n.scrollWidth<=n.clientWidth),
      issues:[...rows[0].querySelectorAll('.agent-issues a')].map(n=>new URL(n.href).pathname),
      many:rows[1].querySelector('.agent-issues').textContent,manyTitle:rows[1].querySelector('.agent-issues').title,
      doing:rows[0].querySelector('.agent-doing').textContent,push:rows[1].querySelector('.agent-doing').textContent,
      states:rows.map(r=>r.querySelector('.agent-state').textContent),empty:rows[2].querySelector('.agent-doing').textContent,unassigned:rows[2].querySelector('.agent-issues').textContent,
      issueCells:rows.every(r=>r.querySelector('.agent-issues').checkVisibility()),lastSeen:rows.some(r=>r.textContent.includes('idle for')||r.title.includes('Last seen')||r.querySelector('.agent-seen'))};
    })()`);
    check(geometry.count===expected&&geometry.rows===expected&&!geometry.overflow&&geometry.oneLine&&geometry.whole&&geometry.headers.every(n=>n.whole&&!n.breaks.length)&&geometry.columns===4&&geometry.issueCells&&!geometry.lastSeen,'agent rows must fit every width '+JSON.stringify({width,palette,...geometry}));
    check(geometry.headers.map(n=>n.text).join(',')==='Agent,Issues,Last action,State','agent column headings '+JSON.stringify(geometry.headers));
    check(geometry.glyphs&&geometry.names.join(',')==='runner@build-host,lane-2@test-host,lane-3@local','agent identities and activity order');
    check(geometry.issues.join(',')==='/issues/12154,/issues/12153'&&geometry.many==='5 issues'&&geometry.manyTitle.includes('#12152')&&geometry.manyTitle.includes('#12148'),'agent issue links and count title '+JSON.stringify(geometry));
    check(geometry.doing==='run_wait 2m'&&geometry.push==='git push 14m'&&geometry.empty===''&&geometry.unassigned===''&&geometry.states.join(',')==='connected,gone,connected','agent last action and session state '+JSON.stringify(geometry));
    results.push({width,palette,...geometry});
    if([400,1440].includes(width)){const shot=await client.cdp('Page.captureScreenshot',{format:'png'});await writeFile(`${client.artifacts}/agents-${width}-${palette}.png`,Buffer.from(shot.data,'base64'));}
   }
  }
  await client.cdp('Emulation.setDeviceMetricsOverride',{width:320,height:800,deviceScaleFactor:1,mobile:false});
  await client.evaluate(`workspaceData.agents.rows[0].last_action.operation='upstream_repository_archive';screen.read()`);
  check(await client.evaluate(`(()=>{const row=document.querySelector('.online-agent'),action=row.querySelector('.agent-doing');return row.getBoundingClientRect().height===37&&row.scrollWidth<=row.clientWidth&&document.documentElement.scrollWidth<=document.documentElement.clientWidth&&action.checkVisibility()&&action.title==='upstream_repository_archive 2m'&&row.querySelector('.agent-state').textContent==='connected';})()`),'long agent operations stay on one phone line');
  await client.evaluate(`workspaceData.agents={count:21,by_vendor:{chatgpt:21},rows:Array.from({length:21},(_,i)=>({agent:'Example agent '+(i+1),vendor:'chatgpt',issues:[],state:'connected'}))};screen.read()`);
  for(const width of [1280,390])for(const palette of ['light','dark']) {
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:1100,deviceScaleFactor:1,mobile:false});
   await client.evaluate(`theme(${JSON.stringify(palette)});document.fonts.ready`);
   const dividers=await client.evaluate(`(()=>{const rows=[...document.querySelectorAll('.online-agent')];return rows.map((row,i)=>({i,border:getComputedStyle(row).borderBottomWidth,style:getComputedStyle(row).borderBottomStyle,height:row.getBoundingClientRect().height,overflow:row.scrollWidth>row.clientWidth}));})()`);
   check(dividers.length===21&&dividers.every((r,i)=>r.height===37&&!r.overflow&&(i===20||r.border==='1px'&&r.style==='solid')),'every agent row except the final one keeps its divider '+JSON.stringify(dividers));
   results.push({width,palette,dividers});
   const shot=await client.cdp('Page.captureScreenshot',{format:'png'});await writeFile(`${client.artifacts}/agent-dividers-${width}-${palette}.png`,Buffer.from(shot.data,'base64'));
  }
  await client.loaded('/issues?view=working','.issues .head');await client.evaluate('screen.reading');
  check(await client.evaluate(`!document.querySelector('.issue-group')`),'working issues have no milestone headings');
  await client.evaluate(`workspaceData.agents={count:0,by_vendor:{},rows:[]};document.querySelector('a.ltab.agents').click()`);await client.evaluate('screen.reading');
  check(await client.evaluate(`document.querySelectorAll('.online-agent').length===0&&document.querySelector('.ltab.agents').textContent==='Agents0'&&document.querySelector('.ltab.agents').getAttribute('aria-current')==='page'`),'zero online agents');
  for(const width of [1440,390]) {
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false});
   await client.loaded('/issues/12154','.issue-detail-workspace');await client.evaluate('screen.reading');
   await checkIssueBookings(client,width,['worker-a@runner','worker-b@runner']);
   await client.evaluate(`workspaceData.issues[0].agents={count:1,by_vendor:{claude:1},rows:[workspaceData.issues[0].agents.rows[1]]};screen.read()`);
   await checkIssueBookings(client,width,['worker-b@runner']);
   await client.evaluate(`workspaceData.issues[0].agents={count:0,by_vendor:{},rows:[]};screen.read()`);
   await checkIssueBookings(client,width,[]);
  }
  await writeFile(client.artifacts+'/agents-list.json',JSON.stringify(results,null,2)+'\n');
 } finally {await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});}
 return results;
}

async function checkIssueBookings(client,width,want) {
 const detail=await client.evaluate(`(()=>{
  const row=[...document.querySelectorAll('.page-fact')].find(row=>row.firstChild.textContent==='Agent');
  const count=[...row.querySelectorAll('[title]')].find(n=>n.textContent.includes(' online'));
  const labels=[...document.querySelectorAll('.issue-booking-label')];
  return {holder:row.querySelector('.holder-name')?.textContent,count:count?.textContent.trim(),vendors:count?.title.match(/\\d+/g),
   names:labels.map(n=>n.textContent),fit:document.documentElement.scrollWidth===document.documentElement.clientWidth,
   oneLine:labels.every(n=>n.clientWidth>=n.scrollWidth&&n.getClientRects().length===1&&getComputedStyle(n).whiteSpace==='nowrap')};
 })()`);
 const count=want.length ? '· '+want.length+' agent'+(want.length===1?'':'s')+' online' : undefined;
 check(detail.holder==='worker-0@builder'&&detail.count===count&&detail.vendors?.join(',')===(want.length?String(want.length):undefined)
  &&detail.names.join(',')===want.join(',')&&detail.oneLine&&detail.fit,'issue detail keeps its holder and live booking labels '+JSON.stringify({width,want,detail}));
}

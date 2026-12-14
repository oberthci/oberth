import {writeFile} from 'node:fs/promises';
import {check} from './cdp.mjs';
import {workspaceFixture,workspaceInjection} from './workspace-fixture.mjs';
import {headerLabel} from './header-labels.mjs';
import {classicScrollbar} from './narrow-viewport.mjs';

export async function agentsList(client) {
 const fixture=workspaceFixture(),results=[];
 fixture.agents={count:3,by_vendor:{chatgpt:1,claude:1,gemini:1},rows:[
  {agent:'runner',host:'build-host',vendor:'chatgpt',issues:[12154,12153],last_seen:'2026-11-16T20:21:00Z',run_id:'22222222abcdef',run_state:'held',step:'verify'},
  {agent:'lane-2',host:'test-host',vendor:'claude',issues:[12152,12151,12150,12149,12148],last_seen:'2026-11-16T20:10:00Z'},
  {agent:'lane-3',host:'local',vendor:'gemini',issues:[12147],last_seen:'2026-11-16T20:00:00Z'},
 ]};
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
      doing:rows[0].querySelector('.agent-doing').textContent,idle:rows[1].querySelector('.agent-doing').textContent,
      issueCells:rows.every(r=>r.querySelector('.agent-issues').checkVisibility()),lastInTitle:rows.every(r=>r.querySelector('.agent-identity').title.includes('Last seen')),idleSeen:rows[1].querySelector('.agent-seen').textContent,seen:rows[0].querySelector('.agent-seen').checkVisibility(),last:rows[0].querySelector('time')?.dateTime};
    })()`);
    check(geometry.count===expected&&geometry.rows===expected&&!geometry.overflow&&geometry.oneLine&&geometry.whole&&geometry.headers.every(n=>n.whole&&!n.breaks.length)&&geometry.columns===(width<=760?2:width<=1000?3:4)&&geometry.issueCells&&geometry.lastInTitle&&geometry.idleSeen===''&&geometry.seen===(width>1000),'agent rows must fit every width '+JSON.stringify({width,palette,...geometry}));
    check(geometry.glyphs&&geometry.names.join(',')==='runner@build-host,lane-2@test-host,lane-3@local','agent identities and activity order');
    check(geometry.issues.join(',')==='/issues/12154,/issues/12153'&&geometry.many==='5 issues'&&geometry.manyTitle.includes('#12152')&&geometry.manyTitle.includes('#12148'),'agent issue links and count title '+JSON.stringify(geometry));
    check(geometry.doing.includes('22222222')&&geometry.doing.includes('held')&&geometry.doing.includes('verify')&&geometry.idle==='idle for 12m'&&geometry.last==='2026-11-16T20:21:00Z','agent current activity and last seen '+JSON.stringify(geometry));
    results.push({width,palette,...geometry});
    if([400,1440].includes(width)){const shot=await client.cdp('Page.captureScreenshot',{format:'png'});await writeFile(`${client.artifacts}/agents-${width}-${palette}.png`,Buffer.from(shot.data,'base64'));}
   }
  }
  await client.loaded('/issues?view=working','.issue-group');await client.evaluate('screen.reading');
  check(await client.evaluate(`(()=>{const groups=[...document.querySelectorAll('.issue-group')];return groups.length>0&&groups.every(n=>!n.textContent.includes(' agent')&&!n.querySelector('.group-progress,.done-bar,.group-fraction')&&n.querySelector('.group-count').textContent===' · '+n.querySelector('.group-count b').textContent+' on this page')&&groups.reduce((sum,n)=>sum+Number(n.querySelector('.group-count b').textContent),0)===document.querySelectorAll('.issues a.row').length;})()`),'group headers retain accurate page counts without duplicate agent or progress facts');
  await client.evaluate(`workspaceData.agents={count:0,by_vendor:{},rows:[]};document.querySelector('a.ltab.agents').click()`);await client.evaluate('screen.reading');
  check(await client.evaluate(`document.querySelectorAll('.online-agent').length===0&&document.querySelector('.ltab.agents').textContent==='Agents0'&&document.querySelector('.ltab.agents').getAttribute('aria-current')==='page'`),'zero online agents');
  await writeFile(client.artifacts+'/agents-list.json',JSON.stringify(results,null,2)+'\n');
 } finally {await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});}
 return results;
}

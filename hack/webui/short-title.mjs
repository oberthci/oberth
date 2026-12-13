import {check,step} from './cdp.mjs';
import {writeFile} from 'node:fs/promises';
import {workspaceFixture,workspaceInjection} from './workspace-fixture.mjs';
import {classicScrollbar} from './narrow-viewport.mjs';
import {applyFontSet} from './font-sets.mjs';

export async function shortTitle(client) {
 step('authored short titles retain full detail and list room');
 const fixture=workspaceFixture(),full='Full invented task whose complete description stays available',short='W'.repeat(60);
 fixture.issues=fixture.issues.slice(0,11).map((issue,i)=>({...issue,title:full+(i?' without short name':''),short_title:i?'':short,labels:['bug'],delivery:'none',work_status:''}));
 fixture.milestones[1].short_title='Compact milestone';
 const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:workspaceInjection(fixture)});
 const results=[];
 try {
  for(const font of ['nimbus','liberation'])for(const width of [1280,1440,360])for(const gutter of [0,15]) {
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false});
   await client.loaded('/issues?view=all','.issues a.row');await client.evaluate('screen.reading');
   await applyFontSet(client,font);await classicScrollbar(client,gutter);
   for(const palette of ['dark','light','mono','color']) {
    const value=await client.evaluate(`(()=>{
     theme(${JSON.stringify(palette)});fitIssueHolders(main);
     const rows=[...document.querySelectorAll('.issues a.row')],row=rows.find(n=>n.dataset.key==='12154'),name=row.querySelector('.title'),fallback=rows.find(n=>n.dataset.key==='12153').querySelector('.title'),label=row.querySelector('.issue-label'),facts=['.place','.status-word','.agent'].every(s=>rows.every(n=>n.querySelector(s).checkVisibility()));
     const range=document.createRange();range.selectNodeContents(name);const text=range.getBoundingClientRect(),box=name.getBoundingClientRect(),clip=row.querySelector('.issue-title').getBoundingClientRect();
     return {name:name.textContent,hover:name.title,fallback:fallback.textContent,label:label.textContent,labelVisible:label.checkVisibility()&&label.getBoundingClientRect().right<=clip.right,whole:name.scrollWidth<=name.clientWidth&&text.left>=box.left&&text.right<=box.right,facts,height:row.getBoundingClientRect().height,overflow:document.documentElement.scrollWidth>document.documentElement.clientWidth};
    })()`);
    const context=JSON.stringify({font,width,gutter,palette,...value});
    check(value.name===short&&value.hover===full&&value.fallback===full+' without short name','short title list choice or full hover lost '+context);
    if(width>=1280)check(value.whole&&value.labelVisible,'60-character short title and row label must fit at 1280 '+context);
    if(width>=1280)check(value.facts,'a 60-character short title must leave Repo, Status and Agent on every row '+context);
    check(value.height===37&&!value.overflow,'short title changed one-line row or overflow '+context);
    results.push({font,width,gutter,palette,...value});
   }
  }
  await client.cdp('Emulation.setDeviceMetricsOverride',{width:1280,height:900,deviceScaleFactor:1,mobile:false});
  await client.loaded('/issues?view=all','.issues a.row');await client.evaluate('screen.reading');
  const milestone=await client.evaluate(`({group:document.querySelector('.group-name[href*="102"]').textContent,hover:document.querySelector('.group-name[href*="102"]').title,side:document.querySelector('.ms-row[href*="102"] .ms-name').textContent,picker:[...document.querySelectorAll('.milestone-picker option')].find(n=>n.value.includes('102')).textContent,pickerHover:[...document.querySelectorAll('.milestone-picker option')].find(n=>n.value.includes('102')).title})`);
  check(milestone.group==='Compact milestone'&&milestone.side==='Compact milestone'&&milestone.picker.startsWith('Compact milestone')&&milestone.hover===fixture.milestones[1].title&&milestone.pickerHover===fixture.milestones[1].title,'milestone lists must prefer short title and retain full hover '+JSON.stringify(milestone));
  const crowded=await client.evaluate(`(async()=>{
   workspaceData.issues[0].labels=['one long label here','two long labels here','third long label','fourth long label','fifth long label','sixth long label'];
   await screen.read();fitIssueHolders(main);
   const row=document.querySelector('.issues a.row[data-key="12154"]'),name=row.querySelector('.title');
   return {overflow:document.documentElement.scrollWidth>document.documentElement.clientWidth,whole:name.scrollWidth<=name.clientWidth,row:row.scrollWidth<=row.clientWidth};
  })()`);
  check(crowded.whole&&crowded.row&&!crowded.overflow,'crowded labels must yield without cutting the short name or overflowing '+JSON.stringify(crowded));
  await client.loaded('/issues/12154','.issue h1');await client.evaluate('screen.reading');
  const detail=await client.evaluate(`({heading:document.querySelector('.issue h1').textContent,short:[...document.querySelectorAll('.page-fact')].find(n=>n.firstChild.textContent==='Short title')?.textContent})`);
  check(detail.heading==='#12154 '+full&&detail.short==='Short title'+short,'issue detail must retain full title and separate short name '+JSON.stringify(detail));
  for(const width of [320,375]) {
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false});
   await client.evaluate('document.fonts.ready');
   const fact=await client.evaluate(`(()=>{const row=[...document.querySelectorAll('.page-fact')].find(n=>n.firstChild.textContent==='Short title'),range=document.createRange();range.selectNodeContents(row.lastChild);const text=range.getBoundingClientRect(),name=row.firstChild.getBoundingClientRect();range.selectNodeContents(row.firstChild);return {clear:text.left>=range.getBoundingClientRect().right,inside:text.right<=row.getBoundingClientRect().right,label:name.width,text:text.left};})()`);
   const heading=await client.evaluate(`(()=>{const h=document.querySelector('.issue h1'),r=document.createRange();r.selectNodeContents(h);return {whole:h.scrollWidth<=h.clientWidth&&h.scrollHeight<=h.clientHeight,lines:r.getClientRects().length,height:h.getBoundingClientRect().height,lineHeight:parseFloat(getComputedStyle(h).lineHeight),fontSize:parseFloat(getComputedStyle(h).fontSize),overflow:document.documentElement.scrollWidth>document.documentElement.clientWidth};})()`);
   check(heading.whole&&heading.lines>1&&!heading.overflow,'full issue heading must wrap readably on phones '+JSON.stringify({width,...heading}));
   check(heading.lineHeight===heading.fontSize*1.25&&heading.height===heading.lines*heading.lineHeight,'wrapped issue heading must use the page heading line height '+JSON.stringify({width,...heading}));
   const shot=await client.cdp('Page.captureScreenshot',{format:'png'});
   await writeFile(`${client.artifacts}/issue-heading-${width}.png`,Buffer.from(shot.data,'base64'));
   results.push({width,heading});
   check(fact.clear&&fact.inside,'detail short title must not cover its label '+JSON.stringify({width,...fact}));
  }
  await client.loaded('/issues/12153','.issue h1');await client.evaluate('screen.reading');
  check(await client.evaluate(`![...document.querySelectorAll('.page-fact')].some(n=>n.firstChild.textContent==='Short title')`),'empty short title must not add detail fact');
 } finally {
  await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});
  await client.cdp('Emulation.setDeviceMetricsOverride',{width:1280,height:900,deviceScaleFactor:1,mobile:false});
  await client.evaluate('theme("auto")');
 }
 return results;
}

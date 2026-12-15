import {readFile,writeFile} from 'node:fs/promises';
import {execFile} from 'node:child_process';
import {promisify} from 'node:util';
import {fileURLToPath} from 'node:url';
import {resolve} from 'node:path';
import {check} from './cdp.mjs';
import {workspaceFixture,workspaceInjection} from './workspace-fixture.mjs';

// Claims use the production lock wire shape, including both row renderer paths.
export async function vendorGlyphs(client) {
 await vendorPresenceFixture(client);
 const data=workspaceFixture(),vendors=['claude','chatgpt','gemini','other'];
 data.issues=vendors.flatMap((vendor,i)=>[true,false].map(online=>{const lock={...data.issues[0].lock,vendor,agent:'lane-'+i,host:'node-'+i,owner:'worker-'+i};return {...data.issues[0],id:23220+i*2+Number(online),title:vendor+' '+(online?'online':'offline'),
  lock:online?lock:null,last_worker:online?null:{...lock,ended_at:'2026-11-16T20:20:00Z',expires_at:'2026-11-16T20:20:00Z'},
  activity:[{kind:'mcp',actor:'worker-'+i,status:online?'online':'offline',time:'2026-11-16T20:20:00Z',calls:1}]};}));
 data.issues[0].last_worker=data.issues[0].lock;
 data.agents={count:4,by_vendor:{claude:1,chatgpt:1,gemini:1,other:1}};
 data.issues.push({...data.issues[0],id:23219,title:'No agent',lock:null,last_worker:null,activity:[]});
 const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:workspaceInjection(data)}),results=[];
 const inspect=`(()=>{const glyphs=[...document.querySelectorAll('.issues a.row,.issue-fields .row[title="Agent"],.issue .page-fact:has(.holder)')].map(row=>{
  const id=Number(row.dataset.key||location.pathname.split('/').at(-1)),glyph=row.querySelector('.vendor-glyph'),record=workspaceData.issues.find(i=>i.id===id),claim=record.lock||record.last_worker;
  if(!claim)return {id,missing:!glyph};
  const expected=vendorGlyph(claim.vendor).querySelector('path').getAttribute('d'),style=getComputedStyle(glyph),box=glyph.getBoundingClientRect();
  let parent=row,background;while(parent){background=getComputedStyle(parent).backgroundColor;if(background!=='rgba(0, 0, 0, 0)')break;parent=parent.parentElement;}
  const ctx=document.createElement('canvas').getContext('2d');
  const luminance=colour=>{ctx.clearRect(0,0,1,1);ctx.fillStyle=colour;ctx.fillRect(0,0,1,1);const channels=[...ctx.getImageData(0,0,1,1).data].slice(0,3).map(n=>n/255).map(n=>n<=.04045?n/12.92:((n+.055)/1.055)**2.4);return channels.reduce((sum,n,i)=>sum+n*[.2126,.7152,.0722][i],0);};
  const foreground=luminance(style.stroke),back=luminance(background),contrast=(Math.max(foreground,back)+.05)/(Math.min(foreground,back)+.05);
  return {id,vendor:claim.vendor,match:[...row.querySelectorAll('.vendor-glyph path')].every(path=>path.getAttribute('d')===expected),width:box.width,height:box.height,stroke:style.stroke,contrast,weight:style.strokeWidth,rowHeight:row.getBoundingClientRect().height,offline:!!glyph.closest('.holder.muted')};
 });return {glyphs,overflow:document.documentElement.scrollWidth>innerWidth};})()`;
 try {
  await client.cdp('Emulation.setDeviceMetricsOverride',{width:1440,height:950,deviceScaleFactor:1,mobile:false});
  for(const palette of ['dark','light']) {
   await client.loaded('/issues?view=all','.issues a.row');
   await client.evaluate(`theme(${JSON.stringify(palette)})`);
   const list=await client.evaluate(inspect);
   check(!list.overflow&&list.glyphs.length===9&&list.glyphs.every(g=>g.missing||g.match&&g.width===14&&g.height===14&&g.rowHeight===37&&g.weight==='1.5px'&&g.contrast>=3),'recorded vendor or row geometry lost '+JSON.stringify({palette,list}));
   check(list.glyphs.filter(g=>g.offline).length===4&&list.glyphs.filter(g=>!g.missing&&!g.offline).length===4,'online/dim states missing '+JSON.stringify(list));
   const marks=await client.evaluate(`(async()=>{
    const result=[];
    for(const vendor of ${JSON.stringify(vendors)}){
     const svg=vendorGlyph(vendor);svg.setAttribute('width','14');svg.setAttribute('height','14');svg.setAttribute('style','fill:none;stroke:white;stroke-width:1.5;stroke-linecap:round;stroke-linejoin:round');
     const path=svg.querySelector('path');document.body.append(svg);const length=path.getTotalLength();svg.remove();
     const canvas=document.createElement('canvas');canvas.width=canvas.height=14;const ctx=canvas.getContext('2d');
     ctx.scale(14/16,14/16);ctx.strokeStyle='white';ctx.lineWidth=1.5;ctx.lineCap=ctx.lineJoin='round';ctx.stroke(new Path2D(path.getAttribute('d')));
     const pixels=ctx.getImageData(0,0,14,14).data,mask=Array.from({length:196},(_,i)=>pixels[i*4+3]/255);
     result.push({vendor,length,mask});
    }
    return result;
   })()`);
   // Keep stroke length bounded so small marks retain quiet interiors.
   check(marks.every(m=>m.length<55),'vendor mark too dense for 14 px '+JSON.stringify(marks.map(({vendor,length})=>({vendor,length}))));
   for(let i=0;i<marks.length;i++)for(let j=0;j<i;j++) {
    const distance=marks[i].mask.reduce((sum,p,k)=>sum+Math.abs(p-marks[j].mask[k]),0);
    check(distance>30,'vendor silhouettes indistinguishable at 14 px '+JSON.stringify({palette,a:marks[i].vendor,b:marks[j].vendor,distance}));
   }
   const shot=await client.cdp('Page.captureScreenshot',{format:'png'});
   await writeFile(`${client.artifacts}/glyphs-${palette}-list.png`,Buffer.from(shot.data,'base64'));
   for(const issue of data.issues.filter(i=>i.lock||i.last_worker)) {
    await client.loaded('/issues/'+issue.id,'.issue-fields,.issue .page-fact:has(.holder)');await client.evaluate(`theme(${JSON.stringify(palette)})`);
    const detail=await client.evaluate(inspect);
    check(!detail.overflow&&detail.glyphs.length===1&&detail.glyphs[0].match&&detail.glyphs[0].width===12&&detail.glyphs[0].height===12&&detail.glyphs[0].contrast>=3,'assignee vendor lost '+JSON.stringify({palette,detail}));
    if(issue.id===23220){const shot=await client.cdp('Page.captureScreenshot',{format:'png'});await writeFile(`${client.artifacts}/glyphs-${palette}-detail.png`,Buffer.from(shot.data,'base64'));}
   }
   results.push({palette,list,marks:marks.map(({mask,...m})=>m)});
  }
  // Retain narrow one-line geometry at the existing breakpoints.
  for(const width of [400,680,1100]) {
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:950,deviceScaleFactor:1,mobile:false});
   await client.loaded('/issues?view=all','.issues a.row');
   check(await client.evaluate(`document.documentElement.scrollWidth<=innerWidth&&[...document.querySelectorAll('.issues a.row')].every(row=>row.getBoundingClientRect().height===37)`),'vendor rows wrapped at '+width);
  }
 } finally {
  await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});
  await client.evaluate(`theme('dark')`);
 }
 return results;
}

// Generate competing MCP/lease sources through the production service. Do not
// prefill the expected aggregate: the browser must catch a bad server merge.
async function vendorPresenceFixture(client) {
 const path=resolve(client.artifacts,'vendor-presence.json');
 const env={...process.env,OBERTH_VENDOR_PRESENCE_FIXTURE:path};
 // The browser preparation already built this producer. Keep its real service
 // responses without invoking a second Go build inside the browser executor.
 if(process.env.OBERTH_UI_SERVICE_BINARY) {
  await promisify(execFile)(resolve(process.env.OBERTH_UI_SERVICE_BINARY),['-test.count=1','-test.timeout=5m','-test.run=^TestVendorPresenceBrowserFixture$'],
   {cwd:fileURLToPath(new URL('../../internal/service/',import.meta.url)),env});
 } else {
  await promisify(execFile)('go',['test','-count=1','-timeout=5m','./internal/service','-run','^TestVendorPresenceBrowserFixture$'],{env});
 }
 const pages=JSON.parse(await readFile(path,'utf8')),results=[];
 await client.cdp('Emulation.setDeviceMetricsOverride',{width:1440,height:950,deviceScaleFactor:1,mobile:false});
 for(const page of pages) {
  const data={...workspaceFixture(),...page,milestones:page.workspace.milestones||[]},vendor=page.issues[0].lock.vendor;
  const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:workspaceInjection(data)});
  try {
   for(const palette of ['dark','light']) {
    await client.loaded('/issues?view=all','.issues a.row');await client.evaluate(`theme(${JSON.stringify(palette)})`);
    const value=await client.evaluate(`(()=>{const row=document.querySelector('.issues a.row'),rows=[...document.querySelectorAll('.issues a.row')],stats=document.querySelector('a.ltab.agents[href*="agents=online"]'),vendor=workspaceData.issues[0].lock.vendor;return {
     breakdown:stats?.title,online:stats?.textContent,glyph:rows.length===workspaceData.issues.length&&rows.every(row=>{const record=workspaceData.issues.find(i=>i.id===Number(row.dataset.key));return row.querySelector('.vendor-glyph path')?.getAttribute('d')===vendorGlyph(record.lock.vendor).querySelector('path').getAttribute('d');}),expected:vendorName[vendor]+' 1',
     rowHeight:row.getBoundingClientRect().height,overflow:document.documentElement.scrollWidth>innerWidth};})()`);
    check(value.breakdown===value.expected&&value.online==='Agents1'&&value.glyph&&value.rowHeight===37&&!value.overflow,
     'declared worker must win over live MCP transport in row and workspace '+JSON.stringify({vendor,palette,...value}));
    const shot=await client.cdp('Page.captureScreenshot',{format:'png'});
    await writeFile(`${client.artifacts}/glyphs-presence-${vendor}${page.issues.length>1?'-multi':''}-${palette}.png`,Buffer.from(shot.data,'base64'));
    results.push({vendor,claims:page.issues.length,palette,...value});
   }
  } finally {await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});}
 }
 await writeFile(client.artifacts+'/vendor-presence-checks.json',JSON.stringify(results,null,2)+'\n');
}

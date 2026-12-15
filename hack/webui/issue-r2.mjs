import {listFilters} from './list-filter.mjs';
import {writeFile} from 'node:fs/promises';
import {pathToFileURL} from 'node:url';
import {launch,check} from './cdp.mjs';
import {workspaceFixture,workspaceInjection} from './workspace-fixture.mjs';

export async function issueR2(client, only) {
 const results={};
 const load=async(path,selector='.issues a.row')=>{await client.loaded(path,selector);await client.evaluate('screen.reading');};
 const shot=async name=>{const s=await client.cdp('Page.captureScreenshot',{format:'png'});await writeFile(client.artifacts+'/'+name+'.png',Buffer.from(s.data,'base64'));};
 if(!only)results.filters=await listFilters(client);
 if(!only||['width','visual'].includes(only)){
  const fixture=workspaceFixture(true);fixture.issues.forEach(i=>{if(i.lock)i.lock.host='work laptop';});
  const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:workspaceInjection(fixture)});
  try{
   results.layout=[];
   for(const width of (only==='width'?[1100]:[1440,1100,400]))for(const palette of ['dark','light']){
    await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:1000,deviceScaleFactor:1,mobile:false});await load('/issues?view=all');await client.evaluate(`theme(${JSON.stringify(palette)})`);
    const m=await client.evaluate(`(()=>{const css=n=>getComputedStyle(n),rect=n=>{const r=n.getBoundingClientRect();return {x:r.x,y:r.y,right:r.right,bottom:r.bottom,height:r.height};};const list=document.querySelector('.issues'),panel=document.querySelector('.list-panel'),title=document.querySelector('.issues .title'),nav=document.querySelector('header nav'),jump=document.querySelector('.list-filter');return {width:innerWidth,sidebar:document.querySelector('.milestones').checkVisibility(),sideRect:rect(document.querySelector('.milestones')),panelRect:rect(panel),fit:title.scrollWidth<=title.clientWidth,agent:!!title.closest(".row").querySelector(".holder-name"),fullTitle:title.title===title.textContent&&css(title).textOverflow==="ellipsis",innerBorder:css(list).borderTopWidth,radius:css(list).borderRadius,shadow:css(list).boxShadow,fg:css(document.body).color,count:css(document.querySelector('.ltab.all b')).color,msTitle:css(document.querySelector('.ms-title')).fontSize,msBackground:css(document.querySelector('.ms-title')).backgroundColor,panelBackground:css(panel).backgroundColor,bar:css(document.querySelector('.done-bar')).borderRadius,keycap:css(document.querySelector('.list-filter kbd')).borderTopWidth,slash:jump.querySelector('kbd').checkVisibility(),nav:rect(nav),jump:rect(jump),header:rect(document.querySelector('header')),navFit:[...nav.children].every(n=>n.scrollWidth<=n.clientWidth),overflow:document.documentElement.scrollWidth>innerWidth};})()`);
    check(m.fit||m.agent&&m.fullTitle||width>=1100&&width<1340,'F3: title must fit or disclose its whole text beside Agent '+JSON.stringify(m));check(m.sidebar&&(width>=1100?m.sideRect.x>=m.panelRect.right:m.sideRect.y>=m.panelRect.bottom),'F3: sidebar stacks below list on phones '+JSON.stringify(m));
    if(only!=='width'){
     check(m.slash,'P3 slash keycap '+JSON.stringify(m));
     check(m.innerBorder==='0px'&&m.radius==='0px'&&m.shadow==='none','P3 frame '+JSON.stringify(m));
     check(m.count===m.fg&&m.msTitle==='12px'&&m.msBackground!==m.panelBackground&&m.bar==='2px','P3 emphasis '+JSON.stringify(m));
     check(m.keycap==='1px','P3 slash keycap');check(!m.overflow&&m.navFit,'P3 header overflow or overlapping nav labels '+JSON.stringify(m));
     check(width===1440?m.nav.x===250:width===1100?m.header.height<=49:m.header.height<=101,'P3 header geometry '+JSON.stringify(m));
     await load('/issues?view=working');await client.evaluate(`theme(${JSON.stringify(palette)})`);
     if(width>=1100)check(await client.evaluate(`[...document.querySelectorAll('.holder-host')].filter(n=>n.checkVisibility()).every(n=>n.scrollWidth<=n.clientWidth)`),'P3 short host clipped');
     await shot(`r2-working-${width}-${palette}`);
    }
    results.layout.push({palette,...m});
   }
  }finally{await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});}
 }
 await client.cdp('Emulation.setDeviceMetricsOverride',{width:1280,height:900,deviceScaleFactor:1,mobile:false});
 return results;
}
if(import.meta.url===pathToFileURL(process.argv[1]).href){let client;try{client=await launch();const result=await issueR2(client,process.argv[2]);await writeFile(client.artifacts+'/r2.json',JSON.stringify(result,null,2));console.log('R2 PASS '+(process.argv[2]||'all'));}finally{await client?.close();}}

import {writeFile} from 'node:fs/promises';
import {check} from './cdp.mjs';
import {workspaceFixture,workspaceInjection} from './workspace-fixture.mjs';

export async function issueTabs(client) {
 const fixture=workspaceFixture(true),results=[];
 fixture.agents={count:12345,by_vendor:{other:12345}};
 const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:workspaceInjection(fixture)+`
 const tabFetch=fetch;
 window.fetch=async(path,options)=>{
  const response=await tabFetch(path,options);
  if(new URL(path,location.href).pathname!=='/api/issues')return response;
  const data=await response.json();
  // Five-digit workspace totals exercise the production strip with all eight tabs populated.
  const counts={open:12345,closed:12345,views:Object.fromEntries(['working','review','blocked','idle','merged','backlog'].map(view=>[view,12345]))};
  Object.assign(data.counts,counts);Object.assign(data.workspace.counts,counts);
  return new Response(JSON.stringify(data));
 };`});
 try {
  for(const view of ['working','all','review','blocked','idle','merged','backlog','closed']) {
   await client.loaded('/issues?view='+view,'.lens-tabs');await client.evaluate('screen.reading');
   for(const width of [1100,1200,320,360,400,480,600,760,1024,1099,1101,1339,1340,1440])for(const palette of ['dark','light']) {
    await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:1000,deviceScaleFactor:1,mobile:false});await client.evaluate(`theme(${JSON.stringify(palette)})`);
    await client.evaluate('new Promise(resolve=>requestAnimationFrame(()=>requestAnimationFrame(resolve)))');
    const geometry=await client.evaluate(`(()=>{
     const strip=document.querySelector('[aria-label="Issue views"]'),presence=[...document.querySelectorAll('.workspace-stat')].find(n=>n.textContent==='12345 agents online'&&n.checkVisibility()),box=strip.getBoundingClientRect(),tabs=[...strip.querySelectorAll('.ltab')].filter(n=>n.checkVisibility()),agents=strip.querySelector('.tab-agents'),agentBox=agents?.checkVisibility()?agents.getBoundingClientRect():null;
     return {labels:tabs.every(n=>{const title=n.querySelector('.tab-title');return !!title&&title.getBoundingClientRect().width>0&&(getComputedStyle(title).fontSize!=='0px'||getComputedStyle(title,'::after').content.includes(JSON.stringify(title.dataset.short)));}),presence:presence?.innerText,presenceWhole:!!presence&&presence.scrollWidth<=presence.clientWidth,container:getComputedStyle(strip.closest('.issue-list')).containerType,font:getComputedStyle(tabs[0]).fontSize,agentDisplay:agents&&getComputedStyle(agents).display,panelWidth:box.width,scrollWidth:strip.scrollWidth,agentWidth:agentBox?.width,scroll:strip.scrollWidth>strip.clientWidth,wrap:getComputedStyle(strip).flexWrap,tabs:tabs.length,choices:strip.querySelector('.tab-more').checkVisibility()?strip.querySelectorAll('.tab-more option:not([disabled])').length:0,whole:tabs.every(n=>{const r=n.getBoundingClientRect();return r.left>=box.left-1&&r.right<=box.right+1&&r.top>=box.top&&r.bottom<=box.bottom&&n.scrollWidth<=n.clientWidth&&(!agentBox||r.right<=agentBox.left);}),pageOverflow:document.documentElement.scrollWidth>innerWidth};
    })()`);
    check(!geometry.scroll&&!geometry.pageOverflow&&geometry.wrap==='nowrap'&&(geometry.tabs===8||geometry.tabs===1&&geometry.choices===8)&&geometry.whole&&geometry.labels,'issue tabs scroll, wrap or overlap '+JSON.stringify({view,width,palette,...geometry}));
    check(geometry.presenceWhole&&geometry.presence===(width<1030?'12345 online':geometry.presence?.includes('agents')?'12345 agents online':'12345 online'),'agent presence must stay visible and whole '+JSON.stringify({view,width,palette,...geometry}));
    results.push({view,viewport:width,palette,...geometry});
    if([320,400,1100,1200].includes(width)) {
     const shot=await client.cdp('Page.captureScreenshot',{format:'png'});
     await writeFile(`${client.artifacts}/tabs-${view}-${width}-${palette}.png`,Buffer.from(shot.data,'base64'));
    }
   }
   await client.cdp('Emulation.setDeviceMetricsOverride',{width:1024,height:1000,deviceScaleFactor:1,mobile:false});
   const sweep=await client.evaluate(`(()=>{
    const panel=document.querySelector('.issue-list'),strip=panel.querySelector('[aria-label="Issue views"]');
    const previous=panel.style.cssText;let failure=null;
    try {
     panel.style.minWidth='0';panel.style.maxWidth='none';
     for(let width=286;width<=1440;width++) {
      panel.style.width=width+'px';
      fitTabs(panel);
      const box=strip.getBoundingClientRect(),agents=strip.querySelector('.tab-agents'),agentBox=agents?.checkVisibility()?agents.getBoundingClientRect():null;
      if(strip.scrollWidth>strip.clientWidth||[...strip.querySelectorAll('.ltab')].filter(n=>n.checkVisibility()).some(n=>{const r=n.getBoundingClientRect();return r.left<box.left-1||r.right>box.right+1||n.scrollWidth>n.clientWidth||(agentBox&&r.right>agentBox.left);})) { failure={width,scroll:strip.scrollWidth,client:strip.clientWidth};break; }
     }
    } finally {panel.style.cssText=previous;fitTabs(panel);}
    return failure;
   })()`);
   check(!sweep,'issue tab panel width sweep '+JSON.stringify({view,...sweep}));
  }
  for(const width of [1440,1100,400,320]) {
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:1000,deviceScaleFactor:1,mobile:false});
   await client.loaded('/issues?view=all&milestones=102,103','.lens-tabs');await client.evaluate('screen.reading');
   const presence=await client.evaluate(`(()=>{const n=[...document.querySelectorAll('.workspace-stat')].find(n=>n.textContent==='12345 agents online'&&n.checkVisibility());return {reset:!!document.querySelector('.milestones .repo-reset'),visible:!!n,whole:!!n&&n.scrollWidth<=n.clientWidth};})()`);
   check(presence.reset&&presence.visible&&presence.whole,'selected milestones must retain whole agent presence '+JSON.stringify({width,presence}));
   const shot=await client.cdp('Page.captureScreenshot',{format:'png'});await writeFile(`${client.artifacts}/presence-selected-${width}.png`,Buffer.from(shot.data,'base64'));
   results.push({selected:true,width,presence});
  }
 } finally {await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});await client.cdp('Emulation.setDeviceMetricsOverride',{width:1280,height:900,deviceScaleFactor:1,mobile:false});}
 return results;
}

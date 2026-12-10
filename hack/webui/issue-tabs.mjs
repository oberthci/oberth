import {writeFile} from 'node:fs/promises';
import {check} from './cdp.mjs';
import {workspaceFixture,workspaceInjection} from './workspace-fixture.mjs';

export async function issueTabs(client) {
 const fixture=workspaceFixture(true),results=[];
 const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:workspaceInjection(fixture)+`
 const tabFetch=fetch;
 window.fetch=async(path,options)=>{
  const response=await tabFetch(path,options);
  if(new URL(path,location.href).pathname!=='/api/issues')return response;
  const data=await response.json();
  // Five-digit workspace totals exercise the production strip with all seven tabs populated.
  const counts={open:12345,closed:12345,views:Object.fromEntries(['working','review','blocked','idle','merged'].map(view=>[view,12345]))};
  Object.assign(data.counts,counts);Object.assign(data.workspace.counts,counts);
  return new Response(JSON.stringify(data));
 };`});
 try {
  for(const view of ['working','all','review','blocked','idle','merged','closed']) {
   await client.loaded('/issues?view='+view,'.lens-tabs');await client.evaluate('screen.reading');
   for(const width of [1100,1200,320,360,400,480,600,760,1024,1099,1101,1339,1340,1440])for(const palette of ['dark','light']) {
    await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:1000,deviceScaleFactor:1,mobile:false});await client.evaluate(`theme(${JSON.stringify(palette)})`);
    const geometry=await client.evaluate(`(()=>{
     const strip=document.querySelector('[aria-label="Issue views"]'),box=strip.getBoundingClientRect(),tabs=[...strip.querySelectorAll('.ltab')].filter(n=>n.checkVisibility()),agents=strip.querySelector('.tab-agents'),agentBox=agents?.checkVisibility()?agents.getBoundingClientRect():null;
     return {container:getComputedStyle(strip.closest('.issue-list')).containerType,font:getComputedStyle(tabs[0]).fontSize,agentDisplay:agents&&getComputedStyle(agents).display,width:box.width,scrollWidth:strip.scrollWidth,agentWidth:agentBox?.width,scroll:strip.scrollWidth>strip.clientWidth,wrap:getComputedStyle(strip).flexWrap,tabs:tabs.length,whole:tabs.every(n=>{const r=n.getBoundingClientRect();return r.left>=box.left-1&&r.right<=box.right+1&&r.top>=box.top&&r.bottom<=box.bottom&&n.scrollWidth<=n.clientWidth&&(!agentBox||r.right<=agentBox.left);}),pageOverflow:document.documentElement.scrollWidth>innerWidth};
    })()`);
    check(!geometry.scroll&&!geometry.pageOverflow&&geometry.wrap==='nowrap'&&geometry.tabs===7&&geometry.whole,'issue tabs scroll, wrap or overlap '+JSON.stringify({view,width,palette,...geometry}));
    results.push({view,width,palette,...geometry});
    if(width===1100||width===1200) {
     const shot=await client.cdp('Page.captureScreenshot',{format:'png'});
     await writeFile(`${client.artifacts}/tabs-${view}-${width}-${palette}.png`,Buffer.from(shot.data,'base64'));
    }
   }
   const sweep=await client.evaluate(`(()=>{
    const panel=document.querySelector('.issue-list'),strip=panel.querySelector('[aria-label="Issue views"]');
    const previous=panel.style.cssText;let failure=null;
    try {
     panel.style.minWidth='0';panel.style.maxWidth='none';
     for(let width=286;width<=1440;width++) {
      panel.style.width=width+'px';
      const box=strip.getBoundingClientRect(),agents=strip.querySelector('.tab-agents'),agentBox=agents?.checkVisibility()?agents.getBoundingClientRect():null;
      if(strip.scrollWidth>strip.clientWidth||[...strip.querySelectorAll('.ltab')].some(n=>{const r=n.getBoundingClientRect();return r.left<box.left-1||r.right>box.right+1||n.scrollWidth>n.clientWidth||(agentBox&&r.right>agentBox.left);})) { failure={width,scroll:strip.scrollWidth,client:strip.clientWidth};break; }
     }
    } finally {panel.style.cssText=previous;}
    return failure;
   })()`);
   check(!sweep,'issue tab panel width sweep '+JSON.stringify({view,...sweep}));
  }
 } finally {await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});await client.cdp('Emulation.setDeviceMetricsOverride',{width:1280,height:900,deviceScaleFactor:1,mobile:false});}
 return results;
}

import {check} from './cdp.mjs';
import {workspaceFixture,workspaceInjection} from './workspace-fixture.mjs';

export async function vendorGlyphs(client) {
 const fixture=workspaceFixture(),issue=fixture.issues[0], holders=['claude','chatgpt','gemini','other'];
 const rows=holders.map((vendor,i)=>({...issue,id:18000+i,lock:{
  owner:'builder',agent:'build-agent',host:'worker',vendor,expires_at:'2026-11-16T21:40:00Z'
 }}));
 fixture.issues.push(...rows);
 const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:workspaceInjection(fixture)});
 try {
  for(const width of [390,1480]){
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false});
   for(const issue of rows){
    await client.loaded('/issues/'+issue.id,'.issue .holder');
    const glyph=await client.evaluate(`(()=>{
     const holder=document.querySelector('.issue .holder'), svg=holder.querySelector('svg');
     return {name:holder.title,hidden:svg?.getAttribute('aria-hidden'),path:svg?.querySelector('path')?.getAttribute('d')};
    })()`);
    check(glyph.name.includes('build-agent@worker')&&glyph.hidden==='true'&&glyph.path,'issue detail must name its holder and keep the vendor mark decorative');
   }
  }
  return {holders,viewports:2};
 } finally {
  await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});
  await client.cdp('Emulation.clearDeviceMetricsOverride');
 }
}

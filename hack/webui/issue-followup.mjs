import {writeFile} from 'node:fs/promises';
import {check,step} from './cdp.mjs';
import {workspaceFixture,workspaceInjection} from './workspace-fixture.mjs';
import {issueActivityProtection} from './list-loading-protection.mjs';

async function releasedLink(client) {
 const fixture=workspaceFixture(),issue=fixture.issues[0];
 Object.assign(issue,{state:'closed',lock:null,delivery:'released',released_in:'refs/tags/v0.30.45',activity:[{time:issue.updated_at,kind:'delivery',summary:'Released; issue closed',status:'released',actor:'system',release_tag:'refs/tags/v0.30.45'}]});
 const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:workspaceInjection(fixture)});
 try {
  for(const width of [1440,400]) {
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:1000,deviceScaleFactor:1,mobile:false});
   await client.loaded('/issues/12154?tab=activity','.issue h1');await client.evaluate('screen.reading');
   const geometry=await client.evaluate(`(()=>{
    const code=[...document.querySelectorAll('.page-fact')].find(n=>n.firstChild.textContent==='Code'),row=document.querySelector('.issue-event');
    const delivery=[...document.querySelectorAll('.page-fact')].find(n=>n.firstChild.textContent==='Delivery'),version=delivery.querySelector('.release-version');
    const v=version.getBoundingClientRect(),clip=version.parentElement.getBoundingClientRect();
    return {code:code.textContent,delivery:delivery.textContent,activity:row.textContent,activityTitle:row.title,rows:document.querySelectorAll('.issue-event').length,
     versionVisible:version.checkVisibility()&&v.top>=clip.top&&v.bottom<=clip.bottom,versionFits:version.scrollWidth<=version.clientWidth&&v.left>=clip.left&&v.right<=clip.right,
     rowHeight:row.getBoundingClientRect().height,overflow:document.documentElement.scrollWidth>innerWidth};
   })()`);
   check(!geometry.code.includes('released')&&geometry.delivery.includes('released v0.30.45')&&geometry.versionVisible&&geometry.versionFits,'released version visible at '+width+' '+JSON.stringify(geometry));
   check(geometry.rows===1&&geometry.activity.includes('Released; issue closed · v0.30.45')&&geometry.activityTitle.includes('system'),'single named system closure at '+width+' '+JSON.stringify(geometry));
   check(!geometry.overflow&&geometry.rowHeight<=37,'released link fits one row at '+width+' '+JSON.stringify(geometry));
   await writeFile(client.artifacts+'/released-link-'+width+'.json',JSON.stringify(geometry,null,2)+'\n');
  }
 } finally {await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});}
}

export async function issueFollowup(client) {
 await issueActivityProtection(client);
 step('released link version and closure geometry');
 await releasedLink(client);
 await client.cdp('Emulation.clearDeviceMetricsOverride');
}

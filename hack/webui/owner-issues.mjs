import {check} from './cdp.mjs';
import {workspaceFixture,workspaceInjection} from './workspace-fixture.mjs';
export async function ownerIssues(client) {
 const fixture=workspaceFixture(),issue=fixture.issues[0];delete issue.milestone;
 issue.activity=[{time:'2026-11-16T20:20:00Z',kind:'delivery',summary:'Published release v1',status:'released'},
  {time:'2026-11-15T20:20:00Z',kind:'delivery',summary:'Merged to main',status:'landed'},
  {time:'2026-11-14T20:20:00Z',kind:'note',summary:'Recorded progress note',status:''}];
 const blank=fixture.issues[1];delete blank.milestone;blank.activity=[];
 const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:workspaceInjection(fixture)+`
const ownerFetch=fetch;window.ownerIssueReads=0;fetch=(path,options)=>{if(new URL(path,location.href).pathname.startsWith("/api/issues"))ownerIssueReads++;return ownerFetch(path,options);};`}),results=[];
 try {
  for(const width of [1440,1100,400])for(const palette of ['dark','light']) {
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:1000,deviceScaleFactor:1,mobile:false});
   await client.loaded('/issues/'+issue.id,'.issue h1');await client.evaluate(`theme(${JSON.stringify(palette)})`);
   const metrics=await client.evaluate(`(()=>{const side=main.querySelector('aside'),body=main.querySelector('.issue-tab-body');return {description:!!main.querySelector('.issue-body'),tabs:[...main.querySelectorAll('.lens-tabs .ltab')].map(n=>n.textContent),current:main.querySelector('.ltab[aria-current]')?.textContent,activity:side?.querySelector('.issue-history')?.textContent,rows:[...main.querySelectorAll('.issue-event')].map(n=>({text:n.textContent,height:n.getBoundingClientRect().height,overflow:n.scrollWidth>n.clientWidth})),sideLeft:side?.getBoundingClientRect().left,bodyRight:body.getBoundingClientRect().right,side:side?.getBoundingClientRect().top,bodyBottom:body.getBoundingClientRect().bottom,width:document.documentElement.scrollWidth,reads:ownerIssueReads};})()`);
   check(metrics.description&&metrics.current==='Description'&&metrics.tabs.join('|')==='Description|Runs','issue must open on Description '+JSON.stringify(metrics));
   check(metrics.activity?.includes('Activity: status changes, notes, agents, runs')&&metrics.activity.includes('Merged')&&metrics.activity.includes('Published release v1'),'issue side history missing delivery events');
   check(metrics.rows.length===3&&metrics.rows[0].text.includes('Published release v1')&&metrics.rows.every(r=>r.height===37&&!r.overflow),'issue activity order/one-line geometry invalid '+JSON.stringify(metrics));
   check(width<1100||metrics.sideLeft>=metrics.bodyRight,'desktop Activity must sit beside Description');
   check(metrics.width<=width&&(width>400||metrics.side>=metrics.bodyBottom),'phone activity must fold below Description');
   check(metrics.reads===1,'issue detail must retain one workspace read');
   await client.loaded('/issues/'+issue.id,'.issue h1');check(await client.evaluate(`ownerIssueReads`)===1,'issue refresh added a workspace read');
   await client.loaded('/issues/'+blank.id,'.issue h1');check(await client.evaluate(`main.querySelector('.issue-history').textContent.includes('No activity recorded yet')`),'issue activity empty explanation missing');
   results.push({width,palette,...metrics});
  }
  return results;
 } finally {await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});}
}

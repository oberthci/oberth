import {issueDetailWhole} from './issue-detail-whole.mjs';
import {issueDetailReview} from './issue-detail-review.mjs';
import {writeFile} from 'node:fs/promises';
import {check} from './cdp.mjs';
import {workspaceFixture,workspaceInjection} from './workspace-fixture.mjs';

export async function issueTabs(client) {
 if (process.env.UIDETAIL_CASE) return ['facts','activity'].includes(process.env.UIDETAIL_CASE) ? issueDetailWhole(client, process.env.UIDETAIL_CASE) : issueDetailReview(client, process.env.UIDETAIL_CASE);
 await issueDetailWhole(client);
 const review = await issueDetailReview(client, process.env.UIDETAIL_CASE);
 if (process.env.UIDETAIL_CASE) return review;
 await issueDetailFacts(client);
 await issueDetailActivity(client);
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
     return {labels:tabs.every(n=>{const title=n.querySelector('.tab-title');return !!title&&title.getBoundingClientRect().width>0&&(getComputedStyle(title).fontSize!=='0px'||getComputedStyle(title,'::after').content.includes(JSON.stringify(title.dataset.short)));}),presence:presence?.innerText,presenceCount:document.querySelectorAll('a.workspace-stat[href*="agents=online"]').length,presenceWhole:!!presence&&presence.scrollWidth<=presence.clientWidth,container:getComputedStyle(strip.closest('.issue-list')).containerType,font:getComputedStyle(tabs[0]).fontSize,agentDisplay:agents&&getComputedStyle(agents).display,panelWidth:box.width,scrollWidth:strip.scrollWidth,agentWidth:agentBox?.width,scroll:strip.scrollWidth>strip.clientWidth,wrap:getComputedStyle(strip).flexWrap,tabs:tabs.length,choices:strip.querySelector('.tab-more').checkVisibility()?strip.querySelectorAll('.tab-more option:not([disabled])').length:0,whole:tabs.every(n=>{const r=n.getBoundingClientRect();return r.left>=box.left-1&&r.right<=box.right+1&&r.top>=box.top&&r.bottom<=box.bottom&&n.scrollWidth<=n.clientWidth&&(!agentBox||r.right<=agentBox.left);}),pageOverflow:document.documentElement.scrollWidth>innerWidth};
    })()`);
    check(!geometry.scroll&&!geometry.pageOverflow&&geometry.wrap==='nowrap'&&(geometry.tabs===8||geometry.tabs===1&&geometry.choices===8)&&geometry.whole&&geometry.labels,'issue tabs scroll, wrap or overlap '+JSON.stringify({view,width,palette,...geometry}));
    check(geometry.presenceCount===1,'exactly one online Agents element may exist '+JSON.stringify({view,width,palette,...geometry}));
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

async function issueDetailFacts(client) {
 const fixture=workspaceFixture(),issue=fixture.issues[0];
 issue.milestone_summary={id:102,title:'PQ key exchange',counts:fixture.milestones.find(m=>m.id===102).counts};
 const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:workspaceInjection(fixture)});
 try {
  for(const width of [1440,1100,760,759,375,320]) {
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:1000,deviceScaleFactor:1,mobile:false});
   await client.loaded('/issues/12154?tab=description','.issue-body');await client.evaluate('screen.reading');
   const facts=await client.evaluate(`(()=>{
    const side=document.querySelector('[aria-label="This issue"]'),body=document.querySelector('.issue-body');
    const rows=[...side.querySelectorAll('.page-fact')],status=rows.find(n=>n.firstChild.textContent==='Status'),code=rows.find(n=>n.firstChild.textContent==='Code'),branch=code?.querySelector('a');
    return {keys:rows.map(n=>n.firstChild.textContent),fields:document.querySelectorAll('.issue-fields').length,bodyFields:!!body.parentElement.querySelector('.page-fact'),
     agentCopies:[...main.querySelectorAll('.holder')].length,milestoneCopies:[...main.querySelectorAll('a')].filter(n=>new URL(n.href).pathname==='/issues'&&new URL(n.href).searchParams.get('milestone')==='102').length,
     keysVisible:rows.every(n=>n.firstChild.checkVisibility()&&n.firstChild.getBoundingClientRect().width>0),above:status.getBoundingClientRect().bottom<body.getBoundingClientRect().top,
     branch:branch?.getAttribute('href'),overflow:document.documentElement.scrollWidth>innerWidth};
   })()`);
   check(facts.fields===0&&!facts.bodyFields&&facts.agentCopies===1&&facts.milestoneCopies===1,'detail facts must have one home '+JSON.stringify({width,facts}));
   check(JSON.stringify(facts.keys)===JSON.stringify(['Status','Agent','Milestone','Code','Labels','Source','Created','Updated']),'detail fact keys '+JSON.stringify(facts));
   check(facts.keysVisible&&(width>=760||facts.above)&&!facts.overflow,'phone facts above body with visible keys '+JSON.stringify({width,facts}));
   const branch=new URL(facts.branch,'http://test');check(branch.pathname==='/runs'&&branch.searchParams.get('repos')===issue.repo&&branch.searchParams.get('ref')===issue.branch,'Code branch targets its runs');
   const shot=await client.cdp('Page.captureScreenshot',{format:'png'});await writeFile(client.artifacts+'/detail-facts-'+width+'.png',Buffer.from(shot.data,'base64'));
  }
 } finally {await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});}
}

async function issueDetailActivity(client) {
 const fixture=workspaceFixture(),issue=fixture.issues[0];
 issue.activity=Array.from({length:25},(_,i)=>({time:issue.updated_at,kind:'run',summary:'Branch run '+i,status:'passed',run_id:'run-'+i}));
 const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:workspaceInjection(fixture)+`
 const activityFetch=fetch;window.branchRunReads=0;fetch=(path,options)=>{if(new URL(path,location.href).pathname==='/api/runs')branchRunReads++;return activityFetch(path,options);};`});
 try {
  for(const width of [1440,1100,760,375,320]) {
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:1000,deviceScaleFactor:1,mobile:false});
   await client.loaded('/issues/12154?tab=activity&milestone=102','.issue h1');await client.evaluate('screen.reading');
   const metrics=await client.evaluate(`(()=>{
    const strip=document.querySelector('[aria-label="Issue detail views"]'),rows=[...document.querySelectorAll('.issue-event')];
    return {tabs:[...strip.querySelectorAll('.ltab')].map(n=>n.textContent),info:!!strip.querySelector('.status-info'),sideHistory:!!document.querySelector('aside .issue-history'),runs:!!document.querySelector('.issue-runs'),body:!!document.querySelector('.issue-body'),events:rows.map(n=>({href:new URL(n.href).pathname,height:n.getBoundingClientRect().height,time:n.querySelector('time')?.checkVisibility(),mark:n.querySelector('.mark')?.checkVisibility()})),position:document.querySelector('.pages .position')?.textContent,reads:branchRunReads,overflow:document.documentElement.scrollWidth>innerWidth};
   })()`);
   check(metrics.tabs.join('|')==='Description|Activity'&&!metrics.info&&!metrics.sideHistory&&!metrics.runs&&!metrics.body,'Activity replaces both old run lists '+JSON.stringify(metrics));
   check(metrics.events.every(n=>n.mark),'Activity status marks must stay visible at every width');
   check(metrics.events.length===20&&metrics.events.every((n,i)=>n.href==='/runs/run-'+i&&n.height===37&&n.time===(width>=600))&&metrics.position==='1-20 of 25'&&!metrics.reads&&!metrics.overflow,'Activity page links, order and geometry '+JSON.stringify({width,metrics}));
   await client.cdp('Input.dispatchKeyEvent',{type:'keyDown',key:'ArrowRight'});await client.evaluate('screen.reading');
   const older=await client.evaluate(`({position:document.querySelector('.pages .position')?.textContent,links:[...document.querySelectorAll('.issue-event')].map(n=>new URL(n.href).pathname),search:location.search})`);
   check(older.position==='21-25 of 25'&&older.links.join('|')===Array.from({length:5},(_,i)=>'/runs/run-'+(20+i)).join('|')&&older.search.includes('milestone=102'),'Activity Older keyboard paging '+JSON.stringify(older));
   await client.cdp('Input.dispatchKeyEvent',{type:'keyDown',key:'ArrowLeft'});await client.evaluate('screen.reading');
   check(await client.evaluate(`document.querySelector('.pages .position')?.textContent==='1-20 of 25'`),'Activity Newer keyboard paging');
  }
 } finally {await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});}
}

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
 return {review};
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
     agentCopies:[...main.querySelectorAll('.holder')].length,milestoneCopies:[...main.querySelectorAll('a')].filter(n=>new URL(n.href).pathname==='/issues'&&new URL(n.href).searchParams.get('q')==='milestone:#102').length,
     keysVisible:rows.every(n=>n.firstChild.checkVisibility()&&n.firstChild.getBoundingClientRect().width>0),above:status.getBoundingClientRect().bottom<body.getBoundingClientRect().top,
     branch:branch?.getAttribute('href'),overflow:document.documentElement.scrollWidth>innerWidth};
   })()`);
   check(facts.fields===0&&!facts.bodyFields&&facts.agentCopies===1&&facts.milestoneCopies===1,'detail facts must have one home '+JSON.stringify({width,facts}));
   check(JSON.stringify(facts.keys)===JSON.stringify(['Priority','Status','Agent','Milestone','Code','Labels','Source','Created','Updated']),'detail fact keys '+JSON.stringify(facts));
   check(facts.keysVisible&&(width>=760||facts.above)&&!facts.overflow,'phone facts above body with visible keys '+JSON.stringify({width,facts}));
   const branch=new URL(facts.branch,'http://test');check(branch.pathname==='/runs'&&branch.searchParams.get('q')==='repo:'+issue.repo+' branch:'+issue.branch.replace(/^refs\/heads\//,''),'Code branch targets its runs');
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
   await client.loaded('/issues/12154?tab=activity&q=milestone%3A%23102','.issue h1');await client.evaluate('screen.reading');
   const metrics=await client.evaluate(`(()=>{
    const strip=document.querySelector('[aria-label="Issue detail views"]'),rows=[...document.querySelectorAll('.issue-event')];
    return {tabs:[...strip.querySelectorAll('.ltab')].map(n=>n.textContent),info:!!strip.querySelector('.status-info'),sideHistory:!!document.querySelector('aside .issue-history'),runs:!!document.querySelector('.issue-runs'),body:!!document.querySelector('.issue-body'),events:rows.map(n=>({href:new URL(n.href).pathname,height:n.getBoundingClientRect().height,time:n.querySelector('time')?.checkVisibility(),mark:n.querySelector('.mark')?.checkVisibility()})),position:document.querySelector('.pages .position')?.textContent,reads:branchRunReads,overflow:document.documentElement.scrollWidth>innerWidth};
   })()`);
   check(metrics.tabs.join('|')==='Description|Activity'&&!metrics.info&&!metrics.sideHistory&&!metrics.runs&&!metrics.body,'Activity replaces both old run lists '+JSON.stringify(metrics));
   check(metrics.events.every(n=>n.mark),'Activity status marks must stay visible at every width');
   check(metrics.events.length===20&&metrics.events.every((n,i)=>n.href==='/runs/run-'+i&&n.height===37&&n.time===(width>=600))&&metrics.position==='1-20 of 25'&&!metrics.reads&&!metrics.overflow,'Activity page links, order and geometry '+JSON.stringify({width,metrics}));
   await client.cdp('Input.dispatchKeyEvent',{type:'keyDown',key:'ArrowRight'});await client.evaluate('screen.reading');
   const older=await client.evaluate(`({position:document.querySelector('.pages .position')?.textContent,links:[...document.querySelectorAll('.issue-event')].map(n=>new URL(n.href).pathname),search:location.search})`);
   check(older.position==='21-25 of 25'&&older.links.join('|')===Array.from({length:5},(_,i)=>'/runs/run-'+(20+i)).join('|')&&new URLSearchParams(older.search).get('q')==='milestone:#102','Activity Older keyboard paging '+JSON.stringify(older));
   await client.cdp('Input.dispatchKeyEvent',{type:'keyDown',key:'ArrowLeft'});await client.evaluate('screen.reading');
   check(await client.evaluate(`document.querySelector('.pages .position')?.textContent==='1-20 of 25'`),'Activity Newer keyboard paging');
  }
 } finally {await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});}
}

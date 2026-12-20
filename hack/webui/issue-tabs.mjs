import {issueDetailWhole} from './issue-detail-whole.mjs';
import {issueDetailReview} from './issue-detail-review.mjs';
import {writeFile} from 'node:fs/promises';
import {check,deadline} from './cdp.mjs';
import {workspaceFixture,workspaceInjection} from './workspace-fixture.mjs';

export async function issueTabs(client) {
 if (process.env.UIDETAIL_CASE === 'live') return issueDetailLive(client);
 if (process.env.UIDETAIL_CASE) return ['facts','activity'].includes(process.env.UIDETAIL_CASE) ? issueDetailWhole(client, process.env.UIDETAIL_CASE) : issueDetailReview(client, process.env.UIDETAIL_CASE);
 await issueDetailWhole(client);
 const review = await issueDetailReview(client, process.env.UIDETAIL_CASE);
 if (process.env.UIDETAIL_CASE) return review;
 await issueDetailFacts(client);
 await issueDetailActivity(client);
 await issueDetailLive(client);
 return {review};
}

async function issueDetailLive(client) {
 const fixture = workspaceFixture(), issue = fixture.issues[0];
 Object.assign(issue, {title:'Inventory reconciliation', body:'Choose a line to inspect.\n'.repeat(90), lock:null, revision:1});
 const injection = await client.cdp('Page.addScriptToEvaluateOnNewDocument', {source:workspaceInjection(fixture)+`
  const liveFetch=fetch, liveIssue=workspaceData.issues[0];
  window.liveIssueTest={reads:0,waiting:null,cursor:0};
  window.fetch=(path, options)=>{
   const {pathname}=new URL(path,location.href);
   if(pathname==='/api/issues/${issue.id}') liveIssueTest.reads++;
   if(pathname!=='/api/events/wait') return liveFetch(path, options);
   return new Promise((resolve,reject)=>{
    const stop=()=>{liveIssueTest.waiting=null;reject(options.signal.reason);};
    options.signal.addEventListener('abort',stop,{once:true});
    liveIssueTest.waiting=(event)=>{
     options.signal.removeEventListener('abort',stop);liveIssueTest.waiting=null;
     resolve(new Response(JSON.stringify({events:[event],next_after_id:++liveIssueTest.cursor})));
    };
   });
  };
  window.changeLiveIssue=(status, emit=true)=>{
   const lock={owner:'fixture-worker',acquired_at:new Date(Date.now()-60000).toISOString(),expires_at:new Date(Date.now()+3600000).toISOString()};
   let kind='issue.updated';
   if(status==='claim'){liveIssue.lock=lock;kind='issue.leased';}
   if(status==='release'){liveIssue.lock=null;liveIssue.last_worker={...lock,ended_at:new Date().toISOString()};kind='issue.released';}
   if(status==='close'){liveIssue.state='closed';liveIssue.body='Updated description.\\n'+liveIssue.body;}
   if(status==='reopen')liveIssue.state='open';
   if(emit)liveIssueTest.waiting({kind,issue_id:liveIssue.id});
  };
  window.hideLiveIssue=hidden=>{
   Object.defineProperty(document,'hidden',{value:hidden,configurable:true});
   document.dispatchEvent(new Event('visibilitychange'));
  };
 `});
 const read = expression => client.evaluate(expression);
 const ready = (name,condition) => deadline(name, () => read(`new Promise(resolve=>{
  const poll=()=>(${condition})?resolve():requestAnimationFrame(poll);poll();
 })`));
 const status = 'document.querySelector(".status-word")?.textContent';
 try {
  await client.loaded('/issues/'+issue.id, '.issue-body');
  await ready('open issue starts a live wait', 'liveIssueTest.waiting');
  check(await read(status)==='Not started','unclaimed issue starts as Not started');
  check(await read('document.title')===`#${issue.id} ${issue.title} · oberth`,'issue tab shows the issue number and full title');
  await read(`{
   const range=document.createRange(), text=document.querySelector('.issue-body').firstChild;
   range.setStart(text,0);range.setEnd(text,13);window.getSelection().addRange(range);
   scrollTo(0,200);window.liveScroll=scrollY;window.liveBody=text.parentElement;
  }`);
  const before = await read('liveIssueTest.reads');
  await read('liveIssueTest.waiting({kind:"issue.updated",issue_id:99999})');
  await ready('live wait continues after another issue', 'liveIssueTest.waiting');
  check(await read('liveIssueTest.reads')===before,'another issue must not trigger a detail read');
  for (const [change,label] of [['claim','In progress'],['release','Idle'],['close','Closed']]) {
   await read(`changeLiveIssue(${JSON.stringify(change)})`);
   await ready('open issue follows '+change, `${status}===${JSON.stringify(label)} && liveIssueTest.waiting`);
   check(await read(`scrollY===liveScroll && document.querySelector('.issue-body')===liveBody && String(getSelection())==='Choose a line'`),
    'live issue retains the selected text and scroll during '+change);
  }
  await read('getSelection().removeAllRanges()');
  await ready('changed description paints after selection clears', 'document.querySelector(".issue-body").textContent.startsWith("Updated description.")');
  await read('hideLiveIssue(true);changeLiveIssue("reopen",false)');
  await ready('hidden issue stops waiting', '!screen.waiting');
  check(await read(status)==='Closed','hidden issue retains its prior state');
  await read('hideLiveIssue(false)');
  await ready('visible issue rereads without another event', `${status}==="Idle" && liveIssueTest.waiting`);
  await read(`{
   window.priority = document.querySelector('select[aria-label=Priority]');
   window.activityTab = document.querySelector('.ltab:last-child');
   window.focusedBody = document.querySelector('.issue-body');
   window.focusedTitle = document.title;
   priority.focus();
  }`);
  const picker = await client.cdp('Runtime.evaluate',{expression:'priority.showPicker()',userGesture:true});
  check(!picker.exceptionDetails,'Priority menu opens');
  const held = await read('liveIssueTest.reads');
  await read(`liveIssue.title='Update while choosing'; changeLiveIssue('claim')`);
  await ready('new detail read completes with Priority open',`liveIssueTest.reads>${held} && !screen.reading && liveIssueTest.waiting`);
  check(await read(`document.activeElement===priority && priority.isConnected && ${status}==='Idle' &&
   document.title===focusedTitle && document.querySelector('.issue-body')===focusedBody`),'open Priority menu keeps the issue page intact');
  await client.cdp('Input.dispatchKeyEvent',{type:'keyDown',key:'Escape'});
  await client.cdp('Input.dispatchKeyEvent',{type:'keyUp',key:'Escape'});
  await read('activityTab.focus()');
  const transferred = await read('liveIssueTest.reads');
  await read(`liveIssue.title='Latest change'; changeLiveIssue('close')`);
  await ready('new detail read completes with another control focused',`liveIssueTest.reads>${transferred} && !screen.reading && liveIssueTest.waiting`);
  check(await read(`document.activeElement===activityTab && priority.isConnected && ${status}==='Idle' &&
   document.title===focusedTitle && document.querySelector('.issue-body')===focusedBody`),'focus on an issue control keeps every pane intact');
  await read('activityTab.blur()');
  await ready('latest issue paints when focus leaves',`${status}==="Closed" && document.title.includes('Latest change') &&
   document.querySelector('.issue-body')!==focusedBody && !priority.isConnected`);
 } finally { await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier}); }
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
     keysVisible:rows.every(n=>n.firstChild.checkVisibility()&&n.firstChild.getBoundingClientRect().width>0),below:status.getBoundingClientRect().top>body.getBoundingClientRect().bottom,
     branch:branch?.getAttribute('href'),overflow:document.documentElement.scrollWidth>innerWidth};
   })()`);
   check(facts.fields===0&&!facts.bodyFields&&facts.agentCopies===1&&facts.milestoneCopies===1,'detail facts must have one home '+JSON.stringify({width,facts}));
   check(JSON.stringify(facts.keys)===JSON.stringify(['Priority','Status','Agent','Milestone','Code','Labels','Source','Created','Updated']),'detail fact keys '+JSON.stringify(facts));
   check(facts.keysVisible&&(width>1000||facts.below)&&!facts.overflow,'stacked facts follow the body with visible keys '+JSON.stringify({width,facts}));
   const branch=new URL(facts.branch,'http://test');check(branch.pathname==='/runs'&&branch.searchParams.get('q')==='repo:'+issue.repo+' branch:'+issue.branch,'Code branch targets its runs');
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

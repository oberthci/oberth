import {writeFile} from 'node:fs/promises';
import {check,deadline,step} from './cdp.mjs';
import {workspaceFixture,workspaceInjection} from './workspace-fixture.mjs';

async function releasedLink(client) {
 const fixture=workspaceFixture(),issue=fixture.issues[0];
 Object.assign(issue,{state:'closed',lock:null,delivery:'released',released_in:'refs/tags/v0.30.45',activity:[{time:issue.updated_at,kind:'delivery',summary:'Released; issue closed',status:'released',actor:'system',release_tag:'refs/tags/v0.30.45'}]});
 const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:workspaceInjection(fixture)});
 try {
  for(const width of [1440,400]) {
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:1000,deviceScaleFactor:1,mobile:false});
   await client.loaded('/issues/12154','.issue h1');await client.evaluate('screen.reading');
   const geometry=await client.evaluate(`(()=>{
    const code=document.querySelector('.issue-fields [title="Code"]'),row=document.querySelector('.issue-event');
    const version=[...code.querySelectorAll('span')].find(n=>n.textContent==='delivery released v0.30.45'&&!n.children.length);
    const v=version.getBoundingClientRect(),clip=version.parentElement.getBoundingClientRect();
    return {code:code.textContent,activity:row.textContent,activityTitle:row.title,rows:document.querySelectorAll('.issue-event').length,
     versionVisible:version.checkVisibility()&&v.top>=clip.top&&v.bottom<=clip.bottom,versionFits:version.scrollWidth<=version.clientWidth&&v.left>=clip.left&&v.right<=clip.right,
     rowHeight:row.getBoundingClientRect().height,overflow:document.documentElement.scrollWidth>innerWidth};
   })()`);
   check(geometry.versionVisible&&geometry.versionFits,'released version visible at '+width+' '+JSON.stringify(geometry));
   check(geometry.rows===1&&geometry.activity.includes('Released; issue closed · v0.30.45')&&geometry.activityTitle.includes('system'),'single named system closure at '+width+' '+JSON.stringify(geometry));
   check(!geometry.overflow&&geometry.rowHeight<=37,'released link fits one row at '+width+' '+JSON.stringify(geometry));
   await writeFile(client.artifacts+'/released-link-'+width+'.json',JSON.stringify(geometry,null,2)+'\n');
  }
 } finally {await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});}
}

export async function issueFollowup(client) {
 step('released link version and closure geometry');
 await releasedLink(client);
 step('issue follow-up visibility and keyboard geometry');
 const fixture=workspaceFixture(),results=[];
 const milestone=fixture.milestones.find(m=>m.id===105);milestone.counts={open:25,closed:0,landed:3,released:2,review:5,active:4,todo:11};
 fixture.issues[6].lock=null;fixture.issues[6].work_status='review';
 fixture.agents={count:1,by_vendor:{other:1}};
 const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:workspaceInjection(fixture)});
 try {
  for(const width of [1440,1100,400])for(const palette of ['dark','light','mono','color'])for(const path of ['/issues?view=all','/issues/12154','/runs','/repos','/status']) {
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:1000,deviceScaleFactor:1,mobile:false});
   await client.loaded(path,path.startsWith('/issues/')?'.issue h1':path.startsWith('/issues')?'.ms-row':path==='/status'?'.server-facts':path==='/repos'?'.repos a.row':'.runs a.row');
   await client.evaluate('screen.reading');await client.evaluate(`theme(${JSON.stringify(palette)})`);
   const geometry=await client.evaluate(`(()=>{
    const rect=n=>{const r=n.getBoundingClientRect();return {x:r.x,y:r.y,right:r.right,bottom:r.bottom,height:r.height};};
    const header=document.querySelector('header'),nav=document.querySelector('header nav'),jump=document.querySelector('#header-jump'),input=jump.querySelector('input');
    const row=[...document.querySelectorAll('.ms-row')].find(n=>n.querySelector('.ms-name')?.textContent==='Upgrade without downtime');
    const name=row?.querySelector('.ms-name'),done=row?.querySelector('.ms-done'),figure=row?.querySelector('.ms-progress');
    const agents=[...document.querySelectorAll('.workspace-stat')].find(n=>n.checkVisibility()&&n.textContent==='1 agent online');
    const review=document.querySelector('.segment-review');
    return {header:rect(header),nav:rect(nav),jump:rect(jump),navLinks:[...nav.children].map(rect),placeholder:input.placeholder,label:input.getAttribute('aria-label'),
     rowVisible:row?.checkVisibility(),nameFits:name&&name.scrollWidth<=name.clientWidth,nameOverflow:name&&getComputedStyle(name).textOverflow,closed:done&&rect(done),figureVisible:figure?.checkVisibility(),agents:agents&&rect(agents),agentsText:agents?.innerText,
     review:review&&getComputedStyle(review).backgroundColor,reviewToken:review&&getComputedStyle(document.documentElement).getPropertyValue('--review').trim(),
     overflow:document.documentElement.scrollWidth>innerWidth,rows:[...document.querySelectorAll('.issues a.row,.issue-group,.ms-row')].filter(n=>n.checkVisibility()).map(n=>n.getBoundingClientRect().height)};
   })()`);
   check(width!==1100||geometry.header.height<=49,'header must be one row at 1100 '+JSON.stringify({width,palette,path,...geometry}));
   check(width!==400||geometry.header.height<=101,'phone header must stay within 100px '+JSON.stringify({width,palette,path,...geometry}));
   check(geometry.navLinks.every(r=>r.height>=30),'navigation remains tappable');
   check(!geometry.overflow,'header must fit viewport '+JSON.stringify({width,palette,path,...geometry}));
   if(path==='/issues?view=all'){
    check((!!geometry.agents&&geometry.agents.x>=0&&geometry.agents.right<=width&&geometry.agentsText===(width===400?'1 online':'1 agent online')),'online agent count placement '+JSON.stringify({width,palette,...geometry}));
    check(!geometry.rowVisible||(geometry.nameFits||geometry.nameOverflow==='ellipsis')&&geometry.closed.right<=width,'Closed column must preserve milestone name '+JSON.stringify({width,palette,...geometry}));
    check(!geometry.figureVisible,'delivery figure hides before squeezing milestone names');
    check(geometry.rows.every(h=>h===37),'issue and milestone rows stay one line');
    check(geometry.reviewToken&&geometry.review!==await client.evaluate(`(()=>{const n=document.createElement('span');n.style.background='var(--running)';document.body.append(n);const c=getComputedStyle(n).backgroundColor;n.remove();return c;})()`),'review segment has its own token colour');
   }
   check(geometry.label===(path.startsWith('/issues')?'Jump to a view, milestone, repository, label or issue':path==='/runs'?'Jump to a repository, branch or run':'Jump to a repository'),'jump label matches available destinations');
   // Real keyboard Enter must follow the repository result on every page, including detail.
   // Detail pages read repository names after the first paint; type only once they are known.
   await deadline('repository discovery on '+path,()=>client.evaluate(`new Promise(resolve=>{const test=()=>{if(jumpRepos!==null)resolve();else requestAnimationFrame(test);};test();})`));
   await client.evaluate(`(()=>{const n=document.querySelector('#header-jump input');n.focus();n.value='origin/team/api';n.dispatchEvent(new Event('input',{bubbles:true}));})()`);
   await client.cdp('Input.dispatchKeyEvent',{type:'keyDown',key:'Enter',code:'Enter',windowsVirtualKeyCode:13});await client.cdp('Input.dispatchKeyEvent',{type:'keyUp',key:'Enter',code:'Enter',windowsVirtualKeyCode:13});await client.evaluate('screen.reading');
   check(await client.evaluate(`location.pathname===${JSON.stringify(path.startsWith('/issues')?'/issues':'/runs')}&&new URLSearchParams(location.search).get('repo')==='origin/team/api'`),'repository Enter stays on the page on '+path);
   results.push({width,palette,path,...geometry});
   if(path==='/issues?view=all'){
    await client.loaded(path,'.ms-row');await client.evaluate(`theme(${JSON.stringify(palette)})`);
    const shot=await client.cdp('Page.captureScreenshot',{format:'png'});await writeFile(`${client.artifacts}/followup-layout-${width}-${palette}.png`,Buffer.from(shot.data,'base64'));
   }
  }
  // A refused runs read keeps painted Runs tab rows on a refresh; on a first read it keeps the issue header and facts
  // with an empty Runs tab and the reason in the notice, never a blank page (#2249).
  step('issue Runs tab refused read');
  const runsRead=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:`{const inner=window.fetch;window.fetch=async(path,options)=>{
   const url=new URL(path,location.href);if(url.pathname!=='/api/runs'||url.searchParams.get('repo')!=='origin/team/api')return inner(path,options);
   if(sessionStorage.getItem('refuse-issue-runs'))return new Response(JSON.stringify({reason:'issue runs refused',remedy:'Try again.'}),{status:500,headers:{'Content-Type':'application/json'}});
   const wide=sessionStorage.getItem('wide-issue-runs')?[{id:'5d2e3f4a5b6c7d8e9f0a1b2c3d4e5f6a',repo:'origin/team/api',ref:'refs/heads/'+'branch-'.repeat(16),status:'failed',display_reason:'R'.repeat(40),created_at:'2026-11-16T20:02:00Z',started_at:'2026-11-16T20:02:05Z',finished_at:'2026-11-16T20:03:05Z'}]:[];
   return new Response(JSON.stringify({runs:[{id:'4c1d2e3f4a5b6c7d8e9f0a1b2c3d4e5f',repo:'origin/team/api',ref:'refs/heads/feat/hybrid-exchange',status:'passed',display_reason:'passed',created_at:'2026-11-16T20:00:00Z',started_at:'2026-11-16T20:00:05Z',finished_at:'2026-11-16T20:01:05Z'},...wide]}),{headers:{'Content-Type':'application/json'}});
  };}`});
  try {
   await client.cdp('Emulation.setDeviceMetricsOverride',{width:1440,height:1000,deviceScaleFactor:1,mobile:false});
   const paint=`({title:document.querySelector('.issue h1')?.textContent||null,body:document.querySelector('.issue-tab-body')?.textContent??null,rows:document.querySelectorAll('.issue-runs a.row').length,notice:document.querySelector('#notice').textContent})`;
   await client.loaded('/issues/12154?tab=runs','.issue-runs a.row');await client.evaluate('screen.reading');
   const refreshed=await client.evaluate(`(async()=>{const before=${paint};sessionStorage.setItem('refuse-issue-runs','1');
    try {await refresh(screen);} finally {sessionStorage.removeItem('refuse-issue-runs');}
    return {before,after:${paint}};})()`);
   check(refreshed.before.rows===1&&refreshed.after.rows===1&&refreshed.before.body===refreshed.after.body&&refreshed.before.title===refreshed.after.title&&refreshed.after.notice.includes('issue runs refused'),
    'Issue Runs tab lost its rows after a refused refresh '+JSON.stringify(refreshed));
   await client.evaluate(`sessionStorage.setItem('refuse-issue-runs','1')`);
   try {await client.loaded('/issues/12154?tab=runs','#notice p');await client.evaluate('screen.reading');} finally {await client.evaluate(`sessionStorage.removeItem('refuse-issue-runs')`);}
   const first=await client.evaluate(paint);
   check(first.title==='#12154 Beacon accepts ML-KEM key shares'&&first.body===''&&first.rows===0&&first.notice.includes('issue runs refused'),'Issue page lost its header or showed Runs tab content after a refused first read '+JSON.stringify(first));
   results.push({refreshed,first});
   // With text .12em wider than this browser draws (font metrics differ between browser builds), the Runs tab
   // keeps a long branch and a 40-character reason inside the tab from 600px up: the branch ellipsizes, the reason stays whole.
   step('issue Runs tab with wider font metrics');
   await client.evaluate(`sessionStorage.setItem('wide-issue-runs','1')`);
   const wider=[];
   try {
    for(const width of [1440,1340,1000,760,600])for(const theme of ['light','mono']) {
     await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:1000,deviceScaleFactor:1,mobile:false});
     await client.evaluate(`localStorage.setItem('oberth.theme',${JSON.stringify(theme)})`);
     await client.loaded('/issues/12154?tab=runs','.issue-runs a.row + a.row');await client.evaluate('screen.reading');
     const wide=await client.evaluate(`(()=>{const list=document.querySelector('.issue-runs');list.style.letterSpacing='.12em';
      const reason=[...list.querySelectorAll('.run-reason')].find(node=>node.textContent==='R'.repeat(40)),ref=[...list.querySelectorAll('.ref')].find(node=>node.title.includes('branch-branch'));
      const result={scroll:list.scrollWidth,client:list.clientWidth,tracks:getComputedStyle(list).gridTemplateColumns,reasonWhole:!!reason&&reason.checkVisibility()&&reason.scrollWidth<=reason.clientWidth+1,refCut:!!ref&&ref.scrollWidth>ref.clientWidth&&getComputedStyle(ref).textOverflow==='ellipsis'};
      list.style.letterSpacing='';return result;})()`);
     if(!(wide.scroll<=wide.client&&wide.reasonWhole&&wide.refCut))wider.push({width,theme,...wide});
    }
   } finally {await client.evaluate(`sessionStorage.removeItem('wide-issue-runs');localStorage.removeItem('oberth.theme')`);}
   check(!wider.length,'Issue Runs tab scrolls sideways or cuts its reason with wider font metrics '+JSON.stringify(wider));
  } finally {await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:runsRead.identifier});}
 } finally {await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});await client.cdp('Emulation.setDeviceMetricsOverride',{width:1280,height:900,deviceScaleFactor:1,mobile:false});}
 return results;
}

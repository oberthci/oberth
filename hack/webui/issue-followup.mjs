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
 step('released link version and closure geometry');
 await releasedLink(client);
 step('issue follow-up visibility and keyboard geometry');
 const fixture=workspaceFixture(),results=[];
 const milestone=fixture.milestones.find(m=>m.id===105);milestone.counts={open:25,closed:0,landed:3,released:2,review:5,active:4,todo:11};
 fixture.issues[6].lock=null;fixture.issues[6].work_status='review';
 fixture.agents={count:1,by_vendor:{other:1}};
 const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:workspaceInjection(fixture)});
 try {
  await client.loaded('/issues?view=all&milestone=105&label=ready&query=authored&returnView=working&before=999&state=closed&work_status=active&stale=true','.lens-tabs');
  await client.evaluate('screen.reading');
  await client.evaluate(`(()=>{const n=document.querySelector('#header-jump input');n.focus();n.value='origin/team/api';n.dispatchEvent(new Event('input',{bubbles:true}));})()`);
  await client.cdp('Input.dispatchKeyEvent',{type:'keyDown',key:'Enter',code:'Enter',windowsVirtualKeyCode:13});
  await client.cdp('Input.dispatchKeyEvent',{type:'keyUp',key:'Enter',code:'Enter',windowsVirtualKeyCode:13});
  const jump=await client.evaluate(`({path:location.pathname,query:Object.fromEntries(new URLSearchParams(location.search))})`);
  check(jump.path==='/issues'&&jump.query.repo==='origin/team/api'&&jump.query.view==='all'&&jump.query.milestone==='105'&&jump.query.label==='ready'&&jump.query.query==='authored'&&jump.query.returnView==='working'&&!['before','after','state','work_status','stale','repos'].some(k=>k in jump.query),'repository Jump lost issue filters '+JSON.stringify(jump));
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
   check(await client.evaluate(`location.pathname===${JSON.stringify(path.startsWith('/issues')?'/issues':'/runs')}&&new URLSearchParams(location.search).get(${JSON.stringify(path.startsWith('/issues')?'repo':'repos')})==='origin/team/api'`),'repository Enter preserves its page on '+path);
   results.push({width,palette,path,...geometry});
   if(path==='/issues?view=all'){
    await client.loaded(path,'.ms-row');await client.evaluate(`theme(${JSON.stringify(palette)})`);
    const shot=await client.cdp('Page.captureScreenshot',{format:'png'});await writeFile(`${client.artifacts}/followup-layout-${width}-${palette}.png`,Buffer.from(shot.data,'base64'));
   }
  }
  step('issue Activity refused refresh retains its rows');
  const issueRead=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:`{const inner=window.fetch;window.fetch=async(path,options)=>{
   if(new URL(path,location.href).pathname==='/api/issues/12154'&&sessionStorage.getItem('refuse-issue-detail'))return new Response(JSON.stringify({reason:'issue detail refused',remedy:'Try again.'}),{status:500,headers:{'Content-Type':'application/json'}});
   return inner(path,options);
  };}`});
  try {
   await client.loaded('/issues/12154?tab=activity','.issue-event');await client.evaluate('screen.reading');
   const refreshed=await client.evaluate(`(async()=>{const before=main.textContent;sessionStorage.setItem('refuse-issue-detail','1');
    try {await refresh(screen);} finally {sessionStorage.removeItem('refuse-issue-detail');}
    return {same:before===main.textContent,notice:document.querySelector('#notice').textContent,rows:document.querySelectorAll('.issue-event').length};})()`);
   check(refreshed.same&&refreshed.rows===6&&refreshed.notice.includes('issue detail refused'),'Issue Activity lost its rows after a refused refresh '+JSON.stringify(refreshed));
   results.push({refreshed});
  } finally {await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:issueRead.identifier});}

 } finally {await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});await client.cdp('Emulation.setDeviceMetricsOverride',{width:1280,height:900,deviceScaleFactor:1,mobile:false});}
 return results;
}

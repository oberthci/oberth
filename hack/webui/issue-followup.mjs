import {writeFile} from 'node:fs/promises';
import {check,deadline,step} from './cdp.mjs';
import {workspaceFixture,workspaceInjection} from './workspace-fixture.mjs';

export async function issueFollowup(client) {
 step('issue follow-up visibility and keyboard geometry');
 const fixture=workspaceFixture(),results=[];
 const milestone=fixture.milestones.find(m=>m.id===105);milestone.counts={open:25,closed:0,landed:3,released:2,review:5,active:4,todo:11};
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
     rowVisible:row?.checkVisibility(),nameFits:name&&name.scrollWidth<=name.clientWidth,closed:done&&rect(done),figureVisible:figure?.checkVisibility(),agents:agents&&rect(agents),
     review:review&&getComputedStyle(review).backgroundColor,reviewToken:review&&getComputedStyle(document.documentElement).getPropertyValue('--review').trim(),
     overflow:document.documentElement.scrollWidth>innerWidth,rows:[...document.querySelectorAll('.issues a.row,.issue-group,.ms-row')].filter(n=>n.checkVisibility()).map(n=>n.getBoundingClientRect().height)};
   })()`);
   check(width!==1100||geometry.header.height<=49,'header must be one row at 1100 '+JSON.stringify({width,palette,path,...geometry}));
   check(width!==400||geometry.header.height<=101,'phone header must stay within 100px '+JSON.stringify({width,palette,path,...geometry}));
   check(geometry.navLinks.every(r=>r.height>=30),'navigation remains tappable');
   check(!geometry.overflow,'header must fit viewport '+JSON.stringify({width,palette,path,...geometry}));
   if(path==='/issues?view=all'){
    check(!!geometry.agents&&geometry.agents.x>=0&&geometry.agents.right<=width,'online agent count must be visible '+JSON.stringify({width,palette,...geometry}));
    check(!geometry.rowVisible||geometry.nameFits&&geometry.closed.right-geometry.closed.x<=100,'Closed column must preserve milestone name '+JSON.stringify({width,palette,...geometry}));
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
   check(await client.evaluate(`location.pathname==='/runs'&&new URLSearchParams(location.search).get('repo')==='origin/team/api'`),'repository Enter opens runs on '+path);
   results.push({width,palette,path,...geometry});
   if(path==='/issues?view=all'){
    await client.loaded(path,'.ms-row');await client.evaluate(`theme(${JSON.stringify(palette)})`);
    const shot=await client.cdp('Page.captureScreenshot',{format:'png'});await writeFile(`${client.artifacts}/followup-layout-${width}-${palette}.png`,Buffer.from(shot.data,'base64'));
   }
  }
 } finally {await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});await client.cdp('Emulation.setDeviceMetricsOverride',{width:1280,height:900,deviceScaleFactor:1,mobile:false});}
 return results;
}

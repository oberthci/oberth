import {check,deadline} from './cdp.mjs';

export async function ownerUI(client) {
 await client.cdp('Emulation.setDeviceMetricsOverride',{width:1280,height:900,deviceScaleFactor:1,mobile:false});
 await client.loaded('/runs','.runs a.row');
 const landing=await client.evaluate(`({tab:document.querySelector('[aria-label="Run views"] [aria-current="page"]').classList[1],running:Number(document.querySelector('.ltab.running b').textContent),held:Number(document.querySelector('.ltab.held b').textContent),rows:screen.listItems.length,count:Number(document.querySelector('.ltab.all b').textContent)})`);
 check(landing.tab==='all'&&landing.running>0&&landing.held>0&&landing.rows===landing.count,'owner bare runs must show All with active and held runs '+JSON.stringify(landing));
 const rapid=await client.evaluate(`(async()=>{
  await screen.reading;
  const original=fetch,view=screen,workspace=main.firstElementChild,side=main.querySelector('.run-side'),rows=main.querySelector('.runs'),entries=[...side.querySelectorAll('[data-repo]')],a=entries[0].dataset.repo,b=entries[1].dataset.repo;
  let release,entered=false,paints=[];const gate=new Promise(resolve=>release=resolve);
  window.ownerFilter={release:()=>release(),entered:()=>entered,restore:()=>{window.fetch=original;observer.disconnect();},paints};
  window.fetch=async(path,options)=>{const u=new URL(path,location.href);const response=await original(path,options);if(u.pathname==='/api/runs'&&u.searchParams.getAll('repos').join()===a){const data=await response.json();entered=true;await gate;return new Response(JSON.stringify(data));}return response;};
  const observer=new MutationObserver(()=>{if(rows.childNodes.length)paints.push({ids:[...rows.querySelectorAll('a.row')].map(row=>row.dataset.key),count:Number(main.querySelector('.ltab.all b').textContent)});});observer.observe(rows,{childList:true});
  main.style.minHeight='1800px';scrollTo(0,80);
  entries[0].click();ownerFilter.first=screen.reading;
  return {a,b,workspace:workspace===main.firstElementChild,sameView:view===screen};
 })()`);
 check(rapid.sameView&&rapid.workspace,'repository filter remounted workspace');
 await deadline('first repository filter read',()=>client.evaluate(`new Promise(resolve=>{const test=()=>ownerFilter.entered()?resolve():requestAnimationFrame(test);test();})`));
 const result=await deadline('newer repository choice before older response',()=>client.evaluate(`(async()=>{
  const view=screen,workspace=main.firstElementChild,rows=main.querySelector('.runs'),b=${JSON.stringify(rapid.b)},entry=main.querySelector('[data-repo="'+b+'"]');
  let stalePaint=false;const observer=new MutationObserver(()=>{if(screen.listItems.some(run=>run.repo!==${JSON.stringify(rapid.a)}&&run.repo!==b))stalePaint=true;});
  observer.observe(rows,{childList:true});
  const before=scrollY;entry.click();
  const immediate={repos:new URLSearchParams(location.search).get('repos'),pressed:entry.getAttribute('aria-pressed'),sameView:screen===view,connected:rows.isConnected,focus:document.activeElement.dataset.repo,scroll:scrollY};
  await screen.reading;
  const beforeLate=screen.listItems.map(run=>run.id);
  ownerFilter.release();await ownerFilter.first;
  const after={repos:screen.listItems.map(run=>run.repo),count:Number(main.querySelector('.ltab.all b').textContent),focus:document.activeElement.dataset.repo,scroll:scrollY,sameWorkspace:workspace===main.firstElementChild,stalePaint,paints:ownerFilter.paints,beforeLate};
  ownerFilter.restore();observer.disconnect();main.style.minHeight='';
  return {before,immediate,after};
 })()`));
 check(result.immediate.sameView&&result.immediate.connected&&result.immediate.pressed==='true'&&result.immediate.repos.split(',').length===2&&result.immediate.focus===rapid.b&&result.immediate.scroll===result.before,'repository filter remounted or delayed the next click '+JSON.stringify(result));
 check(result.after.sameWorkspace&&result.after.focus===rapid.b&&result.after.scroll===result.before&&result.after.repos.every(repo=>[rapid.a,rapid.b].includes(repo))&&result.after.count===result.after.repos.length&&!result.after.stalePaint&&result.after.paints.every(paint=>paint.count===result.after.count&&paint.ids.length===result.after.repos.length),'repository filter lost focus/scroll or accepted a stale result '+JSON.stringify(result));
 // Repository toggles replace the entry; view links create entries that Back and Forward restore.
 const historyScope=await client.evaluate(`({repos:new URLSearchParams(location.search).get('repos')})`);
 await client.evaluate(`main.querySelector('.ltab.failed').click()`);await client.evaluate('screen.reading');
 const back=await client.evaluate(`(async()=>{const view=screen;await new Promise(resolve=>{addEventListener('popstate',resolve,{once:true});history.back();});await screen.reading;return {same:screen===view,repos:new URLSearchParams(location.search).get('repos'),runs:screen.listItems.map(run=>run.repo)};})()`);
 check(back.repos===historyScope.repos&&back.runs.every(repo=>[rapid.a,rapid.b].includes(repo)),'repository filter back did not restore selection '+JSON.stringify(back));
 const forward=await client.evaluate(`(async()=>{await new Promise(resolve=>{addEventListener('popstate',resolve,{once:true});history.forward();});await screen.reading;return {repos:new URLSearchParams(location.search).get('repos'),view:new URLSearchParams(location.search).get('view')};})()`);
 check(forward.repos===historyScope.repos&&forward.view==='failed','repository filter forward did not restore selection '+JSON.stringify(forward));
 // A view tab clicked in the same event turn must use the pending repository choice.
 await client.loaded('/runs?view=all','.runs a.row');
 const tabScope=await client.evaluate(`(async()=>{
  await screen.reading;const entry=main.querySelector('.repo-toggle'),repo=entry.dataset.repo;
  entry.click();main.querySelector('.ltab.failed').click();await screen.reading;
  return {repo,selected:new URLSearchParams(location.search).get('repos'),view:new URLSearchParams(location.search).get('view')};
 })()`);
 check(tabScope.selected===tabScope.repo&&tabScope.view==='failed','immediate view tab lost the pending repository choice '+JSON.stringify(tabScope));
 await client.cdp('Emulation.setDeviceMetricsOverride',{width:375,height:900,deviceScaleFactor:1,mobile:false});
 await client.loaded('/runs?view=all&repos=origin/team/api','.repo-chip');
 const compactScope=await client.evaluate(`(()=>{
  main.querySelector('.repo-chip').click();
  const select=main.querySelector('.tab-more'),option=[...select.options].find(option=>option.value&&new URL(option.value,location.href).searchParams.get('view')==='failed');
  select.value=option.value;select.dispatchEvent(new Event('change'));
  return {repo:new URLSearchParams(location.search).get('repos'),view:new URLSearchParams(location.search).get('view')};
 })()`);
 check(!compactScope.repo&&compactScope.view==='failed','compact view tab restored the removed repository choice '+JSON.stringify(compactScope));
 await client.cdp('Emulation.setDeviceMetricsOverride',{width:1280,height:900,deviceScaleFactor:1,mobile:false});
 // A removed chip leaves at once, so a second click cannot select its repository again.
 await client.cdp('Emulation.setDeviceMetricsOverride',{width:375,height:900,deviceScaleFactor:1,mobile:false});
 await client.loaded('/runs?view=all&repos=origin/team/api','.repo-chip');
 const removedChip=await client.evaluate(`(async()=>{await screen.reading;const chip=main.querySelector('.repo-chip'),shown=chip.checkVisibility();chip.click();const visible=chip.checkVisibility();await screen.reading;return {shown,visible,repos:new URLSearchParams(location.search).get('repos'),chips:main.querySelectorAll('.repo-chip').length};})()`);
 check(removedChip.shown&&!removedChip.visible&&!removedChip.repos&&!removedChip.chips,'a second click on a removed repository chip would select it again '+JSON.stringify(removedChip));
 await client.cdp('Emulation.setDeviceMetricsOverride',{width:1280,height:900,deviceScaleFactor:1,mobile:false});
 // Older and Newer keep the workspace but show the next page from its top.
 await client.loaded('/runs?view=all','.runs a.row');
 const paged=await client.evaluate(`(async()=>{await screen.reading;main.style.minHeight='1800px';scrollTo(0,300);const before=scrollY;navigate('/runs?view=all&before='+screen.listItems.at(-1).id);await screen.reading;const after=scrollY;main.style.minHeight='';return {before,after};})()`);
 check(paged.before>0&&paged.after===0,'another page must start at its top '+JSON.stringify(paged));
 // The issue repository filter uses the same mounted list and history behavior.
 await client.loaded('/issues?view=all&repo=origin/team/api','.issues');
 const issueFilter=await client.evaluate(`(async()=>{
  await screen.reading;const view=screen,workspace=main.firstElementChild,link=main.querySelector('.issue-filter[data-filter="repo"] a');
  if(!link)return {missing:true};link.click();const mounted=workspace===main.firstElementChild;await screen.reading;
  return {mounted,same:screen===view,repo:new URLSearchParams(location.search).get('repo'),choice:screen.listData.choice.repo};
 })()`);
 check(issueFilter.mounted&&issueFilter.same&&!issueFilter.repo&&!issueFilter.choice,'issue repository filter remounted or kept old scope '+JSON.stringify(issueFilter));
 // Inspect every rendered Runs entry point.
 const links=new Set();
 for(const path of ['/repos','/issues/42','/runs/22222222','/status']) {
  await client.loaded(path,'#main');await client.evaluate('screen.reading');
  const hrefs=await client.evaluate(`[...document.querySelectorAll('a[href]')].filter(a=>a.pathname==='/runs').map(a=>a.pathname+a.search)`);
  for(const href of hrefs)links.add(href);
 }
 for(const href of links) {
  await client.loaded(href,'.runs');await client.evaluate('screen.reading');
  const tab=await client.evaluate(`document.querySelector('[aria-label="Run views"] [aria-current="page"]').classList[1]`);
  const explicit=new URL(href,client.origin).searchParams.get('view');
  check(tab===(explicit||'all'),'runs entry point selected an implicit tab '+JSON.stringify({href,tab}));
 }
 return {landing,rapid,result,back,forward,tabScope,compactScope,removedChip,paged,issueFilter,links:[...links]};
}

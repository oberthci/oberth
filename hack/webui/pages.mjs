import {ruleLayout} from './rule-layout.mjs';
import {ownerGrid} from './owner-grid.mjs';
import {ownerIssues} from './owner-issues.mjs';
import {writeFile} from 'node:fs/promises';
import {check,deadline} from './cdp.mjs';
import {statusFacts} from './status-facts.mjs';
import {noRowScrollbars,tallerDraw} from './one-line-rows.mjs';
import {strayText,cellOverlap,columnAlignment,widerDraw} from './layout-checks.mjs';

// Capture every tab in both themes and measure the rendered one-line rows.
export async function pagesDesign(client) {
 await listPagers(client);
 await ownerGrid(client);
 await ownerIssues(client);
 const results=[];
 const views=[['repos-default','/repos','.repos a.row'],['repos-attention','/repos?view=attention','.repos a.row'],['repos-healthy','/repos?view=healthy','.repos a.row'],['repos-all','/repos?view=all','.repos a.row'],
  ['status','/status','.setting-row'],['issue-default','/issues/42','.issue-tab-body'],['issue-description','/issues/42?tab=description','.issue-body'],['issue-activity','/issues/42?tab=activity','.issue-history']];
 for(const width of [1440,1100,400])for(const theme of ['dark','light'])for(const [view,path,selector] of views) {
  await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:1000,deviceScaleFactor:1,mobile:false});
  await client.loaded('/runs','#main');
  await client.evaluate(`localStorage.setItem('oberth.theme',${JSON.stringify(theme)})`);
  await client.loaded(path,selector);
  await ruleLayout(client,{path,width,theme,rowProfile:"lists"});
  await noRowScrollbars(client,{view,width,theme});
  await strayText(client,{view,width,theme});
  await cellOverlap(client,{view,width,theme});
  await columnAlignment(client,{view,width,theme});
  const metrics=await client.evaluate(`(()=>{
   const rows=[...main.querySelectorAll('.row,.setting-row')].filter(row=>row.checkVisibility()&&!row.closest('.server-facts')).map(row=>{
    const cells=[...row.children].filter(cell=>cell.checkVisibility());
    return {text:row.textContent,height:row.getBoundingClientRect().height,cells:cells.map(cell=>{
     const range=document.createRange();range.selectNodeContents(cell);
     const rects=[...range.getClientRects()].filter(rect=>rect.width&&rect.height);
     return {text:cell.textContent,oneLine:rects.every(rect=>Math.abs(rect.top-rects[0].top)<8),height:cell.getBoundingClientRect().height};
    })};
   });
   return {pageWidth:document.documentElement.scrollWidth,rows,headings:[...main.querySelectorAll('h1,h2')].map(node=>node.textContent),
    tabs:[...main.querySelectorAll('.lens-tabs a,.lens-tabs span.ltab')].map(node=>({text:node.textContent,current:node.getAttribute('aria-current')})),
    side:[...main.querySelectorAll('aside')].map(node=>({label:node.getAttribute('aria-label'),visible:node.checkVisibility()})),
    issueLooseText:[...(main.querySelector('.issue-tab-body')?.childNodes||[])].filter(node=>node.nodeType===Node.TEXT_NODE).map(node=>node.textContent.trim()).filter(Boolean),
    statusFilters:main.querySelectorAll('select,input[type=search],.lens-tabs').length,
    factStarts:[...main.querySelectorAll('.server-facts .fact-value')].map(node=>node.getBoundingClientRect().left),
    from:[...main.querySelectorAll('.effective-settings .setting-row:not(.head)')].map(row=>[...row.children].map(cell=>cell.textContent)),
    repoKeys:[...main.querySelectorAll('.repos a.row')].map(row=>row.dataset.key),issueRunLinks:[...main.querySelectorAll('.issue-event[href]')].map(row=>new URL(row.href).pathname),sourceFact:[...main.querySelectorAll('[aria-label="This issue"] .page-fact')].find(n=>n.firstChild.textContent==='Source')?.textContent,floatingSource:!!main.querySelector('.issue-meta'),text:main.textContent};
  })()`);
  check(metrics.pageWidth<=width,'page overflow '+JSON.stringify({view,width,theme,...metrics}));
  check(metrics.rows.every(row=>row.height<=44&&row.cells.every(cell=>cell.oneLine&&cell.height<=44)),'a row wrapped '+JSON.stringify({view,width,theme,rows:metrics.rows}));
  if(!view.startsWith('repos'))check(metrics.side.length===1&&metrics.side[0].visible,'side column missing '+view);
  if(view.startsWith('repos')) {
   check(!metrics.headings.length&&metrics.tabs.length===3&&metrics.side.length===0,'repository panels missing');
   if(view==='repos-default')check(metrics.tabs[0].text.startsWith('All')&&metrics.tabs[0].current==='page'&&metrics.repoKeys.includes('origin/team/web')&&metrics.repoKeys.includes('origin/team/api'),'All must be first and default '+JSON.stringify(metrics.tabs));
   if(view==='repos-attention')check(metrics.text.includes('Why')&&metrics.text.includes('no branches synced')&&!metrics.repoKeys.includes('origin/team/web'),'attention default or reason wrong');
   if(view==='repos-healthy')check(metrics.repoKeys.includes('origin/team/web')&&metrics.repoKeys.includes('origin/team/api'),'healthy split wrong');
   if(view==='repos-all')check(metrics.repoKeys.includes('origin/team/api')&&metrics.repoKeys.includes('origin/team/web')&&metrics.repoKeys.includes('mirror/tools/cli'),'All omits repositories');
  } else if(view==='status') {
   await widerDraw(client,{view,width,theme},'.server-facts');
   await tallerDraw(client,{view,width,theme},'.server-facts .row');
   await statusFacts(client,{view,width,theme});
   check(metrics.statusFilters===0&&metrics.side[0].label==='Server parts','status contains filters or misses parts');
   check(metrics.text.includes('Runs today4, 1 failed'),'server-window run totals are wrong');
   check(metrics.factStarts.every(left=>Math.abs(left-metrics.factStarts[0])<1),'server fact values do not align');
   for(const text of ['This server','Configuration in use','Version','Repositories','Runs today','Agents','Fix-resume · last 24h'])check(metrics.text.includes(text),'missing server fact '+text);
   const rank={set:0,default:1,observed:2};check(metrics.from.length>=40&&metrics.from.every((cells,i)=>cells.length===3&&cells[2] in rank&&(!i||rank[cells[2]]>=rank[metrics.from[i-1][2]])),'settings ordering or origins wrong');
  } else {
   check(metrics.headings[0]==='#42 Flaky test in pkg/check'&&metrics.tabs.length===2&&metrics.side[0].label==='This issue','issue identity/tabs/facts wrong');
   check(metrics.sourceFact==='Sourcemanual, 4 occurrences'&&!metrics.floatingSource,'issue source must sit in facts '+JSON.stringify({source:metrics.sourceFact,floating:metrics.floatingSource}));
   if(view==='issue-default')check(metrics.tabs[0].current==='page'&&metrics.text.includes('The check sometimes returns'),'default Description wrong');
   if(view==='issue-description')check(metrics.text.includes('The check sometimes returns')&&metrics.text.includes('Imported source'),'Description lost source information');
   check(!metrics.issueLooseText.length,'Issue tab rendered stray text '+JSON.stringify(metrics.issueLooseText));
   if(view==='issue-activity')check(metrics.issueRunLinks.includes('/runs/'+'22222222'.repeat(4)),'Activity tab lost the linked branch run');
  }
  const shot=await client.cdp('Page.captureScreenshot',{format:'png',captureBeyondViewport:true,clip:{x:0,y:0,width,height:Math.max(1000,await client.evaluate('document.documentElement.scrollHeight')),scale:1}});
  await writeFile(`${client.artifacts}/${view}-${width}-${theme}.png`,Buffer.from(shot.data,'base64'));
  results.push({view,width,theme,...metrics});
 }
 // A part that is not ready shows what to do under its one-line row, and the server detail sits behind a Detail disclosure.
 const notReady=[];
 for(const width of [1440,400]) {
 await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:1000,deviceScaleFactor:1,mobile:false});
 await client.loaded('/status','.setting-row');
 const state=await client.evaluate(`(async()=>{
  const original=fetch;
  window.fetch=async(path,options)=>{
   const response=await original(path,options);if(new URL(path,location.href).pathname!=='/api/status')return response;
   const status=await response.json();
   Object.assign(status,{ready:false,display_reason:'1 part not ready',detail:'store probe: dial tcp 10.0.0.9:5432: connection refused'});
   status.parts=[{name:status.parts?.[0]?.name||'store',ready:false,display_reason:'store unreachable',remedy:'Check the store pod, then reload this page.'},...(status.parts||[]).slice(1)];
   return new Response(JSON.stringify(status));
  };
  const disclosure=()=>[...main.querySelectorAll('details')].find(node=>node.querySelector(':scope > summary')?.textContent==='Detail');
  // An open Detail stays open across a live refresh.
  try {await screen.reading;await screen.read();if(disclosure())disclosure().open=true;await screen.read();} finally {window.fetch=original;}
  const remedy=document.querySelector('[aria-label="Server parts"] .part-remedy'),row=remedy?.previousElementSibling;
  return {remedy:remedy?.textContent,visible:remedy?.checkVisibility(),row:row?.textContent,rowHeight:row?.getBoundingClientRect().height,detail:disclosure()?.querySelector('pre')?.textContent,detailOpen:disclosure()?.open,pageWidth:document.documentElement.scrollWidth,width:innerWidth};
 })()`);
 check(state.remedy==='Check the store pod, then reload this page.'&&state.visible&&state.row?.endsWith('store unreachable')&&state.rowHeight<=44
  &&state.detail?.includes('connection refused')&&state.detailOpen&&state.pageWidth<=state.width,'not-ready part lost its remedy or the server detail '+JSON.stringify(state));
 await strayText(client,{view:'status-not-ready',width});
 await cellOverlap(client,{view:'status-not-ready',width});
 const shot=await client.cdp('Page.captureScreenshot',{format:'png',captureBeyondViewport:true,clip:{x:0,y:0,width,height:Math.max(1000,await client.evaluate('document.documentElement.scrollHeight')),scale:1}});
 await writeFile(`${client.artifacts}/status-not-ready-${width}.png`,Buffer.from(shot.data,'base64'));
 notReady.push(state);
 }
 // The Status overview must remain independent of the global upstream picker.
 await client.loaded('/status?upstreams=','.setting-row');
 const scope=await client.evaluate(`({repos:[...document.querySelectorAll('.server-facts .row')].find(row=>row.textContent.startsWith('Repositories')).textContent,requests:uiFetches.map(r=>r.path)})`);
 check(scope.repos==='Repositories3, 3 upstreams'&&scope.requests.includes('/api/runs/hold-stats')===false,'status scope changed with picker');
 await writeFile(client.artifacts+'/pages-metrics.json',JSON.stringify({results,notReady,scope},null,2)+'\n');
 await client.loaded('/runs?upstreams=*','#main');
 await client.evaluate(`theme('auto')`);
 await client.cdp('Emulation.setDeviceMetricsOverride',{width:1280,height:900,deviceScaleFactor:1,mobile:false});
 return {captures:results.length,rows:results.reduce((n,r)=>n+r.rows.length,0),notReady,scope};
}

async function listPagers(client) {
 const injected=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:`const pagerFetch=fetch;window.fetch=async(path,options)=>{
  const response=await pagerFetch(path,options),url=new URL(path,location.href),q=url.searchParams;
  if(url.pathname==='/api/issues/42'){
   const issue=await response.json();issue.activity=Array.from({length:45},(_,i)=>({time:issue.updated_at,kind:'run',summary:'Pager activity '+i,status:'passed',run_id:'pager-activity-'+i}));return new Response(JSON.stringify(issue));
  }
  if(url.pathname==='/api/runs'){
   const page=await response.json(),offset=q.has('after')?Math.max(0,Number(q.get('after'))-50):Number(q.get('before')||0),template=page.runs[0];
   Object.assign(page,{runs:Array.from({length:Math.min(50,120-offset)},(_,i)=>({...template,id:'pager-'+(offset+i)})),offset,total:120,next_cursor:offset+50<120?String(offset+50):'',next_after:offset?String(offset):''});return new Response(JSON.stringify(page));
  }
  if(url.pathname==='/api/runs/22222222'){
   const run=await response.json(),offset=Number(q.get('step_offset')||0),template=run.steps[0];
   Object.assign(run,{status:'passed',failed:0,running:0,passed:340,step_count:340,steps_planned_exact:true,steps:Array.from({length:Math.min(100,340-offset)},(_,i)=>({...template,plan_path:'pager-step-'+(offset+i),name:'step '+(offset+i),status:'passed'}))});
   if(offset+100<340)run.next_step_offset=offset+100;else delete run.next_step_offset;return new Response(JSON.stringify(run));
  }
  return response;
 };`});
 const key=async name=>{await client.cdp('Input.dispatchKeyEvent',{type:'keyDown',key:name,code:name});await client.cdp('Input.dispatchKeyEvent',{type:'keyUp',key:name,code:name});};
 const position=()=>client.evaluate(`document.querySelector('.pages .position')?.textContent`);
 const wait=async text=>deadline('pager '+text,()=>client.evaluate(`new Promise(resolve=>{const test=()=>{if(document.querySelector('.pages .position')?.textContent===${JSON.stringify(text)})resolve();else requestAnimationFrame(test);};test();})`));
 try {
  for(const [path,selector,first,second] of [['/runs?view=all','.runs a.row','1-50 of 120','51-100 of 120'],['/runs/22222222?view=all','.steps a.row','Steps 1-100 of 340','Steps 101-200 of 340'],['/issues/42?tab=activity','.issue-history','1-20 of 45','21-40 of 45']]){
   await client.loaded(path,selector);
   check(await position()===first,'shared list pager missing '+path+' '+await position());
   for(const width of [1440,1000,700,375,320])for(const theme of ['auto','light','dark','mono','color']) {
    await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:1000,deviceScaleFactor:1,mobile:false});await client.evaluate(`theme(${JSON.stringify(theme)})`);
    const measure=()=>client.evaluate(`(()=>{const pager=document.querySelector('.pages');pager.scrollIntoView({block:'center'});const box=pager.getBoundingClientRect(),parent=pager.parentElement.getBoundingClientRect(),buttons=[...pager.querySelectorAll('a,[aria-disabled]')];return {width:box.width,parent:pager.parentElement.clientWidth,left:box.left,right:box.right,parentLeft:parent.left,parentRight:parent.right,viewport:document.documentElement.clientWidth,insideRows:pager.parentElement.matches('.runs'),position:pager.querySelector('.position').textContent,title:pager.querySelector('.position').title,buttons:buttons.map(node=>{const r=node.getBoundingClientRect();return {left:r.left,right:r.right,top:r.top,x:(r.left+r.right)/2,y:(r.top+r.bottom)/2,hit:node.contains(document.elementFromPoint((r.left+r.right)/2,(r.top+r.bottom)/2))};})};})()`);
    const pin=async()=>{const placement=await measure();check(placement.title===placement.position&&!!placement.title&&!placement.insideRows&&placement.width>=placement.parent-2&&placement.left>=placement.parentLeft-.5&&placement.right<=Math.min(placement.parentRight,placement.viewport)+.5&&placement.buttons.every(b=>b.left>=placement.left-.5&&b.right<=placement.right+.5&&b.hit&&Math.abs(b.top-placement.buttons[0].top)<1),'shared pager is clipped or wraps '+JSON.stringify({path,width,theme,placement}));return placement;};
    const click=async button=>{await client.cdp('Input.dispatchMouseEvent',{type:'mousePressed',x:button.x,y:button.y,button:'left',clickCount:1});await client.cdp('Input.dispatchMouseEvent',{type:'mouseReleased',x:button.x,y:button.y,button:'left',clickCount:1});};
    let placement=await pin();await click(placement.buttons[1]);await wait(second);placement=await pin();await click(placement.buttons[0]);await wait(first);
   }
   await key('ArrowRight');await wait(second);await key('ArrowLeft');await wait(first);
   if(path.startsWith('/runs/')){await key('ArrowRight');await wait(second);await client.loaded('/runs/22222222'+await client.evaluate('location.search'),'.steps a.row');check(await position()===second,'step position lost on reload');}
  }
  check(await client.evaluate(`pagePosition({offset:0,total:340},100,false)`)==='1-100 of >=340','inexact step total lost its lower bound');
  await client.loaded('/issues?view=all','.issues a.row');
  check(await client.evaluate(`!!document.querySelector('.pages .position')&&!!document.querySelector('.pages a[aria-keyshortcuts="ArrowRight"]')`),'issue shared pager missing');
  const issueFirst=await position();
  await key('ArrowRight');await deadline('issue older page',()=>client.evaluate(`new Promise(resolve=>{const test=()=>{if(new URLSearchParams(location.search).has('before')&&document.querySelector('.pages .position')?.textContent!==${JSON.stringify(issueFirst)}&&document.querySelector('.pages a[aria-keyshortcuts="ArrowLeft"]'))resolve();else requestAnimationFrame(test);};test();})`));
  await key('ArrowLeft');await deadline('issue newer page',()=>client.evaluate(`new Promise(resolve=>{const test=()=>{if(new URLSearchParams(location.search).has('after')&&document.querySelector('.pages .position')?.textContent===${JSON.stringify(issueFirst)})resolve();else requestAnimationFrame(test);};test();})`));
 } finally {await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injected.identifier});await client.cdp('Emulation.setDeviceMetricsOverride',{width:1280,height:900,deviceScaleFactor:1,mobile:false});await client.evaluate(`theme('auto')`);}
}

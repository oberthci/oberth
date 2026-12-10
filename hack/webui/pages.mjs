import {ownerGrid} from './owner-grid.mjs';
import {ownerIssues} from './owner-issues.mjs';
import {writeFile} from 'node:fs/promises';
import {check} from './cdp.mjs';
import {noRowScrollbars,tallerDraw} from './one-line-rows.mjs';
import {strayText,cellOverlap,columnAlignment,widerDraw} from './layout-checks.mjs';

// Capture every tab in both themes and measure the rendered one-line rows.
export async function pagesDesign(client) {
 await ownerGrid(client);
 await ownerIssues(client);
 const results=[];
 const views=[['repos-default','/repos','.repos a.row'],['repos-attention','/repos?view=attention','.repos a.row'],['repos-healthy','/repos?view=healthy','.repos a.row'],['repos-all','/repos?view=all','.repos a.row'],
  ['status','/status','.setting-row'],['issue-default','/issues/42','.issue-tab-body'],['issue-description','/issues/42?tab=description','.issue-body'],['issue-runs','/issues/42?tab=runs','.issue-runs']];
 for(const width of [1440,1100,400])for(const theme of ['dark','light'])for(const [view,path,selector] of views) {
  await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:1000,deviceScaleFactor:1,mobile:false});
  await client.loaded('/runs','#main');
  await client.evaluate(`localStorage.setItem('oberth.theme',${JSON.stringify(theme)})`);
  await client.loaded(path,selector);
  await noRowScrollbars(client,{view,width,theme});
  await strayText(client,{view,width,theme});
  await cellOverlap(client,{view,width,theme});
  await columnAlignment(client,{view,width,theme});
  const metrics=await client.evaluate(`(()=>{
   const rows=[...main.querySelectorAll('.row,.setting-row')].filter(row=>row.checkVisibility()).map(row=>{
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
    repoKeys:[...main.querySelectorAll('.repos a.row')].map(row=>row.dataset.key),issueRunLinks:[...main.querySelectorAll('.issue-runs a.row')].map(row=>new URL(row.href).pathname),sourceFact:[...main.querySelectorAll('[aria-label="This issue"] .page-fact')].find(n=>n.firstChild.textContent==='Source')?.textContent,floatingSource:!!main.querySelector('.issue-meta'),text:main.textContent};
  })()`);
  check(metrics.pageWidth<=width,'page overflow '+JSON.stringify({view,width,theme,...metrics}));
  check(metrics.rows.every(row=>row.height<=44&&row.cells.every(cell=>cell.oneLine&&cell.height<=44)),'a row wrapped '+JSON.stringify({view,width,theme,rows:metrics.rows}));
  check(metrics.side.length===1&&metrics.side[0].visible,'side column missing '+view);
  if(view.startsWith('repos')) {
   check(!metrics.headings.length&&metrics.tabs.length===3&&metrics.side[0].label==='Upstreams','repository panels missing');
   if(view==='repos-default')check(metrics.tabs[0].text.startsWith('All')&&metrics.tabs[0].current==='page'&&metrics.repoKeys.includes('origin/team/web')&&metrics.repoKeys.includes('origin/team/api'),'All must be first and default '+JSON.stringify(metrics.tabs));
   if(view==='repos-attention')check(metrics.text.includes('Why')&&metrics.text.includes('last run failed')&&!metrics.repoKeys.includes('origin/team/web'),'attention default or reason wrong');
   if(view==='repos-healthy')check(metrics.repoKeys.includes('origin/team/web')&&!metrics.repoKeys.includes('origin/team/api'),'healthy split wrong');
   if(view==='repos-all')check(metrics.repoKeys.includes('origin/team/api')&&metrics.repoKeys.includes('origin/team/web')&&metrics.repoKeys.includes('mirror/tools/cli'),'All omits repositories');
  } else if(view==='status') {
   await widerDraw(client,{view,width,theme},'.server-facts');
   await tallerDraw(client,{view,width,theme},'.server-facts .row');
   const facts=await client.evaluate(`(()=>{
    const region=document.querySelector('.server-facts');
    return {scroll:region.scrollWidth,client:region.clientWidth,values:[...region.querySelectorAll('.fact-value')].map(node=>({text:node.textContent,title:node.title,cut:node.scrollWidth>node.clientWidth+1,ellipsis:getComputedStyle(node).textOverflow==='ellipsis'}))};
   })()`);
   check(facts.scroll<=facts.client&&facts.values.every(value=>!value.cut||(value.ellipsis&&value.title===value.text)),'server facts scroll sideways or cut text without a title '+JSON.stringify({width,theme,...facts}));
   check(metrics.statusFilters===0&&metrics.side[0].label==='Server parts','status contains filters or misses parts');
   check(metrics.text.includes('Runs today4, 1 failed'),'server-window run totals are wrong');
   check(metrics.factStarts.every(left=>Math.abs(left-metrics.factStarts[0])<1),'server fact values do not align');
   for(const text of ['This server','Configuration in use','Version','Health','Repositories','Runs today','Agents online','Fix-resume, last 24h'])check(metrics.text.includes(text),'missing server fact '+text);
   const rank={set:0,default:1,observed:2};check(metrics.from.length>=40&&metrics.from.every((cells,i)=>cells.length===3&&cells[2] in rank&&(!i||rank[cells[2]]>=rank[metrics.from[i-1][2]])),'settings ordering or origins wrong');
  } else {
   check(metrics.headings[0]==='#42 Flaky test in pkg/check'&&metrics.tabs.length===2&&metrics.side[0].label==='This issue','issue identity/tabs/facts wrong');
   check(metrics.sourceFact==='Sourcemanual, 4 occurrences'&&!metrics.floatingSource,'issue source must sit in facts '+JSON.stringify({source:metrics.sourceFact,floating:metrics.floatingSource}));
   if(view==='issue-default')check(metrics.tabs[0].current==='page'&&metrics.text.includes('The check sometimes returns'),'default Description wrong');
   if(view==='issue-description')check(metrics.text.includes('The check sometimes returns')&&metrics.text.includes('Imported source'),'Description lost source information');
   check(!metrics.issueLooseText.length,'Issue tab rendered stray text '+JSON.stringify(metrics.issueLooseText));
   if(view==='issue-runs')check(metrics.issueRunLinks.includes('/runs/'+'22222222'.repeat(4)),'Runs tab lost the linked branch run');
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
 check(scope.repos.includes('3 visible')&&scope.requests.includes('/api/runs/hold-stats')===false,'status scope changed with picker');
 await writeFile(client.artifacts+'/pages-metrics.json',JSON.stringify({results,notReady,scope},null,2)+'\n');
 await client.loaded('/runs?upstreams=*','#main');
 await client.evaluate(`theme('auto')`);
 await client.cdp('Emulation.setDeviceMetricsOverride',{width:1280,height:900,deviceScaleFactor:1,mobile:false});
 return {captures:results.length,rows:results.reduce((n,r)=>n+r.rows.length,0),notReady,scope};
}

import {renderedJumpPlaceholder} from './header-labels.mjs';
import {currentFailures} from './current-failures.mjs';
import {ownerRepos} from './owner-repos.mjs';
import {catalogLive} from './catalog-live.mjs';
import {runPageReads,runDurationClock} from './run-page-reads.mjs';
import {writeFile} from 'node:fs/promises';
import {check,deadline} from './cdp.mjs';
import {strayText,cellOverlap,columnAlignment} from './layout-checks.mjs';
import {tallerDraw} from './one-line-rows.mjs';

export async function runViews(client) {
 await runIssueLink(client);
 await currentFailures(client);
 await catalogLive(client);
 await ownerRepos(client);
 const results=[];
 for(const width of [1440,1100,400])for(const theme of ['dark','light']) {
  await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:1000,deviceScaleFactor:1,mobile:false});
  for(const view of ['running','held','failed','passed','all']) {
   await client.loaded('/runs?view='+view,'.runs a.row');
   if(view==='failed') {
    const request=client.requests.findLast(request=>request.path==='/api/runs'),query=new URL(request.url).searchParams;
    check(query.get('latest')==='true'&&query.get('status')==='failed','Failed today must select current failures');
    check(client.requests.some(request=>request.path==='/api/runs/counts'&&new URL(request.url).searchParams.get('latest')==='true'),'current failure counts missing');
   }
   if(view==='held') {
    const request=client.requests.findLast(request=>request.path==='/api/runs'),query=new URL(request.url).searchParams;
    check(query.get('view')==='held'&&!query.has('held'),'Held UI used the operational native-hold selector');
   }
   await client.evaluate(`theme(${JSON.stringify(theme)})`);
   const metrics=await client.evaluate(`(()=>{
    const tabs=[...document.querySelectorAll('[aria-label="Run views"] .ltab')];
    const rows=[...document.querySelectorAll('.runs a.row')];
    return {tabs:tabs.map(tab=>({text:tab.textContent,current:tab.getAttribute('aria-current')})), title:document.querySelector('main > h1')?.textContent,
     rows:rows.map(row=>({held:screen.jumpData.runs.find(run=>run.id===row.dataset.key)?.held,message:row.querySelector(".message")?.textContent,height:row.getBoundingClientRect().height,overflow:row.scrollWidth>row.clientWidth})),
     side:[...document.querySelectorAll('.run-side > .ms-row')].map(row=>({repo:row.dataset.repo,count:Number(row.querySelector('.ms-count').textContent),expected:screen.jumpData.runs.filter(run=>run.repo===row.dataset.repo).length})),
     jump:document.querySelector('#header-jump input').placeholder,overflow:document.documentElement.scrollWidth>innerWidth};
   })()`);
   check(!metrics.title&&!metrics.overflow&&metrics.rows.length&&metrics.rows.every(row=>row.height===37&&!row.overflow),'Runs rows/frame invalid '+JSON.stringify({width,theme,view,metrics}));
   check(metrics.rows.every(row=>row.message.startsWith('held for a fix')===!!row.held)&&(view!=='held'||metrics.rows.every(row=>row.held)),'held run message missing in '+view+' '+JSON.stringify(metrics.rows));
   await tallerDraw(client,{width,theme,view});
   check(metrics.tabs.map(tab=>tab.text.replace(/[0-9,]+$/,'')).join('|')==='All runs|Running|Held for a fix|Failed today|Passed today','Runs tabs missing '+JSON.stringify(metrics));
   const hint='Jump to a repository, branch or run',middle='Jump to a run',jump=await renderedJumpPlaceholder(client,hint,middle);
   const expected=jump.fullWidth<=jump.content?hint:jump.middleWidth<=jump.content?middle:jump.shortWidth<=jump.content?'Jump':'';
   check(metrics.tabs.filter(tab=>tab.current==='page').length===1&&metrics.jump===expected&&(!jump.text||jump.width<=jump.renderedWidth),'Runs selection/jump missing '+JSON.stringify({metrics,expected,jump}));
   check(metrics.side.every(row=>row.count===row.expected),'picker count differs from current view '+JSON.stringify({view,side:metrics.side}));
   if(width===1440)check(metrics.side.length>0,'repository membership missing');
   await strayText(client,{width,theme,view});
   await cellOverlap(client,{width,theme,view});
   await columnAlignment(client,{width,theme,view});
   const shot=await captureView(client);
   await writeFile(`${client.artifacts}/runs-${view}-${width}-${theme}.png`,Buffer.from(shot.data,'base64'));
   results.push({width,theme,view,...metrics});
  }
  for(const view of ['failed','running','all']) {
   await client.loaded('/runs/22222222?view='+view,'.run-identity');
   await client.evaluate(`theme(${JSON.stringify(theme)})`);
   if(view!=='running')check(await client.evaluate(`!!document.querySelector('.steps a.row + .log')`),'inline log pane missing');
   if(view!=='running')await deadline('inline log tail',()=>client.evaluate(`new Promise(resolve=>{const test=()=>{if(document.querySelector('.terminal pre')?.textContent){observer.disconnect();resolve();}};const observer=new MutationObserver(test);observer.observe(document,{subtree:true,childList:true});test();})`));
   const metrics=await client.evaluate(`({overflow:document.documentElement.scrollWidth>innerWidth,identity:document.querySelector('.run-identity').textContent,
    facts:document.querySelector('[aria-label="This run"]').textContent,steps:[...document.querySelectorAll('.steps a.row')].map(row=>({name:row.dataset.key,height:row.getBoundingClientRect().height})),
    inline:!!document.querySelector('.steps a.row + .log'),tail:document.querySelector('.terminal pre')?.textContent,
    requests:uiFetches.filter(request=>request.path.endsWith('/logs')).length})`);
   check(!metrics.overflow&&metrics.identity.includes('api')&&metrics.identity.includes('fix-login')&&metrics.identity.includes('failed'),'Run identity/frame invalid '+JSON.stringify({width,theme,view,metrics}));
   check(['This run','Trigger','Commit','Started','Duration','Runner','Rerun','Rerun and hold failed step'].every(word=>metrics.facts.includes(word)),'Run facts/actions missing '+JSON.stringify(metrics));
   check(metrics.steps.every(row=>row.height===37),'step row wrapped '+JSON.stringify(metrics));
   await tallerDraw(client,{width,theme,run:view});
   await strayText(client,{width,theme,run:view});
   await cellOverlap(client,{width,theme,run:view});
   if(view==='failed')check(metrics.steps.length===1&&metrics.steps[0].name==='x-test'&&metrics.inline&&metrics.tail,'Failed step/log not inline '+JSON.stringify(metrics));
   if(view==='all')check(metrics.steps.length===4&&metrics.inline,'All steps lost plan order or log');
   const shot=await captureView(client);
   await writeFile(`${client.artifacts}/run-${view}-${width}-${theme}.png`,Buffer.from(shot.data,'base64'));
   results.push({width,theme,view,...metrics});
  }
 }
 await client.loaded('/runs','.runs a.row');
 const metadata=await client.evaluate(`(async()=>{const original=fetch;window.fetch=async(path,options)=>{const response=await original(path,options);if(!String(path).startsWith('/api/runs?'))return response;const page=await response.json();page.runs=page.runs.slice(0,1);return new Response(JSON.stringify(page));};try{await screen.read();return {rows:document.querySelectorAll('.runs a.row').length,count:document.querySelector('.ltab.running b').textContent,repos:document.querySelectorAll('.run-side > .ms-row').length};}finally{window.fetch=original;}})()`);
 check(metadata.rows===1&&metadata.count==='2'&&metadata.repos===4,'whole-view metadata came from one page '+JSON.stringify(metadata));
 // A refused list read leaves the last whole paint: new counts never go over old rows.
 await client.loaded('/runs?view=all','.runs a.row');
 const refused=await client.evaluate(`(async()=>{
  const original=fetch,paint=()=>({tabs:[...document.querySelectorAll('[aria-label="Run views"] .ltab')].map(tab=>tab.textContent),rows:document.querySelectorAll('.runs a.row').length,side:document.querySelector('.run-side').textContent});
  await screen.reading;const before=paint();
  window.fetch=async(path,options)=>{
   const url=new URL(path,location.href);
   if(url.pathname==='/api/runs')return new Response(JSON.stringify({reason:'run list refused',remedy:'Try again.'}),{status:409,headers:{'Content-Type':'application/json'}});
   const response=await original(path,options);if(url.pathname!=='/api/runs/counts')return response;
   const data=await response.json();data.passed+=7;return new Response(JSON.stringify(data));
  };
  try {await refresh(screen);} finally {window.fetch=original;}
  return {before,after:paint(),notice:document.querySelector('#notice').textContent};
 })()`);
 check(JSON.stringify(refused.before)===JSON.stringify(refused.after)&&refused.notice.includes('run list refused'),'Runs half-painted after a refused list read '+JSON.stringify(refused));
 await client.loaded('/runs/22222222','.steps a.row');
 const rerun=await client.evaluate(`(async()=>{const original=fetch,calls=[];window.fetch=(path,options)=>{if(path==='/mcp'&&JSON.parse(options.body).params.name==='run_rerun')calls.push(JSON.parse(options.body).params.arguments);return original(path,options);};try{[...document.querySelectorAll('main button')].find(button=>button.textContent==='Rerun and hold failed step').click();await new Promise(resolve=>{const test=()=>{if(location.pathname.startsWith('/runs/55555555'))resolve();else requestAnimationFrame(test);};test();});return calls;}finally{window.fetch=original;}})()`);
 check(rerun.length===1&&rerun[0].assist===true&&rerun[0].id.startsWith('22222222'),'assisted rerun did not submit one typed request '+JSON.stringify(rerun));
 await client.loaded('/runs/22222222','.steps a.row');
 check(await client.evaluate(`document.querySelector('[aria-label="Step views"] [aria-current="page"]').textContent.startsWith('Failed')`),'Failed is not the default');
 // A run watched on its default Running tab ends: the page moves to the tab that shows its steps. A tab the reader chose stays, with its own empty text.
 const watched=await client.evaluate(`(async()=>{
  const original=fetch;let scene='running';
  window.fetch=async(path,options)=>{
   const response=await original(path,options),url=new URL(path,location.href);
   if(url.pathname!=='/api/runs/22222222')return response;
   const run=await response.json(),template=run.steps[0],statuses=['passed','passed','passed',scene==='running'?'running':'passed'];
   let steps=statuses.map((status,i)=>({...template,plan_path:'watch-'+i,name:'watch '+i,status}));
   Object.assign(run,{status:scene,failed:0,running:scene==='running'?1:0,passed:statuses.filter(status=>status==='passed').length,step_count:4,steps_planned_exact:true});
   const view=url.searchParams.get('view'),pick=view==='steps'?(run.running?'running':'all'):view;
   if(pick==='failed'||pick==='running')steps=steps.filter(step=>step.status===pick);
   run.steps=steps;delete run.next_step_offset;
   return new Response(JSON.stringify(run));
  };
  const state=()=>({tab:document.querySelector('[aria-label="Step views"] [aria-current="page"]')?.textContent,rows:document.querySelectorAll('.steps a.row').length,empty:document.querySelector('.steps .empty')?.textContent||''});
  try {
   history.replaceState(null,'','/runs/22222222');await route();const during=state();
   scene='passed';await screen.read();const after=state();
   history.replaceState(null,'','/runs/22222222?view=running');await route();
   return {during,after,chosen:state()};
  } finally {window.fetch=original;}
 })()`);
 check(watched.during.tab.startsWith('Running')&&watched.during.rows===1&&watched.after.tab.startsWith('All steps')&&watched.after.rows===4&&!watched.after.empty
  &&watched.chosen.tab.startsWith('Running')&&watched.chosen.rows===0&&watched.chosen.empty==='No step is running.','finished run kept an empty default tab '+JSON.stringify(watched));
 await client.loaded('/runs','.runs a.row');
 const behavior=await client.evaluate(`(async()=>{
  const original=fetch;let ended=false;
  window.fetch=async(path,options)=>{
   const response=await original(path,options),url=new URL(path,location.href);
   if(url.pathname==='/api/runs/counts'&&ended){const data=await response.json();data.queued=0;data.running=0;for(const group of data.repositories||[]){group.counts.queued=0;group.counts.running=0;}return new Response(JSON.stringify(data));}
   if(url.pathname==='/api/runs'&&ended&&url.searchParams.get('view')==='running'){const page=await response.json();page.runs=[];return new Response(JSON.stringify(page));}
   return response;
  };
  const state=()=>({tab:document.querySelector('[aria-label="Run views"] [aria-current="page"]').textContent,url:location.search,rows:document.querySelectorAll('.runs a.row').length,empty:document.querySelector('.runs .empty')?.textContent});
  try {const before=state();ended=true;await screen.read();const after=state();await route();return {before,after,reloaded:state()};}finally{window.fetch=original;}
 })()`);
 check(behavior.before.tab.startsWith('Running')&&new URLSearchParams(behavior.before.url).get('view')==='running'&&behavior.after.tab.startsWith('Running')&&behavior.after.rows===0&&behavior.after.empty&&behavior.reloaded.tab.startsWith('Running')&&behavior.reloaded.empty===behavior.after.empty,'runs landing tab moved during live refresh '+JSON.stringify(behavior));
 // The live wait starts right after the list read, with no serial read in between, so no update is missed during the initial load.
 await client.loaded('/runs?view=all','.runs a.row');
 const liveStart=await deadline('runs live wait',()=>client.evaluate(`new Promise(resolve=>{const test=()=>{const paths=uiFetches.map(request=>request.path),at=paths.indexOf('/api/events/wait');if(at<0)return setTimeout(test,5);resolve({before:paths[at-1],paths});};test();})`));
 check(liveStart.before==='/api/runs','runs live wait starts after a serial read '+JSON.stringify(liveStart));
 const reads=await runPageReads(client),clock=await runDurationClock(client);
 return {results,behavior,watched,refused,reads,clock,liveStart};
}

async function captureView(client) {
 const {cssContentSize}=await client.cdp('Page.getLayoutMetrics');
 const width=await client.evaluate('innerWidth');
 return client.cdp('Page.captureScreenshot',{format:'png',captureBeyondViewport:true,clip:{x:0,y:0,width,height:Math.ceil(cssContentSize.height),scale:1}});
}

async function runIssueLink(client) {
 const injected=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:`const issueRunFetch=fetch;window.fetch=async(path,options)=>{const response=await issueRunFetch(path,options);if(new URL(path,location.href).pathname!=='/api/runs/22222222')return response;const run=await response.json();run.issues=[{id:42,title:'Flaky test in pkg/check'}];return new Response(JSON.stringify(run));};`});
 try {
  await client.loaded('/runs/22222222','.run-fact');
  const link=await client.evaluate(`(()=>{const link=document.querySelector('.run-side a[href^="/issues/42"]');const text=link?.textContent;if(link)link.click();return text;})()`);
  check(link==='#42 Flaky test in pkg/check','run has no link to its issue '+JSON.stringify(link));
  await deadline('run to issue',()=>client.evaluate(`new Promise(resolve=>{const test=()=>{if(document.querySelector('.issue-head h1')?.textContent==='#42 Flaky test in pkg/check')resolve();else requestAnimationFrame(test);};test();})`));
 } finally {await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injected.identifier});}
}

import {check,deadline} from './cdp.mjs';
import {observeWebPage,waitForWebPage} from './web-protection-fixture.mjs';

export async function issuesFollowup(client) {
 // CI shards share one browser: stop the previous lane's page and count from here.
 await client.evaluate('screen?.controller?.abort()');
 const mark=client.requests.length,catalogReads=()=>client.requests.slice(mark).filter(request=>request.path==='/api/repos'&&new URL(request.url).searchParams.has('names_only')).length;
 await client.loaded('/issues','#q');
 await client.evaluate('screen.reading');
 await deadline('catalog discovery from issues',()=>client.evaluate(`new Promise(resolve=>{
  const ready=()=>document.querySelector('#upstream-options input')?resolve():requestAnimationFrame(ready);
  ready();
 })`));
 const before=catalogReads();
 await client.evaluate(`(async()=>{await navigate('/repos');await screen.reading;await navigate('/issues');await screen.reading;})()`);
 const after=catalogReads();
 check(before===1&&after===1,'list navigation reuses a discovered upstream catalog '+JSON.stringify({before,after}));
 return {before,after,slow:await slowIssueReads(client),refused:await refusedCatalog(client)};
}

// The upstream names are a side read: while the server refuses them, the list stays as it is.
async function refusedCatalog(client) {
 const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:`{
  const native=window.fetch;window.catalogReads=0;window.listReads=0;
  window.fetch=async (path,options)=>{
   const url=new URL(path,location.href);
   if(url.pathname==='/api/issues')window.listReads++;
   if(url.pathname==='/api/repos'&&url.searchParams.has('names_only')&&++window.catalogReads<3)
    return new Response('{"reason":"Server is starting."}',{status:503,headers:{'Content-Type':'application/json','Retry-After':'1'}});
   return native(path,options);
  };
 }`});
 try {
  await client.loaded('/issues?q=is:open+pri:high,medium','.issues-table a.row');
  await client.evaluate('window.firstIssueRow=document.querySelector(".issues-table a.row"); true');
  await waitForWebPage(client,'upstream names after two refusals','!!document.querySelector("#upstream-options input")');
  const facts=await client.evaluate('({catalog:catalogReads,list:listReads,kept:firstIssueRow.isConnected})');
  check(facts.kept&&facts.catalog===3&&facts.list===1,'a refused side read must leave the list alone '+JSON.stringify(facts));
  return facts;
 } finally {await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});}
}

async function slowIssueReads(client) {
 const events=await observeWebPage(client);
 const slow=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:`{
  const native=window.fetch, reads=window.issueReads=[];
  let releaseCatalog;
  const catalogGate=new Promise(resolve=>{releaseCatalog=resolve;});
  window.releaseIssueCatalog=releaseCatalog;
  window.fetch=async (path,options)=>{
   const url=new URL(path,location.href);
   const name=url.pathname==='/api/issues'?'issues':url.pathname==='/api/repos'&&url.searchParams.has('names_only')?'catalog':null;
   if(!name)return native(path,options);
   reads.push(name+' start');
   const [response]=await Promise.all([native(path,options),new Promise(resolve=>setTimeout(resolve,2500))]);
   if(name==='catalog')await catalogGate;
   reads.push(name+' end');
   return response;
  };
 }`});
 const results=[];
 try {
  for(const width of [390,1280,1480])for(const palette of ['light','dark']) {
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:844,deviceScaleFactor:1,mobile:false});
   await client.cdp('Network.setCacheDisabled',{cacheDisabled:true});
   await client.loaded('/issues?q=is:open+pri:high,medium','#q');
   await client.evaluate(`theme(${JSON.stringify(palette)})`);
   await waitForWebPage(client,'rows and event subscription before catalog completion',
    '!!document.querySelector(".issues-table a.row") && !!webEvents.send');
   const first=await client.evaluate(`(()=>{
    const list=()=>[...document.querySelectorAll('.issues-table a.row')];
    const geometry=rows=>rows.map(row=>row.getBoundingClientRect().toJSON());
    const rows=list(), bounds=geometry(rows);
    window.sameIssueRows=()=>JSON.stringify(geometry(list()))===JSON.stringify(bounds)&&list().every((row,index)=>row===rows[index]);
    return {reads:[...issueReads],count:rows.length,rail:document.querySelector('.issues-rail .msr')?.checkVisibility(),
     tab:document.querySelector('.tab[aria-current=page] .cnt').textContent};
   })()`);
   check(first.reads.join(',')==='issues start,catalog start,issues end',
    'independent issue reads must overlap and rows must paint before catalog completion '+JSON.stringify({width,palette,first}));
   check(first.rail&&/^\d/.test(first.tab),'the workspace response must paint the milestone rail and counts with the rows');
   await client.evaluate('releaseIssueCatalog()');
   await waitForWebPage(client,'upstream options from catalog','!!document.querySelector("#upstream-options input")');
   const last=await client.evaluate('({reads:issueReads,sameRows:sameIssueRows()})');
   check(last.sameRows&&last.reads.join(',')==='issues start,catalog start,issues end,catalog end',
    'catalog arrival must keep every row in place and use two data reads '+JSON.stringify({width,palette,last}));
   results.push({width,palette,rows:first.count,reads:last.reads,sameRows:last.sameRows});
  }
  return results;
 } finally {
  await client.evaluate('window.releaseIssueCatalog?.(); theme("dark")');
  await client.cdp('Network.setCacheDisabled',{cacheDisabled:false});
  await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:slow.identifier});
  await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:events.identifier});
  await client.cdp('Emulation.clearDeviceMetricsOverride');
 }
}

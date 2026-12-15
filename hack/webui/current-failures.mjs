import {check} from './cdp.mjs';

// Historical failures deliberately outnumber current failures. The sidebar,
// tab and list must agree, including with a selected repository.
export async function currentFailures(client) {
 const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:`
  const failureFetch=fetch;
  window.fetch=async(path,options)=>{
   const response=await failureFetch(path,options),url=new URL(path,location.href);
   if(url.pathname==='/api/runs'&&url.searchParams.get('latest')==='true'){const page=await response.json();page.runs[0].ref='refs/tags/v1';return new Response(JSON.stringify(page));}
   if(url.pathname!=='/api/runs/counts')return response;
   const data=await response.json();
   if(url.searchParams.has('held'))return new Response(JSON.stringify(data));
   const latest=url.searchParams.get('latest')==='true',failed=latest?1:59;
   data.failed=failed;
   for(const group of data.views?.failed||[])group.counts.failed=group.repo==='origin/team/api'?1:0;
   for(const group of data.repositories||[])group.counts.failed=group.repo==='origin/team/api'?failed:0;
   return new Response(JSON.stringify(data));
  };`});
 const results=[];
 try {
  for(const scope of ['', '&repos=api']) {
   await client.loaded('/runs?view=failed'+scope,'.runs a.row');
   const value=await client.evaluate(`({tab:Number(main.querySelector('.ltab.failed b').textContent),side:[...main.querySelectorAll('.run-side .ms-count')].reduce((n,cell)=>n+(Number(cell.textContent)||0),0),rows:main.querySelectorAll('.runs a.row').length,ref:main.querySelector('.runs a.row .ref')?.textContent})`);
   check(value.tab===1&&value.side===value.tab&&value.rows===1&&value.ref==='tag v1','current failure counts disagree '+JSON.stringify(value));
   results.push(value);
  }
  await client.loaded('/status','.server-facts');
  const server=await client.evaluate(`([...main.querySelectorAll('.server-facts .page-fact')].find(row=>row.textContent.includes('Runs today'))||main.querySelector('.server-facts')).textContent`);
  check(server.includes('1 failed'),'Server failure count lost current release tag '+server);
 } finally {await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});}
 // A deleted-only repository still has history. Keep that fact legible on
 // one line in both palettes, including a narrow phone.
 await client.loaded('/repos','.repos a.row');
 for(const width of [1440,360])for(const palette of ['light','dark']) {
  await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:1000,deviceScaleFactor:1,mobile:false});
  const value=await client.evaluate(`(async()=>{
   const original=fetch;
   window.fetch=async(path,options)=>{
    const response=await original(path,options),url=new URL(path,location.href);
    if(url.pathname!=='/api/repos')return response;
    const data=await response.json(),repo=data.repositories.find(repo=>repo.recent_runs?.length);
    data.repositories=[{...repo,branch_count:1,display_reason:'no default branch run',latest_run:null,recent_runs:Array.from({length:20},(_,i)=>({...repo.recent_runs[0],id:'deleted-'+i}))}];
    return new Response(JSON.stringify(data));
   };
   try {theme(${JSON.stringify(palette)});await screen.read();const row=main.querySelector('.repos a.row');return {latest:row.querySelector('.latest').textContent,why:row.querySelector('.repo-why').textContent,bars:row.querySelectorAll('.bar').length,height:row.getBoundingClientRect().height,overflow:document.documentElement.scrollWidth>innerWidth};}
   finally {window.fetch=original;}
  })()`);
  check(value.latest==='no default branch run'&&value.why===value.latest&&value.bars===20&&value.height===37&&!value.overflow,'deleted history row disagrees or wraps '+JSON.stringify({width,palette,value}));
  results.push(value);
 }
 return results;
}

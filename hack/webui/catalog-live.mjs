import {writeFile} from 'node:fs/promises';
import {check,deadline} from './cdp.mjs';

// Review F5 reproduction: events_wait -> live() -> refresh(), with the native
// example server and a repository that acquires its first run after first paint.
export async function catalogLive(client) {
 const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:`
  const catalogFetch=fetch,reply=value=>new Response(JSON.stringify(value));
  window.catalogState={added:[],events:[],cursor:0,next:null,reads:[],mode:'ok'};
  window.fetch=async(path,options={})=>{
   const url=new URL(path,location.href),s=catalogState;
   if(url.pathname==='/api/events/wait')return new Promise((resolve,reject)=>{
    const abort=()=>{if(s.next===send)s.next=null;reject(new DOMException('Aborted','AbortError'));};
    const send=()=>{if(!s.events.length)return;s.next=null;options.signal.removeEventListener('abort',abort);resolve(reply({events:s.events.splice(0),next_after_id:s.cursor}));};
    s.next=send;options.signal.addEventListener('abort',abort,{once:true});send();
   });
   if(['/api/repos','/api/runs','/api/runs/counts'].includes(url.pathname)){
    s.reads.push(String(path));
    if(url.pathname==='/api/repos'&&s.mode==='fail')return new Response(JSON.stringify({reason:'discovery temporarily unavailable',remedy:'Reload the page.'}),{status:503});
    const page=await(await catalogFetch(path,options)).json();
    if(url.pathname==='/api/repos'){
     page.repositories.push({repo:'origin/team/zero-runs'});
     if(s.mode!=='omit')for(const repo of s.added)page.repositories.push({repo});
    }
    for(const [index,repo] of s.added.entries()){
     if(url.pathname==='/api/runs/counts'&&!url.searchParams.has('held')){page.total++;page.passed++;page.repositories.push({repo,counts:{passed:1}});}
     if(url.pathname==='/api/runs'&&!url.searchParams.has('repos')&&!url.searchParams.has('repo'))page.runs.push({...page.runs[0],repo,id:'new-run-'+index,status:'passed',display_reason:''});
    }
    return reply(page);
   }
   return catalogFetch(path,options);
  };`});
 const settled=()=>deadline('catalog live subscription',()=>client.evaluate(`new Promise(resolve=>{const test=()=>{if(catalogState.next&&!screen.reading)resolve();else requestAnimationFrame(test);};test();})`));
 const snapshot=()=>client.evaluate(`({runs:screen.jumpData.runs.map(r=>r.repo),picker:[...main.querySelectorAll('.repo-toggle')].map(n=>n.dataset.repo),jump:jumpRepos.map(r=>r.repo),pressed:[...main.querySelectorAll('.repo-toggle[aria-pressed="true"]')].map(n=>n.dataset.repo),chips:[...main.querySelectorAll('.repo-chip')].map(n=>n.getAttribute('aria-label')),url:location.search,side:main.querySelector('.run-side').textContent,tabs:main.querySelector('[aria-label="Run views"]').textContent,calls:catalogState.reads,notice:notice.textContent})`);
 const emit=async(repo,{add=false,mode='ok'}={})=>{
  await settled();
  await client.evaluate(`(()=>{const s=catalogState;s.reads=[];s.mode=${JSON.stringify(mode)};if(${add})s.added.push(${JSON.stringify(repo)});s.events.push({id:++s.cursor,kind:'run.finished',repo:${JSON.stringify(repo)},run_id:'new-run-0'});s.next();})()`);
  await settled();return snapshot();
 };
 const reads=(result,catalog,runs=1,selected='')=>{
  const repos=result.calls.filter(path=>path.startsWith('/api/repos?')).map(path=>new URL(path,client.origin)),facts=repos.filter(url=>url.searchParams.has('repo')),names=repos.filter(url=>url.searchParams.get('names_only')==='true');
  check(result.calls.length===4+runs+catalog+Number(!!selected)&&repos.length===catalog+Number(!!selected),'unexpected live catalog reads '+JSON.stringify(result));
  check(names.length===catalog&&names.every(url=>url.pathname+url.search==='/api/repos?names_only=true&archived=include'),'catalog refresh must read names only '+JSON.stringify(result.calls));
  check(facts.length===Number(!!selected)&&facts.every(url=>url.searchParams.get('repo')===selected&&url.searchParams.get('archived')==='include'&&!url.searchParams.has('names_only')&&!url.searchParams.has('recent_runs')),'attention home must read only current canonical repository facts '+JSON.stringify(result.calls));
 };
 const results=[];
 try {
  await client.cdp('Emulation.setDeviceMetricsOverride',{width:1440,height:1000,deviceScaleFactor:1,mobile:false});
  for(const selection of ['', '&repos=api']) {
   await client.loaded('/runs?view=all'+selection,'.runs a.row');await settled();
   const before=await snapshot(),repo='origin/team/new-repo';
   check(before.picker.includes('origin/team/zero-runs'),'picker lost repository with zero runs');
   const added=await emit(repo,{add:true});
   if(!selection)check(added.runs.includes(repo),'new run did not arrive live');
   check(added.picker.includes(repo),'live run is visible but its repository is missing from the picker');reads(added,1,1,selection?'origin/team/api':'');
   check(added.jump.includes(repo),'refreshed catalog did not reach the shared jump picker');
   if(selection)check(added.pressed.join()==='origin/team/api'&&added.chips.join()==='Remove origin/team/api'&&added.url===before.url&&added.runs.every(name=>name==='origin/team/api'),'catalog refresh changed selected repository '+JSON.stringify(added));
   const repeated=await emit(repo);reads(repeated,0,1,selection?'origin/team/api':'');
   const second=await emit('origin/team/another-repo',{add:true});reads(second,1,1,selection?'origin/team/api':'');
   check(second.picker.includes('origin/team/another-repo'),'later repository did not refresh discovery');
   results.push({selection,before,added,repeated,second});
  }
  for(const mode of ['fail','omit']) {
   await client.loaded('/runs?view=all','.runs a.row');await settled();const before=await snapshot();
   const repo='origin/team/new-repo',first=await emit(repo,{add:true,mode});reads(first,1,mode==='fail'?0:1);
   if(mode==='fail')check(first.runs.join()===before.runs.join()&&first.tabs===before.tabs&&first.side===before.side,'failed catalog read replaced the last whole paint '+JSON.stringify(first));
   const repeated=[];
   for(let i=0;i<3;i++){const result=await emit(repo,{mode});reads(result,0);repeated.push(result);}
   const recovered=await emit('origin/team/another-repo',{add:true});reads(recovered,1);
   check(recovered.picker.includes(repo)&&recovered.picker.includes('origin/team/another-repo'),'next new repository did not recover discovery');
   results.push({mode,first,repeated,recovered});
  }
  await writeFile(client.artifacts+'/catalog-live.json',JSON.stringify(results,null,2)+'\n');
  const shot=await client.cdp('Page.captureScreenshot',{format:'png'});
  await writeFile(client.artifacts+'/catalog-live.png',Buffer.from(shot.data,'base64'));
  return results;
 } finally {
  await client.evaluate('screen.controller.abort()');
  await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});
 }
}

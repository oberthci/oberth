import {writeFile} from 'node:fs/promises';
import {check} from './cdp.mjs';

// Exercise the real screens and served styles with names beyond their columns.
// This also catches nested secondary lines: nowrap on the outer row is insufficient.
export async function listRows(client) {
 await client.loaded('/runs','#main');
 const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:`
  const listFetch=fetch, longRepo='upstream-'.repeat(5)+'/team/'+'r'.repeat(60), longRef='refs/heads/'+'branch-'.repeat(16);
  window.fetch=async(path,options)=>{
   const response=await listFetch(path,options), route=new URL(path,location.href).pathname;
   if(!['/api/repos','/api/runs','/api/issues','/api/status'].includes(route)||!response.ok)return response;
   const page=await response.json();
   if(route==='/api/repos')page.repositories.forEach((repo,index)=>{
    repo.repo=longRepo.slice(0,-1)+index;repo.default_branch=longRef;
    repo.ssh_identity={source:index%2?'repository':'upstream',fingerprint:'SHA256:'+'k'.repeat(43)};
    if(repo.latest_run)repo.latest_run.ref=longRef;
   });
   if(route==='/api/runs')page.runs.forEach((run,index)=>{run.repo=longRepo;run.ref=longRef;run.display_reason=index%2?'R'.repeat(40):'';});
   if(route==='/api/issues')page.issues.forEach(issue=>{
    issue.repo=longRepo;issue.title='Long issue title '.repeat(12);
    if(issue.lock)issue.lock.owner='owner-'.repeat(16);
   });
   if(route==='/api/status'&&page.settings?.length)page.settings[0].value='long-value-'.repeat(16);
   return new Response(JSON.stringify(page),{status:response.status,headers:response.headers});
  };`});
 const results=[];
 try {
  for(const width of [1280,1440,1920,1024,760,600,360])for(const theme of ['light','dark','mono','color']) {
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false});
   await client.evaluate(`localStorage.setItem('oberth.theme',${JSON.stringify(theme)})`);
   for(const [path,selector] of [['/repos','.repos a.row'],['/runs','.runs a.row'],['/issues','.issues a.row'],['/status','.setting-row']]) {
    await client.loaded(path,selector);
    if(width===1280&&theme==='light'&&path==='/repos') {
     const shot=await client.cdp('Page.captureScreenshot',{format:'png'});
     await writeFile(client.artifacts+'/repositories-long.png',Buffer.from(shot.data,'base64'));
    }
    const metrics=await client.evaluate(`(()=>{
     const visible=node=>node.checkVisibility();
     return {overflow:document.documentElement.scrollWidth>innerWidth,rows:[...document.querySelectorAll(${JSON.stringify(selector)})].map(row=>{
      const style=getComputedStyle(row),height=row.getBoundingClientRect().height, inset=node=>{const s=getComputedStyle(node);return parseFloat(s.paddingTop)+parseFloat(s.paddingBottom)+parseFloat(s.borderTopWidth)+parseFloat(s.borderBottomWidth);};
      return {text:row.textContent,height,line:parseFloat(style.lineHeight),content:height-inset(row)-(row.matches('.setting-row')?inset(row.firstElementChild):0),
       cells:[...row.children].filter(visible).map(cell=>({text:cell.textContent,space:getComputedStyle(cell).whiteSpace,height:cell.getBoundingClientRect().height-inset(cell)})),
       names:[...row.querySelectorAll('.repo,.ref,.repo-name,.branch,.latest-ref,.title,.place,.lock-owner')].filter(visible).map(cell=>({text:cell.textContent,title:cell.title,cut:cell.scrollWidth>cell.clientWidth,overflow:getComputedStyle(cell).textOverflow})),
       facts:[...row.querySelectorAll('.state,.message')].filter(visible).map(cell=>({text:cell.textContent,whole:cell.scrollWidth<=cell.clientWidth+1,overflow:getComputedStyle(cell).textOverflow}))};
     })};
    })()`);
    const context=JSON.stringify({width,theme,path,...metrics});
    check(metrics.rows.length>0&&!metrics.overflow,'list fixture missing or page overflow '+context);
    check(metrics.rows.every(row=>Math.abs(row.content-row.line)<1&&row.cells.every(cell=>cell.height<=row.line+1&&cell.space==='nowrap')),'list row is not one line '+context);
    check(metrics.rows.every(row=>row.names.every(name=>name.title&&(!name.cut||name.overflow==='ellipsis'))),'list name cut without its full title '+context);
    check(metrics.rows.every(row=>row.facts.every(fact=>fact.whole&&fact.overflow!=='ellipsis')),'status or reason truncated '+context);
    if(path==='/runs')check(metrics.rows.some(row=>row.facts.some(fact=>fact.text==='R'.repeat(40)))&&metrics.rows.every(row=>row.facts.length===2),'40-character reason hidden '+context);
    if(path==='/repos')check(metrics.rows.every(row=>!row.text.includes('SHA256:')),'fingerprint still in repository row '+context);
    results.push({width,theme,path,heights:metrics.rows.map(row=>row.height)});
   }
  }
  return results;
 } finally {
  await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});
  await client.evaluate(`theme('auto')`);
  await client.cdp('Emulation.setDeviceMetricsOverride',{width:1280,height:900,deviceScaleFactor:1,mobile:false});
 }
}

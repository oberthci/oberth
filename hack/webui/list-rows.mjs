import {ruleLayout} from './rule-layout.mjs';
import {writeFile} from 'node:fs/promises';
import {scopedRunRows} from './scoped-run-rows.mjs';
import {check} from './cdp.mjs';
import {widerDraw} from './layout-checks.mjs';
import {classicScrollbar} from './narrow-viewport.mjs';
import {noRowScrollbars,tallerDraw} from './one-line-rows.mjs';
import {wholeDetailValue} from './issue-detail-whole.mjs';

// Long-content disclosure and synthetic font stress stay here. ruleChecks owns
// ordinary row lines, scroll geometry and fingerprint exposure in every theme.
export async function listRows(client) {
 const scoped=await scopedRunRows(client);
 await client.loaded('/runs','#main');
 const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:`
  const listFetch=fetch, longRepo='upstream-'.repeat(5)+'/team/'+'r'.repeat(60), longRef='refs/heads/'+'branch-'.repeat(16);
  window.fetch=async(path,options)=>{
   const url=new URL(path,location.href),route=url.pathname,selected=route==='/api/repos'?url.searchParams.get('repo'):null;
   if(selected)url.searchParams.delete('repo');
   const response=await listFetch(selected?url.pathname+url.search:path,options);
   if(!['/api/repos','/api/runs','/api/issues','/api/status'].includes(route)||!response.ok)return response;
   const page=await response.json();
   if(route==='/api/repos')page.repositories.forEach((repo,index)=>{
    repo.repo=longRepo.slice(0,-1)+index;repo.default_branch=longRef;
    repo.ssh_identity={source:index%2?'repository':'upstream',fingerprint:'SHA256:'+'k'.repeat(43)};
    if(repo.latest_run){repo.latest_run.ref=longRef;if(index%2)repo.latest_run.status='cancelled';}
   });
   if(route==='/api/repos'&&(!url.searchParams.has('names_only')||selected)){
    page.repositories.push({...page.repositories[0],repo:longRepo+'-refused',ssh_identity:{display_reason:'SSH identity refused.',remedy:'Ask an administrator to inspect the repository key.'}});
    page.repositories.push({...page.repositories[0],repo:longRepo+'-long-refusal',ssh_identity:{display_reason:'R'.repeat(40),remedy:'Ask an administrator to inspect the repository key.'}});
   }
   if(selected)page.repositories=page.repositories.filter(repo=>repo.repo===selected);
   // Ordinary maximum-length reasons; scopedRunRows and runReview separately stress held messages.
   if(route==='/api/runs')page.runs.forEach((run,index)=>{run.held=false;run.repo=longRepo;run.ref=longRef;run.selected_file=index%2?'.oberth/release-pipeline.yaml':'';run.assist_count=index%2?3:0;run.display_reason=index%2?'R'.repeat(40):'';});
   if(route==='/api/issues')page.issues.forEach(issue=>{
    issue.repo=longRepo;issue.title='Long issue title '.repeat(12);
    if(issue.lock)issue.lock.owner='owner-'.repeat(16);
   });
   if(route==='/api/status'&&page.settings?.length)page.settings[0].value='long-value-'.repeat(16);
   return new Response(JSON.stringify(page),{status:response.status,headers:response.headers});
  };`});
 const results=[...scoped];
 try {
  for(const width of [1280,1440,1920,1279,1024,900,899,760,600,500,499,400,399,375,360,320])for(const theme of ['dark','light']) {
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false});
   await client.evaluate(`localStorage.setItem('oberth.theme',${JSON.stringify(theme)})`);
   for(const [path,selector] of [['/repos','.repos a.row'],['/runs','.runs a.row'],['/issues','.issues a.row'],['/status','.setting-row']]) {
    await client.loaded(path,selector);
    if(path==='/runs'&&width<=400)await classicScrollbar(client,17);
    // Measure after ResizeObserver has fitted the header for this layout.
    await client.evaluate('document.fonts.ready.then(()=>new Promise(r=>requestAnimationFrame(()=>requestAnimationFrame(r))))');
    await noRowScrollbars(client,{width,theme,path});
    await tallerDraw(client,{width,theme,path});
    if(width===1280&&theme==='light'&&['/repos','/runs'].includes(path)) {
     const shot=await client.cdp('Page.captureScreenshot',{format:'png'});
     await writeFile(client.artifacts+(path==='/repos'?'/repositories-long.png':'/runs-workflow-reason.png'),Buffer.from(shot.data,'base64'));
    }
    const metrics=await client.evaluate(`(()=>{
     const visible=node=>node.checkVisibility();
     const whole=node=>{
      const box=node.getBoundingClientRect(),cell=node.closest('.message,.repo-cell,.latest')?.getBoundingClientRect()||box,range=document.createRange();range.selectNodeContents(node);
      return node.checkVisibility()&&getComputedStyle(node).textOverflow!=='ellipsis'&&[...range.getClientRects()].filter(rect=>rect.width).every(rect=>rect.left>=Math.max(box.left,cell.left)-.5&&rect.right<=Math.min(box.right,cell.right)+.5);
     };
     return {overflow:document.documentElement.scrollWidth>innerWidth,tableOverflow:document.querySelector('.runs,.repos')?.scrollWidth>document.querySelector('.runs,.repos')?.clientWidth,rows:[...document.querySelectorAll(${JSON.stringify(selector)})].map(row=>{
      const style=getComputedStyle(row),height=row.getBoundingClientRect().height, inset=node=>{const s=getComputedStyle(node);return parseFloat(s.paddingTop)+parseFloat(s.paddingBottom)+parseFloat(s.borderTopWidth)+parseFloat(s.borderBottomWidth);};
      return {key:row.dataset.key,reason:row.querySelector('.repo-why')?.textContent,text:row.textContent,height,line:parseFloat(style.lineHeight),content:height-inset(row)-(row.matches('.setting-row')?inset(row.firstElementChild):0),
       cells:[...row.children].filter(visible).map(cell=>({text:cell.textContent,space:getComputedStyle(cell).whiteSpace,height:cell.getBoundingClientRect().height-inset(cell)})),
       names:[...row.querySelectorAll('.repo,.ref,.repo-name,.branch,.title,.place,.lock-owner')].filter(visible).map(cell=>({text:cell.textContent,title:cell.title,width:cell.clientWidth,min:parseFloat(getComputedStyle(cell).fontSize)*2.4,cut:cell.scrollWidth>cell.clientWidth,overflow:getComputedStyle(cell).textOverflow})),
       prefix:row.querySelector('.message-prefix')&&{text:row.querySelector('.message-prefix').textContent,title:row.querySelector('.message-prefix').title,width:row.querySelector('.message-prefix').clientWidth,overflow:getComputedStyle(row.querySelector('.message-prefix')).textOverflow},
       assist:row.querySelector('.message-assist')&&{text:row.querySelector('.message-assist').textContent,shown:visible(row.querySelector('.message-assist')),whole:whole(row.querySelector('.message-assist'))},
       attributes:[row,...row.querySelectorAll('[title],[aria-label]')].flatMap(node=>[node.title,node.getAttribute('aria-label')]).filter(Boolean),
       identity:row.querySelector('.key-source')&&{label:row.querySelector('.key-source').getAttribute('aria-label'),text:row.querySelector('.key-source').textContent,title:row.querySelector('.key-source').title,legend:row.querySelector('.key-source [title]')?.title},
       facts:[...row.querySelectorAll('.state,.message-reason,.key-reason,.repo-why')].filter(node=>visible(node)&&getComputedStyle(node).fontSize!=='0px').map(cell=>({text:cell.textContent,title:cell.title,whole:whole(cell),repositoryReason:cell.matches('.repo-why'),phoneReason:innerWidth<500&&cell.matches('.repo-why')&&cell.checkVisibility()&&cell.clientWidth>0,overflow:getComputedStyle(cell).textOverflow}))};
     })};
    })()`);
    if(['light','dark'].includes(theme))await ruleLayout(client,{path,width,theme,rowProfile:'lists',fixture:'long lists'});
    const context=JSON.stringify({width,theme,path,...metrics});
    check(metrics.rows.length>0&&!metrics.overflow,'list fixture missing or page overflow '+context);
    check(!metrics.tableOverflow,'list scrolls horizontally '+context);
    check(metrics.rows.every(row=>(path==='/status'?Math.abs(row.content-row.line)<1:row.height===37)&&row.cells.every(cell=>cell.height<=row.line+1&&cell.space==='nowrap')),'list row is not one line '+context);
    check(metrics.rows.every(row=>row.names.every(name=>name.title&&(!name.cut||name.overflow==='ellipsis'))),'list name cut without its full title '+context);
    check(metrics.rows.every(row=>row.facts.every(fact=>fact.repositoryReason?fact.overflow==='ellipsis'&&fact.title.startsWith(fact.text):fact.whole&&fact.overflow!=='ellipsis')),'status or reason truncated '+context);
    if(path==='/runs'){
     if(width<600)check(metrics.rows.every(row=>row.cells.length===4&&row.names.length===2&&row.facts.length===0),'phone Runs rows keep status repository branch and age '+context);
     check((width<600||metrics.rows.some(row=>row.facts.some(fact=>fact.text===' · '+'R'.repeat(40))))&&metrics.rows.every(row=>row.facts.length===(width<600?0:2)),'40-character reason hidden '+context);
     // The assist count shows whole from 900px up and gives way to the status and reason below.
     check(metrics.rows.some(row=>row.assist)&&metrics.rows.filter(row=>row.assist).every(row=>row.assist.text===' · assisted ×3'&&(width<900?!row.assist.shown:row.assist.shown&&row.assist.whole)),'assist count cut or shown on a phone '+context);
     check(metrics.rows.some(row=>row.prefix)&&metrics.rows.filter(row=>row.prefix).every(row=>row.prefix.title==='.oberth/release-pipeline.yaml selected'&&row.prefix.overflow==='ellipsis'),'selected workflow prefix lacks ellipsis or full title '+context);
     check(metrics.rows.filter(row=>row.prefix).every(row=>(width<600?row.prefix.width===0:row.prefix.width>=10)),'run prefix has no room for its ellipsis '+context);
    }
    let homes;
    if(path==='/repos'){
     check(width>=500||metrics.rows.every(row=>row.facts.some(fact=>fact.phoneReason)),'phone reason must remain visible '+context);
     check(metrics.rows.every(row=>row.names.every(name=>!name.cut||name.width>=name.min)),'repository name has no readable room '+context);
     if(width<1000)check(metrics.rows.every(row=>row.cells.length===(width<600?3:4)&&row.names.every(name=>!name.title.startsWith('refs/heads/'))),'narrow repository keeps lower-priority columns '+context);
     check(metrics.rows.every(row=>![row.text,...row.attributes].some(text=>text.includes('SHA256:'))),'fingerprint still in repository row '+context);
     const reasons=['no branches synced','SSH identity refused.','R'.repeat(40)],remedy='Ask an administrator to inspect the repository key.';
     if(width<500)homes=await repositoryReasonHomes(client,{width,theme},reasons,remedy);
     check(reasons.every(reason=>width>=500?metrics.rows.some(row=>row.facts.some(fact=>fact.text===reason&&fact.repositoryReason&&fact.title.startsWith(reason)&&(reason===reasons[0]||fact.title.includes(remedy)))):homes.filter(home=>home.reason===reason).length===2&&homes.filter(home=>home.reason===reason).every(home=>home.whole&&(reason===reasons[0]||home.remedy===remedy))),'attention reason or SSH remedy is not visible in its home '+context);
     check(metrics.rows.filter(row=>['U','R'].includes(row.identity?.text)).every(row=>[row.identity.legend,row.identity.title,row.identity.label].every(value=>value==='SSH key: '+(row.identity.text==='U'?'upstream':'repository'))),'identity source mark lacks its legend '+context);
    }
    results.push({width,theme,path,heights:metrics.rows.map(row=>row.height),...(homes?{homes}:{})});
   }
  }
  // Font metrics differ between browser builds: one drew the same 40-character reason 52px (over .1em a
  // letter) wider and the repository list scrolled sideways. Draw the lists with text .12em wider than this
  // browser does, at the narrowest width of every layout: from 600px up no list may scroll sideways and every
  // reason stays available in full through its title.
  for(const width of [1440,1340,1280,1000,900,680,600])for(const theme of ['light','dark']) {
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false});
   await client.evaluate(`localStorage.setItem('oberth.theme',${JSON.stringify(theme)})`);
   for(const [path,selector] of [['/repos','.repos a.row'],['/repos?view=all','.repos a.row'],['/runs?view=all','.runs a.row'],['/status','.setting-row']]) {
    await client.loaded(path,selector);
    await noRowScrollbars(client,{width,theme,path});
    await tallerDraw(client,{width,theme,path});
    const wide=await widerDraw(client,{width,theme,path},path==='/status'?'main':'.runs,.repos');
    check(path==='/status'||wide.reasons.length>0,'wider draw must exercise reasons '+JSON.stringify({width,theme,path}));
    results.push({width,theme,path,wide:{scroll:wide.scroll,client:wide.client,tracks:wide.tracks}});
   }
  }
  return results;
 } finally {
  await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});
  await client.evaluate(`theme('dark')`);
  await client.cdp('Emulation.setDeviceMetricsOverride',{width:1280,height:900,deviceScaleFactor:1,mobile:false});
 }
}


export async function repositoryReasonHomes(client,context,reasons,remedy) {
 const results=[];
 for(const view of ['all','attention'])for(const reason of reasons) {
  await client.loaded('/repos?view='+view,'.repos a.row');
  const target=await client.evaluate(`(()=>{
   const row=[...document.querySelectorAll('.repos a.row')].find(row=>row.querySelector('.repo-why').textContent===${JSON.stringify(reason)});
   if(!row)return null;
   const repo=row.dataset.key;row.click();return repo;
  })()`);
  check(target,'attention fixture reason missing '+JSON.stringify({context,view,reason}));
  await client.evaluate('screen.reading');
  const state=await client.evaluate(`(()=>{
   const nodes=[...document.querySelectorAll('#notice [data-key="repository-attention"]')],home=nodes[0],parts=home?[...home.querySelectorAll('p')].filter(n=>n.textContent.trim()):[];
   return {path:location.pathname,repo:new URLSearchParams(location.search).get('repos'),homes:nodes.length,scope:[...document.querySelectorAll('.repo-chip')].map(node=>({title:node.title,cut:node.scrollWidth>node.clientWidth,overflow:getComputedStyle(node).textOverflow})),parts:parts.map(node=>({text:node.textContent,whole:(${wholeDetailValue.toString()})(node)})),overflow:document.documentElement.scrollWidth>document.documentElement.clientWidth};
  })()`);
  const whole=state.parts.some(p=>p.text===reason&&p.whole),ssh=reason!==reasons[0],shownRemedy=state.parts.find(p=>p.text===remedy&&p.whole)?.text;
  check(state.path==='/runs'&&state.repo===target&&state.homes===1&&state.scope.length===1&&state.scope.every(n=>n.title===target&&(!n.cut||n.overflow==='ellipsis'))&&!state.overflow&&whole&&(!ssh||shownRemedy===remedy),'attention reason home is missing or clipped '+JSON.stringify({context,view,reason,state}));
  results.push({...context,view,reason,remedy:shownRemedy,whole,...state});
 }
 return results;
}

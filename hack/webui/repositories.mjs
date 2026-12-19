import {repoBars} from './repo-bars.mjs';
import {webTexts} from './web-texts.mjs';
import {wholeDetailValue} from './issue-detail-whole.mjs';
import {writeFile} from 'node:fs/promises';
import {check,deadline} from './cdp.mjs';

// The repositories page: each row shows its last runs on any branch or tag as bars, oldest left, in
// the example's spelled order (p passed, f failed, r running, q queued, c
// cancelled); every bar links to its run with status, ref and time as its title;
// a repository without runs says so. One read serves every row, and each row
// stays one line at every width. A pass that is not evidence (a) is drawn as other
// runs that are no result, with its reason ending the bar title and as the
// latest-run cell's title; the cell keeps the status word.
const spelled={'origin/team/api':'pfpppcfppppfrppppqfp','origin/team/web':'ppapa','mirror/tools/cli':''};
const why={'origin/team/api':'','origin/team/web':'','mirror/tools/cli':'no branches synced'};
const colour={p:'passed',a:'other',f:'failed',r:'running',q:'other',c:'other'};

export async function repositories(client){
 const results=[{history:await repoBars(client)},{longReasons:await repositoryLongReasons(client)}];
 await client.evaluate(`localStorage.setItem('oberth.token',${JSON.stringify(client.token)})`);
 // The first page must finish its own reads before the reads below are counted.
 await client.evaluate('screen.reading');
 await client.cdp('Emulation.setEmulatedMedia',{features:[{name:'prefers-color-scheme',value:'light'},{name:'prefers-reduced-motion',value:'reduce'}]});
 for(const width of [1280,1024,760,360]){
  await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false});
  const mark=client.requests.length;
  await client.loaded('/repos?view=all','.repos a.row');
  const page=await client.evaluate(`({scroll:document.documentElement.scrollWidth,head:Array.from(document.querySelectorAll('.repos .head span')).map(node=>node.textContent),rows:Array.from(document.querySelectorAll('.repos a.row')).map(row=>({key:row.dataset.key,height:row.getBoundingClientRect().height,latest:row.children[2].textContent.trim(),latestTitle:row.children[2].title,latestKind:row.children[2].querySelector('.state')?.classList[1],when:row.children[3].textContent,hidden:row.children[4].getAttribute('aria-hidden'),branch:row.children[1].textContent,count:{text:row.children[5].textContent,title:row.children[5].title,kind:row.children[5].className,colour:getComputedStyle(row.children[5]).color},warningColour:getComputedStyle(document.querySelector('.bar.running')).color,cells:Array.from(row.children).map(cell=>cell.getBoundingClientRect().height),bars:Array.from(row.querySelectorAll('.bar')).map(bar=>({colour:bar.classList[1],href:bar.getAttribute('href'),title:bar.title,label:bar.getAttribute('aria-label'),tab:bar.tabIndex,left:bar.getBoundingClientRect().left,width:bar.getBoundingClientRect().width,height:bar.getBoundingClientRect().height}))}))})`);
  const reads=client.requests.slice(mark).filter(request=>request.path.startsWith('/api/repos')||request.path.startsWith('/api/runs'));
  check(reads.length===1&&new URL(reads[0].url).searchParams.get('recent_runs')==='true','the page did not read every strip with the repository list in one request '+JSON.stringify(reads));
  check(page.scroll<=width&&JSON.stringify(page.head)==='["Repository","Default branch","Latest on main","When","Last runs","Reason"]','repositories page overflowed or lost its head '+JSON.stringify(page));
  for(const row of page.rows){
   const letters=spelled[row.key],reason=why[row.key];
   check(row.count.text===reason,'repository Reason cell wrong '+JSON.stringify(row));
   check(JSON.stringify(row.bars.map(bar=>bar.colour))===JSON.stringify([...letters].map(letter=>colour[letter])),'bars out of order or miscoloured '+JSON.stringify(row));
   check(row.bars.every((bar,index)=>bar.href==='/runs/'+(0x7700+index).toString(16).padStart(32,'0')+'?upstreams=*'&&bar.label===null&&bar.title.split(' · ')[1]==='main'&&bar.tab===-1&&(width<1280||bar.width===7&&bar.height===20)&&(width<1280||!index||bar.left>row.bars[index-1].left)),'bar link, title or shape wrong '+JSON.stringify(row.bars));
   // The bars live inside the row's link: the strip is hidden from the accessibility tree, so the
   // bars are no separate nodes in it (the row's name is checked below).
   check(row.hidden==='true','bar strip exposed inside the row link '+JSON.stringify(row));
   if(!letters)check(row.latest==='no default branch run'&&!row.bars.length,'repository without runs not marked '+JSON.stringify(row));
   // Every visible cell stays within one line, including on a phone.
   check(row.cells.every(height=>height<=24)&&row.height<=44,'repository row is not one line '+JSON.stringify({width,row}));
  }
  const api=page.rows.find(row=>row.key==='origin/team/api');
  // The example carries stored refs (refs/heads/...) and a latest run from an earlier day; the row
  // prints branch names as the run list does.
  check(api.latest==='passed'&&api.when==='1d ago'&&api.branch==='main','latest run or default branch not shown as a branch name '+JSON.stringify(api));
  const web=page.rows.find(row=>row.key==='origin/team/web');
  check(web.latest==='passed'&&web.latestTitle==='assisted; not evidence'&&web.latestKind==='other'&&api.latestTitle===''&&web.bars[2].title.endsWith(' · assisted; not evidence')&&!web.bars[1].title.includes('evidence'),'not-evidence pass not named '+JSON.stringify(web));
  check(api.bars[0].title.startsWith('passed · main · Sat Nov 14 2026 20:00:00 GMT+0100')&&api.bars[19].title.startsWith('passed · main · Sun Nov 15 2026 15:00:00 GMT+0100')&&api.bars[5].title.startsWith('cancelled · ')&&api.bars[17].title.startsWith('queued · '),'bar titles wrong '+JSON.stringify(api.bars.map(bar=>bar.title)));
  const capture=await client.cdp('Page.captureScreenshot',{format:'png',captureBeyondViewport:true,clip:{x:0,y:0,width,height:Math.max(900,await client.evaluate('document.documentElement.scrollHeight')),scale:1}});
  await writeFile(`${client.artifacts}/repositories-strip-${width}-light.png`,Buffer.from(capture.data,'base64'));
  results.push({width,...page});
 }
 results.push({lifecycle:await repositoryBranchLifecycle(client)});
 results.push({defaultReasons:await repositoryDefaultReasons(client)});
 // Each retained palette draws four distinct visible bar fills.
 const looks=[];
 for(const palette of ['light','dark']){
  const bars=await barLooks(client,palette);looks.push({palette,bars});
  check(bars.every(bar=>bar.matches),'history and run list disagree on status colour '+JSON.stringify({palette,bars}));
  check(new Set(bars.map(bar=>bar.fill)).size===4&&bars.every(bar=>bar.fill!=='rgba(0, 0, 0, 0)'),'bar colours not four visible fills '+JSON.stringify({palette,bars}));
 }
 // A pass that is not evidence is drawn as a cancelled run (other), never as a pass or a failure,
 // in both themes.
 const noResult=[];
 for(const theme of ['light','dark'])noResult.push({theme,...await client.evaluate(`(()=>{document.documentElement.dataset.theme=${JSON.stringify(theme)};
  const look=node=>{const style=getComputedStyle(node);return style.backgroundColor+'|'+style.borderTopStyle+' '+style.borderTopColor;};
  const bar=(repo,index)=>document.querySelectorAll('.repos a.row[data-key="'+repo+'"] .bar')[index];
  const out={assisted:look(bar('origin/team/web',2)),cancelled:look(bar('origin/team/api',5)),passed:look(bar('origin/team/api',0)),failed:look(bar('origin/team/api',1))};
  document.documentElement.dataset.theme='light';return out;})()`)});
 check(noResult.every(look=>look.assisted===look.cancelled&&look.assisted!==look.passed&&look.assisted!==look.failed),'not-evidence pass not drawn as other '+JSON.stringify(noResult));
 results.push({looks,noResult});
 // A row link's accessible name is its text cells, as on a page without bars: aria-hidden does not
 // take descendants out of a name, so the row names itself and no bar title may appear in it. An
 // unread default branch leaves no gap in the label (the tree collapses spaces, so the label is read too).
 await client.loaded('/repos?view=all','.repos .bar');
 await client.cdp('Accessibility.enable');
 const {nodes}=await client.cdp('Accessibility.getFullAXTree');
 const names=nodes.filter(node=>node.role?.value==='link'&&!node.ignored).map(node=>node.name?.value||'');
 const rowText=await client.evaluate(`Array.from(document.querySelectorAll('.repos a.row')).map(row=>Array.from(row.children).filter(cell=>!cell.matches('.recent')).map(cell=>cell.textContent.replace(/\\s+/g,' ').trim()).filter(Boolean).join(' '))`);
 const labels=await client.evaluate(`Array.from(document.querySelectorAll('.repos a.row')).map(row=>row.getAttribute('aria-labelledby')?.split(' ').map(id=>document.getElementById(id).textContent.replace(/\\s+/g,' ').trim()).filter(Boolean).join(' ') || row.getAttribute('aria-label'))`);
 check(JSON.stringify(labels)===JSON.stringify(rowText)&&rowText.length===3&&rowText.includes('cli main no default branch run — no branches synced')&&rowText.every(text=>names.includes(text))&&!names.some(name=>name.includes(' · main · ')),'row link names are not their text cells '+JSON.stringify({rowText,names}));
 results.push({rowNames:rowText});
 // Advance the same connected rows without a read; the real accessibility tree must follow.
 const tick=await client.evaluate(`(()=>{
  const row=document.querySelector('.repos a.row[data-key="origin/team/api"]'),stamp=row.querySelector('time'),before=Date.now,reads=uiFetches.length;
  try {Date.now=()=>Date.parse(stamp.dateTime)+3*86400000;refreshTimes();}
  finally {Date.now=before;}
  return {visible:stamp.textContent,sameRow:row===document.querySelector('.repos a.row[data-key="origin/team/api"]'),newReads:uiFetches.length-reads};
 })()`);
 const refreshed=await client.cdp('Accessibility.getFullAXTree');
 const refreshedNames=refreshed.nodes.filter(node=>node.role?.value==='link'&&!node.ignored).map(node=>node.name?.value||'');
 const expected=rowText.find(text=>text.startsWith('api ')).replace('1d ago','3d ago');
 check(tick.visible==='3d ago'&&tick.sameRow&&tick.newReads===0&&refreshedNames.includes(expected)&&!refreshedNames.some(name=>name.includes(' · main · ')),'repository accessible name did not advance with visible age '+JSON.stringify({tick,expected,refreshedNames}));
 results.push({accessibleTick:{...tick,name:expected}});
 // Keep source and refusal reasons in the real name, without key fingerprints.
 await client.evaluate(`(()=>{
  const panel=document.createElement('div');panel.id='ui-key-names';main.append(panel);
  for(const [suffix,identity,why] of [['key',{source:'repository',fingerprint:'SHA256:public'},null],['refused',{display_reason:'SSH identity refused.',remedy:'Ask an administrator.'},'SSH identity refused.']])
   panel.append(repoRow({repo:'origin/test/'+suffix,branch_count:1,ssh_identity:identity},why,suffix));
 })()`);
 const keyTree=await client.cdp('Accessibility.getFullAXTree');
 const keyNames=keyTree.nodes.filter(node=>node.role?.value==='link'&&!node.ignored).map(node=>node.name?.value||'');
 check(keyNames.some(name=>name.startsWith('key ')&&name.includes('repository')&&!name.includes('SHA256:'))&&keyNames.some(name=>name.startsWith('refused ')&&name.includes('SSH identity refused. Ask an administrator.')),'repository source/refusal accessible name is wrong '+JSON.stringify(keyNames));
 await client.evaluate(`document.querySelector('#ui-key-names').remove()`);
 results.push({keyNames:keyNames.filter(name=>name.startsWith('key ')||name.startsWith('refused '))});
 results.push({webTexts:await webTexts(client)});
 await client.loaded("/repos?view=all&upstreams=*", ".repos .bar");
 // A bar opens its own run, not the row's run list.
 const navigated=client.nextEvent('Page.navigatedWithinDocument');
 await client.evaluate(`document.querySelector('.repos a.row[data-key="origin/team/web"] .bar:last-child').click()`);
 await deadline('repository bar navigation',()=>navigated);
 const path=await client.evaluate('location.pathname+location.search');
 check(path==='/runs/'+(0x7704).toString(16).padStart(32,'0')+'?upstreams=*','bar did not open its run '+path);
 await client.cdp('Emulation.setDeviceMetricsOverride',{width:1280,height:900,deviceScaleFactor:1,mobile:false});
 return results;
}

// barLooks reads, in one theme, the drawn fill and edge of the first bar of each kind.
async function barLooks(client,theme){
 await client.loaded('/repos?view=all','.repos .bar');
 return client.evaluate(`(()=>{document.documentElement.dataset.theme=${JSON.stringify(theme)};
  const looks=['passed','failed','running','queued','cancelled'].map(status=>{
   const bar=document.querySelector('.repos .bar[title^="'+status+' · "]'),style=getComputedStyle(bar);
   const pill=state(status);main.append(pill);
   const matches=style.color===getComputedStyle(pill).color;
   pill.remove();
   return {kind:bar.classList[1],fill:style.backgroundColor,edge:style.borderTopStyle+' '+style.borderTopColor,matches};
  });
  document.documentElement.dataset.theme='light';return looks;})()`);
}

// One repo rests at 1 after linking, grows during agent work and returns to 1
// after promotion/pruning; 0 is a fault. Feed successive counts through
// the served screen, keeping its columns, links and one-line row.
async function repositoryBranchLifecycle(client){
 const results=[];
 await client.cdp('Emulation.setDeviceMetricsOverride',{width:1280,height:900,deviceScaleFactor:1,mobile:false});
 try {
  for(const [phase,count] of [['linked resting state',1],['agents push work branches',3],['finished SDLC promoted and pruned',1],['empty mirror fault',0]]){
   const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:`
    const branchFetch=window.fetch;
    window.fetch=async(path,options)=>{
     const response=await branchFetch(path,options);
     if(new URL(path,location.href).pathname!=='/api/repos'||!response.ok)return response;
     const page=await response.json();
     Object.assign(page.repositories.find(repo=>repo.repo==='origin/team/api'),{branch_count:${count},display_reason:${JSON.stringify(count===0?'no branches synced':'')}});
     return new Response(JSON.stringify(page),{status:response.status,headers:response.headers});
    };`});
   try {
    await client.loaded('/repos?view=all','.repos a.row');
    const row=await client.evaluate(`(()=>{
     const row=document.querySelector('.repos a.row[data-key="origin/team/api"]'),cell=row.children[5];
     return {count:cell.textContent,title:cell.title,kind:cell.className,visible:cell.checkVisibility(),height:row.getBoundingClientRect().height,cells:[...row.children].map(cell=>cell.getBoundingClientRect().height)};
    })()`);
    check(row.count===(count===0?'no branches synced':'')&&row.visible,'repository lifecycle reason wrong '+JSON.stringify({phase,row}));
    check(row.kind==='repo-why running'&&row.title===row.count,'repository lifecycle reason title wrong '+JSON.stringify({phase,row}));
    check(row.cells.length===6&&row.cells.every(height=>height<=24)&&row.height<=44,'repository lifecycle row is not one line '+JSON.stringify({phase,row}));
    results.push({phase,...row});
   } finally {await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});}
  }
 } finally {
  await client.cdp('Emulation.setDeviceMetricsOverride',{width:360,height:900,deviceScaleFactor:1,mobile:false});
  await client.loaded('/repos?view=all','.repos .bar');
 }
 return results;
}

async function repositoryDefaultReasons(client) {
 const results=[];
 for(const width of [1280,360])for(const scenario of ['feature-only','default-unknown','default-idle']) {
  await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false});
  const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:`
   const defaultFetch=fetch;
   window.fetch=async(path,options)=>{
    const response=await defaultFetch(path,options);
    if(new URL(path,location.href).pathname!=='/api/repos'||!response.ok)return response;
    const page=await response.json(),repo=page.repositories[0];
    repo.display_reason=${JSON.stringify(scenario==='default-unknown'?'default branch unknown':scenario==='default-idle'?'default branch idle 7d':'no default branch run')};
    repo.default_branch=${JSON.stringify(scenario==='default-unknown'?'':'refs/heads/main')};
    repo.branch_count=${scenario==='default-unknown'?'null':'2'};
    repo.recent_runs=${scenario==='default-idle'?"[{...repo.recent_runs.at(-1),created_at:'2026-11-08T14:00:00Z'}]":scenario==='feature-only'?"['fix/1-a','tag v1','land/v2'].map((ref,i)=>({...repo.recent_runs[i],ref:ref.startsWith('tag ')?'refs/tags/'+ref.slice(4):'refs/heads/'+ref,created_at:new Date(Date.parse('2026-11-16T18:22:00Z')+i*3600000).toISOString()}))":'[]'};
    repo.latest_run=${scenario==='default-idle'?"{...repo.latest_run,created_at:'2026-11-08T14:00:00Z'}":'null'};
    page.repositories=[repo];return new Response(JSON.stringify(page));
   };`});
  try {
   await client.loaded('/repos?view=attention&upstreams=*','.repos a.row');
   const row=await client.evaluate(`(()=>{const row=document.querySelector('.repos a.row');return {latest:row.querySelector('.latest').textContent.trim(),why:row.querySelector('.repo-why').textContent,bars:row.querySelectorAll('.bar').length,refs:[...row.querySelectorAll('.bar')].map(bar=>bar.title.split(' · ')[1]),last:row.querySelector('.recent').title,height:row.getBoundingClientRect().height,scroll:document.documentElement.scrollWidth};})()`);
   const reason=scenario==='feature-only'?'no default branch run':scenario==='default-unknown'?'default branch unknown':'default branch idle 7d';
   check(row.why===reason&&(scenario==='default-idle'?row.latest==='passed':row.latest===reason),'repository default-branch reason is false '+JSON.stringify({scenario,row}));
   check(row.bars===(scenario==='default-idle'?1:scenario==='feature-only'?3:0)&&row.height<=44&&row.scroll<=width&&reason.length<=40,'default-branch reason lost history or whole words '+JSON.stringify({width,scenario,row}));
   // Runs only on other branches and tags still fill the strip, oldest left, and its title names the newest.
   check(scenario!=='feature-only'||JSON.stringify(row.refs)==='["fix/1-a","tag v1","land/v2"]'&&row.last==='last run on land/v2, just now','strip lost runs on other branches '+JSON.stringify({width,scenario,row}));
   results.push({width,scenario,...row});
  } finally {await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});}
 }
 await client.loaded('/repos?view=all&upstreams=*','.repos .bar');
 return results;
}

// A full 40-character reason must fit; below 600px a row tap opens the
// existing repository notice, including its remedy, without a hover gesture.
async function repositoryLongReasons(client) {
 const reason='Repository access needs an administrator';
 const remedy='Check the repository identity.';
 check(reason.length===40,'maximum reason fixture must be 40 characters');
 const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:`
  const reasonFetch=fetch;
  window.fetch=async(path,options)=>{
   const response=await reasonFetch(path,options);
   if(new URL(path,location.href).pathname!=='/api/repos'||!response.ok)return response;
   const page=await response.json();
   page.repositories[0].display_reason=${JSON.stringify(reason)};
   page.repositories[0].ssh_identity={display_reason:${JSON.stringify(reason)},remedy:${JSON.stringify(remedy)}};
   return new Response(JSON.stringify(page));
  };`});
 const results=[];
 try {
  for(const palette of ['dark','light'])for(const view of ['all','attention'])for(const width of [320,501,599,600,768,1280]) {
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false});
   await client.loaded('/repos?view='+view+'&upstreams=*','.repos a.row');
   await client.evaluate(`theme(${JSON.stringify(palette)})`);
   const value=await client.evaluate(`(()=>{
    fitTabs(main);
    const list=document.querySelector('.repos'),row=list.querySelector('a.row'),cell=row.querySelector('.repo-why'),style=getComputedStyle(cell);
    const range=document.createRange();range.selectNodeContents(cell);
    const ink=range.getBoundingClientRect(),box=cell.getBoundingClientRect();
    const probes=[];
    if(innerWidth>=600)for(const text of ['W'.repeat(40),'Repository identity needs administrator']) {
     cell.textContent=text;fitTabs(main);
     const r=document.createRange();r.selectNodeContents(cell);const textBox=r.getBoundingClientRect(),cellBox=cell.getBoundingClientRect();
     probes.push({text,length:text.length,whole:cell.scrollWidth<=cell.clientWidth&&textBox.left>=cellBox.left-.5&&textBox.right<=cellBox.right+.5,overflow:list.scrollWidth>list.clientWidth||document.documentElement.scrollWidth>innerWidth});
    }
    cell.textContent=${JSON.stringify(reason)};fitTabs(main);
    return {pageWidth:document.documentElement.scrollWidth,listWidth:list.clientWidth,listScroll:list.scrollWidth,height:row.getBoundingClientRect().height,
     probes,text:cell.textContent,visible:cell.checkVisibility(),nowrap:style.whiteSpace,whole:cell.scrollWidth<=cell.clientWidth&&ink.left>=box.left-.5&&ink.right<=box.right+.5};
   })()`);
   check(value.pageWidth<=width&&value.listScroll<=value.listWidth&&value.height===37&&value.text===reason,
    'repository reason changed row or overflowed '+JSON.stringify({palette,view,width,...value}));
   check(width<600?!value.visible:value.visible&&value.whole&&value.nowrap==='nowrap'&&value.probes.every(probe=>probe.whole&&!probe.overflow),
    'repository reason must be whole '+JSON.stringify({palette,view,width,...value}));
   if([320,600,768,1280].includes(width)) {
    const shot=await client.cdp('Page.captureScreenshot',{format:'png'});
    await writeFile(`${client.artifacts}/repositories-reason-${view}-${width}-${palette}.png`,Buffer.from(shot.data,'base64'));
   }
   if(width<600) {
    await client.cdp('Emulation.setTouchEmulationEnabled',{enabled:true,maxTouchPoints:1});
    const point=await client.evaluate(`(()=>{const r=document.querySelector('.repos a.row').getBoundingClientRect();return {x:r.x+20,y:r.y+r.height/2};})()`);
    await client.cdp('Input.dispatchTouchEvent',{type:'touchStart',touchPoints:[point]});
    await client.cdp('Input.dispatchTouchEvent',{type:'touchEnd',touchPoints:[]});
    await deadline('repository tap notice',()=>client.evaluate(`new Promise(resolve=>{const test=()=>{if(location.pathname==='/runs'&&notice.textContent.includes(${JSON.stringify(reason)}))resolve();else requestAnimationFrame(test);};test();})`));
    const notice=await client.evaluate(`(()=>{const n=document.querySelector('#notice'),p=n.querySelector('p');return {text:n.textContent,whole:[...n.querySelectorAll('p')].filter(p=>p.textContent).every(${wholeDetailValue.toString()}),visible:p?.checkVisibility(),overflow:document.documentElement.scrollWidth>innerWidth};})()`);
    check(notice.visible&&notice.whole&&!notice.overflow&&notice.text.includes(reason)&&notice.text.includes(remedy),'tap must reveal whole repository reason and remedy '+JSON.stringify({width,palette,notice}));
    await client.cdp('Emulation.setTouchEmulationEnabled',{enabled:false});
    value.tapNotice=notice;
    if(width===320) {
     const shot=await client.cdp('Page.captureScreenshot',{format:'png'});
     await writeFile(`${client.artifacts}/repositories-tap-${view}-${width}-${palette}.png`,Buffer.from(shot.data,'base64'));
    }
   }
   results.push({palette,view,width,...value});
  }
 } finally {
  await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});
  await client.cdp('Emulation.setTouchEmulationEnabled',{enabled:false});
  await client.evaluate(`theme('dark')`);
 }
 return results;
}

import {writeFile} from 'node:fs/promises';
import {check,deadline} from './cdp.mjs';

// The repositories page: each row shows its last runs as bars, oldest left, in
// the example's spelled order (p passed, f failed, r running, q queued, c
// cancelled); every bar links to its run with status, ref and time as its title;
// a repository without runs says so. One read serves every row, and each row
// stays one line at every width. A pass that is not evidence (a) is drawn as other
// runs that are no result, with its reason ending the bar title and as the
// latest-run cell's title; the cell keeps the status word.
const spelled={'origin/team/api':'pfpppcfppppfrppppqfp','origin/team/web':'ppapa','mirror/tools/cli':''};
const why={'origin/team/api':'','origin/team/web':'','mirror/tools/cli':'no branches synced'};
const colour={p:'passed',a:'other',f:'failed',r:'running',q:'running',c:'other'};

export async function repositories(client){
 const results=[];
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
  check(page.scroll<=width&&JSON.stringify(page.head)==='["Repository","Default branch","Latest on main","When","Last 20","Why"]','repositories page overflowed or lost its head '+JSON.stringify(page));
  for(const row of page.rows){
   const letters=spelled[row.key],reason=why[row.key];
   check(row.count.text===reason,'repository Why cell wrong '+JSON.stringify(row));
   check(JSON.stringify(row.bars.map(bar=>bar.colour))===JSON.stringify([...letters].map(letter=>colour[letter])),'bars out of order or miscoloured '+JSON.stringify(row));
   check(row.bars.every((bar,index)=>bar.href==='/runs/'+(0x7700+index).toString(16).padStart(32,'0')+'?upstreams=*'&&bar.label===null&&bar.title.split(' · ')[1]==='main'&&bar.tab===-1&&(width<1280||bar.width===5&&bar.height===16)&&(width<1280||!index||bar.left>row.bars[index-1].left)),'bar link, title or shape wrong '+JSON.stringify(row.bars));
   // The bars live inside the row's link: the strip is hidden from the accessibility tree, so the
   // bars are no separate nodes in it (the row's name is checked below).
   check(row.hidden==='true','bar strip exposed inside the row link '+JSON.stringify(row));
   if(!letters)check(row.latest==='no run on main'&&!row.bars.length,'repository without runs not marked '+JSON.stringify(row));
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
 // The four colours are drawn: one bar of each kind has its own visible fill.
 const light=await barLooks(client,'light');
 check(new Set(light.map(bar=>bar.fill)).size===4&&light.every(bar=>bar.fill!=='rgba(0, 0, 0, 0)'),'bar colours not four visible fills '+JSON.stringify(light));
 // The mono theme draws running hollow, as its status mark, so it differs from white failed.
 const mono=await barLooks(client,'mono'),look=bar=>bar.fill+'|'+bar.edge,running=mono.find(bar=>bar.kind==='running');
 check(new Set(mono.map(look)).size===4&&running.fill==='rgba(0, 0, 0, 0)'&&running.edge.startsWith('solid ')&&mono.every(bar=>bar.fill!=='rgba(0, 0, 0, 0)'||bar.edge.startsWith('solid ')),'mono bars not four visible looks '+JSON.stringify(mono));
 // A pass that is not evidence is drawn as a cancelled run (other), never as a pass or a failure,
 // in the light and the mono theme.
 const noResult=[];
 for(const theme of ['light','mono'])noResult.push({theme,...await client.evaluate(`(()=>{document.documentElement.dataset.theme=${JSON.stringify(theme)};
  const look=node=>{const style=getComputedStyle(node);return style.backgroundColor+'|'+style.borderTopStyle+' '+style.borderTopColor;};
  const bar=(repo,index)=>document.querySelectorAll('.repos a.row[data-key="'+repo+'"] .bar')[index];
  const out={assisted:look(bar('origin/team/web',2)),cancelled:look(bar('origin/team/api',5)),passed:look(bar('origin/team/api',0)),failed:look(bar('origin/team/api',1))};
  document.documentElement.dataset.theme='light';return out;})()`)});
 check(noResult.every(look=>look.assisted===look.cancelled&&look.assisted!==look.passed&&look.assisted!==look.failed),'not-evidence pass not drawn as other '+JSON.stringify(noResult));
 results.push({light,mono,noResult});
 // A row link's accessible name is its text cells, as on a page without bars: aria-hidden does not
 // take descendants out of a name, so the row names itself and no bar title may appear in it. An
 // unread default branch leaves no gap in the label (the tree collapses spaces, so the label is read too).
 await client.loaded('/repos?view=all','.repos .bar');
 await client.cdp('Accessibility.enable');
 const {nodes}=await client.cdp('Accessibility.getFullAXTree');
 const names=nodes.filter(node=>node.role?.value==='link'&&!node.ignored).map(node=>node.name?.value||'');
 const rowText=await client.evaluate(`Array.from(document.querySelectorAll('.repos a.row')).map(row=>Array.from(row.children).filter(cell=>!cell.matches('.recent')).map(cell=>cell.textContent.replace(/\\s+/g,' ').trim()).filter(Boolean).join(' '))`);
 const labels=await client.evaluate(`Array.from(document.querySelectorAll('.repos a.row')).map(row=>row.getAttribute('aria-labelledby')?.split(' ').map(id=>document.getElementById(id).textContent.replace(/\\s+/g,' ').trim()).filter(Boolean).join(' ') || row.getAttribute('aria-label'))`);
 check(JSON.stringify(labels)===JSON.stringify(rowText)&&rowText.length===3&&rowText.includes('cli main no run on main — no branches synced')&&rowText.every(text=>names.includes(text))&&!names.some(name=>name.includes(' · main · ')),'row link names are not their text cells '+JSON.stringify({rowText,names}));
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
  const looks=['passed','failed','running','other'].map(kind=>{const style=getComputedStyle(document.querySelector('.repos .bar.'+kind));return {kind,fill:style.backgroundColor,edge:style.borderTopStyle+' '+style.borderTopColor};});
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
     page.repositories.find(repo=>repo.repo==='origin/team/api').branch_count=${count};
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
    repo.default_branch=${JSON.stringify(scenario==='default-unknown'?'':'refs/heads/main')};
    repo.branch_count=${scenario==='default-unknown'?'null':'2'};
    repo.recent_runs=${scenario==='default-idle'?"[{...repo.recent_runs.at(-1),created_at:'2026-11-08T14:00:00Z'}]":'[]'};
    repo.latest_run=${scenario==='default-idle'?"{...repo.latest_run,created_at:'2026-11-08T14:00:00Z'}":'null'};
    page.repositories=[repo];return new Response(JSON.stringify(page));
   };`});
  try {
   await client.loaded('/repos?view=attention&upstreams=*','.repos a.row');
   const row=await client.evaluate(`(()=>{const row=document.querySelector('.repos a.row');return {latest:row.querySelector('.latest').textContent.trim(),why:row.querySelector('.repo-why').textContent,bars:row.querySelectorAll('.bar').length,height:row.getBoundingClientRect().height,scroll:document.documentElement.scrollWidth};})()`);
   const reason=scenario==='feature-only'?'no run on main':scenario==='default-unknown'?'default branch unknown':'default branch idle 7d';
   check(row.why===reason&&(scenario==='default-idle'?row.latest==='passed':row.latest===reason),'repository default-branch reason is false '+JSON.stringify({scenario,row}));
   check(row.bars===(scenario==='default-idle'?1:0)&&row.height<=44&&row.scroll<=width&&reason.length<=40,'default-branch reason lost history or whole words '+JSON.stringify({width,scenario,row}));
   results.push({width,scenario,...row});
  } finally {await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});}
 }
 await client.loaded('/repos?view=all&upstreams=*','.repos .bar');
 return results;
}

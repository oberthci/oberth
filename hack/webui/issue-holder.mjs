import {writeFile} from 'node:fs/promises';
import {check,step} from './cdp.mjs';
import {workspaceFixture,workspaceInjection} from './workspace-fixture.mjs';
import {cellOverlap} from './layout-checks.mjs';

// Whole Agent facts have the same home in every tab, the milestone list and detail.
export async function issueHolder(client) {
 await holderPriority(client);
 await holderReadable(client);
 step('whole Agent names and separator spaces');
 const results=[];
 for(const [sans,mono] of [['Nimbus Sans','Noto Mono'],['Liberation Sans','Liberation Mono']]) {
  const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:`
   addEventListener('DOMContentLoaded',()=>{
    const sheet=new CSSStyleSheet();
    sheet.replaceSync(':root{--mono:"${mono}"}body{font-family:"${sans}"}');document.adoptedStyleSheets=[sheet];
   });`});
  try {
   for(const width of [320,375,520,700,819,820,1000,1100,1440,1920]) {
    await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:1000,deviceScaleFactor:1,mobile:false});
    for(const path of [...['all','working','review','blocked','idle','merged','backlog','closed'].map(view=>'/issues?view='+view+'&upstreams=*'),'/issues?kind=milestone&view=all&upstreams=*','/issues/71?upstreams=*']) {
     await client.loaded(path,path.startsWith('/issues/71')?'.issue .holder':'.issues');await client.evaluate('screen.reading');
     const metrics=await client.evaluate(`(()=>{
      const whole=${paintedWhole.toString()};
      const shown=node=>node.checkVisibility();
      const visibleText=node=>{const walk=document.createTreeWalker(node,NodeFilter.SHOW_TEXT);let text='',n;while(n=walk.nextNode())if(shown(n.parentElement))text+=n.textContent;return text;};
      return {overflow:document.documentElement.scrollWidth>document.documentElement.clientWidth,
       holders:[...document.querySelectorAll('.issues a.row > .holder,.issue .holder')].map(node=>({text:node.textContent,visible:shown(node),hidden:!!node.closest('.agent-hidden'),name:node.querySelector('.holder-name')?.textContent,nameWhole:!shown(node)||!node.querySelector('.holder-name')||whole(node.querySelector('.holder-name'))&&getComputedStyle(node.querySelector('.holder-name')).textOverflow!=='ellipsis',age:node.querySelector('.holder-age')?.checkVisibility()})),
       joined:[...document.querySelectorAll('.holder,.group-count,.issue-reason')].filter(shown).map(node=>({text:visibleText(node).trim(),rendered:node.innerText.replace(/\\n/g,'').trim()})),
       labelsWhole:[...document.querySelectorAll('.issues .issue-label')].filter(shown).every(whole),
       misplaced:document.querySelectorAll('.issue-title .holder').length,
       prior:document.querySelector('.issues [data-key="70"] > .holder')?.textContent,
       named:document.querySelector('.issues [data-key="71"] > .holder .holder-name')?.textContent};
     })()`);
     results.push({sans,width,path,...metrics});
     await writeFile(client.artifacts+'/issue-holder.json',JSON.stringify(results,null,2)+'\n');
     const context=JSON.stringify(results.at(-1));
     check(!metrics.misplaced&&(!['/issues?view=all&upstreams=*','/issues?view=idle&upstreams=*'].includes(path)||metrics.prior==='was previous-worker, 3h'),'previous Agent must have one home in the Agent cell '+context);
     check(metrics.holders.every(h=>h.visible===!h.hidden),'Agent must stay visible until its final fallback '+context);
     check(metrics.holders.every(h=>h.nameWhole),'Agent names must stay whole '+context);
     check(metrics.holders.every(h=>!h.visible||!h.name||h.age===(width>=820||path.startsWith('/issues/71'))),'Agent ages hide below 820 in lists '+context);
     check(metrics.joined.every(n=>n.text===n.rendered),'Agent and group separator spaces must survive layout '+context);
     check(metrics.labelsWhole,'issue labels must be whole or hidden '+context);
     check(!metrics.overflow,'whole Agent names must fit the page '+context);
     if(['/issues?view=all&upstreams=*','/issues?view=working&upstreams=*'].includes(path))check(metrics.named==='agent-b@builder','#71 must read agent-b@builder whole '+context);
    }
   }
  } finally {await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});}
 }
 return {cases:results.length};
}

// Primary facts outrank a whole holder when the two cannot share a narrow row.
export async function holderPriority(client) {
 step('Issue titles and reasons outrank the Agent column');
 const results=[];
 for(const maximum of [false,'33',true]) {
  const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:workspaceInjection(holderPriorityFixture(maximum))});
  try {
   await blockedReasonHome(client,899,holderPriorityFixture(maximum).issues[1].waiting_reason);
   for(const view of ['all','blocked'])for(const width of [320,375,520,700,819,820,1000,1100,1440,1920]) {
    await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:1000,deviceScaleFactor:1,mobile:false});
    await client.loaded('/issues?view='+view,'.issues a.row');await client.evaluate('screen.reading');
    await client.evaluate(`(async()=>{window.readableSheet=new CSSStyleSheet();document.adoptedStyleSheets=[readableSheet];for(const family of ['Nimbus Sans','Noto Mono','Liberation Sans','Liberation Mono']){const face=new FontFace(family,'local("'+family+'")');await face.load();document.fonts.add(face);}})()`);
    const cases=await client.evaluate('('+readableCases.toString()+')(false,'+paintedWhole.toString()+')');
    results.push({maximum,view,width,cases});
    await writeFile(client.artifacts+'/holder-priority.json',JSON.stringify(results,null,2)+'\n');
    for(const c of cases){const context=JSON.stringify({maximum,view,width,...c});
     check(c.rows.length===(view==='all'?4:1),'priority fixture must retain every issue '+context);
     check(c.rows.every(r=>r.issueVisible&&r.reasonVisible&&r.reasonWhole),'Issue titles and reasons must stay visible and whole '+context);
     check(c.rows.every(r=>r.statusWhole),'status marks must stay visible on every Issue row '+context);
     check(c.rows.every(r=>!r.overlap),'Issue reason and Agent ink must never overlap '+context);
     check(c.rows.every(r=>!r.visible||r.titleWidth+.5>=r.titleFloor),'Agent must yield before title falls below 16ch '+context);
     check((!c.hidden||!c.secondary)&&c.rows.every(r=>r.visible===!c.hidden&&(!r.visible||r.whole&&r.name===r.expected)),'Agent must be whole or its column hidden '+context);
     check(c.rows.every(r=>!r.visible||r.fonts.every(size=>size>=11)),'Agent text must be at least 11 px '+context);
     check(c.rows.every(r=>r.rowTitle.includes(r.full)),'row hover must retain the full holder '+context);
     check(!c.overflow&&c.rows.every(r=>r.height===37&&r.scroll<=r.client&&r.titleFits),'primary Issue facts must fit one line '+context);
     if(width===1920)check(!c.hidden,'Agent must return when the list has room '+context);
     check(c.actualGutter===c.gutter,'priority check must install classic scrollbars '+context);
    }
    await cellOverlap(client,{maximum,view,width},'.issues a.row');
    if([320,700,820,1000,1100,1440].includes(width)){
     const shot=await client.cdp('Page.captureScreenshot',{format:'png'});await writeFile(client.artifacts+'/priority-'+(maximum===true?'maximum':maximum||'short')+'-'+view+'-'+width+'.png',Buffer.from(shot.data,'base64'));
    }
   }
  } finally {await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});}
 }
 return results;
}

export function holderPriorityFixture(maximum=false) {
 const fixture=holderBoundaryFixture(),live=maximum===true?fixture.issues[6]:fixture.issues[0],prior=maximum===true?fixture.issues[8]:fixture.issues[2];
 const short={agent:'lane-1',host:'builder',vendor:'other'},old={agent:'worker-01',host:'node-1',vendor:'other'};
 fixture.issues=[
  {...live,id:900,milestone:null,title:'Fix the cache warm-up race in the working task',lock:{...live.lock,...(maximum?{}:short)}},
  {...prior,id:899,milestone:null,title:'Fix the cache warm-up race in the blocked task',waiting_reason:'Needs owner key rotation before the merg',last_worker:{...prior.last_worker,...(maximum?{}:old)}},
  {...fixture.issues[3],id:898,milestone:null,title:'Fix the cache warm-up race in the released task',lock:null,last_worker:null},
  {...fixture.issues[4],id:897,milestone:null,title:'Fix the cache warm-up race in the unassigned task',lock:null,last_worker:null}
 ];
 check(fixture.issues.every(i=>i.title.length>=40),'priority titles must expose squeezed prefixes');
 check(fixture.issues[1].waiting_reason.length===40,'priority reason must reach the API maximum');
 fixture.milestones=[];fixture.counts={open:4,closed:0};fixture.unassigned={open:4,closed:0};return fixture;
}

// Include bounds absent from the example server: 16+16 and API-maximum 24+40.
export async function holderReadable(client) {
 step('readable Agent identities at API bounds');
 const fixture=holderBoundaryFixture(),results=[];
 const paths=[...['all','working','idle','blocked','merged','backlog','closed'].map(view=>'/issues?view='+view),'/issues?kind=milestone&view=all',
  ...[8000,7994,7999,7993].flatMap(id=>['description','activity'].map(tab=>'/issues/'+id+'?tab='+tab))];
 const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:workspaceInjection(fixture)});
 try {
  await blockedReasonHome(client,7998,'A'.repeat(40));
  for(const path of paths) {
   const detail=/^\/issues\//.test(path);
   await client.loaded(path,detail?'.issue .holder':'.issues');await client.evaluate('screen.reading');
   await client.evaluate(`(async()=>{window.readableSheet=new CSSStyleSheet();document.adoptedStyleSheets=[readableSheet];for(const family of ['Nimbus Sans','Noto Mono','Liberation Sans','Liberation Mono']){const face=new FontFace(family,'local("'+family+'")');await face.load();document.fonts.add(face);}})()`);
   for(const width of [320,375,520,700,819,820,1000,1100,1440]) {
    await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:1000,deviceScaleFactor:1,mobile:false});
    const cases=await client.evaluate('('+readableCases.toString()+')('+detail+','+paintedWhole.toString()+')');
    results.push({path,width,detail,cases});
    await writeFile(client.artifacts+'/holder-readable.json',JSON.stringify(results,null,2)+'\n');
    if(['/issues?view=all','/issues/7994?tab=description','/issues/7994?tab=activity'].includes(path)&&[320,820,1100,1440].includes(width)){
     const shot=await client.cdp('Page.captureScreenshot',{format:'png'});await writeFile(client.artifacts+'/readable-'+(detail?(path.includes('description')?'description':'activity'):'list')+'-'+width+'.png',Buffer.from(shot.data,'base64'));
    }
    for(const c of cases){const context=JSON.stringify({path,width,...c});
     check(c.rows.length>0&&c.rows.length===c.items,'every issue must draw Agent once '+context);
     check(c.rows.every(r=>r.visible===!c.hidden),'Agent must stay visible until its final fallback '+context);
     check(c.rows.every(r=>r.issueVisible&&r.reasonVisible&&r.reasonWhole),'Issue titles and reasons must stay visible and whole '+context);
     check(c.rows.every(r=>r.statusWhole),'status marks must stay visible on every Issue row '+context);
     check(c.rows.every(r=>!r.overlap),'Issue reason and Agent ink must never overlap '+context);
     check(c.rows.every(r=>!r.visible||r.titleWidth+.5>=r.titleFloor),'Agent must yield before title falls below 16ch '+context);
     check(c.rows.every(r=>r.fonts.every(size=>size>=11)),'Agent text must be at least 11 px '+context);
     check(c.rows.every(r=>!r.visible||r.name===r.expected),'Agent must show the expected visible identity '+context);
     check(c.rows.every(r=>(!r.visible||r.whole)&&r.titleFits&&(detail?r.height>=37:r.height===37)&&r.scroll<=r.client)&&!c.overflow,'readable Agent facts must fit '+(detail?'the detail page ':'one line ')+context);
     check(c.rows.every(r=>r.title.includes(r.full)&&r.rowTitle.includes(r.full)),'full identity must stay in hover '+context);
     check(c.actualGutter===c.gutter,'readable holder check must install classic scrollbars '+context);
    }
   }
  }
 } finally {await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});}
 return results;
}

// Self-contained browser probe: only displayed text contributes to geometry.
function readableCases(detail, wholeText) {
 const ruler=document.createElement('span');
 ruler.style.cssText='display:block;position:fixed;inline-size:16ch;visibility:hidden;left:0;top:0';document.body.append(ruler);
 const results=[],visibleText=node=>{
  const walk=document.createTreeWalker(node,NodeFilter.SHOW_TEXT);let text='',n;
  while(n=walk.nextNode())if(n.parentElement.checkVisibility())text+=n.textContent;
  return text;
 };
 for(const [sans,mono] of [['Nimbus Sans','Noto Mono'],['Liberation Sans','Liberation Mono']])for(const gutter of [15,17])for(const palette of ['auto','dark','light','mono','color']){
  readableSheet.replaceSync(':root{--mono:"'+mono+'";overflow-y:scroll!important;scrollbar-gutter:stable!important}body{font-family:"'+sans+'"}.blocked-reason{font-family:"'+mono+'"}html::-webkit-scrollbar{width:'+gutter+'px;height:'+gutter+'px}');
  theme(palette);dispatchEvent(new Event('resize'));
  const holders=[...document.querySelectorAll(detail?'.issue .holder':'.issues a.row > .holder')];
  const rows=holders.map(holder=>{
   const row=holder.closest('.row'),box=row.getBoundingClientRect(),name=holder.querySelector('.holder-name');
   const id=detail?Number(location.pathname.split('/').at(-1)):Number(row.dataset.key);
   const issue=[...workspaceData.issues,...workspaceData.milestones].find(i=>i.id===id),lock=issue.lock||issue.last_worker;
   const full=lock?lock.agent+'@'+lock.host:'',expected=lock?(issue.lock?'':'was ')+lock.agent+(detail||innerWidth>=820?'@'+lock.host:''):'—';
   const whole=(!name||getComputedStyle(name).textOverflow!=='ellipsis')&&wholeText(holder);
   const title=row.querySelector('.issue-title'),caption=title?.querySelector('.title'),reason=title?.querySelector('.blocked-reason,.issue-reason');
   if(caption)ruler.style.font=getComputedStyle(caption).font;
   const titleWidth=caption?.clientWidth||0,titleFloor=caption?Math.min(caption.scrollWidth,ruler.getBoundingClientRect().width):0;
   // Filtered tabs omit Status; every mark in the All view is a primary fact.
   const mark=row.querySelector('.state > .mark,.state > .status-info'),markBox=mark?.getBoundingClientRect(),markSize=mark?.classList.contains('status-info')?12:7;
   const statusWhole=detail||(!row.closest(".lens-all")&&!mark)||!!mark&&mark.checkVisibility()&&markBox.width===markSize&&markBox.height===markSize&&markBox.left>=box.left-.5&&markBox.right<=box.right+.5;
   const agentBox=holder.getBoundingClientRect(),ink=document.createRange();if(reason)ink.selectNodeContents(reason);
   const overlap=!!reason&&holder.checkVisibility()&&[...ink.getClientRects()].some(r=>Math.min(r.right,agentBox.right)-Math.max(r.left,agentBox.left)>.5&&Math.min(r.bottom,agentBox.bottom)-Math.max(r.top,agentBox.top)>.5);
   return {id,full,expected,overlap,statusWhole,titleWidth,titleFloor,name:name?visibleText(name):holder.textContent,visible:holder.checkVisibility(),title:holder.title||'—',rowTitle:detail?holder.title:row.title,
    issueVisible:detail||!!caption&&caption.checkVisibility()&&caption.getBoundingClientRect().width>0,reasonVisible:!reason||reason.checkVisibility(),reasonWhole:!reason||wholeText(reason),
    titleFits:!title||!title.checkVisibility()||title.scrollWidth<=title.clientWidth,
    fonts:[holder,...holder.querySelectorAll('.holder-name,.holder-name *,.holder-age')].filter(n=>n.checkVisibility()).map(n=>parseFloat(getComputedStyle(n).fontSize)),
    whole,height:box.height,scroll:row.scrollWidth,client:row.clientWidth};
  });
  results.push({sans,gutter,palette,hidden:!detail&&document.querySelector('.issues').classList.contains('agent-hidden'),secondary:!detail&&[...document.querySelectorAll('.issues :is(.place,.touched,.labels)')].some(n=>n.checkVisibility()),actualGutter:innerWidth-document.documentElement.clientWidth,overflow:document.documentElement.scrollWidth>document.documentElement.clientWidth,items:detail?1:document.querySelectorAll('.issues a.row').length,rows});
 }
 ruler.remove();return results;
}

// Measure text ink, including inline host fragments, through actual clips.
function paintedWhole(node) {
 const row=node.closest('.row')?.getBoundingClientRect(),root=document.documentElement;
 const walk=document.createTreeWalker(node,NodeFilter.SHOW_TEXT);let text;
 while(text=walk.nextNode()) {
  if(!text.textContent.trim()||!text.parentElement.checkVisibility())continue;
  let left=Math.max(0,row?.left??0),right=Math.min(root.clientWidth,row?.right??root.clientWidth),top=row?.top??-Infinity,bottom=row?.bottom??Infinity;
  for(let parent=text.parentElement;parent;parent=parent.parentElement){
   const style=getComputedStyle(parent),edge=parent.getBoundingClientRect();
   if(['hidden','clip','auto','scroll'].includes(style.overflowX)&&edge.width){left=Math.max(left,edge.left);right=Math.min(right,edge.right);}
   if(['hidden','clip','auto','scroll'].includes(style.overflowY)&&edge.height){top=Math.max(top,edge.top);bottom=Math.min(bottom,edge.bottom);}
  }
  const range=document.createRange();range.selectNodeContents(text);
  if([...range.getClientRects()].filter(r=>r.width&&r.height).some(r=>r.left<left-.5||r.right>right+.5||r.top<top-.5||r.bottom>bottom+.5))return false;
 }
 return true;
}

export function holderBoundaryFixture() {
 const fixture=workspaceFixture(),base=fixture.issues[0];
 const identities=[{agent:'worker-123456789',host:'runner-123456789'},
  {agent:'agent-'.repeat(4),host:'runner-'.repeat(5)+'node1'}];
 check(identities[0].agent.length+identities[0].host.length+1===33&&identities[1].agent.length===24&&identities[1].host.length===40,'holder fixtures must match 33 and API maximum');
 const variants=identities.flatMap(identity=>['working','idle','blocked','merged','backlog','closed'].map(view=>({view,identity})));
 fixture.issues=variants.map(({view,identity},i)=>({...base,id:8000-i,milestone:102,state:view==='closed'?'closed':'open',title:'Readable identity '+i,
  work_status:view==='blocked'?'waiting':'todo',waiting_reason:view==='blocked'?'A'.repeat(40):undefined,
  delivery:view==='merged'?'released':'none',released_in:view==='merged'?'refs/tags/v0.30.46':undefined,
  lock:view==='working'?{...identity,vendor:'other',expires_at:'2026-11-16T20:25:00Z'}:null,
  last_worker:view==='working'?null:{...identity,vendor:'other',ended_at:view==='backlog'?'2026-11-16T20:21:00Z':'2026-11-16T04:22:00Z',expires_at:'2026-11-16T04:22:00Z'}}));
 fixture.milestones=[
  {...fixture.issues[6],id:102,title:'API maximum holder',kind:'milestone',milestone:null,counts:{open:10,closed:2}},
  {...fixture.issues[0],id:103,title:'33-character holder',kind:'milestone',milestone:null,counts:{open:0,closed:0}}
 ];
 // Ended claims are Idle; include never-claimed rows for Backlog as well.
 fixture.issues.push(...identities.map((_,i)=>({...base,id:7988-i,milestone:102,state:'open',title:'Unclaimed identity '+i,work_status:'todo',delivery:'none',lock:null,last_worker:null})));
 fixture.milestones[0].counts.open=12;
 fixture.counts={open:12,closed:2};fixture.agents={count:2,by_vendor:{other:2}};
 return fixture;
}

async function blockedReasonHome(client,id,reason) {
 await client.cdp('Emulation.setDeviceMetricsOverride',{width:320,height:900,deviceScaleFactor:1,mobile:false});
 await client.loaded('/issues/'+id,'.issue');await client.evaluate('screen.reading');
 await client.evaluate(`const sheet=new CSSStyleSheet();sheet.replaceSync('html{overflow-y:scroll!important;scrollbar-gutter:stable!important}html::-webkit-scrollbar{width:17px}');document.adoptedStyleSheets=[...document.adoptedStyleSheets,sheet]`);
 for(const palette of ['auto','dark','light','mono','color']) {
  const value=await client.evaluate(`(()=>{theme(${JSON.stringify(palette)});const n=document.querySelector('.fact-reason');return {text:n?.textContent,whole:!!n&&(${paintedWhole.toString()})(n),font:n&&parseFloat(getComputedStyle(n).fontSize)};})()`);
  check(value.text===reason&&value.whole&&value.font>=11,'blocked reason must remain whole in its detail home '+JSON.stringify({palette,value}));
 }
}

import {writeFile} from 'node:fs/promises';
import {check,step} from './cdp.mjs';
import {workspaceFixture,workspaceInjection} from './workspace-fixture.mjs';

// Whole Agent facts have the same home in every tab, the milestone list and detail.
export async function issueHolder(client) {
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
   for(const width of [320,375,520,700,819,820,1000,1440]) {
    await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:1000,deviceScaleFactor:1,mobile:false});
    for(const path of [...['all','working','review','blocked','idle','merged','backlog','closed'].map(view=>'/issues?view='+view+'&upstreams=*'),'/issues?kind=milestone&view=all&upstreams=*','/issues/71?upstreams=*']) {
     await client.loaded(path,path.startsWith('/issues/71')?'.issue .holder':'.issues');await client.evaluate('screen.reading');
     const metrics=await client.evaluate(`(()=>{
      const whole=${paintedWhole.toString()};
      const shown=node=>node.checkVisibility();
      const visibleText=node=>{const walk=document.createTreeWalker(node,NodeFilter.SHOW_TEXT);let text='',n;while(n=walk.nextNode())if(shown(n.parentElement))text+=n.textContent;return text;};
      return {overflow:document.documentElement.scrollWidth>document.documentElement.clientWidth,
       holders:[...document.querySelectorAll('.issues a.row > .holder,.issue .holder')].map(node=>({text:node.textContent,visible:shown(node),name:node.querySelector('.holder-name')?.textContent,nameWhole:!shown(node)||!node.querySelector('.holder-name')||whole(node.querySelector('.holder-name'))&&getComputedStyle(node.querySelector('.holder-name')).textOverflow!=='ellipsis',age:node.querySelector('.holder-age')?.checkVisibility()})),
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
     check(metrics.holders.every(h=>h.visible),'Agent column must show at every width '+context);
     check(metrics.holders.every(h=>h.nameWhole),'Agent names must stay whole '+context);
     check(metrics.holders.every(h=>!h.name||h.age===(width>=820||path.startsWith('/issues/71'))),'Agent ages hide below 820 in lists '+context);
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

// Include bounds absent from the example server: 16+16 and API-maximum 24+40.
export async function holderReadable(client) {
 step('readable Agent identities at API bounds');
 const fixture=holderBoundaryFixture(),results=[];
 const paths=[...['all','working','idle','blocked','merged','backlog','closed'].map(view=>'/issues?view='+view),'/issues?kind=milestone&view=all',
  ...[8000,7994,7999,7993].flatMap(id=>['description','runs'].map(tab=>'/issues/'+id+'?tab='+tab))];
 const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:workspaceInjection(fixture)});
 try {
  for(const path of paths) {
   const detail=/^\/issues\//.test(path);
   await client.loaded(path,detail?'.issue .holder':'.issues');await client.evaluate('screen.reading');
   await client.evaluate(`(async()=>{window.readableSheet=new CSSStyleSheet();document.adoptedStyleSheets=[readableSheet];for(const family of ['Nimbus Sans','Noto Mono','Liberation Sans','Liberation Mono']){const face=new FontFace(family,'local("'+family+'")');await face.load();document.fonts.add(face);}})()`);
   for(const width of [320,375,520,700,819,820,1000,1100,1440]) {
    await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:1000,deviceScaleFactor:1,mobile:false});
    const cases=await client.evaluate('('+readableCases.toString()+')('+detail+','+paintedWhole.toString()+')');
    results.push({path,width,detail,cases});
    await writeFile(client.artifacts+'/holder-readable.json',JSON.stringify(results,null,2)+'\n');
    if(['/issues?view=all','/issues/7994?tab=description','/issues/7994?tab=runs'].includes(path)&&[320,820,1100,1440].includes(width)){
     const shot=await client.cdp('Page.captureScreenshot',{format:'png'});await writeFile(client.artifacts+'/readable-'+(detail?(path.includes('description')?'description':'runs'):'list')+'-'+width+'.png',Buffer.from(shot.data,'base64'));
    }
    for(const c of cases){const context=JSON.stringify({path,width,...c});
     check(c.rows.length>0&&c.rows.length===c.items,'every issue must draw Agent once '+context);
     check(c.rows.every(r=>r.visible),'Agent column must show at every width '+context);
     check(c.rows.every(r=>r.fonts.every(size=>size>=11)),'Agent text must be at least 11 px '+context);
     check(c.rows.every(r=>r.name===r.expected),'Agent must show the expected visible identity '+context);
     check(c.rows.every(r=>r.whole&&r.titleFits&&(detail?r.height>=37:r.height===37)&&r.scroll<=r.client)&&!c.overflow,'readable Agent facts must fit '+(detail?'the detail page ':'one line ')+context);
     check(c.rows.every(r=>r.title.includes(r.full)),'full identity must stay in hover '+context);
     check(c.actualGutter===c.gutter,'readable holder check must install classic scrollbars '+context);
    }
   }
  }
 } finally {await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});}
 return results;
}

// Self-contained browser probe: only displayed text contributes to geometry.
function readableCases(detail, wholeText) {
 const results=[],visibleText=node=>{
  const walk=document.createTreeWalker(node,NodeFilter.SHOW_TEXT);let text='',n;
  while(n=walk.nextNode())if(n.parentElement.checkVisibility())text+=n.textContent;
  return text;
 };
 for(const [sans,mono] of [['Nimbus Sans','Noto Mono'],['Liberation Sans','Liberation Mono']])for(const gutter of [15,17])for(const palette of ['auto','dark','light','mono','color']){
  readableSheet.replaceSync(':root{--mono:"'+mono+'";overflow-y:scroll!important;scrollbar-gutter:stable!important}body{font-family:"'+sans+'"}html::-webkit-scrollbar{width:'+gutter+'px;height:'+gutter+'px}');
  theme(palette);dispatchEvent(new Event('resize'));
  const holders=[...document.querySelectorAll(detail?'.issue .holder':'.issues a.row > .holder')];
  const rows=holders.map(holder=>{
   const row=holder.closest('.row'),box=row.getBoundingClientRect(),name=holder.querySelector('.holder-name');
   const id=detail?Number(location.pathname.split('/').at(-1)):Number(row.dataset.key);
   const issue=[...workspaceData.issues,...workspaceData.milestones].find(i=>i.id===id),lock=issue.lock||issue.last_worker;
   const full=lock.agent+'@'+lock.host,expected=(issue.lock?'':'was ')+lock.agent+(detail||innerWidth>=820?'@'+lock.host:'');
   const whole=!!name&&getComputedStyle(name).textOverflow!=='ellipsis'&&wholeText(holder);
   const title=row.querySelector('.issue-title');
   return {id,full,expected,name:name?visibleText(name):holder.textContent,visible:holder.checkVisibility(),title:holder.title,
    titleFits:!title||!title.checkVisibility()||title.scrollWidth<=title.clientWidth,
    fonts:[holder,...holder.querySelectorAll('.holder-name,.holder-name *,.holder-age')].filter(n=>n.checkVisibility()).map(n=>parseFloat(getComputedStyle(n).fontSize)),
    whole,height:box.height,scroll:row.scrollWidth,client:row.clientWidth};
  });
  results.push({sans,gutter,palette,actualGutter:innerWidth-document.documentElement.clientWidth,overflow:document.documentElement.scrollWidth>document.documentElement.clientWidth,items:detail?1:document.querySelectorAll('.issues a.row').length,rows});
 }
 return results;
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
 fixture.counts={open:10,closed:2};fixture.agents={count:2,by_vendor:{other:2}};
 return fixture;
}

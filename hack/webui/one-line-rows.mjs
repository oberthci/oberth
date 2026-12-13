import {ruleLayout} from './rule-layout.mjs';
import {writeFile} from 'node:fs/promises';
import {check,step} from './cdp.mjs';
import {workspaceFixture,workspaceInjection} from './workspace-fixture.mjs';
import {issueColumns} from './issue-columns.mjs';
import {checkIssueFacts} from './issue-detail-whole.mjs';
import {inlineFontDraw} from './layout-checks.mjs';

// Include every breakpoint used by the existing row/capture suites, both sides
// of the workspace breakpoints, and desktop/phone delivery sizes.
const widths=[320,339,340,359,360,383,384,400,410,411,430,499,500,519,520,599,600,619,620,679,680,759,760,768,780,798,800,819,820,839,840,860,899,900,919,920,960,1024,1099,1100,1101,1199,1200,1201,1279,1280,1339,1340,1440,1579,1580,1600,1920];
export async function noRowScrollbars(client,context) {
 const cells=await client.evaluate(`[...document.querySelectorAll('main .row *,main .setting-row *,main .issue-group *,main .ms-row *')].filter(cell=>cell.checkVisibility()).map(cell=>{
  const style=getComputedStyle(cell);
  return {text:cell.textContent,overflowX:style.overflowX,overflowY:style.overflowY};
 }).filter(cell=>[cell.overflowX,cell.overflowY].some(value=>value==='auto'||value==='scroll'))`);
 check(cells.length===0,'scrollable cell in one-line row '+JSON.stringify({context,cells}));
}
// Font metrics differ between browser builds: one drew a monospace duration on a system-font line 1px
// taller and the row grew to 38px. Draw every inline run of another font or size 1.5 times larger; no
// one-line row may grow, so its height never depends on how a browser draws its fonts.
export async function tallerDraw(client,context,selector='main .row,main .setting-row') {
 const grown=await client.evaluate(`(()=>{
  const rows=[...document.querySelectorAll(${JSON.stringify(selector)})].filter(row=>row.checkVisibility()&&!row.matches('.issue-detail-workspace .page-fact'));
  const {normal:before,enlarged:after}=(${inlineFontDraw.toString()})(rows,()=>rows.map(row=>row.getBoundingClientRect().height));
  return rows.map((row,index)=>({row:row.className,text:row.textContent.slice(0,80),before:before[index],after:after[index]})).filter(row=>row.after>row.before+.5);
 })()`);
 check(!grown.length,'row height depends on font metrics '+JSON.stringify({context,grown}));
}
const themes=['auto','dark','light','mono','color'];
export function assertWorkspaceReads(client) {
  check(!client.requests.some(request=>request.path==='/mcp'&&/issue_(create|update|close|lock)/.test(request.body||'')),'workspace made a mutation');
}

export async function oneLineRows(client) {
 const columns=await issueColumns(client);
 step('workspace one-line rows');
 const results=[];
 const fixture=workspaceFixture(true);
 fixture.issues[0].labels=['security review','verified in walk','whole chip'];
 const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:workspaceInjection(fixture)});
 try {
  const previous=new Map();
  for(const width of widths) {
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:1000,deviceScaleFactor:1,mobile:false});
   for(const [path,selector] of [['/issues?view=all','.issues a.row'],['/issues/12154?tab=activity','.issue-event']]) {
    await client.loaded(path,selector);
    for(const theme of themes) {
     const metrics=await client.evaluate(`(()=>{
      theme(${JSON.stringify(theme)});
      const visible=node=>{if(!node.checkVisibility())return false;const box=node.getBoundingClientRect();for(let parent=node.parentElement;parent;parent=parent.parentElement){if(getComputedStyle(parent).overflow==='hidden'){const clip=parent.getBoundingClientRect();if(box.top>=clip.bottom||box.bottom<=clip.top)return false;}}return true;};
      const whole=node=>{const box=node.getBoundingClientRect(),range=document.createRange();range.selectNodeContents(node);return [...range.getClientRects()].filter(r=>r.width).every(r=>r.left>=box.left-.5&&r.right<=box.right+.5);};
      const list=document.querySelector('.issues'),fit=['labels-hidden','agent-room','agent-hidden'].filter(c=>list?.classList.contains(c));
      list?.classList.remove(...fit);
      const baseColumns=list?[...list.querySelector('a.row').children].map((n,i)=>visible(n)?i:null).filter(i=>i!==null).join(','):'';
      list?.classList.add(...fit);
      const rows=[...document.querySelectorAll('.issues a.row,.issue-group,.milestones .row,.issue-event')].filter(row=>visible(row)&&!row.closest('.page-fact'));
      return {baseColumns,font:list?getComputedStyle(list).font:'',available:document.querySelector('.issues')?.clientWidth||document.documentElement.clientWidth,hostShown:!!document.querySelector('.issues .holder-host')?.checkVisibility(),overflow:document.documentElement.scrollWidth>innerWidth,rows:rows.map(row=>({height:row.getBoundingClientRect().height,detailAgent:!!row.closest('.issue')&&!!row.querySelector('.holder'),expected:row.classList.contains('ms-title')?44:row.classList.contains('head')?38:37,line:getComputedStyle(row).lineHeight,cells:[...row.children].filter(visible).map(cell=>cell.getBoundingClientRect().height)})),
       names:[...document.querySelectorAll('.title,.host,.account,.activity-name,.milestone-name')].filter(node=>visible(node)&&node.textContent&&!node.closest('.head')).map(node=>({text:node.textContent,title:node.title,cut:node.scrollWidth>node.clientWidth,overflow:getComputedStyle(node).textOverflow})),
       facts:[...document.querySelectorAll('.status-word,.reason,.issue-label')].filter(visible).map(node=>({text:node.textContent,whole:whole(node),overflow:getComputedStyle(node).textOverflow})),
       columns:[...document.querySelector('.issues a.row,.issue-event').children].map((node,i)=>visible(node)?i:null).filter(i=>i!==null),
       titles:[...document.querySelectorAll('.issues a.row:not(:has(.holder-name)) .issue-title:not(:has(.issue-reason,.blocked-reason)) .title')].map(node=>({width:node.clientWidth,textWidth:node.scrollWidth}))};
     })()`);
     await ruleLayout(client,{path,width,theme,rowProfile:'workspace',fixture:'workspace long content'});
     const context=JSON.stringify({width,theme,path,...metrics});
     await noRowScrollbars(client,{width,theme,path});
     await tallerDraw(client,{width,theme,path});
     if(path.startsWith('/issues/'))await checkIssueFacts(client,{width,theme,path},true);
     check(!metrics.overflow&&metrics.rows.length>0,'workspace overflow or fixture absent '+context);
     check(metrics.rows.every(row=>row.detailAgent?row.height>=37:row.height===row.expected&&row.cells.every(height=>height<=22)),'workspace row wrapped '+context);
     check(metrics.names.every(name=>name.title&&(!name.cut||name.overflow==='ellipsis')),'name lacks full title or ellipsis '+context);
     check(metrics.facts.every(fact=>fact.whole&&fact.overflow!=='ellipsis'),'status, reason or label clipped '+context);
     if(width>=384&&(width<1100||width>=1340))check(metrics.titles.every(title=>title.textWidth<=title.width),'40-character issue title cut '+context);
     const key=theme+path+metrics.hostShown+metrics.baseColumns+metrics.font,prior=previous.get(key);
     // Compare retention within the same font and responsive column inputs; new columns can force a fit stage.
     check(!prior||metrics.available<prior.available||prior.columns.every(column=>metrics.columns.includes(column)),'columns disappear despite more room '+context);
     previous.set(key,{available:metrics.available,columns:metrics.columns});
     results.push({width,theme,path,rows:metrics.rows.length});
    }
   }
  }
 } finally {await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});}
 // Every workspace tab uses the same columns and keeps complete reasons on one line.
 const allViews=workspaceFixture(),base=allViews.issues[0];
 allViews.issues=['working','review','blocked','idle','merged','backlog','closed'].map((view,i)=>({...base,id:700-i,milestone:102,state:view==='closed'?'closed':'open',
  work_status:view==='review'?'review':['blocked','merged'].includes(view)?'waiting':'todo',delivery:view==='merged'?'released':'none',released_in:view==='merged'?'refs/tags/v0.30.46':undefined,
  waiting_reason:['blocked','merged'].includes(view)?'W'.repeat(40):undefined,lock:view==='working'?{agent:'agent-b',host:'builder',vendor:'chatgpt',expires_at:'2026-11-16T20:25:00Z'}:null,
  last_worker:view==='idle'?{agent:'previous',host:'builder',ended_at:'2026-11-16T17:22:00Z'}:null}));
 const viewsInjection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:workspaceInjection(allViews)});
 try {
  for(const view of ['all','working','review','blocked','idle','merged','backlog','closed'])for(const width of [320,375,700,1000,1440]){
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:1000,deviceScaleFactor:1,mobile:false});await client.loaded('/issues?view='+view,'.issues a.row');
   for(const palette of ['auto','dark','light','mono','color']){
    await client.evaluate(`theme(${JSON.stringify(palette)})`);
    const geometry=await client.evaluate(`(()=>{
     const rows=[...document.querySelectorAll('.issues a.row')],heads=[...document.querySelectorAll('.column-heading')].map(n=>n.textContent);
     const whole=n=>{const r=n.getBoundingClientRect(),range=document.createRange();range.selectNodeContents(n);return [...range.getClientRects()].filter(b=>b.width).every(b=>b.left>=r.left-.5&&b.right<=r.right+.5);};
     return {heads,overflow:document.documentElement.scrollWidth>innerWidth,rows:rows.map(r=>({height:r.getBoundingClientRect().height,scroll:r.scrollWidth>r.clientWidth,cells:r.children.length})),reasons:[...document.querySelectorAll('.blocked-reason,.issue-reason')].filter(n=>n.checkVisibility()).map(n=>({text:n.textContent,whole:whole(n)}))};
    })()`);
    const expected=view==='all'?'#|Issue|Repo|Status|Agent|Last activity':'#|Issue|Repo|Agent|Last activity';
    check(geometry.heads.join('|')===expected&&!geometry.overflow&&geometry.rows.every(r=>r.height===37&&!r.scroll&&r.cells===geometry.heads.length)&&geometry.reasons.every(r=>r.whole),'every issue tab must use one column set and whole reasons '+JSON.stringify({view,width,palette,geometry}));
    if(['all','merged'].includes(view))check(geometry.reasons.some(r=>r.text==='released v0.30.46'),'released title reason must use the bare version');
    results.push({view,width,palette,rows:geometry.rows.length});
   }
  }
 }finally{await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:viewsInjection.identifier});}
 const scene=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:workspaceInjection(workspaceFixture())});
 try {
  await client.cdp('Emulation.setDeviceMetricsOverride',{width:1600,height:1000,deviceScaleFactor:1,mobile:false});
  await client.loaded('/issues?view=all','.issues a.row');
  check(await client.evaluate(`document.querySelectorAll('.issues a.row').length===11&&document.querySelectorAll('.ltab').length===8&&[...document.querySelectorAll('.issues .issue-group')].some(n=>n.textContent.includes('Upgrade without downtime'))`),'workspace grouping or chips missing');
  check(await client.evaluate(`document.querySelector('.tab-agents .workspace-stat').textContent==='3 agents online'&&document.querySelector('.tab-agents .workspace-stat').title.includes('ChatGPT 1')&&!document.querySelector('.issue-stats')&&!document.querySelector('main').textContent.includes('finished, not closed')`),'wire presence misplaced or redundant finished strip returned');
  await client.loaded('/issues?view=merged','.issues a.row');
  check(await client.evaluate(`[...document.querySelectorAll('.issues a.row')].map(row=>row.dataset.key).sort().join()==='12145,12150,12153'`),'Merged must list delivered issues ahead of their live claims');
  for(const [query,count] of [['view=all&milestone=101',6],['view=all&milestone=102',2],['view=all&unassigned=true',2],['kind=milestone&view=closed',1],['view=merged',0],['view=all&query=Wrapper',2]]) {
   const emptyMerged=query==='view=merged'?await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:"workspaceData.issues.forEach(issue=>issue.delivery='none');"}):null;
   try {
    await client.loaded('/issues?'+query,count?'.issues a.row':'.issues .empty');
    check(await client.evaluate(`document.querySelectorAll('.issues a.row').length===${count}`),'workspace filter failed '+query);
    if(query==='view=all&milestone=101')check(await client.evaluate(`document.querySelector('.issue-group').textContent.includes('6 on this page')`),'parent scope header did not count its child issues');
   }finally{if(emptyMerged)await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:emptyMerged.identifier});}
  }
  await client.loaded('/issues/12154?tab=activity','.issue-event');
  check(await client.evaluate(`document.querySelector('.issue-events .activity-name').textContent==='last call · 8 calls'&&document.querySelector('.issue-events time').dateTime==='2026-11-16T20:20:00Z'&&document.querySelector('.issue-events .online')`),'activity wire fields missing');
  await client.loaded('/issues/12153?tab=description','.issue h1');
  check(await client.evaluate(`[...document.querySelectorAll('.page-fact')].find(n=>n.firstChild.textContent==='Delivery').textContent.includes('released')`),'delivery evidence missing from its own fact');
  await client.loaded('/issues?view=all&milestone=102','.issues a.row');
  await client.evaluate(`document.querySelector('.issues a.row').click()`);
  check(await client.evaluate(`(async()=>{await screen.reading;return location.search.includes('milestone=102')&&document.querySelector('.back').search.includes('milestone=102')})()`),'issue backlink lost milestone choice');
  for(const width of [1600,430])for(const [page,path,selector] of [['issues','/issues','.issues a.row'],['issue','/issues/12154?tab=activity','.issue-event']]) {
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:1000,deviceScaleFactor:1,mobile:false});
   await client.loaded(path,selector);
   await client.evaluate(`theme('dark');`);
   const capture=await client.cdp('Page.captureScreenshot',{format:'png'});
   await writeFile(`${client.artifacts}/IWS-INT-${page}-${width}.png`,Buffer.from(capture.data,'base64'));
  }
  check(await client.evaluate(`[...document.querySelectorAll('.page-fact')].find(n=>n.firstChild.textContent==='Agent').textContent.includes('builder')&&document.querySelectorAll('.issue-events a').length===2&&!document.querySelector('main button:not(.status-info)')`),'detail evidence, links or read-only behavior wrong');
  assertWorkspaceReads(client);
 } finally {
  await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:scene.identifier});
  await client.evaluate(`theme('auto')`);
  await client.cdp('Emulation.setDeviceMetricsOverride',{width:1280,height:900,deviceScaleFactor:1,mobile:false});
 }
 await client.loaded('/issues?view=merged','.issues .empty');
 check(await client.evaluate(`!document.querySelector('#notice').textContent&&!document.querySelector('.issues a.row')`),'absent delivery fields broke the empty Merged view');
 await client.loaded('/issues/70?tab=activity','.issue h1');
 check(await client.evaluate(`!document.querySelector('.issue-events')&&document.querySelector('.issue-history').textContent.includes('No activity recorded yet')`),'absent activity did not show its empty state');
 return {columns,rows:results};
}

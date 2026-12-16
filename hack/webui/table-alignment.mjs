import {check} from './cdp.mjs';
import {workspaceFixture,workspaceInjection} from './workspace-fixture.mjs';

// Measure the shared column edges, and the painted edge of plain text/number
// cells. Badges keep their own internal padding; their column edge must align.
export function tableGeometry() {
 const ink=node=>{
  const walker=document.createTreeWalker(node,NodeFilter.SHOW_TEXT),rects=[];let text;
  while((text=walker.nextNode()))if(text.parentElement.checkVisibility()&&text.data.trim()) {
   const range=document.createRange();range.selectNodeContents(text);rects.push(...range.getClientRects());
  }
  return rects.length?{left:Math.min(...rects.map(r=>r.left)),right:Math.max(...rects.map(r=>r.right))}:node.getBoundingClientRect();
 };
 const tables=[
  ['.repos','.row:not(.head)', ['left','left','left','right','right','left']],
  ['.runs','.row:not(.head)', ['left','left','left','right','left']],
  ['.run-side','.ms-row', ['left','right']],
  ['.issues','.row:not(.head)',null],
  ['.milestones:not(.run-side):not(.page-side)','.ms-row:not(.priority-row)', ['left','right']],
  ['.agents-list','.online-agent', ['left','left','left','left']],
  ['.settings-table','.setting-row:not(.head)', ['left','left','left']],
 ];
 const columns=[];
 for(const [selector,rows,sides] of tables)for(const table of document.querySelectorAll(selector)) {
  const head=table.querySelector('.head');if(!head?.checkVisibility())continue;
  for(const [index,header] of [...head.children].entries()) {
   if(!header.checkVisibility()||getComputedStyle(header).visibility==='hidden')continue;
   const side=sides?.[index]||(header.matches('.touched')?'right':'left');
   const h=header.getBoundingClientRect(),hi=ink(header);
   for(const row of table.querySelectorAll(rows)) {
    const cell=row.children[index];if(!cell?.checkVisibility())continue;
    const box=cell.getBoundingClientRect(),ci=ink(cell);
    const plain=!cell.children.length||cell.matches('.when,.repo-when,.touched,.issue-id,.ms-count,.agent-state');
    columns.push({table:selector,label:header.textContent,side,headerEdge:h[side],cellEdge:box[side],headerInk:hi[side],cellInk:ci[side],plain:plain&&!!cell.textContent.trim(),align:getComputedStyle(cell).textAlign});
   }
  }
 }
 const markers=[...document.querySelectorAll('.repos .key-source')].filter(n=>n.checkVisibility()).map(n=>({gap:n.getBoundingClientRect().left-Math.min(ink(n.previousElementSibling).right,n.previousElementSibling.getBoundingClientRect().right)}));
 const history=[...document.querySelectorAll('.repos .repo-history')].filter(n=>n.checkVisibility()).map(n=>({header:ink(n).right,gap:ink(n.nextElementSibling).left-ink(n).right,minimumGap:parseFloat(getComputedStyle(n).getPropertyValue('--space-3')),cells:[...n.closest('.repos').querySelectorAll('.recent')].map(c=>c.getBoundingClientRect().right)}));
 const stats=[...document.querySelectorAll('.hold-stats-table .setting-row > span:last-child')].filter(n=>n.checkVisibility()&&n.textContent.trim()).map(n=>({right:n.getBoundingClientRect().right,ink:ink(n).right,padding:parseFloat(getComputedStyle(n).paddingRight)}));
 return {columns,markers,history,stats,heads:[...document.querySelectorAll('.row.head > span,.setting-row.head > span')].map(n=>n.textContent),priorityLine:!!document.querySelector('.priority-counts'),overflow:document.documentElement.scrollWidth>innerWidth};
}

export function assertTableGeometry(value,context='') {
 check(!value.overflow,'table document overflow '+context);
 check(value.heads.every(text=>!/^\p{Ll}/u.test(text)),'table header starts lowercase '+context);
 check(!value.priorityLine,'no separate priority-count line '+context);
 for(const c of value.columns) {
  check(Math.abs(c.headerEdge-c.cellEdge)<1,'table column edges '+JSON.stringify({context,...c}));
  if(c.plain)check(Math.abs(c.headerInk-c.cellInk)<1,'table text alignment '+JSON.stringify({context,...c}));
 }
 check(value.markers.every(m=>m.gap>=0&&m.gap<=8),'repository source mark stays beside name '+JSON.stringify({context,markers:value.markers}));
 check(value.history.every(h=>h.cells.every(right=>Math.abs(h.header-right)<1)),'history heading aligns right '+context);
 check(value.history.every(h=>h.gap>=h.minimumGap-.5),'history and reason headings have a visible column gap '+context);
 check(value.stats.every(s=>Math.abs(s.right-s.padding-s.ink)<1),'statistics numbers align right '+context);
}

export async function tableAlignment(client) {
 const fixture=workspaceFixture();
 fixture.agents.rows.forEach((agent,index)=>{agent.state=index?'gone':'connected';agent.last_action={operation:'run_wait',at:'2026-11-16T20:20:00Z'};});
 const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:workspaceInjection(fixture)+`
  const repoFetch=fetch;window.fetch=async(path,options)=>{
   const response=await repoFetch(path,options);
   if(new URL(path,location.href).pathname!=='/api/repos')return response;
   const data=await response.json();data.repositories[0].ssh_identity={source:'upstream'};
   return new Response(JSON.stringify(data));
  };`}),results=[];
 try {
  for(const width of [1440,1280,390])for(const palette of ['light','dark']) {
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false});
   for(const path of ['/repos','/runs?view=all','/issues?view=all','/issues?view=working','/issues?agents=online','/status']) {
    await client.loaded(path,'.workspace,.agents-panel');await client.evaluate('screen.reading');
    await client.evaluate(`theme(${JSON.stringify(palette)});document.fonts.ready`);
    if(path.startsWith('/runs'))await client.evaluate(`document.querySelector('.run-side .ms-row .ms-count').textContent='100000'`);
    if(path==='/status')await client.evaluate(`document.querySelector('.stats-details').open=true;screen.reading`);
    const value=await client.evaluate(`(${tableGeometry})()`);
    assertTableGeometry(value,`${path} ${width} ${palette}`);results.push({path,width,palette,...value});
   }
  }
 } finally {
  await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});
  await client.cdp('Emulation.clearDeviceMetricsOverride');
 }
 return results;
}

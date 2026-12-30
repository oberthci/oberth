import {check} from './cdp.mjs';
import {designWebData,designWebInjection} from './design-web.mjs';

export async function milestoneSegments(client) {
 await checkMilestoneTimeline(client);
 const fixture=designWebData();
 const sample=fixture.lists.issues, parent=sample.milestones[0].id;
 sample.issues=Array.from({length:108},(_,index)=>({id:900-index,title:'Example task',priority:'medium',
  view:index<91?'closed':'todo',repo:'origin/team/api',milestones:[parent]}));
 const [origin,mirror,third]=['origin','mirror','third'];
 fixture.catalog.upstreams.push({name:third});
 sample.milestones=[
  {id:parent,title:'Origin plan',upstream:origin,due:'2027-01-31'},
  {id:101,parent,title:'Origin first',upstream:origin},
  {id:102,parent,title:'Origin second',upstream:origin},
  {id:200,title:'Mirror plan',upstream:mirror},
  {id:201,parent:200,title:'Mirror child',upstream:mirror},
  {id:300,title:'Third plan',upstream:third},
  ...Array.from({length:16},(_,i)=>({id:301+i,parent:300,title:'Third child '+i,upstream:third})),
  {id:500,title:'Empty phase',upstream:origin}
 ].map(row=>({...row,state:'open'}));
 for (const [index, member] of [101,102].entries()) sample.issues[91+index].milestones = [member];
 for (const row of sample.milestones.filter(item=>item.parent && item.parent !== parent)) sample.issues.push({
  id:1000+row.id,title:'Phase task',priority:'medium',view:'todo',upstream:row.upstream,milestones:[row.id]
 });
 const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:designWebInjection(fixture)+`;
 {
  const native=window.fetch;
  window.fetch=async (path,options)=>{
   const url=new URL(path,location.href), response=await native(path,options);
   if(url.pathname!=='/api/issues'||url.searchParams.get('view')!=='closed')return response;
   const page=await response.json();
   page.unassigned_count=99999;
   page.milestones[0].count=9999;
   return new Response(JSON.stringify(page),{headers:response.headers});
  };
 }`});
 try {
  await client.loaded('/issues?q=upstream:origin+upstream:mirror+upstream:third','.issues-rail .pbar');
  const facts=await client.evaluate(`(()=>{
   const row=document.querySelector('.issues-rail .msr'), bar=row.querySelector('.pbar');
   return {fill:bar.firstChild.style.width,segments:bar.children.length,progress:row.querySelector('.small').textContent,rows:row.getBoundingClientRect().height};
  })()`);
  check(JSON.stringify(facts)===JSON.stringify({fill:'84%',segments:1,progress:'91/108',rows:37}),'milestone progress and count have one 37px row and one colour');
  const tree = () => client.evaluate(`[...document.querySelectorAll('.issues-rail .msr')].filter(row=>row.dataset.key!=='none')
   .map(row=>[Number(row.dataset.key),row.querySelector('.tree')?.textContent || '',!!row.querySelector('.msname.child')])`);
  const first = await tree();
  check(JSON.stringify(first.slice(0,7))===JSON.stringify([[parent,'',false],[101,'├',true],[102,'└',true],
   [200,'',false],[201,'└',true],[300,'',false],[301,'├',true]]),'milestone tree follows three server-ordered groups');
  await client.evaluate('document.querySelector(".issues-rail [data-key=milestone_before]").click(); screen.reading');
  const second=await tree();
  check(JSON.stringify(second)===JSON.stringify([[315,'',false],[316,'',false]]),'children without an on-page parent have no branch signs');
  await client.evaluate('document.querySelector(".issues-rail [data-key=milestone_after]").click(); screen.reading');
  check(JSON.stringify(await tree())===JSON.stringify(first),'newer milestone page restores the same tree');
  check(await client.evaluate('document.querySelector(".issues-rail .foot > span").textContent.endsWith("1 milestone left out")'),'server omitted count is visible');
  await client.loaded('/issues?q=is:open+milestone:%23'+parent,'.issues-rail .foot > a[href*="tab=timeline"]');
  check(await client.evaluate('document.querySelector(".issues-rail .foot > a").pathname')==='/issues/'+parent,'selected milestone opens its timeline');
  await client.loaded('/issues?q=is:open+milestone:%23101','.issues-rail .pbar');
  check(JSON.stringify(await tree())===JSON.stringify([[parent,'',false],[101,'└',true]]),'the selected child and its parent share one matching issue');
  check(await client.evaluate('document.querySelector(".issues-rail .foot > span").textContent.endsWith("21 milestones left out")'),'omitted count follows the list filter');
  await client.loaded('/issues?q=is:closed','.issues-rail [data-key=none]');
  for(const width of [390,1280,1480])for(const palette of ['light','dark']) {
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:844,deviceScaleFactor:1,mobile:false});
   await client.evaluate(`theme(${JSON.stringify(palette)}); document.fonts.ready`);
   const counts=await client.evaluate(`[...document.querySelectorAll('.issues-rail .msr:is(:first-of-type,[data-key=none])')].map(row=>{
    const cell=row.lastElementChild, box=cell.getBoundingClientRect(), range=document.createRange();
    range.selectNodeContents(cell);
    const ink=range.getBoundingClientRect();
    return {text:cell.textContent,whole:ink.left>=box.left-.5&&ink.right<=box.right+.5};
   })`);
   check(JSON.stringify(counts.map(count=>count.text))===JSON.stringify(['9,999','99,999'])&&counts.every(count=>count.whole),
    'closed milestone counts must fit their grid column '+JSON.stringify({width,palette,counts}));
  }
  return {...facts,first,second};
 } finally {
  await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});
  await client.evaluate('theme("dark")');
  await client.cdp('Emulation.clearDeviceMetricsOverride');
 }
}

async function checkMilestoneTimeline(client) {
 const fixture=designWebData(), parent={id:501,title:'January plan',kind:'milestone',state:'open',priority:'medium',
  upstream:'origin',start:'2026-12-28',due:'2027-01-31',body:'Read only',created_at:'2026-12-28T00:00:00Z',updated_at:'2026-12-28T00:00:00Z'};
 const day=i=>new Date(Date.parse(parent.start)+i*86400000).toISOString().slice(0,10);
 const bands=Array.from({length:5},(_,i)=>({id:502+i,title:'Week '+(i+1),start:day(i*7),due:day(i*7+6)}));
 const issues=['open','claimed','ready','released','closed'].map((state,i)=>({
  id:601+i,title:'Prepare component '+i,milestone:bands[i].id,state,overdue:i===0,repo:'origin/team/'+(i%2?'web':'api')
 }));
 const lanes=['Ari','Bea','Cam',''].map((owner,i)=>({owner,issues:i===0?[issues[0],issues[4]]:[issues[i]]}));
 const plan={parent,bands,lanes,today:day(7),refresh_seconds:3600};
 const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:designWebInjection(fixture)+`;
 {
  const native=window.fetch, plan=${JSON.stringify(plan)};
  window.renameTimelineIssue=()=>{plan.lanes[0].issues[0].title+=' revised';};
  window.fetch=async (path,options)=>{
   const url=new URL(path,location.href);
   if(url.pathname==='/api/issues/501')return Response.json(plan.parent);
   if(url.pathname==='/api/issues/501/timeline')return Response.json(plan);
   return native(path,options);
  };
 }`});
 try {
  await client.loaded('/issues/501?tab=timeline','.timeline-bar');
  for(const [width,palette] of [[1280,'light'],[375,'dark']]){
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:844,deviceScaleFactor:1,mobile:false});
   await client.evaluate(`theme(${JSON.stringify(palette)}); document.fonts.ready`);
   const facts=await client.evaluate(`(()=>{
    const box=document.querySelector('.timeline-scroll'), rows=[...box.querySelectorAll('.timeline-lane')];
    const bars=[...box.querySelectorAll('.timeline-bar')], name=rows[0].querySelector('.timeline-name');
    box.scrollLeft=0;
    const left=name.getBoundingClientRect().left;
    const firstDue=Math.min(...[...rows[0].querySelectorAll('.timeline-due')].map(line=>line.getBoundingClientRect().right));
    const gap=firstDue-bars[0].getBoundingClientRect().right, aligned=gap>=0&&gap<8;
    box.scrollLeft=500;
    return {
     lanes:rows.map(row=>[row.querySelector('strong').textContent,...[...row.querySelectorAll('a')].map(a=>a.pathname)]),
     states:bars.map(a=>a.dataset.state),colours:bars.map(a=>getComputedStyle(a.querySelector('span')).color),
     groups:bars.map(a=>getComputedStyle(a).borderLeftColor),overdue:bars.filter(a=>a.querySelector('strong')?.textContent==='Overdue').map(a=>a.pathname),
     weeks:box.querySelectorAll('.timeline-week').length,days:box.querySelectorAll('.timeline-track > time').length,
     lines:rows[0].querySelectorAll('.timeline-due').length,aligned,
     sticky:box.scrollLeft>0&&name.getBoundingClientRect().left===left&&document.documentElement.scrollWidth<=innerWidth
    };
   })()`);
   const kept=await client.evaluate(`(async()=>{
    const grid=()=>document.querySelector('.timeline-scroll');
    const before=grid(), left=before.scrollLeft;
    renameTimelineIssue();
    await screen.read();
    return before!==grid()&&grid().scrollLeft===left;
   })()`);
   check(kept,'timeline lost horizontal position after a live update');
   const expected=lanes.map(lane=>[lane.owner||'Unassigned',...lane.issues.map(i=>'/issues/'+i.id)]);
   check(JSON.stringify(facts.lanes)===JSON.stringify(expected),'timeline owner assignment '+JSON.stringify(facts));
   check(facts.days===35&&facts.weeks===5&&facts.lines===5&&facts.aligned&&facts.sticky,'timeline grid and sticky owners '+JSON.stringify(facts));
   check(facts.states.join()=== 'open,closed,claimed,ready,released'&&new Set(facts.colours).size===5,'timeline state colours '+JSON.stringify(facts));
   check(facts.groups[0]===facts.groups[1]&&facts.groups[0]!==facts.groups[2]&&facts.overdue.join()==='/issues/601','timeline repository and overdue mark '+JSON.stringify(facts));
  }
 } finally {
  await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});
  await client.evaluate('theme("dark")');
  await client.cdp('Emulation.clearDeviceMetricsOverride');
 }
}

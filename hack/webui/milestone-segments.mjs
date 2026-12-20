import {check} from './cdp.mjs';
import {designWebData,designWebInjection} from './design-web.mjs';

export async function milestoneSegments(client) {
 const fixture=designWebData();
 const sample=fixture.lists.issues, parent=sample.milestones[0].id;
 sample.issues=Array.from({length:108},(_,index)=>({id:900-index,title:'Example task',priority:'medium',
  view:index<91?'closed':'todo',repo:'origin/team/api',milestones:[parent]}));
 const [origin,mirror,third]=['origin','mirror','third'];
 fixture.catalog.upstreams.push({name:third});
 sample.milestones=[
  {id:parent,title:'Origin plan',upstream:origin},
  {id:101,parent,title:'Origin first',upstream:origin},
  {id:102,parent,title:'Origin second',upstream:origin},
  {id:200,title:'Mirror plan',upstream:mirror},
  {id:201,parent:200,title:'Mirror child',upstream:mirror},
  {id:300,title:'Third plan',upstream:third},
  ...Array.from({length:16},(_,i)=>({id:301+i,parent:300,title:'Third child '+i,upstream:third}))
 ].map(row=>({...row,state:'open'}));
 const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:designWebInjection(fixture)});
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
  return {...facts,first,second};
 } finally {
  await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});
 }
}

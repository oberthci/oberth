import {check} from './cdp.mjs';
import {designWebData,designWebInjection} from './design-web.mjs';

export async function milestoneSegments(client) {
 const fixture=designWebData();
 const sample=fixture.lists.issues, parent=sample.milestones[0].id;
 sample.issues=Array.from({length:108},(_,index)=>({id:900-index,title:'Example task',priority:'medium',
  view:index<91?'closed':'todo',repo:'origin/team/api',milestones:[parent]}));
 const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:designWebInjection(fixture)});
 try {
  await client.loaded('/issues','.issues-rail .pbar');
  const facts=await client.evaluate(`(()=>{
   const row=document.querySelector('.issues-rail .msr'), bar=row.querySelector('.pbar');
   return {fill:bar.firstChild.style.width,segments:bar.children.length,progress:row.querySelector('.small').textContent,rows:row.getBoundingClientRect().height};
  })()`);
  check(JSON.stringify(facts)===JSON.stringify({fill:'84%',segments:1,progress:'91/108',rows:37}),'milestone progress and count have one 37px row and one colour');
  return facts;
 } finally {
  await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});
 }
}

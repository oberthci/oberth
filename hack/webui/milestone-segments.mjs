import {check} from './cdp.mjs';
import {designWebData,designWebFixture} from './design-web.mjs';

export async function milestoneSegments(client) {
 const fixture=designWebData();
 Object.assign(fixture.lists.issues.milestones[0],{done:91,total:108});
 const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:'('+designWebFixture+')('+JSON.stringify(fixture)+')'});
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

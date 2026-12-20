import {check} from './cdp.mjs';
import {designWebData,designWebInjection} from './design-web.mjs';
import {ruleLayout} from './rule-layout.mjs';
import {listLoadingProtection} from './list-loading-protection.mjs';

export async function listRows(client) {
 await listLoadingProtection(client);
 const fixture=designWebData(), title='A long & complete issue title '+ 'with a branch and labels '.repeat(9);
 fixture.lists.issues.issues[0].title=title;
 fixture.lists.issues.issues[0].short_title=title;
 const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:designWebInjection(fixture)});
 try {
  for(const [width,height] of [[1480,900],[1000,900],[390,844],[320,844]]) {
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height,deviceScaleFactor:1,mobile:false});
   for(const kind of ['issues','runs','repos']) {
    await client.loaded('/'+kind,'.list-table a.row');
    const facts=await client.evaluate(`(()=>{
     const table=document.querySelector('.list-table'), row=table.querySelector('.row'), head=table.querySelector('.thead');
     const left=node=>[...node.children].map(cell=>cell.getBoundingClientRect().left);
     const scroll=table.closest('.scroll');
     return {row:left(row),head:left(head),title:row.title,overflow:document.documentElement.scrollWidth>innerWidth,
      height:row.getBoundingClientRect().height,scroll:scroll.scrollWidth,client:scroll.clientWidth};
    })()`);
    check(JSON.stringify(facts.row)===JSON.stringify(facts.head),'columns align '+JSON.stringify({kind,width,facts}));
    check(!facts.overflow&&facts.height===37,'list rows fit on one line '+JSON.stringify({kind,width,facts}));
    if(kind==='issues')check(facts.title===title,'authored title remains visible in full on hover');
    if(width<800)check(facts.scroll>facts.client,'narrow table scrolls inside its card');
    await ruleLayout(client,{path:'/'+kind,width});
   }
  }
  return {viewports:4,views:3};
 } finally {
  await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});
  await client.cdp('Emulation.clearDeviceMetricsOverride');
 }
}

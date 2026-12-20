import {check} from './cdp.mjs';
import {designWebData,designWebFixture} from './design-web.mjs';
export const ruleWidths=[320,375,700,1000,1440];
export const ruleThemes=['dark','light'];
export const ruleFonts=[['Nimbus Sans','Noto Mono'],['Liberation Sans','Liberation Mono']];
export const ruleGutters=[15,17];
export const ruleViews=[
 ...["all","running","held","failed-today","passed-today"].map(view=>["/runs?q=is:"+view,".runs-table"]),
 ...["all","attention","healthy"].map(view=>["/repos?q=is:"+view,".repos-table"]),
 ...["open","in-progress","idle","backlog","closed"].map(view=>["/issues?q=is:"+view,".issues-table"]),
 ["/status",".server-facts"],
];

export async function ruleChecks(client) {
 const fixture=designWebData();
 const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:'('+designWebFixture+')('+JSON.stringify(fixture)+')'});
 try {
  for(const [path,selector] of ruleViews){
   await client.loaded(path,selector);
   await client.evaluate('screen.reading');
   const rules=await client.evaluate(`(()=>{
    const list=document.querySelector('.list-table'), active=document.querySelector('.tab[aria-current=page]');
    const path=new URL(location.href), q=path.searchParams.get('q');
    return {active:active?.textContent, columns:list?.querySelector('.thead')?.children.length,
     rows:[...document.querySelectorAll('.list-table .row')].map(row=>({href:new URL(row.href).origin,height:row.getBoundingClientRect().height})),
     extra:[...path.searchParams.keys()].filter(key=>key!=='q'),q,
     overflow:document.documentElement.scrollWidth>innerWidth};
   })()`);
   check(!rules.extra.length&&!rules.overflow,'list URL and viewport are stable '+path);
   if(path!=='/status')check(rules.active&&rules.columns>0&&rules.rows.every(row=>row.href===client.origin&&row.height===37),'active view, row geometry and same origin '+path);
  }
  return {views:ruleViews.length};
 } finally {await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});}
}

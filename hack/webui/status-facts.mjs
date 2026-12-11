import {check} from './cdp.mjs';

// Status summaries are messages, not the one-line rows used by the lists.
export async function statusFacts(client,context,{baseline=false}={}) {
 const facts=await client.evaluate(`[...document.querySelectorAll('.server-facts .page-fact')].map(row=>{
  const value=row.querySelector('.fact-value'),box=value.getBoundingClientRect(),edge=row.getBoundingClientRect(),range=document.createRange();range.selectNodeContents(value);
  return {label:row.firstElementChild.textContent,text:value.textContent,title:value.title,visible:value.checkVisibility(),client:value.clientWidth,scroll:value.scrollWidth,height:value.clientHeight,scrollHeight:value.scrollHeight,
   whole:[...range.getClientRects()].filter(r=>r.width&&r.height).every(r=>r.left>=box.left-.5&&r.right<=box.right+.5&&r.top>=box.top-.5&&r.bottom<=box.bottom+.5&&r.bottom<=edge.bottom+.5),
   ellipsis:getComputedStyle(value).textOverflow==='ellipsis'};
 })`);
 if(!baseline)check(facts.length===6&&facts.every(fact=>fact.visible&&fact.text&&fact.text===fact.title&&fact.scroll<=fact.client&&fact.scrollHeight<=fact.height&&fact.whole),'Status fact values must be readable whole '+JSON.stringify({context,facts}));
 return facts;
}

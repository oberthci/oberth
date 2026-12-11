import {check} from './cdp.mjs';

// Status summaries are messages, not the one-line rows used by the lists.
export async function statusFacts(client,context,{baseline=false}={}) {
 const facts=await client.evaluate(`[...document.querySelectorAll('.server-facts .page-fact')].map(row=>{
  const value=row.querySelector('.fact-value'),box=value.getBoundingClientRect(),edge=row.getBoundingClientRect(),label=row.firstElementChild.getBoundingClientRect(),range=document.createRange();range.selectNodeContents(value);
  return {stacked:box.top>=label.bottom-.5,beside:box.left>=label.right-.5,rowHeight:edge.height,paddingTop:parseFloat(getComputedStyle(row).paddingTop),paddingBottom:parseFloat(getComputedStyle(row).paddingBottom),label:row.firstElementChild.textContent,text:value.textContent,title:value.title,visible:value.checkVisibility(),client:value.clientWidth,scroll:value.scrollWidth,height:value.clientHeight,scrollHeight:value.scrollHeight,
   whole:[...range.getClientRects()].filter(r=>r.width&&r.height).every(r=>r.left>=box.left-.5&&r.right<=box.right+.5&&r.top>=box.top-.5&&r.bottom<=box.bottom+.5&&r.bottom<=edge.bottom+.5),
   ellipsis:getComputedStyle(value).textOverflow==='ellipsis'};
 })`);
 if(!baseline)check(facts.length===4&&facts.every(fact=>!fact.ellipsis&&fact.visible&&fact.text&&(!fact.title||fact.text===fact.title)&&fact.scroll<=fact.client&&fact.scrollHeight<=fact.height&&fact.whole),'Status fact values must be readable whole '+JSON.stringify({context,facts}));
 if(!baseline)check(facts.every(fact=>context.width<600?fact.stacked:fact.beside),'Status fact labels must stack only below 600px '+JSON.stringify({context,facts}));
 if(!baseline&&context.width>=600)check(facts.every(fact=>fact.height>22||fact.rowHeight===37),'short Status facts must keep the original row height '+JSON.stringify({context,facts}));
 if(!baseline)check(facts.every(fact=>fact.paddingTop>=6&&fact.paddingBottom>=6),'Status facts must keep vertical padding when wrapped '+JSON.stringify({context,facts}));
 return facts;
}

import {check} from './cdp.mjs';

// Server facts keep one whole text line at every viewport width.
export async function statusFacts(client,context,{baseline=false}={}) {
 const facts=await client.evaluate(`[...document.querySelectorAll('.server-facts .page-fact')].map(row=>{
  const value=row.querySelector('.fact-value'),box=value.getBoundingClientRect(),edge=row.getBoundingClientRect(),label=row.firstElementChild.getBoundingClientRect(),range=document.createRange();range.selectNodeContents(value);
  return {titleRequired:["Version","Agents"].includes(row.firstElementChild.textContent),stacked:box.top>=label.bottom-.5,beside:box.left>=label.right-.5,rowHeight:edge.height,label:row.firstElementChild.textContent,text:value.textContent,title:value.title,visible:value.checkVisibility(),client:value.clientWidth,scroll:value.scrollWidth,height:value.clientHeight,scrollHeight:value.scrollHeight,
   textHeight:range.getBoundingClientRect().height,line:parseFloat(getComputedStyle(value).lineHeight),labelWhole:(()=>{const r=document.createRange();r.selectNodeContents(row.firstElementChild);const box=r.getBoundingClientRect();return box.width<=label.width+.5&&box.height<=parseFloat(getComputedStyle(row.firstElementChild).lineHeight)+.5&&box.top>=edge.top-.5&&box.bottom<=edge.bottom+.5;})(),
   whole:[...range.getClientRects()].filter(r=>r.width&&r.height).every(r=>r.left>=box.left-.5&&r.right<=box.right+.5&&r.right<=edge.right-parseFloat(getComputedStyle(row).paddingRight)+.5&&r.top>=box.top-.5&&r.bottom<=box.bottom+.5&&r.bottom<=edge.bottom+.5),
   font:parseFloat(getComputedStyle(value).fontSize),ellipsis:getComputedStyle(value).textOverflow==='ellipsis'};
 })`);
 if(!baseline)check(facts.length===4&&facts.every(fact=>!fact.ellipsis&&fact.font>=11&&fact.visible&&fact.text&&(fact.titleRequired?fact.text===fact.title:!fact.title||fact.text===fact.title)&&fact.scroll<=fact.client&&fact.scrollHeight<=fact.height&&fact.whole),'Status fact values must be readable whole '+JSON.stringify({context,facts}));
 if(!baseline)check(facts.every(fact=>fact.beside&&!fact.stacked&&fact.rowHeight===37&&fact.height<=fact.line+.5&&fact.textHeight<=fact.line+.5&&fact.labelWhole),'Status facts must remain single-line 37px rows '+JSON.stringify({context,facts}));
 return facts;
}

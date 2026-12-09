import {check} from './cdp.mjs';

// Generic page checks that any screen can run after it paints: a JavaScript
// value printed as text ("null", "undefined", "NaN", "[object Object]").
// Log output is data, not page text, so preformatted blocks are skipped.
export async function strayText(client,context) {
 const stray=await client.evaluate(`(()=>{
  const found=[],word=/^(null|undefined|NaN|\\[object Object\\])$/,inside=/\\b(undefined|NaN)\\b|\\[object Object\\]/;
  const walker=document.createTreeWalker(document.querySelector('main'),NodeFilter.SHOW_TEXT);
  for(let node=walker.nextNode();node;node=walker.nextNode()){
   const text=node.textContent.trim();
   if(!text||node.parentElement.closest('pre,code,textarea,.terminal'))continue;
   if(word.test(text)||inside.test(text))found.push({text,parent:node.parentElement.className||node.parentElement.tagName});
  }
  for(const node of document.querySelectorAll('main [title],main [aria-label]'))for(const name of ['title','aria-label']){
   const text=node.getAttribute(name);if(text&&(word.test(text.trim())||inside.test(text)))found.push({attribute:name,text,parent:node.className||node.tagName});
  }
  return found;
 })()`);
 check(stray.length===0,'stray value text on the page '+JSON.stringify({context,stray}));
}

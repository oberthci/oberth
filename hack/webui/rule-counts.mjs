import {check} from './cdp.mjs';

// Follow the same row links and pager the reader sees, retaining filters and scope.
export async function destinationCount(client,path,selector) {
 if(!['/runs','/repos'].includes(new URL(path,'http://fixture').pathname))return undefined;
 const seenPages=new Set([path]),keys=new Set();let paged=false,expected;
 try {
  for(;;){
   const page=await client.evaluate(`(()=>{
    const region=document.querySelector('.runs,.repos');if(!region)return null;
    const tab=document.querySelector('[aria-label="Run views"] .ltab[aria-current="page"],[aria-label="Repository views"] .ltab[aria-current="page"]');
    const pager=region.querySelector('a.pager');
    return {count:Number(tab.querySelector('b').textContent.replaceAll(',','')),keys:[...region.querySelectorAll('a.row')].map(row=>row.dataset.key||row.getAttribute('href')),next:pager?.getAttribute('href')};
   })()`);
   if(!page)return undefined;
   if(expected===undefined)expected=page.count;
   check(expected===page.count,'G6 tab count changed between pages');
   for(const key of page.keys){check(!keys.has(key),'G6 destination repeated a row: '+key);keys.add(key);}
   if(!page.next)break;
   check(!seenPages.has(page.next),'G6 pagination repeated a URL');seenPages.add(page.next);
   paged=true;await client.loaded(page.next,selector);await client.evaluate('screen.reading');
  }
  return keys.size;
 } finally {if(paged){await client.loaded(path,selector);await client.evaluate('screen.reading');}}
}

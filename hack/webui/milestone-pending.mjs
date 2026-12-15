import {deadline,check,step} from './cdp.mjs';
import {workspaceFixture,workspaceInjection} from './workspace-fixture.mjs';
import {writeFile} from 'node:fs/promises';

export async function milestonePending(client) {
 step('milestone controls during pending selection');
 const results=[];
const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:workspaceInjection(workspaceFixture())+`
window.rapidHold=false;window.rapidPending=[];const rapidFetch=fetch;window.fetch=async(path,options)=>{const reply=await rapidFetch(path,options);if(rapidHold&&new URL(path,location.href).pathname==='/api/issues')await new Promise(resolve=>rapidPending.push(resolve));return reply;};`});
try{
 for(const next of ['same-space','second-milestone','working-tab']){
  await client.loaded('/issues?view=all&upstreams=*','.ms-row:not(.priority-row)');await client.evaluate('screen.reading');
  await client.evaluate(`rapidHold=true;document.querySelector('.ms-row:not(.priority-row)[href*="milestone=102"]').focus();document.activeElement.click();true`);
  await deadline('first selection waiting',async()=>{while(!await client.evaluate('rapidPending.length>0')){}});
  const first=await client.evaluate('location.search');
  const retained=await client.evaluate(`!!document.querySelector('.ms-row:not(.priority-row)')`);
  if(retained){
   if(next==='same-space'){
    await client.cdp('Input.dispatchKeyEvent',{type:'keyDown',key:' ',code:'Space',windowsVirtualKeyCode:32,text:' '});
    await client.cdp('Input.dispatchKeyEvent',{type:'keyUp',key:' ',code:'Space',windowsVirtualKeyCode:32});
   }else await client.evaluate(next==='second-milestone'?`document.querySelector('.ms-row:not(.priority-row)[href*="milestone=105"]').click();true`:`document.querySelector('.lens-tabs a.working').click();true`);
  }
  const second=await client.evaluate('location.search');
  await client.evaluate('rapidHold=false;rapidPending.splice(0).forEach(resolve=>resolve());true');await client.evaluate('screen.reading');
  const after=await client.evaluate('({search:location.search,selected:[...document.querySelectorAll(".ms-row:not(.priority-row)[aria-current]")].map(n=>n.dataset.key)})');
  results.push({next,retained,first,second,after});
  if(!retained) {
   if(next==='same-space') {
    await client.cdp('Input.dispatchKeyEvent',{type:'keyDown',key:' ',code:'Space',windowsVirtualKeyCode:32,text:' '});
    await client.cdp('Input.dispatchKeyEvent',{type:'keyUp',key:' ',code:'Space',windowsVirtualKeyCode:32});
   }else await client.evaluate(next==='second-milestone'?`document.querySelector('.ms-row:not(.priority-row)[href*="milestone=105"]').click();true`:`document.querySelector('.lens-tabs a.working').click();true`);
   await client.evaluate('screen.reading');
   const query=new URLSearchParams(await client.evaluate('location.search'));
   check(next==='same-space'?!query.has('milestone'):next==='second-milestone'?query.get('milestones')==='102,105':query.get('milestone')==='102'&&query.get('view')==='working','completed selection must compose: '+next);
  }
 }
 await writeFile(client.artifacts+'/rapid.json',JSON.stringify(results,null,2));
 const failures=results.filter(r=>r.retained&&(r.next==='same-space'?new URLSearchParams(r.after.search).has('milestone'):r.next==='second-milestone'?new URLSearchParams(r.after.search).get('milestones')!=='102,105':new URLSearchParams(r.after.search).get('milestone')!=='102'));
 check(!failures.length,'retained controls must compose with the current address: '+failures.map(r=>r.next).join(', '));
}finally{await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});}
 return results;
}

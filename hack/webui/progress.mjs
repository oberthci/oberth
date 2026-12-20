import {launch,check,deadline} from './cdp.mjs';

export async function progress() {
 const results=[];
 for(const path of ['/runs','/runs?q=is:running','/runs/'+ 'c'.repeat(32)]) {
  const list=path==='/runs'||path==='/runs?q=is:running';
  const client=await launch({env:{OBERTH_UI_PROGRESS:'1'},artifacts:process.env.OBERTH_UI_ARTIFACTS+'/progress-'+(path==='/runs'?'all':list?'running':'run')});
  try {
   const selector=list?'.runs-table a.row .badge':'.run-identity .state';
   await client.loaded(path,selector);
   const state=()=>client.evaluate(`document.querySelector(${JSON.stringify(selector)})?.textContent.trim()||''`);
   check(await state()==='queued','progress page did not start before the first container');
   const seen=[];
   for(const phase of ['running','steps','passed']) {
    await deadline('commit native '+phase,()=>client.evaluate(`fetch('/example/progress?phase=${phase}',{method:'POST'}).then(async response=>{if(!response.ok)throw new Error(await response.text());})`));
    const emptyRunning=path==='/runs?q=is:running'&&phase==='passed',expected=emptyRunning?'':phase==='passed'?'passed':'running';
    await deadline('observe native '+phase,()=>client.evaluate(`new Promise(resolve=>{
     const test=()=>{const status=document.querySelector(${JSON.stringify(selector)})?.textContent.trim()||'';if(status!==${JSON.stringify(expected)})return;
      ${emptyRunning?`if(!document.querySelector('.runs-table .empty')||!document.querySelector('.tab[title^="On a node"][aria-current="page"]')||new URLSearchParams(location.search).get('q')!=='is:running')return;`:''}
     ${list?'':phase==='steps'?`if(document.querySelector('.steps [data-key="test"] .step-icon')?.getAttribute('aria-label')!=='running')return;`:phase==='running'?`if(!document.querySelector('.terminal pre')?.textContent.includes('prepare live output'))return;`:''}
      observer.disconnect();resolve();};
     const observer=new MutationObserver(test);observer.observe(document.body,{subtree:true,childList:true,characterData:true});test();
    })`));
    if(!list) {
     const header=await client.evaluate(`({status:screen.logStep.status,reasons:[...screen.logHeader.querySelectorAll(':scope > p')].map(node=>node.textContent)})`);
     check(header.reasons.length===0,'native step invented a status sentence '+JSON.stringify(header));
    }
    if(path==='/runs')check(await client.evaluate(`document.querySelector('.tab[title="Every run"][aria-current="page"]')!==null&&new URLSearchParams(location.search).get('q').trim()==='is:all'`),'bare progress list left All');
    const notice=await client.evaluate(`document.querySelector('#notice').textContent`);
    check(notice==='','native progress showed a page error '+notice);
    seen.push({phase,status:await state()});
   }
   results.push({path,seen});
  } finally {await client.close();}
 }
 return results;
}

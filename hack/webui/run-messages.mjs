import {assistMessages} from './assist-messages.mjs';
import {writeFile} from 'node:fs/promises';
import {check} from './cdp.mjs';
import {noRowScrollbars} from './one-line-rows.mjs';

export async function runMessages(client) {
 await assistMessages(client);
 const fixtures=[
  {id:'message-held-reason',status:'running',held:true,display_reason:'held for a fix',message:'held for a fix'},
  {id:'message-held-long',status:'failed',held:true,display_reason:'R'.repeat(40),message:'held for a fix · '+'R'.repeat(40)},
  {id:'message-held',status:'failed',held:true,assist_count:0,display_reason:'test failed: exit 2',message:'held for a fix · test failed: exit 2'},
  {id:'message-pass',status:'passed',assist_count:1,display_reason:'assisted; not evidence',message:'assisted ×1 · not evidence'},
  {id:'message-fail',status:'failed',assist_count:2,display_reason:'exited with code 1',message:'assisted ×2 · exited with code 1'},
  {id:'message-before',status:'passed',assist_count:3,display_reason:'passed before patch; not predictive',detail:'Steps passed before patch: build. This check did not validate the patched source.',message:'assisted ×3 · not evidence'},
  // A 40-character reason, the longest the server sends, on an assisted run (REL61b P2-2).
  {id:'message-long',status:'failed',assist_count:2,display_reason:'secret store sealed: unseal it to resume',message:'assisted ×2 · secret store sealed: unseal it to resume'},
 ];
 const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:`
  const messageFetch=fetch,messageFixtures=${JSON.stringify(fixtures)};
  window.fetch=async(path,options)=>{
   const response=await messageFetch(path,options);
   if(new URL(path,location.href).pathname!=='/api/runs')return response;
   const page=await response.json();page.runs=messageFixtures.map(fixture=>({...page.runs[0],...fixture,selected_file:''}));
   return new Response(JSON.stringify(page),{status:response.status,headers:response.headers});
  };`});
 const results=[];
 try {
  for(const width of [1440,1000,700,600,400])for(const theme of ['light','dark']) {
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:1000,deviceScaleFactor:1,mobile:false});
   await client.loaded('/runs?view=all','.runs a.row');
   const metrics=await client.evaluate(`(()=>{
    theme(${JSON.stringify(theme)});
    const whole=node=>{const box=node.getBoundingClientRect(),range=document.createRange();range.selectNodeContents(node);return [...range.getClientRects()].filter(r=>r.width).every(r=>r.left>=box.left-.5&&r.right<=box.right+.5);};
    const rows=[...document.querySelectorAll('.runs a.row')].map(row=>{
     const message=row.querySelector('.message'),reason=message.querySelector('.message-reason'),parts=[...message.children].filter(node=>node.checkVisibility());
     const text=message.textContent,shown=parts.map(node=>node.textContent).join(''),textWidth=parts.reduce((sum,node)=>{const range=document.createRange();range.selectNodeContents(node);return sum+range.getBoundingClientRect().width;},0);
     const canvas=document.createElement('canvas'),context=canvas.getContext('2d');context.font=getComputedStyle(message).font;
     return {id:row.dataset.key,text,shown,visible:message.checkVisibility(),prefixOnly:message.classList.contains('held-prefix-only'),title:message.title,aria:row.getAttribute('aria-label'),height:row.getBoundingClientRect().height,whole:whole(message)&&parts.every(whole),
      textWidth,fullAtFloor:context.measureText(text).width*11/parseFloat(getComputedStyle(message).fontSize),expectedWidth:context.measureText(shown).width,reasonRight:reason.getBoundingClientRect().right,state:row.querySelector('.state').className,font:parseFloat(getComputedStyle(row).fontSize),messageFont:parseFloat(getComputedStyle(message).fontSize),room:message.clientWidth};
    });
    const list=document.querySelector('.runs'),listBox=list.getBoundingClientRect();
    const before=screen.listItems.find(run=>run.id==='message-before');
    return {rows,overflow:document.documentElement.scrollWidth>innerWidth,listScroll:list.scrollWidth-list.clientWidth,listRight:Math.min(listBox.right,innerWidth)};
   })()`);
   const context=JSON.stringify({width,theme,...metrics});
   check(!metrics.overflow&&metrics.rows.length===fixtures.length,'run message fixture or frame invalid '+context);
   check(metrics.listScroll<=0,'run list scrolls sideways '+context);
   for(const fixture of fixtures) {
    const row=metrics.rows.find(row=>row.id===fixture.id);
    check(row.font===metrics.rows.find(r=>r.id==='message-fail').font,'held row changes uniform typography '+context);
    check(row.messageFont>=11,'rendered run message must be at least 11px '+context);
    if(fixture.held&&width>=600)check(row.prefixOnly===(row.fullAtFloor>row.room+.5),'held reason must show exactly when the full message fits at 11px '+context);
    if(fixture.held&&width>=600){const natural=row.fullAtFloor*row.font/11;check(natural>row.room+.5||row.messageFont===row.font,'held message shrinks despite fitting '+context);}
    check(row.text===fixture.message&&row.title===row.text&&row.aria.endsWith(row.text),'run message repeats state or assistance '+context);
    // Phone columns give way to branch and age; wider rows retain complete reasons.
    check(row.visible===(width>=600),'run message visibility follows phone columns '+context);
    check(row.reasonRight<=metrics.listRight+.5,'assisted run reason leaves the screen '+context);
    check(row.shown===(width<600?'':fixture.held&&row.prefixOnly?'held for a fix':width<900?fixture.message.replace(/^assisted ×\d+ · /,''):fixture.message),'assisted run message shown wrong at this width '+context);
    check(row.height===37&&row.whole&&Math.abs(row.textWidth-row.expectedWidth)<1,'run message is clipped or separator spaces collapsed '+context);
    check((row.text.match(/assisted/g)||[]).length===Number(!fixture.held)&&!row.text.includes('before patch'),'run message repeats a word or before-patch state '+context);
    check(row.state==='state '+(fixture.status==='passed'?'other':fixture.status),'run message lost evidence or failure state '+context);
   }
   const unchanged=await client.evaluate(`({held:runMessage({held:true,selected_file:'a.yaml',assist_count:1,display_reason:'test failed: exit 2'}),plain:runMessage({display_reason:'step failed'}),selected:runMessage({selected_file:'hack/walk-vm.yaml',display_reason:'step failed'}),unused:assistSummary({assist_requested:true}),zero:runMessage({assist_count:0,display_reason:'assisted; not evidence'}),short:runMessage({assist_count:1,display_reason:'passed before patch'})})`);
   check(unchanged.held==='held for a fix · test failed: exit 2 · a.yaml selected · assisted ×1'&&unchanged.plain==='step failed'&&unchanged.selected==='hack/walk-vm.yaml selected · step failed'&&unchanged.unused==='assist available (unused)'&&unchanged.zero==='assisted; not evidence'&&unchanged.short==='assisted ×1 · not evidence','unrelated composer changed '+JSON.stringify(unchanged));
   const selected=await client.evaluate(`(()=>{
    const run={selected_file:'a.yaml',assist_count:1,display_reason:'secret store sealed: unseal it to resume'},cell=runMessageCell(run);
    const original=document.querySelector('.runs a.row .message');original.replaceWith(cell);
    const reason=cell.querySelector('.message-reason'),range=document.createRange();range.selectNodeContents(reason);
    const canvas=document.createElement('canvas'),context=canvas.getContext('2d');context.font=getComputedStyle(reason).font;
    const result={text:cell.textContent,title:cell.title,assist:cell.querySelector('.message-assist')?.textContent,reason:reason.textContent,width:range.getBoundingClientRect().width,room:reason.clientWidth,expectedWidth:context.measureText(reason.textContent).width};
    cell.replaceWith(original);return result;
   })()`);
   check(selected.text==='a.yaml selected · assisted ×1 · secret store sealed: unseal it to resume'&&selected.title===selected.text&&selected.assist===' · assisted ×1'&&selected.reason===' · secret store sealed: unseal it to resume'&&(width<600?selected.width===0&&selected.room===0:selected.width<=selected.room+.5&&Math.abs(selected.width-selected.expectedWidth)<1),'workflow separator spaces collapsed '+JSON.stringify({width,theme,selected}));
   await noRowScrollbars(client,{width,theme,path:'/runs'});
   if(theme==='light') {
    const shot=await client.cdp('Page.captureScreenshot',{format:'png'});
    await writeFile(`${client.artifacts}/run-messages-${width}.png`,Buffer.from(shot.data,'base64'));
   }
   results.push({width,theme,...metrics,selected});
  }
  return results;
 } finally {
  await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});
  await client.evaluate(`theme('dark')`);
  await client.cdp('Emulation.setDeviceMetricsOverride',{width:1280,height:900,deviceScaleFactor:1,mobile:false});
 }
}

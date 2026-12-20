import {writeFile} from 'node:fs/promises';
import {check} from './cdp.mjs';
import {noRowScrollbars} from './one-line-rows.mjs';

const stalePass = "Passed before patch. This check did not validate the patched source.";
const failure = Array.from({length:20},(_,i)=>"Failure evidence "+(i+1)).join("\n");
const cases=[
 {id:'assist-released',status:'failed',mark:'released',passed:30,failed:1,text:'held, claimed by repair-agent, released without a patch',listText:'released, no patch'},
 {id:'assist-passed',status:'passed',mark:'resumed, passed',passed:31,failed:0,text:'patched and resumed, passed',detail:stalePass},
 {id:'assist-failed',status:'failed',mark:'resumed, failed',passed:30,failed:2,text:'patched and resumed, failed again',detail:failure},
 {id:'assist-lost',status:'failed',mark:'failed',passed:30,failed:2,text:'failed · hold lost: out of memory',reason:'exited with code 1'},
];

export async function assistMessages(client, assert=true) {
 const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:`
  const assistCases=${JSON.stringify(cases)}, assistFetch=fetch, template='/api/runs/2222222222222222';
  const assistFields=item=>({id:item.id,status:'running',assist_count:1,assist_detail:item.text,display_reason:'',passed:item.passed,failed:item.failed,step_count:42,steps_planned_exact:true});
  window.fetch=async(path,options)=>{
   const url=new URL(path,location.href), item=assistCases.find(item=>url.pathname==='/api/runs/'+item.id);
   const log=assistCases.find(item=>url.pathname==='/api/runs/'+item.id+'/logs');
   if(log) return Response.json({content:log.status==='passed'?'Running tests after resume\\nPASS pkg/check\\n':'Running tests\\nFAIL pkg/check\\n',meta:{scan_complete:true,bytes_exact:true}});
   const response=await assistFetch(item?template+url.search:path,options);
   if(!item&&url.pathname!=='/api/runs')return response;
   const body=await response.json();
   if(item) Object.assign(body,assistFields(item),{steps:[{plan_path:'x-test',name:'test',status:item.status,assist_state:item.mark,assist_detail:item.text,detail:item.detail,display_reason:item.reason,
    attempts:item.status==='passed'?[{node_id:'first',status:'failed'},{node_id:'second',status:'passed'}]:[]},{plan_path:'sibling',name:'package',status:'running'}]});
   else body.runs=assistCases.map(item=>({...body.runs[0],...assistFields(item),ref:'refs/heads/'+item.id}));
   return new Response(JSON.stringify(body),{status:response.status,headers:response.headers});
  };`});
 const results=[];
 try {
  for(const width of assert?[360,400,599,600,700,899,900,1199,1200,1440]:[360,1440])for(const palette of ([360,1440].includes(width)?['dark','light']:['dark'])) {
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false});
   await client.loaded('/runs?view=all','.runs a.row');
   await client.evaluate(`theme(${JSON.stringify(palette)})`);
   const rows=await client.evaluate(`[...document.querySelectorAll('.runs a.row')].map(row=>{
    const assist=row.querySelector('.assist-detail');
    return {id:row.dataset.key,aria:row.getAttribute('aria-label'),title:row.querySelector('.message').title,text:assist.textContent,clipped:assist.scrollWidth>assist.clientWidth,height:row.getBoundingClientRect().height};
   })`);
   if(assert) {
    check(rows.length===cases.length&&rows.every((row,index)=>row.title===cases[index].text&&row.aria.endsWith(cases[index].text)&&row.height===37),'run list lost the assistance description or one-line row '+JSON.stringify({width,rows}));
    check(rows.every((row,index)=>row.text===(cases[index].listText||cases[index].text)),'run list did not show the short release outcome '+JSON.stringify({width,rows}));
    if(width>=600)check(!rows[0].clipped,'short release outcome is clipped '+JSON.stringify({width,row:rows[0]}));
    await noRowScrollbars(client,{width,path:'/runs'});
   }
   if(width===360||width===1440)await screenshot(client,'list-'+palette,width);
   for(const item of cases) {
    await client.loaded('/runs/'+item.id,'.steps .assist-mark');
    // Select the patched step explicitly when a running sibling owns the initial log.
    await client.evaluate(`document.querySelector('.steps [data-key="x-test"]').click()`);
    const detail=await client.evaluate(`(()=>{
     const mark=document.querySelector('.steps .assist-mark'),progress=document.querySelector('.run-progress'),line=document.querySelector('.log-line');
     return {mark:mark.title,aria:mark.getAttribute('aria-label'),header:document.querySelector('.step-reason')?.innerText||'',neutral:!!document.querySelector('.step-reason.assist-outcome'),
      progress:progress.textContent,visible:progress.checkVisibility(),overflow:document.documentElement.scrollWidth>innerWidth,row:mark.closest('.row').getBoundingClientRect().height,line:line.getBoundingClientRect().height};
    })()`);
    if(assert) {
     if(item.status==='passed')check(!detail.header.includes(stalePass),'patched step displayed the earlier pass qualification '+JSON.stringify({width,palette,detail}));
     check(detail.mark===item.text&&detail.aria===item.text&&detail.header.includes(item.text)&&detail.neutral===(item.status==='passed'),'step header or assist mark lost the recorded outcome '+JSON.stringify({width,item,detail}));
     if(item.reason)check(detail.header.includes(item.reason)&&!detail.header.includes('gave up'),'hold loss obscured the authored exit or showed gave up '+JSON.stringify(detail));
     if(item.id==='assist-failed')check(detail.header.indexOf(item.text)<detail.header.indexOf(failure),'assistance appears below failure evidence '+JSON.stringify({width,palette,detail}));
     const failed=item.failed?', '+item.failed+' failed':'';
     check(detail.progress===item.passed+'/42 steps passed'+failed&&detail.visible,'running header shows the wrong current failed count '+JSON.stringify({width,item,detail}));
     check(detail.row===36&&detail.line===42&&!detail.overflow,'assistance wrapped a row or overflowed the page '+JSON.stringify({width,item,detail}));
    }
    if(width===360||width===1440)await screenshot(client,item.id+'-'+palette,width);
    results.push({width,palette,id:item.id,detail});
   }
  }
  return results;
 } finally {
  await client.evaluate('theme("dark")');
  await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});
  await client.cdp('Emulation.setDeviceMetricsOverride',{width:1280,height:900,deviceScaleFactor:1,mobile:false});
 }
}

async function screenshot(client,name,width) {
 const shot=await client.cdp('Page.captureScreenshot',{format:'png'});
 await writeFile(`${client.artifacts}/assist-${name}-${width}.png`,Buffer.from(shot.data,'base64'));
}

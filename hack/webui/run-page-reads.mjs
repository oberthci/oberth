import {check} from './cdp.mjs';

export async function runPageReads(client) {
 await client.loaded('/runs/22222222?view=all','.steps a.row');
 const result=await client.evaluate(`(async()=>{
  const original=fetch;let reads=0,paintedAtSecond=null;const offsets=[];
  window.fetch=async(path,options)=>{
   const url=new URL(path,location.href);
   if(url.pathname==='/mcp'&&JSON.parse(options.body).params.name==='run_hold_list')return new Response(JSON.stringify({result:{structuredContent:{holds:[]}}}));
   const response=await original(path,options);
   if(url.pathname!=='/api/runs/22222222')return response;
   reads++;if(reads===2)paintedAtSecond=document.querySelectorAll('.steps a.row').length;
   const run=await response.json(),offset=Number(url.searchParams.get('step_offset')||0);offsets.push(offset);
   const template=run.steps[0];run.held=false;run.failed=0;run.running=0;run.passed=301;run.step_count=301;run.steps_planned_exact=true;
   let steps=Array.from({length:301},(_,i)=>({...template,plan_path:'step-'+i,name:'step '+i,status:'passed'}));
   if(['failed','steps'].includes(url.searchParams.get('view')))steps=steps.filter(step=>step.status==='failed');
   run.steps=steps.slice(offset,offset+100);if(offset+100<steps.length)run.next_step_offset=offset+100;else delete run.next_step_offset;
   return new Response(JSON.stringify(run));
  };
  try {
   await route();const initial=reads;await screen.read();const refresh=reads-initial,rows=document.querySelectorAll('.steps a.row').length;
   const next=document.querySelector('.steps .pages a[aria-keyshortcuts="ArrowRight"]');
   if(next){screen.offset=100;await screen.read();}
   const navigated=document.querySelector('.steps a.row')?.dataset.key;
   return {initial,refresh,rows,paintedAtSecond,navigated,offsets,log:!!document.querySelector('.run-workspace > .log'),total:document.querySelector('.run-facts .run-progress').textContent};
  } finally {window.fetch=original;}
 })()`);
 check(result.initial===1&&result.refresh===1&&result.rows===100&&result.paintedAtSecond===100,'run reads undisplayed step pages '+JSON.stringify(result));
 check(result.navigated==='step-100'&&result.log&&result.total==='301/301 steps passed','plan paging lost order or complete totals '+JSON.stringify(result));
 return result;
}

export async function runDurationClock(client) {
 const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:`const interval=window.setInterval;window.setInterval=(callback,delay,...args)=>{if(delay===30000)window.runClockTick=()=>callback(...args);return interval(callback,delay,...args);};`});
 try {
  await client.loaded('/runs/33333333?view=all','.run-facts');
  const result=await client.evaluate(`(()=>{screen.controller.abort();const fact=document.querySelector('.run-duration'),before=fact.textContent;const now=Date.now();Date.now=()=>now+60000;runClockTick();return {before,after:fact.textContent,clock:Boolean(fact.querySelector('[data-start]'))};})()`);
  check(result.clock&&result.before!==result.after,'running duration stopped ticking '+JSON.stringify(result));
  return result;
 } finally {await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});}
}

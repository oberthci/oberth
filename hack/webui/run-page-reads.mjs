import {check} from './cdp.mjs';

export async function runPageReads(client) {
 await client.loaded('/runs/22222222?view=all','.steps a.row');
 const result=await client.evaluate(`(async()=>{
  const original=fetch,cases=[];let mixed=true,reads=0,paintedAtSecond=null,requests=[];
  window.fetch=async(path,options)=>{
   const url=new URL(path,location.href);
   if(url.pathname==='/mcp'&&JSON.parse(options.body).params.name==='run_hold_list')return new Response(JSON.stringify({result:{structuredContent:{holds:[]}}}));
   const response=await original(path,options);
   if(url.pathname!=='/api/runs/22222222')return response;
   reads++;if(reads===2)paintedAtSecond=document.querySelectorAll('.steps a.row').length;
   const run=await response.json(),offset=Number(url.searchParams.get('step_offset')||0),limit=Number(url.searchParams.get('step_limit')||100),view=url.searchParams.get('view');requests.push({view,offset,limit});
   const template=run.steps[0];run.held=false;run.failed=mixed?102:0;run.running=0;run.passed=mixed?199:301;run.step_count=301;run.steps_planned_exact=true;
   let steps=Array.from({length:301},(_,i)=>({...template,plan_path:'step-'+i,name:'step '+i,status:mixed&&i>=199?'failed':'passed'}));
   if(['failed','steps'].includes(view))steps=steps.filter(step=>step.status==='failed');
   run.steps=steps.slice(offset,offset+limit);if(offset+limit<steps.length)run.next_step_offset=offset+limit;else delete run.next_step_offset;
   return new Response(JSON.stringify(run));
  };
  try {for(const choice of [true,false]){
   mixed=choice;reads=0;requests=[];paintedAtSecond=null;
   await route();const initial=reads,selected=screen.selected;await screen.read();const refresh=reads-initial,rows=document.querySelectorAll('.steps a.row').length;
   const next=document.querySelector('.steps .pages a[aria-keyshortcuts="ArrowRight"]');
   if(next){screen.offset=100;await screen.read();}
   const navigated=document.querySelector('.steps a.row')?.dataset.key;
   cases.push({mixed,initial,refresh,rows,selected,paintedAtSecond,navigated,requests,log:!!document.querySelector('.run-workspace > .log'),total:document.querySelector('.run-facts .run-progress').textContent});
  }return cases;}finally{window.fetch=original;}
 })()`);
 for(const row of result){
  const dashboard=offset=>({view:'dashboard',offset,limit:100}),failure={view:'failed',offset:0,limit:1};
  const expected=row.mixed?[dashboard(0),failure,dashboard(0),failure,dashboard(100)]:[dashboard(0),dashboard(0),dashboard(100)];
  check(row.initial===(row.mixed?2:1)&&row.refresh===(row.mixed?2:1)&&row.rows===100&&row.paintedAtSecond===(row.mixed?0:100)&&JSON.stringify(row.requests)===JSON.stringify(expected),'run reads undisplayed step pages '+JSON.stringify(row));
  check(row.selected===(row.mixed?'step-199':'step-99')&&row.navigated==='step-100'&&row.log&&row.total===(row.mixed?'199/301 steps passed':'301/301 steps passed'),'plan paging lost order or complete totals '+JSON.stringify(row));
 }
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

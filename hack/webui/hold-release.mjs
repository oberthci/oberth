import {check,deadline,launch} from './cdp.mjs';
import {tallerDraw} from './one-line-rows.mjs';

export async function holdRelease() {
 const results=[];
 for(const phase of ["step", "linger", "terminal", "sibling"]) for(const [width,external] of [[1024,false],[360,true]]) {
  const client=await launch({env:{OBERTH_UI_HOLD_RELEASE:'1',OBERTH_UI_HOLD_PHASE:phase},artifacts:process.env.OBERTH_UI_ARTIFACTS+'/hold-release-'+phase+'-'+width});
  try {
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false});
   await client.loaded('/runs/'+ 'e'.repeat(32)+'?view=all','.steps a.row');
   await deadline('load hold controls',()=>client.evaluate(`new Promise(resolve=>{const test=()=>{if(![...document.querySelectorAll('main button')].some(node=>node.textContent==='Release'))return;observer.disconnect();resolve();};const observer=new MutationObserver(test);observer.observe(main,{subtree:true,childList:true});test();})`));
   const before=await client.evaluate(`(async()=>{
    await screen.reading;
    window.holdSnapshot=()=>({reason:document.querySelector('.run-reason .summary-text')?.textContent||'',
     exclusion:document.querySelector('.run-exclusion .summary-text')?.textContent||'',
     step:document.querySelector('.steps a.row .state').textContent.trim(),log:document.querySelector('h2').textContent,
     holds:[...document.querySelectorAll('main .toolbar span')].map(node=>node.textContent).filter(text=>text.startsWith('Step ')),
     reasons:[...document.querySelectorAll('.steps a.row .state')].map(node=>node.textContent.trim()),
     rows:[...document.querySelectorAll('.steps a.row')].map(row=>({height:row.getBoundingClientRect().height,cells:[...row.children].map(node=>node.getBoundingClientRect().height)})),
     overflow:document.documentElement.scrollWidth>innerWidth});
    window.holdRefreshes=[];window.holdReads=0;window.holdPrompts=[];
    const original=fetch;
    window.fetch=(path,options)=>{if(new URL(path,location.href).pathname==='/api/runs/'+ 'e'.repeat(32))holdReads++;return original(path,options);};
    window.prompt=question=>{holdPrompts.push(question);return question.startsWith('Category:')?'other':'source change';};
    window.holdObserver=new MutationObserver(()=>holdRefreshes.push(holdSnapshot()));
    holdObserver.observe(main,{subtree:true,childList:true,characterData:true});
    return holdSnapshot();
   })()`);
   check(before.reason.endsWith('held for debugging')&&before.step==='held'&&before.log==='release-cli · held','initial hold not visible '+JSON.stringify(before));
   const stale=await client.evaluate(`(async()=>{
    const values=[];
    for(const args of [{pod_uid:'old-pod',hold_generation:1},{pod_uid:'pod-uid',hold_generation:2}]){
     try{await call('run_resume',{id:'e'.repeat(32),step:'[0].release-cli',...args});values.push({accepted:true});}
     catch(error){values.push({reason:error.reason,remedy:error.remedy});}
    }
    return values;
   })()`);
   check(stale[0].reason==='hold pod changed'&&stale[1].reason==='hold generation changed'&&stale.every(value=>value.remedy==='List holds, then retry with the current pod UID and generation.'),'stale selector lost specific reason '+JSON.stringify(stale));
   const mark=client.requests.length;
   const after=await deadline('release hold and inspect first refresh',()=>client.evaluate(`(async()=>{
    ${external?`await call('run_hold_abandon',{id:'e'.repeat(32),step:'[0].release-cli',category:'other',reason:'external release'});await refresh(screen);`:
     `Array.from(document.querySelectorAll('main button')).find(node=>node.textContent==='Release').click();
      await new Promise(resolve=>{const test=()=>{if(document.querySelector('.steps a.row .state').textContent.trim()!=='held'){observer.disconnect();resolve();}};const observer=new MutationObserver(test);observer.observe(main,{subtree:true,childList:true});test();});
      await screen.reading;`}
    await Promise.resolve();holdObserver.disconnect();
    return {...holdSnapshot(),reads:holdReads,prompts:holdPrompts,refreshes:holdRefreshes};
   })()`));
   check(after.reads===1,'release needed more than one refresh '+JSON.stringify(after));
   if(phase==='sibling') {
    check(after.reason.endsWith('held for debugging')&&after.exclusion==='held · [1].still-held'&&after.reasons.join(',')==='running,held','header did not follow live sibling '+JSON.stringify(after));
    check(after.holds.length===1&&after.holds[0].startsWith('Step [1].still-held:')&&!after.holds[0].includes('unknown'),'released hold remained listed '+JSON.stringify(after));
   } else check(!after.reason.includes('held')&&after.step===(phase==='step'?'failed':'running')&&after.log==='release-cli · '+(phase==='step'?'failed':'running')&&after.exclusion===(phase==='terminal'?'':'held · [0].release-cli'),'header and step did not drop held together '+JSON.stringify(after));
   if(phase!=='sibling')check(after.refreshes.every(value=>value.step==='held'?value.reason.endsWith('held for debugging'):!value.reason.includes('held')),'refresh exposed conflicting hold states '+JSON.stringify(after));
   check(external?after.prompts.length===0:after.prompts.length===2&&after.prompts[0].startsWith('Category:')&&after.prompts[1].startsWith('Reason'),'release category prompt not stubbed '+JSON.stringify(after.prompts));
   const requests=client.requests.slice(mark).filter(request=>request.path==='/mcp').map(request=>JSON.parse(request.body).params).filter(params=>params.name==='run_hold_abandon');
   check(requests.length===1&&requests[0].arguments.category==='other'&&requests[0].arguments.step==='[0].release-cli'&&requests[0].arguments.reason===(external?'external release':'source change'),'release did not send category and exact step');
   for(const snapshot of [before,after])check(!snapshot.overflow&&snapshot.rows.every(row=>row.height===37&&row.cells.every(height=>height<=22)),'release wrapped a step row '+JSON.stringify({width,snapshot}));
   await tallerDraw(client,{phase,width,page:'hold-release'});
   const second=await client.evaluate(`(async()=>{
    const refusals=[];
    for(const name of ['run_hold_exec','run_resume','run_hold_abandon']){
     const args={id:'e'.repeat(32),step:'[0].release-cli',...(name==='run_hold_exec'?{argv:['true']}:name==='run_resume'?{pod_uid:'pod-uid',hold_generation:1}:{category:'other',reason:'source change'})};
     try{await call(name,args);refusals.push({accepted:true});}
     catch(error){refusals.push({reason:error.reason,remedy:error.remedy});}
    }
    return refusals;
   })()`);
   check(second.every((value,index)=>phase==='terminal'&&index===1?value.reason==='failed run needs terminal resume'&&value.remedy==='Use the fix commit; omit step, from_step, pod UID, generation and note.':value.reason==='hold already released'&&value.remedy==='List holds again before choosing another action.'),'second action lost closed-cycle cause '+JSON.stringify(second));
   client.checkFatal();results.push({phase,width,external,before,after,stale,second});
  } finally {await client.close();}
 }
 return results;
}

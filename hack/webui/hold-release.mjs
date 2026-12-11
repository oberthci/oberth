import {check,launch} from './cdp.mjs';

// Keep the real hold projection and stale-selector proofs around the log-header actions.
export async function holdRelease() {
 const results=[];
 for(const phase of ['step','linger','terminal','sibling'])for(const width of [1024,360]) {
  const client=await launch({env:{OBERTH_UI_HOLD_RELEASE:'1',OBERTH_UI_HOLD_PHASE:phase},artifacts:process.env.OBERTH_UI_ARTIFACTS+'/hold-release-'+phase+'-'+width});
  try {
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false});
   await client.loaded('/runs/'+'e'.repeat(32),'.log-line');
   const before=await client.evaluate(`(async()=>{await screen.reading;window.holdReads=0;const original=fetch;window.fetch=(path,options)=>{if(new URL(path,location.href).pathname==='/api/runs/'+'e'.repeat(32))holdReads++;return original(path,options);};return {step:screen.logStep.status,primary:document.querySelector('.log-tools button').textContent,held:document.querySelector('.step-reason').textContent};})()`);
   check(before.step==='held'&&before.primary==='Resume from here'&&before.held.includes('Held for a fix'),'live hold absent from its selected log header '+JSON.stringify(before));
   const stale=await client.evaluate(`(async()=>{const values=[];for(const args of [{pod_uid:'old-pod',hold_generation:1},{pod_uid:'pod-uid',hold_generation:2}]){try{await call('run_resume',{id:'e'.repeat(32),step:'[0].release-cli',...args});values.push({accepted:true});}catch(error){values.push({reason:error.reason,remedy:error.remedy});}}return values;})()`);
   check(stale[0].reason==='hold pod changed'&&stale[1].reason==='hold generation changed'&&stale.every(value=>value.remedy==='List holds, then retry with the current pod UID and generation.'),'stale selector lost its refusal '+JSON.stringify(stale));
   const after=await client.evaluate(`(async()=>{await call('run_hold_abandon',{id:'e'.repeat(32),step:'[0].release-cli',category:'other',reason:'external release'});await refresh(screen);return {reads:holdReads,step:screen.logStep.status,pill:document.querySelector('.run-identity .state').textContent.trim(),reason:document.querySelector('.step-reason')?.textContent||'',rows:[...document.querySelectorAll('.steps a.row')].map(row=>({height:row.getBoundingClientRect().height,icon:row.querySelector('.step-icon').getAttribute('aria-label')})),overflow:document.documentElement.scrollWidth>innerWidth};})()`);
   check(after.reads===1&&after.step===(phase==='step'?'failed':'running')&&!after.reason.includes('Held for a fix'),'released hold survived the first refresh '+JSON.stringify({phase,after}));
   check((after.pill==='held')===(phase==='sibling')&&!after.overflow&&after.rows.every(row=>row.height===36),'held header/plan rail disagree '+JSON.stringify({phase,width,after}));
   const second=await client.evaluate(`(async()=>{const values=[];for(const name of ['run_hold_exec','run_resume','run_hold_abandon']){const args={id:'e'.repeat(32),step:'[0].release-cli',...(name==='run_hold_exec'?{argv:['true']}:name==='run_resume'?{pod_uid:'pod-uid',hold_generation:1}:{category:'other',reason:'source change'})};try{await call(name,args);values.push({accepted:true});}catch(error){values.push({reason:error.reason,remedy:error.remedy});}}return values;})()`);
   check(second.every((value,i)=>phase==='terminal'&&i===1?value.reason==='failed run needs terminal resume'&&value.remedy==='Use the fix commit; omit step, from_step, pod UID, generation and note.':value.reason==='hold already released'&&value.remedy==='List holds again before choosing another action.'),'released hold lost its closed-cycle refusal '+JSON.stringify(second));
   results.push({phase,width,before,after,stale,second});
  } finally {await client.close();}
 }
 return results;
}

import {check,launch,deadline} from './cdp.mjs';

// Keep the real hold projection and stale-selector proofs around the log-header actions.
export async function holdRelease() {
 const results=[];
 for(const phase of ['step','linger','terminal','sibling'])for(const width of [1024,700,375,320]) {
  const client=await launch({env:{OBERTH_UI_HOLD_RELEASE:'1',OBERTH_UI_HOLD_PHASE:phase},artifacts:process.env.OBERTH_UI_ARTIFACTS+'/hold-release-'+phase+'-'+width});
  try {
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false});
   // The suite deadline bounds readiness while a loaded node serves the run and its log.
   await client.loaded('/runs/'+'e'.repeat(32),'.log-line',null);
   const before=await client.evaluate(`(async()=>{await screen.reading;window.holdReads=0;window.releaseCalls=[];window.prompt=()=> 'other';const original=fetch;window.fetch=(path,options)=>{if(new URL(path,location.href).pathname==='/mcp'){const q=JSON.parse(options.body);if(q.params.name==='run_hold_release')releaseCalls.push(q.params.arguments);}if(new URL(path,location.href).pathname==='/api/runs/'+'e'.repeat(32))holdReads++;return original(path,options);};return {step:screen.logStep.status,primary:document.querySelector('.log-tools button').textContent,held:document.querySelector('.run-identity').textContent};})()`);
   check(before.step==='held'&&before.primary==='Resume from here'&&before.held.includes('held for a fix'),'live hold absent from its selected log header '+JSON.stringify(before));
   for(const probeWidth of [320,375,700,width]) {
    await client.cdp('Emulation.setDeviceMetricsOverride',{width:probeWidth,height:900,deviceScaleFactor:1,mobile:false});
    const control=await client.evaluate(`new Promise(resolve=>requestAnimationFrame(()=>{const buttons=[...document.querySelectorAll('.loghead button')].filter(n=>n.textContent==='Release'),release=buttons[0];resolve({count:buttons.length,visible:release?.checkVisibility(),phone:!!release?.closest('.step-reason')});}))`);
    check(control.count===1&&control.visible&&control.phone===(probeWidth<700),'live Release is unreachable at this width '+JSON.stringify({phase,width:probeWidth,control}));
   }
   const stale=await client.evaluate(`(async()=>{const values=[];for(const args of [{pod_uid:'old-pod',hold_generation:1},{pod_uid:'pod-uid',hold_generation:2}]){try{await call('run_resume',{id:'e'.repeat(32),step:'[0].release-cli',...args});values.push({accepted:true});}catch(error){values.push({reason:error.reason,remedy:error.remedy});}}return values;})()`);
   check(stale[0].reason==='hold pod changed'&&stale[1].reason==='hold generation changed'&&stale.every(value=>value.remedy==='List holds, then retry with the current pod UID and generation.'),'stale selector lost its refusal '+JSON.stringify(stale));
   const target=await client.evaluate(`(()=>{const release=[...document.querySelectorAll('.loghead button')].find(n=>n.textContent==='Release'&&n.checkVisibility());if(!release)return null;release.scrollIntoView();const b=release.getBoundingClientRect();return {x:b.x+b.width/2,y:b.y+b.height/2,phone:!!release.closest('.step-reason')};})()`);
   check(target&&(width>=700||target.phone),'live Release is unreachable at this width '+JSON.stringify({phase,width,target}));
   await client.cdp('Input.dispatchMouseEvent',{type:'mousePressed',x:target.x,y:target.y,button:'left',clickCount:1});
   await client.cdp('Input.dispatchMouseEvent',{type:'mouseReleased',x:target.x,y:target.y,button:'left',clickCount:1});
   await deadline('UI Release refresh',()=>client.evaluate(`new Promise(resolve=>{const test=()=>{if(releaseCalls.length&&!screen.actionPending&&!screen.reading&&screen.logStep.status!=='held')resolve();else requestAnimationFrame(test);};test();})`),null);
   const after=await client.evaluate(`(async()=>{return {releaseCalls,reads:holdReads,step:screen.logStep.status,pill:document.querySelector('.run-identity .state').textContent.trim(),header:document.querySelector('.run-head').textContent,cause:screen.run.assistance_header?.reason||'',reason:document.querySelector('.step-reason')?.textContent||'',rows:[...document.querySelectorAll('.steps a.row')].map(row=>({height:row.getBoundingClientRect().height,icon:row.querySelector('.step-icon').getAttribute('aria-label')})),overflow:document.documentElement.scrollWidth>innerWidth};})()`);
   check(after.releaseCalls.length===1&&after.releaseCalls[0].step==='[0].release-cli'&&after.releaseCalls[0].category==='other'&&after.reads===1&&after.step===(phase==='step'?'failed':'running')&&!after.reason.includes('Held for a fix'),'released hold survived the first refresh '+JSON.stringify({phase,after}));
   check((after.pill==='held for a fix')===(phase==='sibling')&&!after.overflow&&after.rows.every(row=>row.height===36),'held header/plan rail disagree '+JSON.stringify({phase,width,after}));
   check(!after.header.includes('held ·')&&(after.cause==='held')===(phase==='sibling'),'released hold survived in assistance header '+JSON.stringify({phase,width,after}));
   const second=await client.evaluate(`(async()=>{const values=[];for(const name of ['run_hold_exec','run_resume','run_hold_release']){const args={id:'e'.repeat(32),step:'[0].release-cli',...(name==='run_hold_exec'?{argv:['true']}:name==='run_resume'?{pod_uid:'pod-uid',hold_generation:1}:{category:'other',reason:'source change'})};try{await call(name,args);values.push({accepted:true});}catch(error){values.push({reason:error.reason,remedy:error.remedy});}}return values;})()`);
   check(second.every((value,i)=>phase==='terminal'&&i===1?value.reason==='failed run needs terminal resume'&&value.remedy==='Use the fix commit; omit step, from_step, pod UID, generation and note.':value.reason==='hold already released'&&value.remedy==='List holds again before choosing another action.'),'released hold lost its closed-cycle refusal '+JSON.stringify(second));
   results.push({phase,width,before,after,stale,second});
  } finally {await client.close();}
 }
 return results;
}

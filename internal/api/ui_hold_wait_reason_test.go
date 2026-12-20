//go:build !ci_go

package api_test

import "testing"

func TestUIHoldWaitReasonStates(t *testing.T) {
	runUIActionContract(t, `
const offered='held; not opened yet, 3 min left';
for(const phase of ['offered','opened','ended']){
 const view=reset(),active=phase!=='ended';
 const reason=phase==='offered'?offered:phase==='opened'?'held for a fix':'exited with code 7';
 const hold={step:'build',actionable:true,remaining_seconds:180,reason:phase==='offered'?offered:''};
 Object.assign(view,{run:{...run,held:active,display_reason:active?'held for a fix':'exited with code 7'},holds:active?[hold]:[]});
 const region=h('section',{},stepHeader({plan_path:'build',name:'build',status:active?'held':'failed',display_reason:reason},view));
 const shown=text(region);
 if(active){
  assert(shown.includes('now')&&shown.includes('Push the fix'),'open hold lost its timeline or remedy');
  assert(!shown.includes(offered)&&!shown.includes('180s left'),'old countdown survived');
 }else assert(shown.includes('exited with code 7')&&!all(region).some(node=>node.attrs?.['aria-current']==='time'),'ended step without a receipt changed');
 assert(calls.length===0,'rendering changed hold pickup');
}`)
}

func TestUIOfferedHoldKeepsClockReason(t *testing.T) {
	runUIActionContract(t, `
for(const clockReason of ['notice window','server wait, 4h cap','4h hold cap','native deadline']){
 const view=reset(),offered='held; not opened yet, 3 min left';
 const hold={step:'build',actionable:true,remaining_seconds:180,reason:offered,clock_reason:clockReason,end:'2126-01-01T10:15:00Z',ttl_paused:clockReason.startsWith('server wait')};
 Object.assign(view,{run:{...run,held:true,display_reason:'held for a fix'},holds:[hold]});
 const region=h('section',{},stepHeader({plan_path:'build',name:'build',status:'held',display_reason:offered},view));
 const shown=text(region);
 assert(shown.includes('closes by itself')===!hold.ttl_paused,'clock projection does not follow pause: '+shown);
 assert(!shown.includes(offered)&&!shown.includes(clockReason)&&!shown.includes('180s left'),'old hold clock survived');
 assert(calls.length===0,'rendering changed pickup');
}
`)
}

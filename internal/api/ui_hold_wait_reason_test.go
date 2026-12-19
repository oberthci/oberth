//go:build !ci_go

package api_test

import "testing"

func TestUIHoldWaitReasonStates(t *testing.T) {
	runUIActionContract(t, `
const offered='held; not picked up yet, 3 min left';
for(const phase of ['offered','picked up','ended']){
 const view=reset(),active=phase!=='ended';
 const reason=phase==='offered'?offered:phase==='picked up'?'held for a fix':'exited with code 7';
 const hold={step:'build',actionable:true,remaining_seconds:180,reason:phase==='offered'?offered:''};
 Object.assign(view,{run:{...run,held:active,display_reason:active?'held for a fix':'exited with code 7'},holds:active?[hold]:[]});
 const region=h('section',{},stepHeader({plan_path:'build',name:'build',status:active?'held':'failed',display_reason:reason},view));
 const shown=text(region),paragraphs=all(region).filter(node=>node.tag==='p');
 if(phase==='offered'){
  assert(paragraphs.some(node=>text(node)===offered),'offered reason must stay whole on its own line');
  assert(shown.split(offered).length===2&&!shown.includes('180s left'),'offered countdown duplicated');
 }else if(phase==='picked up')assert(shown.includes('180s left')&&!shown.includes('not picked up'),'picked-up line changed');
 else assert(shown.includes('exited with code 7')&&!shown.includes('left')&&!shown.includes('not picked up'),'ended line changed');
 assert(calls.length===0,'rendering changed hold pickup');
}`)
}

func TestUIOfferedHoldKeepsClockReason(t *testing.T) {
	runUIActionContract(t, `
for(const clockReason of ['notice window','server wait, 4h cap','4h hold cap','native deadline']){
 const view=reset(),offered='held; not picked up yet, 3 min left';
 const hold={step:'build',actionable:true,remaining_seconds:180,reason:offered,clock_reason:clockReason,ttl_paused:clockReason.startsWith('server wait')};
 Object.assign(view,{run:{...run,held:true,display_reason:'held for a fix'},holds:[hold]});
 const region=h('section',{},stepHeader({plan_path:'build',name:'build',status:'held',display_reason:offered},view));
 const shown=text(region);
 assert(shown.includes(clockReason),'offered hold lost its limiting clock: '+shown);
 assert(shown.split(offered).length===2&&!shown.includes('180s left'),'offered countdown duplicated');
 assert(calls.length===0,'rendering changed pickup');
}
`)
}

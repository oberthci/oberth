package api_test

import "testing"

func TestUIHoldReleaseOtherReason(t *testing.T) {
	runUIActionContract(t, `
for(const reason of [null,'needs a source change']) {
 const view=reset();answer=['other',reason];
 const region=runActions(view,run,[],[{step:'build',remaining_ms:1000}]);
 await region.children.find(node=>node.label==='Release').click();
 assert(prompts.length===2&&prompts[1].includes('40'),'other must collect a short reason');
 assert(confirms.length===0&&errors.length===0,'reason input acquired an extra confirmation or error');
 if(reason===null) {
  assert(calls.length===0&&refreshed===0&&!view.actionPending&&!view.actionAccepted&&view.actionButtons.every(node=>!node.disabled),'cancelled reason dispatched or locked actions');
 }else {
  assert(calls.length===1&&calls[0].name==='run_hold_abandon'&&calls[0].args.category==='other'&&calls[0].args.reason===reason,'typed reason was not sent once');
  assert(calls[0].signal===view.controller.signal&&refreshed===1&&view.actionAccepted,'accepted release lost observation');
 }
}`)
}

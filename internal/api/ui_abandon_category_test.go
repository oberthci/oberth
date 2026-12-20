//go:build !ci_go

package api_test

import (
	"testing"
)

func TestUIHoldReleaseCategoryFlow(t *testing.T) {
	runUIActionContract(t, `
for(const category of [null,'','outside-container','logs','refused','deadline','guidance','infra','go-on','other']){
 const view=reset();answer=category==='other'?[category,'source change']:category;
 const region=regionFor(view,{step:'build',remaining_ms:1000});
 const release=all(region).find(node=>node.label==='Release');
 await release.click();
 assert(prompts.length===(category==='other'?2:1)&&confirms.length===0,'release must ask for a category in its existing confirmation step');
 assert(['outside-container','logs','refused','deadline','guidance','infra','go-on','other'].every(value=>prompts[0].includes(value)),'category choices missing');
 if(!category){assert(calls.length===0&&!view.actionPending&&!release.disabled,'cancelled category dispatched or locked actions');continue}
 assert(calls.length===1&&calls[0].name==='run_hold_release','release must make one request');
 assert(JSON.stringify(calls[0].args)===JSON.stringify({id:run.id,reason:category==='other'?'source change':'web UI',step:'build',category}),'release category or identity lost');
 assert(calls[0].signal===view.controller.signal&&refreshed===1&&view.actionAccepted,'accepted release lost observation');
 assert(errors.length===0,'release raised an error');
}`)
}

func TestUIFrozenHoldShowsRemedy(t *testing.T) {
	runUIActionContract(t, `
const view=reset(),hold={step:'build',actionable:false,reason:'hold scan unavailable; retry resume',detail:'open /proc/42/stat (euid=1000): permission denied',remedy:'Abandon the hold; this run cannot resume in place.'};
const region=regionFor(view,hold);
const shown=text(region);
for(const value of [hold.reason,hold.detail,hold.remedy])assert(shown.includes(value),'hold state or remedy missing: '+value);
assert(all(region).filter(node=>node.label==='Release').length===1,'unactionable hold lost abandonment');
assert(all(region).find(node=>node.label==='Resume from here').disabled,'unavailable resume was enabled');
`)
}

func TestUIActionConfirmationScopes(t *testing.T) {
	runUIActionContract(t, `
for(const allow of [false,true]){
 const view=reset();approved=allow;
 const region=runActions(view,run,[],[]);await region.children.find(node=>node.label==='Cancel').click();
 assert(confirms.length===1&&prompts.length===0,'cancel confirmation changed');
 assert(calls.length===Number(allow),'cancel dispatch changed');
 if(allow){assert(calls[0].name==='run_cancel'&&JSON.stringify(calls[0].args)===JSON.stringify({id:run.id,reason:'web UI'}),'cancel request changed');assert(refreshed===1&&view.actionAccepted,'cancel observation changed')}
 else assert(!view.actionPending&&view.actionButtons.every(node=>!node.disabled),'cancelled confirmation locked actions');
}
for(const label of ['Rerun','Promote']){
 const view=reset(),sha='a'.repeat(40);
 const region=runActions(view,{...run,status:'passed',commit_sha:sha,next:{name:'promote',arguments:{repo:run.repo,sha}}},[{repo:run.repo,default_branch:'refs/heads/main'}],[]);
 await region.children.find(node=>node.label===label).click();
 assert(prompts.length===0&&confirms.length===0&&calls.length===1,'ordinary action acquired a prompt or duplicate request');
 if(label==='Rerun'){
  assert(calls[0].name==='run_rerun'&&JSON.stringify(calls[0].args)===JSON.stringify({id:run.id,reason:'web UI'}),'rerun request changed');
  assert(JSON.stringify(navigated)===JSON.stringify(['/runs/receipt'])&&refreshed===0,'rerun successor navigation changed');
 }else{
  assert(calls[0].name==='promote'&&JSON.stringify(calls[0].args)===JSON.stringify({repo:run.repo,sha,reason:'web UI'}),'promotion request changed');
  assert(refreshed===1&&view.actionAccepted&&navigated.length===0,'promotion observation changed');
 }
 assert(errors.length===0,'ordinary action raised an error');
}`)
}

func TestUIHoldCountdownExplainsClock(t *testing.T) {
	runUIActionContract(t, `
for(const reason of ['notice window','assist window','server wait, 4h cap','4h hold cap','native deadline']){
 const view=reset(),region=regionFor(view,{step:'build',actionable:true,remaining_seconds:151,remaining_ms:150001,clock_reason:reason,end:'2126-01-01T10:15:00Z'});
 const shown=text(region);
 assert(shown.includes('closes by itself')&&!shown.includes('151s left')&&!shown.includes(reason),'absolute close replaced by a countdown: '+shown);
 assert(calls.length===0,'listing picked up hold');
}`)
}

func TestUIHoldCountdownWindows(t *testing.T) {
	runUIActionContract(t, `
for(const hold of [
 {step:'build',remaining_seconds:293,clock_reason:'notice window'},
 {step:'build',remaining_seconds:1793,clock_reason:'assist window'},
 {step:'build',remaining_seconds:0,clock_reason:'native deadline'}
]) {
 const view=reset(),region=regionFor(view,{...hold,actionable:true});
 const shown=text(region);
 assert(shown.includes('now')&&!shown.includes('closes by itself')&&!shown.includes(hold.clock_reason),'absent close time was guessed: '+shown);
 assert(calls.length===0,'listing picked up hold');
}
`)
}

func TestUIResumeAdviceDoesNotSubmit(t *testing.T) {
	runUIActionContract(t, `
const view=reset(),advisory='No hold recorded. Fix and push with -o oberth.resume=1 to retry about 2 of 3 steps.';
const region=runActions(view,{...run,status:'failed',advisory},[],[]),notice=runNotice({...run,status:'failed',advisory});
assert(!text(notice).includes(advisory),'run header repeated resume advice');
assert(calls.length===0,'advice submitted work');
assert(region.children.filter(node=>node.label).map(node=>node.label).join(',')==='Rerun','existing rerun action changed');
`)
}

func TestUIResumeShowsExportNote(t *testing.T) {
	runUIActionContract(t, `
const view=reset(),note='Step "checks": patch secret check unavailable.';
let shown=[];notice.replaceChildren=(...nodes)=>{shown=nodes};
const resume=action('Resume',async()=>({mode:'held',detail:note}),view);
await resume.click();
assert(text(h('section',{},...shown)).includes(note),'accepted resume hid export note');
assert(view.actionAccepted&&errors.length===0,'export note refused the resume');
`)
}

func TestUIRunHoldEndReasonSurvivesFailedStep(t *testing.T) {
	runUIActionContract(t, `
for (const why of ['hold released','hold expired','resumed step failed','hold ended without a fix']) {
 const ended={...run,status:'failed',failed:1,display_reason:why,steps:[{status:'failed'},{status:'skipped'}]};
 assert(text(runNotice(ended))===why && runMessage(ended).includes(why),'missing run or list reason '+why);
 assert(!runNotice({...ended,display_reason:'exited with code 7'}),'ordinary step diagnosis duplicated');
}
`)
}

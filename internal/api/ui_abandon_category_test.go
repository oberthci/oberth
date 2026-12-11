package api_test

import (
	"os/exec"
	"strings"
	"testing"
)

func runUIActionContract(t *testing.T, scenario string) {
	t.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("browser script runtime unavailable")
	}
	f := setup(t, nil)
	app := uiRequest(f, "/assets/app.js").Body.String()
	copy, _, ok := strings.Cut(app, "\nconst main =")
	if !ok {
		t.Fatal("copy catalogue missing")
	}
	_, action, ok := strings.Cut(app, "function action(")
	if !ok {
		t.Fatal("action function missing")
	}
	action, _, ok = strings.Cut(action, "const themes =")
	if !ok {
		t.Fatal("action boundary missing")
	}
	run := uiRequest(f, "/assets/run.js").Body.String()
	harness := `
let calls=[], prompts=[], confirms=[], refreshed=0, navigated=[], errors=[], answer=null, approved=true;
const h=(tag,attrs={},...children)=>({tag,attrs,children:children.flat(),append(...nodes){this.children.push(...nodes)}});
const button=(label,click)=>({label,click,disabled:false,isConnected:true,classList:{add(){}}});
const clock=()=>h('span'),notEvidence=()=>false;
const time=()=>'',refName=s=>s.replace('refs/heads/',''),empty=()=>null;
const prompt=question=>{prompts.push(question);return Array.isArray(answer)?answer.shift():answer},confirm=question=>{confirms.push(question);return approved};
const call=async(name,args,signal)=>{calls.push({name,args,signal});return {id:'receipt'}};
const notice={replaceChildren(){}},refresh=async()=>{refreshed++},navigate=path=>navigated.push(path),showError=error=>errors.push(String(error));
function reset(){calls=[];prompts=[];confirms=[];refreshed=0;navigated=[];errors=[];answer=null;approved=true;return {controller:{signal:{aborted:false}}}}
const run={id:'12345678',repo:'origin/team/widget',status:'running',ref:'refs/heads/topic'};
function regionFor(view,hold){Object.assign(view,{run,holds:[hold]});return h('section',{},stepHeader({plan_path:'build',name:'build',status:'held'},view));}
function all(node){return !node?[]:[node,...(node.children||[]).flatMap(all)];}
function text(node){return node==null?'':typeof node==='object'?(node.children||[]).map(text).join(''):String(node);}
function assert(value,message){if(!value)throw Error(message)}
`
	program := copy + harness + "function action(" + action + run + "\nsummaryLine=(text,kind)=>h('p',{class:kind},text);\n(async()=>{" + scenario + "})().catch(error=>{console.error(error);process.exitCode=1});"
	if raw, err := exec.CommandContext(t.Context(), node, "-e", program).CombinedOutput(); err != nil {
		t.Fatal(string(raw), err)
	}
}

func TestUIHoldReleaseCategoryFlow(t *testing.T) {
	runUIActionContract(t, `
for(const category of [null,'','outside-container','logs','refused','deadline','guidance','infra','other']){
 const view=reset();answer=category==='other'?[category,'source change']:category;
 const region=regionFor(view,{step:'build',remaining_ms:1000});
 const release=all(region).find(node=>node.label==='Release');
 await release.click();
 assert(prompts.length===(category==='other'?2:1)&&confirms.length===0,'release must ask for a category in its existing confirmation step');
 assert(['outside-container','logs','refused','deadline','guidance','infra','other'].every(value=>prompts[0].includes(value)),'category choices missing');
 if(!category){assert(calls.length===0&&!view.actionPending&&!release.disabled,'cancelled category dispatched or locked actions');continue}
 assert(calls.length===1&&calls[0].name==='run_hold_abandon','release must make one request');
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
 const region=runActions(view,{...run,status:'passed',commit_sha:sha},[{repo:run.repo,default_branch:'refs/heads/main'}],[]);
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
for(const reason of ['notice window','assist window','sibling wait; 4h cap','4h hold cap','native deadline']){
 const view=reset(),region=regionFor(view,{step:'build',remaining_seconds:151,remaining_ms:150001,clock_reason:reason});
 const shown=text(region);
 assert(shown.includes('151s left')&&shown.includes(reason),'countdown lost its clock: '+shown);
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
 const view=reset(),region=regionFor(view,hold);
 const shown=text(region);
 assert(shown.includes(hold.remaining_seconds+'s left')&&shown.includes(hold.clock_reason),'web countdown differs: '+shown);
 assert(calls.length===0,'listing picked up hold');
}
`)
}

func TestUIResumeAdviceDoesNotSubmit(t *testing.T) {
	runUIActionContract(t, `
const view=reset(),advisory='Fix locally; push with -o oberth.resume=1 to try failed steps. Assisted; finish with a full unassisted run.';
const region=runActions(view,{...run,status:'failed',advisory},[],[]),notice=runNotice({...run,status:'failed',advisory});
assert(text(notice).includes(advisory),'failed run lost resume advice');
assert(calls.length===0,'advice submitted work');
assert(region.children.filter(node=>node.label).map(node=>node.label).join(',')==='Rerun','existing rerun action changed');
`)
}

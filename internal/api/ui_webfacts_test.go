//go:build !ci_go

package api_test

import (
	"os/exec"
	"strings"
	"testing"
)

func TestUIWebFactsPromotionOffer(t *testing.T) {
	runUIActionContract(t, `
const sha='a'.repeat(40), passed={...run,status:'passed',commit_sha:sha}, repos=[{repo:run.repo,default_branch:'main'}];
for(const next of [undefined,null,{name:'run_get',arguments:{id:run.id},message:'Ask an operator to promote.'},{name:'run_logs',arguments:{id:run.id}},{name:'promote',arguments:{repo:run.repo,sha}}]){
 const view=reset(),buttons=runActions(view,{...passed,next},repos).children.map(node=>node.label);
 assert(buttons.join(',')===(next?.name==='promote'?'Rerun,Promote':'Rerun'),'promotion must follow this caller\'s run.next offer: '+next);
 if(buttons.includes('Promote')){
  await view.actionButtons.find(node=>node.label==='Promote').click();
  assert(calls.length===1&&calls[0].name==='promote'&&calls[0].args.repo===run.repo&&calls[0].args.sha===sha,'offered promotion request changed');
 }
}
for(const extra of [{status:'failed'},{assist_count:1},{assistance_exclusion:{reason:'resumed'}},{commit_sha:''},{ref:'refs/heads/main'}]){
 const buttons=runActions(reset(),{...passed,next:{name:'promote',arguments:{repo:run.repo,sha}},...extra},repos).children.map(node=>node.label);
 assert(!buttons.includes('Promote'),'promotion eligibility changed');
}
`)
}

func TestUIWebFactsStepHasNoRunSize(t *testing.T) {
	runUIActionContract(t, `
const header=stepHeader({name:'build',status:'passed'},{logUsage:{body:{logical:987654}}});
assert(!all({children:header}).some(node=>node.attrs?.class==='step-size'),'whole-run log size must not label a step');
`)
}

func TestUIWebFactsEmptyFinishedLog(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal(err)
	}
	app := uiRequest(setup(t, nil), "/assets/app.js").Body.String()
	source := app[strings.Index(app, "function chooseStep("):strings.Index(app, "function releaseActions(")]
	script := `const assert=require('node:assert/strict');
function h(tag,attrs={},...children){return {tag,attrs,children:children.flat(),hidden:false,textContent:'',append(...nodes){this.children.push(...nodes)},replaceChildren(...nodes){this.children=nodes}}}
const fitStepClocks=()=>{},stepHeader=()=>[],replace=()=>{},logMessage=()=>'',decorateLog=()=>{},resetLog=(regions,text)=>{regions.output.textContent=text};
const document={querySelectorAll:()=>[]},ResizeObserver=class{observe(){}disconnect(){}};
let content='',result={usage:{body:{logical:400}},meta:{}};
const loadLog=(view,path,args,regions)=>{regions.output.textContent=content;regions.update(result)};
` + source + `
for(const status of ['passed','failed','cancelled','skipped','running','held','pending','queued']){
 const controller=new AbortController(),view={controller},pane=h('section');
 const step={name:'build',plan_path:'build',status,...(!['pending','queued','skipped'].includes(status)?{started_at:'2026-01-01T00:00:00Z'}:{})};
 content='';chooseStep(view,step,'/api/runs/invented',pane,false);
 const terminal=pane.children.find(node=>node.attrs.class==='terminal');
 assert.equal(terminal.hidden,!['running','held'].includes(status),'empty terminal visibility for '+status);
 if(status==='skipped'){controller.abort();continue}
 content='command output\n';view.logReload();
 assert.equal(terminal.hidden,['pending','queued'].includes(status),'nonempty terminal visibility for '+status);
 if(['running','held'].includes(status)){
  view.logStep={...step,status:'passed'};content='';view.logReload();
  assert.equal(terminal.hidden,true,'live-to-finished empty log retained terminal');
  view.logStep=step;view.logReload();assert.equal(terminal.hidden,false,'running log failed to reopen');
 }
 controller.abort();
}
`
	if out, err := exec.CommandContext(t.Context(), node, "-e", script).CombinedOutput(); err != nil {
		t.Fatal(string(out), err)
	}
}

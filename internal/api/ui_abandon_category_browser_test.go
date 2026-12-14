//go:build !ci_go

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
		t.Fatal("browser script runtime unavailable")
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
	action, _, ok = strings.Cut(action, "const themeButton =")
	if !ok {
		t.Fatal("action boundary missing")
	}
	run := uiReasonPresentation(t) + "\n" + uiRequest(f, "/assets/run.js").Body.String()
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

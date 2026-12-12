//go:build !ci_go

package api_test

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"testing"
)

func TestUIIssueKinds(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal("node is not installed")
	}
	source, err := os.ReadFile("ui/issues.js")
	if err != nil {
		t.Fatal(err)
	}
	adapter := uiRequest(setup(t, nil), "/assets/issue-data.js").Body.Bytes()
	views, err := os.ReadFile("ui/issue-views.js")
	if err != nil {
		t.Fatal(err)
	}
	encoded, _ := json.Marshal(string(adapter) + "\n" + string(views) + "\n" + string(source))
	program := fmt.Sprintf(`const vm=require('node:vm');
function find(node,predicate){if(!node||typeof node!=='object')return;if(predicate(node))return node;for(const child of node.children||[]){const found=find(child,predicate);if(found)return found}}
function h(tag,attrs={},...children){return {tag,attrs,children:children.flat().filter(x=>x!=null),append(...nodes){this.children.push(...nodes)},replaceChildren(...nodes){this.children=nodes},get textContent(){return this.children.map(x=>typeof x==='object'?x.textContent:String(x)).join('')}}}
const box={h,empty:words=>h('p',{},...words),params:()=>'',number:String,workChip:x=>h('span',{},x),URLSearchParams,fullTime:x=>x,time:x=>x,visibleIssue:()=>true,upstreamOf:x=>x.split('/')[0],main:h('main'),location:{search:''},document:{createDocumentFragment:()=>h('fragment')}};
box.statusGlossary={};box.statusInfo=()=>null;box.tabGlossary=()=>null;vm.createContext(box);vm.runInContext(%s,box);
(async()=>{
 for(const [kind,label] of [['manual','manual'],['ci','CI'],['milestone','milestone']]){
  const issue=box.workspaceIssue({id:1,kind,title:'Release',state:'open',work_status:'',view:'backlog',occurrences:1});
  const row=box.issueRow(issue,'',0);
  if(row.children[0].textContent!=='#1'||box.issueLabels(issue).length!==(kind==='ci'?1:0))throw Error('wrong row kind: '+kind);
  box.readWorkspaceIssue=async()=>issue;box.readIssuePage=async()=>({milestones:[]});
  const view={controller:{signal:{aborted:false}}};box.main.children=[];
  box.issueScreen(view,1);await view.read();
  const detail=box.main.children[1],side=find(detail,node=>node.tag==='aside'&&node.attrs?.['aria-label']==='This issue');
  const source=side&&find(side,node=>node.attrs?.class==='row ms-row page-fact'&&node.children[0].textContent==='Source');
  if(source?.children[1].textContent!==label+', 1 occurrence')throw Error('wrong detail kind: '+kind);
  if(find(detail,node=>node.attrs?.class==='issue-meta muted'))throw Error('source still floats below the panels');
 }
 const choice=vm.runInContext("issueChoice(new URLSearchParams('kind=milestone&milestone=7&label=ready'))",box);
 if(choice.kind!=='milestone'||choice.milestone!=='7'||choice.label!=='ready')throw Error('workspace filters lost');
})().catch(error=>{console.error(error);process.exitCode=1});`, encoded)
	if out, err := exec.CommandContext(t.Context(), node, "-e", program).CombinedOutput(); err != nil {
		t.Fatalf("issue kind: %v %s", err, out)
	}
}

func TestUIIssueColumns(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Fatal("node is not installed")
	}
	out, err := exec.CommandContext(t.Context(), "node", "../../hack/webui/issue-columns-unit.mjs").CombinedOutput()
	if err != nil {
		t.Fatalf("issue columns: %v\n%s", err, out)
	}
}

func TestUIMilestoneView(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Fatal("node is not installed")
	}
	out, err := exec.CommandContext(t.Context(), "node", "--test", "../../hack/webui/milestone-view-unit.mjs").CombinedOutput()
	if err != nil {
		t.Fatalf("milestone view: %v\n%s", err, out)
	}
}

func TestUIIssueViews(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Fatal("node is not installed")
	}
	if out, err := exec.CommandContext(t.Context(), "node", "--test", "../../hack/webui/issue-views-unit.mjs", "../../hack/webui/issue-derived-unit.mjs", "../../hack/webui/jump-unit.mjs").CombinedOutput(); err != nil {
		t.Fatalf("issue views: %v\n%s", err, out)
	}
}

func TestUIIssueLease(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Fatal("node unavailable")
	}
	out, err := exec.CommandContext(t.Context(), "node", "../../hack/webui/issue-lease-unit.mjs").CombinedOutput()
	if err != nil {
		t.Fatalf("issue lease UI: %v\n%s", err, out)

	}
}

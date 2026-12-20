//go:build !ci_go

package api_test

import (
	"encoding/json"
	"os/exec"
	"strings"
	"testing"
)

func TestIssueDetailTabsAndActivityScope(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal("node unavailable")
	}
	var source string
	for _, file := range []string{"list-filter.js", "issue-data.js", "issue-views.js", "issues.js", "page-read.js"} {
		source += uiRequest(setup(t, nil), "/assets/"+file).Body.String() + "\n"
	}
	common := uiRequest(setup(t, nil), "/assets/app.js").Body.String()
	source += common[strings.Index(common, "function pager("):strings.Index(common, "function params(")]
	encoded, _ := json.Marshal(source)
	script := `const vm=require('node:vm'),assert=require('node:assert/strict');
 const h=(tag,attrs={},...children)=>({tag,attrs,children:children.flat(Infinity).filter(x=>x!=null),append(...nodes){this.children.push(...nodes.flat(Infinity).filter(x=>x!=null))},replaceChildren(...nodes){this.children=nodes.flat(Infinity).filter(x=>x!=null)},get textContent(){return this.children.map(x=>typeof x==='object'?x.textContent:String(x)).join(' ')}});
 const box={h,number:String,statusGlossary:{},statusInfo:()=>null,tabGlossary:()=>null,URLSearchParams,Date,performance,main:h('main'),location:{search:''},params:values=>new URLSearchParams(Object.entries(values).filter(([,v])=>v!=null)).toString(),fullTime:x=>x,time:x=>x,refName:x=>x,visibleIssue:()=>true,empty:words=>h('p',{},words),document:{addEventListener(){},createDocumentFragment:()=>h('fragment')}};
 vm.createContext(box);vm.runInContext(` + string(encoded) + `,box);
 const find=(node,cls)=>node.attrs?.class===cls?node:node.children?.map(child=>typeof child==='object'?find(child,cls):null).find(Boolean);
 const issue=box.workspaceIssue({id:42,title:'Task',body:'The complete description',kind:'manual',state:'open',view:'in-progress',repo:'origin/team/api',branch:'fix/42',occurrences:1,activity:Array.from({length:25},(_,i)=>({time:'2026-12-11T12:00:00Z',kind:'run',summary:'Branch run '+i,status:'passed',run_id:'run-'+i}))});
 box.readWorkspaceIssue=async()=>issue;box.readIssuePage=async()=>({milestones:[]});
 let reads=[];box.get=async(path)=>{reads.push(path);throw Error('issue detail must not read branch runs')};
 (async()=>{
 for(const [query,current] of [['','Description'],['?tab=description','Description'],['?tab=activity&milestone=7&activity_page=2','Activity']]) {
  box.location.search=query;box.main.children=[];const view={controller:{signal:{aborted:false}}};box.issueScreen(view,42);await view.read();
  const tabs=find(box.main,'lens-tabs');assert.equal(tabs.children.length,2);assert.equal(tabs.children.find(node=>node.attrs['aria-current']==='page').textContent.trim(),current);
  assert.match(box.main.textContent,/This issue/);assert.match(box.main.textContent,/Created/);assert.match(box.main.textContent,/Updated/);
  assert.equal(!!find(box.main,'issue-body'),current==='Description');
 }
 assert.equal(reads.length,0);
 const code=find(box.main,'issue-code'),branch=code.children.find(node=>node.tag==='a'),q=new URL(branch.attrs.href,'http://example.test').searchParams;
 assert.equal(q.get('q'),'repo:origin/team/api branch:fix/42');
 const history=find(box.main,'issue-history'),events=find(box.main,'issue-events');assert.equal(events.children.length,5);
 assert.deepEqual(Array.from(events.children,node=>node.attrs.href),Array.from({length:5},(_,i)=>'/runs/run-'+(20+i)));
 const pages=find(history,'pages');assert.match(pages.textContent,/21-25 of 25/);
 const newer=pages.children.find(node=>node.attrs['aria-keyshortcuts']==='ArrowLeft'),back=new URL(newer.attrs.href,'http://example.test').searchParams;
 assert.equal(back.get('tab'),'activity');assert.equal(back.get('milestone'),'7');assert.equal(back.get('activity_page'),'1');
 const view={controller:{signal:{aborted:true}}};box.issueScreen(view,42);const before=box.main.textContent;await view.read();assert.equal(box.main.textContent,before);
 })().catch(error=>{console.error(error);process.exitCode=1});`
	if out, err := exec.CommandContext(t.Context(), node, "-e", script).CombinedOutput(); err != nil {
		t.Fatal(string(out), err)
	}
}

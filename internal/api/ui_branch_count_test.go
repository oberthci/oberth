//go:build !ci_go

package api_test

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"testing"
)

func TestRepositoryAttentionReasonCell(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal("node is not installed")
	}
	source, err := os.ReadFile("ui/lists.js")
	if err != nil {
		t.Fatal(err)
	}
	encoded, _ := json.Marshal(string(source))
	program := fmt.Sprintf(`const vm=require('node:vm');
function h(tag,attrs={},...children){return {tag,attrs,setAttribute(key,value){this.attrs[key]=value},children:children.flat().filter(x=>x!=null),get textContent(){return this.children.map(x=>typeof x==='object'?x.textContent:String(x)).join('')}}}
const box={h,params:()=>'',refName:x=>x,time:x=>x,state:()=>h('span'),notEvidence:()=>false};vm.createContext(box);vm.runInContext(%s,box);
// Linked/resting, agent work, parallel/unfinished work, finished SDLC, fault, unreadable.
for(const count of [1,3,32,1,0,null]){
 const repo={repo:'origin/team/widget',branch_count:count,display_reason:count===0?'no branches synced':'',latest_run:{status:'passed',ref:'refs/heads/main',created_at:new Date().toISOString()}};
 const reason=box.repoAttention(repo),row=box.repoRow(repo,reason),cell=row.children[5];
 if(row.children.length!==6||cell.textContent!==(count===0?'no branches synced':''))throw Error('repository reason cell lost its reason or layout');
 if(cell.attrs.class!=='repo-why running'||cell.attrs.title!==reason||reason.length>40)throw Error('repository reason lacks its whole short title');
}
for(const [branch,missing] of [['','default branch unknown'],['refs/heads/main','no default branch run'],['refs/heads/'+'long'.repeat(20),'no default branch run']]){
 const row=box.repoRow({repo:'origin/team/widget',default_branch:branch},'');
 if(row.children[2].textContent!==missing||row.children[3].attrs.title!==missing)throw Error('missing default run must distinguish unknown branch from no run');
}`, encoded)
	if out, err := exec.CommandContext(t.Context(), node, "-e", program).CombinedOutput(); err != nil {
		t.Fatalf("attention reason cell: %v %s", err, out)
	}
}

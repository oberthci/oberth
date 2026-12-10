package api_test

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"testing"
)

func TestRepositoryBranchCountCell(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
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
 const row=box.repoRow({repo:'origin/team/widget',branch_count:count}),cell=row.children[5];
 if(row.children.length!==6||cell.textContent!==(count===null?'unknown':String(count)))throw Error('branch count cell lost its count or layout');
 if(count===0){
  if(cell.attrs.class!=='running'||cell.attrs.title!=='fault: no branches synced'||cell.attrs.title.length>40)throw Error('zero branch count lacks warning or short reason');
 }else if(cell.attrs.class||cell.attrs.title)throw Error('nonzero or unknown branch count has fault warning');
}`, encoded)
	if out, err := exec.CommandContext(t.Context(), node, "-e", program).CombinedOutput(); err != nil {
		t.Fatalf("branch count cell: %v %s", err, out)
	}
}

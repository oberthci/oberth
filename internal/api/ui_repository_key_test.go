package api_test

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"testing"
)

func TestRepositoryRowShowsIdentitySourceAndFingerprint(t *testing.T) {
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
function h(tag,attrs={},...children){return {tag,attrs,children:children.flat().filter(x=>x!=null),get textContent(){return this.children.map(x=>typeof x==='object'?x.textContent:String(x)).join('')}}}
const box={h,params:()=>'',refName:x=>x,time:x=>x,state:()=>h('span'),notEvidence:()=>false};vm.createContext(box);vm.runInContext(%s,box);
for(const source of ['repository','upstream']){
 const row=box.repoRow({repo:'origin/team/widget',branch_count:0,ssh_identity:{source,fingerprint:'SHA256:public'}});
 if(!row.textContent.includes(source)||!row.textContent.includes('SHA256:public')||!row.attrs['aria-label'].includes('SHA256:public'))throw Error('identity missing from visible or accessible row');
}
const refused=box.repoRow({repo:'origin/team/widget',branch_count:0,ssh_identity:{display_reason:'SSH identity refused.',remedy:'Ask an administrator to inspect the repository key.'}});
for(const text of ['SSH identity refused.','Ask an administrator to inspect the repository key.']){
 if(!refused.textContent.includes(text)||!refused.attrs['aria-label'].includes(text))throw Error('refusal missing from visible or accessible row');
}
if(refused.textContent.includes('undefined'))throw Error('missing identity rendered as undefined');
box.repoRow({repo:'origin/team/widget',branch_count:0});`, encoded)
	if out, err := exec.CommandContext(t.Context(), node, "-e", program).CombinedOutput(); err != nil {
		t.Fatalf("repository identity row: %v %s", err, out)
	}
}

//go:build !ci_go

package api_test

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"testing"
)

func TestRepositoryRowDisclosesOnlyIdentitySource(t *testing.T) {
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
const all=node=>[node,...node.children.filter(x=>typeof x==='object').flatMap(all)];
const name=node=>node.attrs['aria-label']||node.children.map(x=>typeof x==='object'?name(x):String(x)).join('');
const rowName=row=>row.attrs['aria-labelledby'].split(' ').map(id=>name(all(row).find(node=>node.attrs.id===id))).join(' ');
const box={h,params:()=>'',refName:x=>x,time:x=>x,state:()=>h('span'),notEvidence:()=>false};vm.createContext(box);vm.runInContext(%s,box);
for(const source of ['repository','upstream']){
 const row=box.repoRow({repo:'origin/team/widget',branch_count:0,ssh_identity:{source,fingerprint:'SHA256:public'}});
 const glyph=row.children[0].children[1];
 if(row.textContent.includes('SHA256:')||glyph.attrs.title!=='SSH key: '+source||glyph.attrs['aria-label']!=='SSH key: '+source||!rowName(row).includes(source)||rowName(row).includes('SHA256:')||all(row).some(node=>Object.values(node.attrs).some(value=>String(value).includes('SHA256:'))))throw Error('repository identity must disclose only its source');
 if(glyph.children[0].children[0] !== (source==='upstream'?'U':'R')||glyph.children[0].attrs.title!=='SSH key: '+source)throw Error('identity source glyph or legend missing');
 if(row.children[0].children[0].attrs.title!=='origin/team/widget')throw Error('full repository title missing');
}
const refused=box.repoRow({repo:'origin/team/widget',branch_count:0,ssh_identity:{display_reason:'SSH identity refused.',remedy:'Ask an administrator to inspect the repository key.'}});
if(refused.children[0].children[1].textContent!=='SSH identity refused.')throw Error('refusal reason hidden');
for(const text of ['SSH identity refused.','Ask an administrator to inspect the repository key.']){
 if(!refused.children[0].children[1].attrs.title.includes(text)||!rowName(refused).includes(text))throw Error('refusal missing from tooltip or accessible row');
}
if(refused.textContent.includes('undefined'))throw Error('missing identity rendered as undefined');
box.repoRow({repo:'origin/team/widget',branch_count:0});`, encoded)
	if out, err := exec.CommandContext(t.Context(), node, "-e", program).CombinedOutput(); err != nil {
		t.Fatalf("repository identity row: %v %s", err, out)
	}
}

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
	program := fmt.Sprintf(`const vm=require('node:vm'),assert=require('node:assert/strict');
 const box={h:(tag,attrs,...children)=>({tag,attrs,children})};
 vm.createContext(box);vm.runInContext(%s,box);
 for(const reason of ['', 'no branches synced', 'default branch failed', 'default branch unknown', 'no default branch run', 'default branch idle 7d', 'SSH identity refused.', 'Repository access needs an administrator']){
  assert.equal(box.repoAttention({display_reason:reason}),reason);assert.ok(reason.length<=40);
  const cell=box.repoColumns({}).at(-1)[2]({display_reason:reason});
  assert.equal(cell.children[0],reason);
  assert.equal(cell.attrs.title,reason || null);
 }
 const blocked=box.repoColumns({}).at(-1)[2]({
  display_reason:'SSH identity refused.',ssh_identity:{display_reason:'SSH identity refused.',remedy:'Check the key registration.'}
 });
 assert.equal(blocked.children[0],'SSH identity refused.');
 assert.equal(blocked.attrs.title,'SSH identity refused. · Check the key registration.');
 assert.equal(blocked.attrs['aria-label'],blocked.attrs.title);
 assert.equal(box.repoAttention({branch_count:0,latest_run:{status:'failed'}}),'');`, encoded)
	if out, err := exec.CommandContext(t.Context(), node, "-e", program).CombinedOutput(); err != nil {
		t.Fatalf("attention reason cell: %v %s", err, out)
	}
}

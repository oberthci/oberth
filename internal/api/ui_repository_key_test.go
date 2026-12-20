//go:build !ci_go

package api_test

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"testing"
)

func TestRepositoryRowDisclosesReasonWithoutIdentityMaterial(t *testing.T) {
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
 const box={h:(tag,attrs,...children)=>({tag,attrs,children}),upstreamOf:name=>name.split('/')[0],refName:String,time:String,recentRuns:()=>'',runListBadge:()=>''};
 vm.createContext(box);vm.runInContext(%s,box);
 const repo={repo:'origin/team/api',default_branch:'main',display_reason:'SSH identity refused.',
  ssh_identity:{source:'upstream',fingerprint:'example-fingerprint-value',key:'example-key-value'}};
 const row=box.repoColumns({repoLabels:new Map([[repo.repo,'api']])}).map(([, ,cell])=>cell(repo));
 assert.ok(JSON.stringify(row).includes(repo.display_reason));
 assert.ok(!JSON.stringify(row).includes('example-fingerprint-value'));
 assert.ok(!JSON.stringify(row).includes('example-key-value'));`, encoded)
	if out, err := exec.CommandContext(t.Context(), node, "-e", program).CombinedOutput(); err != nil {
		t.Fatalf("repository identity row: %v %s", err, out)
	}
}

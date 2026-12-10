package api_test

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"testing"
)

func TestWebFailureEvidenceUsesExistingDetail(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node unavailable")
	}
	source, err := os.ReadFile("ui/run.js")
	if err != nil {
		t.Fatal(err)
	}
	encoded, _ := json.Marshal(string(source))
	program := fmt.Sprintf(`const vm=require('node:vm');
 const box={h:(tag,attrs,...children)=>({tag,attrs,children}),time:()=>'',fullTimes:()=>'',logUsage:()=>null,params:()=>'',detail:text=>({tag:'details',children:[text]})};
 vm.createContext(box);vm.runInContext(%s,box);
 for (const evidence of ['Container: main OOMKilled memory cgroup exceeded', 'Failure evidence:\nWorkflow event: FailedCreate <script>policy requires limits</script>', 'Failure evidence:\nread the step log\nPod exit 1']) {
 const run=box.runDetail({id:'run',object_sha:'sha',repo:'repo',ref:'main',detail:evidence},false,'');
 if(run.tag!=='details'||!run.children.some(c=>c&&c.tag==='pre'&&c.children[0]===evidence))throw Error('run evidence missing from text detail');
 const step=box.stepHeader({name:'build',status:'failed',detail:evidence});
 if(!step.some(c=>c&&c.tag==='details'&&c.children[0]===evidence))throw Error('step evidence missing'); };`, encoded)
	out, err := exec.CommandContext(t.Context(), "node", "-e", program).CombinedOutput()
	if err != nil {
		t.Fatalf("web evidence: %v %s", err, out)
	}
}

//go:build !ci_go

package api_test

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"testing"
)

func TestWebStepReasonPreservesFailureEvidence(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Fatal("node unavailable")
	}
	source, err := os.ReadFile("ui/run.js")
	if err != nil {
		t.Fatal(err)
	}
	encoded, _ := json.Marshal(uiReasonPresentation(t) + "\n" + string(source))
	program := fmt.Sprintf(`const vm=require('node:vm');
 const box={h:(tag,attrs,...children)=>({tag,attrs,children}),clock:()=>null,notEvidence:()=>false};
 vm.createContext(box);vm.runInContext(%s,box);
 for (const evidence of ['Container: main OOMKilled memory cgroup exceeded', 'Failure evidence:\nWorkflow event: FailedCreate <script>policy requires limits</script>', 'Failure evidence:\nread the step log\nPod exit 1']) {
 const step=box.stepHeader({name:'build',status:'failed',detail:evidence});
 if(!JSON.stringify(step).includes(JSON.stringify(evidence).slice(1,-1)))throw Error('step reason lost plain text evidence');
 if(JSON.stringify(step).includes('"tag":"details"'))throw Error('removed Detail toggle returned'); };`, encoded)
	out, err := exec.CommandContext(t.Context(), "node", "-e", program).CombinedOutput()
	if err != nil {
		t.Fatalf("web evidence: %v %s", err, out)
	}
}

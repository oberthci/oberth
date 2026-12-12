//go:build !ci_go

package api_test

import (
	"context"
	"encoding/json"
	"os/exec"
	"strings"
	"testing"
)

func TestAssistDisplayCountStepsActors(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal("browser script runtime unavailable; run at the Linux gate")
	}
	source := uiRequest(setup(t, nil), "/assets/run.js").Body.String()
	script := source + `
const run={id:'12345678',repo:'repo',ref:'refs/heads/work',assist_count:3,assist_steps:['build','test'],assist_cycles:[{sequence:1,step:'build',actor:'one',outcome:'failed'},{sequence:2,step:'test',actor:'two',outcome:'passed'}],display_reason:'assisted; not evidence'};
const h=(tag,attrs,...children)=>({tag,attrs,children});
const params=x=>new URLSearchParams(x).toString();
const logUsage=()=>null;const fullTimes=()=>'';const time=()=>'';
process.stdout.write(JSON.stringify({summary:assistSummary(run),root:assistSummary({...run,assist_steps:['']}),zero:assistSummary({...run,assist_count:0}),message:runMessage(run)}));`
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	cmd := exec.CommandContext(ctx, node, "-e", script)
	raw, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatal(string(raw), err)
	}
	var got struct {
		Summary, Zero, Message, Root string
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got.Summary != "assisted ×3" || got.Zero != "" || got.Root != "assisted ×3" || !strings.Contains(got.Message, got.Summary) {
		t.Fatal("browser hid count, steps or actors", string(raw))
	}
}

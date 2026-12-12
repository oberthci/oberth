//go:build !ci_go

package api_test

import (
	"encoding/json"
	"os/exec"
	"testing"
)

func TestRunNextWebHeaderUsesServerTextWithoutChangingListMessage(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal("browser script runtime unavailable")
	}
	source := uiRequest(setup(t, nil), "/assets/run.js").Body.String()
	script := `const h=(tag,attrs,...children)=>({tag,attrs,children:children.flat()});
 const params=v=>new URLSearchParams(v).toString();
 const state=()=>null,refName=v=>v;
 ` + source + `
 runFacts=()=>null;
 summaryLine=(text,kind)=>({text,kind});
 const run={id:'12345678',repo:'org/app',ref:'topic',status:'failed',display_reason:'test failed',next:'oberth log 12345678 test'};
 process.stdout.write(JSON.stringify({header:runHeader(run,false).find(x=>x.kind==='run-notice'),list:runMessage(run)}));`
	data, err := exec.CommandContext(t.Context(), node, "-e", script).CombinedOutput()
	if err != nil {
		t.Fatal(string(data), err)
	}
	var got struct {
		Header struct{ Text, Kind string }
		List   string
	}
	if err := json.Unmarshal(data, &got); err != nil || got.Header.Text != "test failed · next: oberth log 12345678 test" || got.List != "test failed" {
		t.Fatal(string(data), err)
	}
}

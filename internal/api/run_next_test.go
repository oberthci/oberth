package api_test

import (
	"encoding/json"
	"os/exec"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/api"
	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestRunNextPreservedAcrossHTTPAndMCP(t *testing.T) {
	const next = "git push oberth HEAD # run_resume 12345678"
	run := apicontract.RunRecord{RunSummary: stepmodel.RunSummary{ID: "12345678", Status: stepmodel.RunFailed, Next: next, Failure: &stepmodel.FailureRecord{Name: "unit tests"}}}
	f := setup(t, func(_ *api.Config, b *apicontract.Bindings) {
		b.RunGet.Handler = &fake.Handler[apicontract.RunGetArgs, apicontract.RunRecord]{Value: run}
		b.RunList.Handler = &fake.Handler[apicontract.RunListArgs, apicontract.RunPage]{Value: apicontract.RunPage{Runs: []apicontract.RunRecord{run}}}
	})
	for _, path := range []string{"/api/runs/12345678", "/api/runs"} {
		reply := request(f, "GET", path, nil)
		if reply.Code != 200 || !strings.Contains(reply.Body.String(), `"next":"`+next+`"`) || !strings.Contains(reply.Body.String(), `"failed_step_name":"unit tests"`) {
			t.Fatal(path, reply.Code, reply.Body.String())
		}
	}
	// The normal MCP tool result retains the same JSON field.
	reply := rpc(f, "run_get", map[string]any{"id": "12345678"})
	if reply.Code != 200 || !strings.Contains(reply.Body.String(), next) {
		t.Fatal(reply.Code, reply.Body.String())
	}
}

func TestRunNextWebHeaderUsesServerTextWithoutChangingListMessage(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("browser script runtime unavailable")
	}
	source := uiRequest(setup(t, nil), "/assets/run.js").Body.String()
	script := `const h=(tag,attrs,...children)=>({tag,attrs,children:children.flat()});
 const params=v=>new URLSearchParams(v).toString();
 const state=()=>null,refName=v=>v;
 ` + source + `
 runOrigin=()=>'';runDetail=()=>null;runReason=()=>null;
 summaryLine=(text,kind)=>({text,kind});
 const run={id:'12345678',repo:'org/app',ref:'topic',status:'failed',display_reason:'test failed',next:'oberth log 12345678 test'};
 process.stdout.write(JSON.stringify({header:runHeader(run,false).find(x=>x.kind==='run-next'),list:runMessage(run)}));`
	data, err := exec.CommandContext(t.Context(), node, "-e", script).CombinedOutput()
	if err != nil {
		t.Fatal(string(data), err)
	}
	var got struct {
		Header struct{ Text, Kind string }
		List   string
	}
	if err := json.Unmarshal(data, &got); err != nil || got.Header.Text != "next: oberth log 12345678 test" || got.List != "test failed" {
		t.Fatal(string(data), err)
	}
}

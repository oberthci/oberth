package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"net/http/httptest"
	"os/exec"
	"strings"
	"testing"
)

func TestAssistPatchTransportSurface(t *testing.T) {
	f := setup(t, nil)
	handler := f.bindings.RunPatch.Handler.(*fake.Handler[apicontract.RunPatchArgs, apicontract.RunPatch])
	handler.Value = apicontract.RunPatch{BaseCommit: "base", SHA256: "digest", Patch: "private patch", Available: true, Complete: true}
	w := rpc(f, "run_patch", map[string]any{"id": "12345678", "sha256": "digest", "byte_offset": 1, "max_bytes": 10})
	if !strings.Contains(w.Body.String(), "private patch") {
		t.Fatal("MCP patch read missing", w.Body.String())
	}
	r := httptest.NewRequest("GET", "/api/runs/12345678/patch?sha256=digest&byte_offset=1&max_bytes=10", nil)
	r.Header.Set("Authorization", "Bearer valid")
	w = httptest.NewRecorder()
	f.server.Handler().ServeHTTP(w, modernRequest(r))
	if w.Code != 200 || !strings.Contains(w.Body.String(), "private patch") {
		t.Fatal("GET patch route missing", w.Code, w.Body.String())
	}
	inputs, _, calls := handler.Observed()
	if calls != 2 || len(inputs) != 2 || inputs[1].ID != "12345678" || inputs[1].ByteOffset != 1 || inputs[1].SHA256 != "digest" || inputs[1].MaxBytes != 10 {
		t.Fatal("transports bypassed canonical binding", inputs, calls)
	}
}
func TestAssistDisplayCountStepsActors(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("browser script runtime unavailable; run at the Linux gate")
	}
	source := uiRequest(setup(t, nil), "/assets/run.js").Body.String()
	script := source + `
const run={id:'12345678',repo:'repo',ref:'refs/heads/work',assist_count:3,assist_steps:['build','test'],assist_cycles:[{sequence:1,step:'build',actor:'one',outcome:'failed'},{sequence:2,step:'test',actor:'two',outcome:'passed'}],display_reason:'assisted; not evidence'};
const h=(tag,attrs,...children)=>({tag,attrs,children});
const params=x=>new URLSearchParams(x).toString();
const logUsage=()=>null;const fullTimes=()=>'';
process.stdout.write(JSON.stringify({summary:assistSummary(run),root:assistSummary({...run,assist_steps:['']}),detail:runDetail(run,false,''),zero:assistSummary({...run,assist_count:0}),message:runMessage(run)}));`
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	cmd := exec.CommandContext(ctx, node, "-e", script)
	raw, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatal(string(raw), err)
	}
	var got struct {
		Summary, Zero, Message, Root string
		Detail                       json.RawMessage
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got.Summary != "assisted ×3 · build, test · one, two" || got.Zero != "" || !strings.Contains(got.Root, " · root · ") || !strings.Contains(got.Message, got.Summary) || !bytes.Contains(got.Detail, []byte("one")) || !bytes.Contains(got.Detail, []byte("two")) {
		t.Fatal("browser hid count, steps or actors", string(raw))
	}
}

package api_test

import (
	"encoding/json"
	"github.com/oberthci/oberth/internal/api"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	statefake "github.com/oberthci/oberth/internal/stateport/fake"
	"github.com/oberthci/oberth/internal/stepmodel"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAssistanceExclusionMCPAndWebWire(t *testing.T) {
	for _, reason := range []string{"held", "hold expired", "pod replaced", "hold state unknown", "resumed", ""} {
		t.Run(reason, func(t *testing.T) { checkAssistanceExclusionMCPAndWebWire(t, reason) })
	}
}

func checkAssistanceExclusionMCPAndWebWire(t *testing.T, reason string) {
	t.Helper()
	id := strings.Repeat("d", 32)
	memory := statefake.WithMoving(statefake.NewRuns(testNow))
	memory.SeedRepository(stateport.Repository{ID: 1, Upstream: "origin", Name: "web", Canonical: "origin/team/web"})
	run := stateport.Run{RunSummary: stepmodel.RunSummary{ID: id, Repo: "origin/team/web", Ref: "refs/heads/topic", Status: stepmodel.RunPassed}, Origin: model.RunOrigin{HoldExcluded: reason != ""}}
	run.Origin.AssistRequested = true
	if reason != "" {
		run.Origin.AssistanceExclusion = model.AssistanceExclusion{Reason: reason, Step: "build"}
	}
	memory.SeedRun(run)
	service := exampleRunService(t, memory, nil)
	f := setup(t, func(_ *api.Config, b *apicontract.Bindings) { b.RunGet.Handler = service.Bindings().RunGet.Handler })
	mcp := httptest.NewRecorder()
	f.server.Handler().ServeHTTP(mcp, wireRequest("tools/call", map[string]any{"name": "run_get", "arguments": map[string]string{"id": id}}))
	assertSuccess(t, mcp)
	var reply struct {
		Result struct{ StructuredContent map[string]json.RawMessage }
	}
	if err := json.Unmarshal(mcp.Body.Bytes(), &reply); err != nil {
		t.Fatal(err)
	}
	web := request(f, "GET", "/api/runs/"+id+"?view=dashboard", nil)
	assertSuccess(t, web)
	var shown map[string]json.RawMessage
	if err := json.Unmarshal(web.Body.Bytes(), &shown); err != nil {
		t.Fatal(err)
	}
	for _, data := range []map[string]json.RawMessage{reply.Result.StructuredContent, shown} {
		checkTerminalHeaderWire(t, data, reason)
		raw, present := data["assistance_exclusion"]
		if present != (reason != "") {
			t.Fatal("cause presence differs", reason, string(raw), mcp.Body.String())
		}
		if !present {
			continue
		}
		var cause model.AssistanceExclusion
		if err := json.Unmarshal(raw, &cause); err != nil || cause.Step != "build" || cause.Reason != reason {
			t.Fatal("wire lost frozen cause", cause, err)
		}
	}
}

func checkTerminalHeaderWire(t *testing.T, data map[string]json.RawMessage, reason string) {
	t.Helper()
	want := data["assistance_exclusion"]
	if reason == model.AssistanceHeld {
		want = nil
	}
	if string(data["assistance_header"]) != string(want) {
		t.Fatal("terminal header differs from its display cause", string(data["assistance_header"]), string(want))
	}
}

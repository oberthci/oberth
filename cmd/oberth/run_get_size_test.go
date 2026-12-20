package main

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"github.com/oberthci/oberth/internal/store"
)

func TestPassedRunGetBudgetThroughMCPAndCLI(t *testing.T) {
	const budget = 20_000
	id, bindings := passedRunSizeFixture(t)
	caller := apicontract.Caller{CredentialID: "bench", Actor: actor.Actor{Identity: "worker", AuthMethod: "key", Fingerprint: "bench", Scope: []string{"origin"}}}
	app, out, diag := fixtureCaller(t, bindings, caller)
	mcp := withMCPProfile(t, app)
	encoder, decoder := mcpPeer(t, mcp, []string{"mcp", "--profile", "pinned"})
	if err := encoder.Encode(modernMCPFrame(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "server/discover"})); err != nil {
		t.Fatal(err)
	}
	var discovered map[string]json.RawMessage
	if err := decoder.Decode(&discovered); err != nil || discovered["error"] != nil {
		t.Fatalf("MCP discovery: %v %s", err, discovered["error"])
	}
	for _, view := range []string{"", "summary", "full"} {
		args := map[string]string{"id": id}
		words := []string{"run", "get", id, "--json"}
		if view != "" {
			args["view"] = view
			words = append(words, "--view", view)
		}
		payload, display, wireSize := readRunGetSizeMCP(t, encoder, decoder, args)
		out.Reset()
		if code := app.run(t.Context(), words); code != 0 {
			t.Fatalf("CLI run get: exit %d: %s", code, diag)
		}
		full := view == "full"
		checkPassedRunSizeRecord(t, payload, full)
		checkPassedRunSizeRecord(t, out.String(), full)
		t.Logf("view=%q MCP JSON=%d display=%d frame=%d CLI JSON=%d bytes", view, len(payload), len(display), wireSize, out.Len())
		for surface, count := range map[string]int{"MCP frame": wireSize, "CLI JSON": out.Len()} {
			if (count >= budget) != full {
				t.Errorf("%s view=%q: %d bytes against %d-byte summary budget", surface, view, count, budget)
			}
		}
		if !strings.Contains(display, "Run "+id+"  passed") {
			t.Errorf("view=%q lost the passed-run display", view)
		}
	}
}

func readRunGetSizeMCP(t *testing.T, encoder *json.Encoder, decoder *json.Decoder, args map[string]string) (string, string, int) {
	t.Helper()
	request := map[string]any{"jsonrpc": "2.0", "id": 2, "method": "tools/call", "params": map[string]any{"name": "run_get", "arguments": args}}
	if err := encoder.Encode(modernMCPFrame(request)); err != nil {
		t.Fatal(err)
	}
	var wire json.RawMessage
	if err := decoder.Decode(&wire); err != nil {
		t.Fatal(err)
	}
	var reply struct {
		Result struct{ Content []struct{ Text string } }
		Error  json.RawMessage
	}
	if err := json.Unmarshal(wire, &reply); err != nil || reply.Error != nil || len(reply.Result.Content) != 2 {
		t.Fatalf("MCP run_get: %v %s", err, reply.Error)
	}
	return reply.Result.Content[0].Text, reply.Result.Content[1].Text, len(wire) + 1
}

func TestRunGetCLIDetailUsesFullUnlessViewIsExplicit(t *testing.T) {
	b := fake.Bindings()
	get := &fake.Handler[apicontract.RunGetArgs, apicontract.RunRecord]{}
	b.RunGet.Handler = get
	app, _, diag := fixture(t, b)
	for _, words := range [][]string{
		{"run", "get", "12345678", "--detail"},
		{"run", "get", "12345678", "--detail", "--view=failed"},
		{"tool", "run_get", `{"id":"12345678"}`, "--detail"},
	} {
		if code := app.run(t.Context(), words); code != 0 {
			t.Fatalf("%v: exit %d: %s", words, code, diag)
		}
	}
	reads, _, _ := get.Observed()
	if len(reads) != 3 || reads[0].View != "full" || reads[1].View != "failed" || reads[2].View != "summary" {
		t.Fatalf("CLI requested views: %+v", reads)
	}
}

func checkPassedRunSizeRecord(t *testing.T, body string, full bool) {
	t.Helper()
	var record apicontract.RunRecord
	if err := json.Unmarshal([]byte(body), &record); err != nil || record.Status != stepmodel.RunPassed || len(record.Steps) != 42 || record.Timing == nil {
		t.Fatalf("passed run fixture: status=%q steps=%d timing=%v error=%v", record.Status, len(record.Steps), record.Timing != nil, err)
	}
	for _, step := range record.Steps {
		timingText := strings.Contains(step.Detail, stepmodel.NativeTimingHeading) || strings.Contains(step.Detail, stepmodel.IncompleteTimingHeading)
		if (step.Timing != nil) != full || timingText != full || (len(step.Logs) > 0) != full || (len(step.Attempts) > 0) != full || step.AttemptCount != 1 {
			t.Errorf("%s full=%t: timing=%t timing text=%t logs=%d attempts=%d count=%d", step.Name, full, step.Timing != nil, timingText, len(step.Logs), len(step.Attempts), step.AttemptCount)
			return
		}
	}
}

func passedRunSizeFixture(t *testing.T) (string, apicontract.Bindings) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "state.sqlite")
	s, err := store.Create(t.Context(), path, store.DefaultOptions(serverReadClock))
	archiveTestOK(t, err)
	db := openServerReads(t, path)
	t.Cleanup(func() { archiveTestOK(t, db.Close()); archiveTestOK(t, s.Close()) })
	const id = "00000000000000000000000000000001"
	const uid = "workflow-uid"
	now := serverReadClock()
	finished := now.Add(time.Minute)
	exec := func(query string, args ...any) {
		_, err := db.ExecContext(t.Context(), query, args...)
		archiveTestOK(t, err)
	}
	exec(`INSERT INTO upstreams(name,org,kind,base_url,key_name) VALUES('origin','team','git','https://forge.invalid','source')`)
	exec(`INSERT INTO repositories(id,upstream,name,canonical) VALUES(1,'origin','team/repo','origin/team/repo')`)
	seedServerRun(exec, 1, now, `{}`)
	workflow := stepmodel.NativeTiming{WorkflowUID: uid, Process: "observer", Sequence: 1}
	batch := stateport.NativeTimingBatch{RunID: id, Workflow: workflow, Steps: map[string]stepmodel.NativeTiming{}}
	steps := make([]stepmodel.RunStep, 0, 42)
	for i := range 42 {
		name := fmt.Sprintf("verify-packaged-release-artifact-%02d", i+1)
		node, pod := fmt.Sprintf("%s-%010d", id, i), id+"-"+name
		step := stepmodel.RunStep{Path: name, Name: name, Status: stepmodel.StepPassed, StartedAt: &now, FinishedAt: &finished, AttemptCount: 1,
			Diagnostic: &stepmodel.NativeDiagnostic{Source: "node", WorkflowUID: uid},
			Attempts:   []stepmodel.StepAttempt{{NodeID: node, PodName: pod, Status: stepmodel.StepPassed, Attempt: 1}}}
		for _, container := range []string{"main", "wait", "init"} {
			step.Logs = append(step.Logs, stepmodel.LogSelector{NodeID: node, PodName: pod, Container: container})
		}
		steps = append(steps, step)
		timing := workflow
		timing.Attempts = []stepmodel.NativeAttemptTiming{{NodeID: node, PodName: pod, QueuedObserved: &now, QueuedSource: "native_pending_observed", PodCreated: &now, PodScheduled: &now,
			ControllerStarted: &now, ControllerFinished: &finished, Containers: []stepmodel.NativeContainerTiming{{Name: "main", Started: &now, Finished: &finished}}}}
		batch.Steps[name] = timing
	}
	summary := stepmodel.RunSummary{ID: id, Repo: "origin/team/repo", Ref: "refs/heads/main", Status: stepmodel.RunPassed, CreatedAt: now, StartedAt: &now, FinishedAt: &finished}
	exec(`UPDATE runs SET status='passed', summary=?, origin=?, step_count=42, steps_running=0, steps_passed=42 WHERE id=?`, serverReadEncode(summary), `{"actor":"worker","trigger":"branch","workflow_uid":"workflow-uid"}`, id)
	exec(`UPDATE native_steps SET value=? WHERE run_id=?`, serverReadEncode(steps), id)
	archiveTestOK(t, s.SaveNativeTiming(t.Context(), batch))
	return id, newServerBenchService(t, s, db).Bindings()
}

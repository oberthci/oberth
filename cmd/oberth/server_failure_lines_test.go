package main

import (
	"encoding/json"
	"io"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/logcontract"
	"github.com/oberthci/oberth/internal/runlog"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestFailedStepTailKeepsEarlyFailuresAcrossViews(t *testing.T) {
	reader, run := realServerLogReaderFor(t, starterWorkflow(), "20532053205320532053205320532053")
	projectFailedMain(t, reader, run)
	logs, err := runlog.Open(t.Context(), t.TempDir(), 64<<10)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = logs.Close() })
	reader.owner.c.logs = logs
	failures := "--- FAIL: TestOne (0.01s)\n--- FAIL: TestTwo/subtest (0.01s)\n--- FAIL: TestThree (0.01s)\n"
	raw := failures + strings.Repeat("ordinary test output\n", 2600)
	entry := runlog.ContainerLog{NodeID: "node", Step: run.Admission.Plan.Entries[0].Path, PodUID: "pod-uid", PodName: "pod", Namespace: "runs", Container: "main", Main: true}
	reservation, err := logs.Reserve(t.Context(), run.ID, entry)
	if err != nil {
		t.Fatal(err)
	}
	if err := reservation.Capture(t.Context(), runlog.CaptureRequest{Source: io.NopCloser(strings.NewReader(raw))}); err != nil {
		t.Fatal(err)
	}
	svc := failedMainLogService(t, reader)
	app, out, diagnostic := fixture(t, svc.Bindings())
	if code := app.run(t.Context(), []string{"tool", "run_logs", `{"id":"` + run.ID + `","step":"build"}`, "--json"}); code != 0 {
		t.Fatal(code, diagnostic.String())
	}
	var result apicontract.LogResult
	if err := json.Unmarshal(out.Bytes(), &result); err != nil {
		t.Fatal(out.String(), err)
	}
	if result.Content != strings.Repeat("ordinary test output\n", 200) || result.Meta.Detail != "Earlier failure lines:\n"+strings.TrimSuffix(failures, "\n") {
		t.Fatal("MCP/tool tail lost failure names or changed tail", result)
	}
	request := httptest.NewRequest("GET", "https://127.0.0.1/api/runs/"+run.ID+"/logs?step=build&tail=true&limit=200", nil)
	request.Header.Set("Authorization", "Bearer valid")
	response, err := app.config.Transport.RoundTrip(request)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = response.Body.Close() }()
	if err := json.NewDecoder(response.Body).Decode(&result); err != nil || !strings.Contains(result.Meta.Detail, failures[:len(failures)-1]) {
		t.Fatal("HTTP tail lost failure names", result, err)
	}
	checkFailureWindowsUnchanged(t, reader, run)
}

func checkFailureWindowsUnchanged(t *testing.T, reader serverLogs, run stateport.Run) {
	t.Helper()
	for _, query := range []apicontract.RunLogsArgs{
		{ID: run.ID, Step: "build", Tail: new(false), Limit: new(1)},
		{ID: run.ID, Step: "build", Tail: new(true), Limit: new(1), ByteOffset: new(int64(50000))},
		{ID: run.ID, Step: "build", Tail: new(true), Pattern: new("ordinary"), Limit: new(1)},
	} {
		result, err := reader.Read(t.Context(), run, query)
		if err != nil || strings.Contains(result.Meta.Detail, "Earlier failure lines:") {
			t.Fatal("explicit window gained a summary", result, err)
		}
	}
}

func TestHeldStepTailKeepsEarlyFailuresBeforeExec(t *testing.T) {
	reader, run, pods, entry := liveServerLogReader(t)
	saveReaderStep(t, reader, run, stepmodel.RunStep{Path: entry.Step, Name: "build", Status: stepmodel.StepHeld, AttemptCount: 1, Attempts: []stepmodel.StepAttempt{{NodeID: entry.NodeID, PodName: entry.PodName, Status: stepmodel.StepHeld}}})
	pods.text = "--- FAIL: TestHeld\n" + strings.Repeat("later output\n", 4000)
	result, err := reader.Read(liveLogContext(t), run, apicontract.RunLogsArgs{ID: run.ID, Step: "build", Tail: new(true), Limit: new(200)})
	if err != nil || result.Meta.Detail != "Earlier failure lines:\n--- FAIL: TestHeld" || result.Content != strings.Repeat("later output\n", 200) {
		t.Fatal("held preview lost early failure", result, err)
	}
	assertLivePreview(t, result.Meta)
}

func TestFailureSummaryOnlyForSelectedFailedOrHeldStep(t *testing.T) {
	steps := []stepmodel.RunStep{{Path: "build", Status: stepmodel.StepPassed, Attempts: []stepmodel.StepAttempt{{NodeID: "passed"}}}, {Path: "test", Status: stepmodel.StepFailed, Attempts: []stepmodel.StepAttempt{{NodeID: "failed"}}}}
	for _, selected := range []struct {
		selector runlog.Selector
		want     bool
	}{
		{runlog.Selector{Step: "build", StepSet: true}, false},
		{runlog.Selector{Step: "test", StepSet: true}, true},
		{runlog.Selector{NodeID: "passed"}, false},
		{runlog.Selector{NodeID: "failed"}, true},
	} {
		if got := failedStepTail(steps, runlog.ReadRequest{Selector: selected.selector, Filter: runlog.Filter{Tail: true}}); got != selected.want {
			t.Fatal(selected, got)
		}
	}
}

func TestCLILogShowsEarlierFailuresBeforeUnchangedTail(t *testing.T) {
	bindings := fake.Bindings()
	bindings.RunGet.Handler = &fake.Handler[apicontract.RunGetArgs, apicontract.RunRecord]{Value: apicontract.RunRecord{RunSummary: stepmodel.RunSummary{ID: "run", Status: stepmodel.RunFailed, Steps: []stepmodel.RunStep{{Path: "build", Name: "build", Status: stepmodel.StepFailed}}}}}
	bindings.RunLogs.Handler = &fake.Handler[apicontract.RunLogsArgs, apicontract.LogResult]{Value: apicontract.LogResult{Content: "unchanged tail\n", Meta: logcontract.Meta{Detail: "Earlier failure lines:\n--- FAIL: TestEarlier"}}}
	app, out, diagnostic := fixture(t, bindings)
	if code := app.run(t.Context(), []string{"log", "run", "build", "--tail"}); code != 0 {
		t.Fatal(code, diagnostic.String())
	}
	if !strings.HasPrefix(out.String(), "== build ==\nEarlier failure lines:\n--- FAIL: TestEarlier\nunchanged tail\n") {
		t.Fatal("CLI hid earlier failures or changed the tail", out.String())
	}
}

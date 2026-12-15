package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/logcontract"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestCMDOUTFIXLogResultStatusWord(t *testing.T) {
	for _, tc := range []struct {
		status       stepmodel.RunStatus
		reason, want string
	}{
		{stepmodel.RunCancelled, "cancelled by operator", "cancelled by operator"},
		{stepmodel.RunCancelled, "cancelled", "cancelled"},
		{stepmodel.RunFailed, "failed to start", "failed to start"},
		{stepmodel.RunRunning, stepmodel.ReasonHeld, "running · held for a fix"},
		{stepmodel.RunFailed, "exited with code 1", "failed · exited with code 1"},
		{stepmodel.RunFailed, "failedness is a different word", "failed · failedness is a different word"},
		{stepmodel.RunPassed, "", "passed"},
		{stepmodel.RunPassed, apicontract.PatchUncheckedReason, "passed · assisted; not every step checked"},
	} {
		t.Run(tc.want, func(t *testing.T) {
			record := apicontract.RunRecord{RunSummary: stepmodel.RunSummary{ID: "run", Status: tc.status, DisplayReason: tc.reason, Steps: []stepmodel.RunStep{{Path: "build", Name: "build", Status: stepmodel.StepPassed}}}}
			for _, jsonMode := range []bool{false, true} {
				checkCMDOUTFIXLogResult(t, record, tc.want, jsonMode)
			}
		})
	}
}

func checkCMDOUTFIXLogResult(t *testing.T, record apicontract.RunRecord, want string, jsonMode bool) {
	t.Helper()
	b := fake.Bindings()
	b.RunGet.Handler = &fake.Handler[apicontract.RunGetArgs, apicontract.RunRecord]{Value: record}
	app, out, diag := fixture(t, b)
	args := []string{"log", "run", "--tail"}
	if jsonMode {
		args = append(args, "--json")
	}
	if code := app.run(t.Context(), args); code != 0 {
		t.Fatal(code, diag.String())
	}
	if !jsonMode {
		if !strings.HasSuffix(out.String(), "result: "+want+"\n") {
			t.Fatal(out.String())
		}
		return
	}
	var got apicontract.RunRecord
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatal(err, out.String())
	}
	gotJSON, _ := json.Marshal(got)
	wantJSON, _ := json.Marshal(record)
	if string(gotJSON) != string(wantJSON) {
		t.Fatal("JSON changed", out.String())
	}
}

type logNoticeCase struct {
	status     stepmodel.RunStatus
	failedRead bool
	reads      int
	fails      bool
}

func TestCMDOUTFIXLogNoticesUseObservedRunState(t *testing.T) {
	for _, tc := range []logNoticeCase{
		{stepmodel.RunQueued, false, 2, false},
		{stepmodel.RunQueued, true, 2, true},
		{stepmodel.RunRunning, false, 2, false},
		{stepmodel.RunRunning, true, 2, true},
		{stepmodel.RunPassed, false, 2, false},
		{stepmodel.RunPassed, true, 1, false},
		{stepmodel.RunFailed, false, 2, false},
		{stepmodel.RunFailed, true, 1, false},
	} {
		name := string(tc.status) + "/" + map[bool]string{false: "success", true: "failed read"}[tc.failedRead]
		t.Run(name, func(t *testing.T) {
			checkCMDOUTFIXLogNotices(t, tc)
		})
	}
}

func checkCMDOUTFIXLogNotices(t *testing.T, tc logNoticeCase) {
	t.Helper()
	status, failedRead := tc.status, tc.failedRead
	b := fake.Bindings()
	reads := 0
	b.RunGet.Handler = &fake.Handler[apicontract.RunGetArgs, apicontract.RunRecord]{Run: func(context.Context) (apicontract.RunRecord, error) {
		reads++
		if failedRead && reads == 2 {
			return apicontract.RunRecord{}, publicerr.New(publicerr.Unavailable, "Connection lost.", "Reconnect.", nil)
		}
		observed := status
		if !failedRead && reads == 1 {
			observed = stepmodel.RunRunning
		}
		return apicontract.RunRecord{RunSummary: stepmodel.RunSummary{ID: "run", Status: observed, Steps: []stepmodel.RunStep{{Path: "build", Name: "build", Status: stepmodel.StepPassed}}}}, nil
	}}
	b.RunLogs.Handler = &fake.Handler[apicontract.RunLogsArgs, apicontract.LogResult]{Value: apicontract.LogResult{Content: "retained output\n", Usage: &logcontract.Usage{Incomplete: true, Trimmed: true, CaptureLimited: true, CaptureReason: "run log byte limit reached", PurgeCompleted: true, AccountingComplete: true}}}
	app, out, diag := fixture(t, b)
	code := app.run(t.Context(), []string{"log", "run", "build", "--tail"})
	if (code != 0) != tc.fails || reads != tc.reads {
		t.Fatal(code, reads, diag.String())
	}
	want := "log trimmed\nrun log byte limit reached\n"
	if status != stepmodel.RunQueued && status != stepmodel.RunRunning {
		want += "capture incomplete\n"
	}
	want += "logs purged\n"
	if !strings.HasSuffix(out.String(), want) {
		t.Fatalf("failedRead=%v: missing final notices %q: %s", failedRead, want, out.String())
	}
	for _, notice := range []string{"log trimmed", "run log byte limit reached", "logs purged", "capture incomplete"} {
		if strings.Count(out.String(), notice) != strings.Count(want, notice) {
			t.Fatal("notice missing or repeated", notice, out.String())
		}
	}
}

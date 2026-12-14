package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/runlog"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestPlainHeldLogPrintsBeforeWaiting(t *testing.T) {
	f, pods, caller := heldLogReader(t)
	app, out, diagnostic := fixtureCaller(t, f.svc.Bindings(), caller)
	waits := 0
	app.config.Wait = func(context.Context, time.Duration) error {
		waits++
		if !strings.Contains(out.String(), pods.text) {
			t.Error("wait began before live held bytes were printed", out.String())
		}
		return context.Canceled
	}
	code := app.run(t.Context(), []string{"log", f.run.ID, "build", "--follow"})
	if code != 130 || waits != 1 || strings.Count(out.String(), pods.text) != 1 || pods.Opens != 1 || !pods.closed || diagnostic.String() != "Stopped.\n" {
		t.Fatal(code, waits, pods.Opens, out.String(), diagnostic.String())
	}
}

func TestNotStartedLogRefusesWithoutWaiting(t *testing.T) {
	for _, status := range []stepmodel.StepStatus{stepmodel.StepPending, stepmodel.StepQueued} {
		for _, tail := range []bool{false, true} {
			t.Run(string(status)+"/tail="+map[bool]string{false: "false", true: "true"}[tail], func(t *testing.T) { checkNotStartedLog(t, status, tail) })
		}
	}
}

func checkNotStartedLog(t *testing.T, status stepmodel.StepStatus, tail bool) {
	reader, run := realServerLogReaderFor(t, starterWorkflow(), strings.Repeat("a", 32))
	saveReaderStep(t, reader, run, stepmodel.RunStep{Path: run.Admission.Plan.Entries[0].Path, Name: "build", Status: status, DisplayReason: "waiting for a lock"})
	svc := failedMainLogService(t, reader)
	caller := apicontract.Caller{Actor: actor.Actor{Identity: "operator", AuthMethod: "bearer", Admin: true}, CredentialID: "credential"}
	app, _, diagnostic := fixtureCaller(t, svc.Bindings(), caller)
	app.config.Wait = func(context.Context, time.Duration) error { t.Error("not-started log waited"); return context.Canceled }
	args := []string{"log", run.ID, "build"}
	if tail {
		args = append(args, "--tail")
	}
	if code := app.run(t.Context(), args); code != 1 || !strings.Contains(diagnostic.String(), "Step has not started.") || !strings.Contains(diagnostic.String(), "waiting for a lock") {
		t.Fatal(code, diagnostic.String())
	}
	server := liveLogAPI(t, svc.Bindings())
	raw, refused := heldStatusToolReply(t, server, "run_logs", apicontract.RunLogsArgs{ID: run.ID, Step: "build", Tail: new(tail)})
	if !refused || !strings.Contains(string(raw), "invalid_transition") || !strings.Contains(string(raw), "waiting for a lock") {
		t.Fatal(string(raw), refused)
	}
	request := httptest.NewRequest("GET", "/api/runs/"+run.ID+"/logs?step=build&tail="+map[bool]string{false: "false", true: "true"}[tail], nil)
	request.Header.Set("Authorization", "Bearer valid")
	reply := httptest.NewRecorder()
	server.Handler().ServeHTTP(reply, request)
	if reply.Code != 409 || !strings.Contains(reply.Body.String(), "Step has not started.") || !strings.Contains(reply.Body.String(), "waiting for a lock") {
		t.Fatal(reply.Code, reply.Body.String())
	}
}

func TestHeldLogWireReadsKeepSnapshotsAndRawCursors(t *testing.T) {
	f, pods, _ := heldLogReader(t)
	server := liveLogAPI(t, f.svc.Bindings())
	for _, tail := range []bool{false, true} {
		var got apicontract.LogResult
		if err := json.Unmarshal(heldStatusTool(t, server, "run_logs", apicontract.RunLogsArgs{ID: f.run.ID, Step: "build", Tail: new(tail)}), &got); err != nil || got.Content != pods.text {
			t.Fatal(got, err)
		}
		req := httptest.NewRequest("GET", "/api/runs/"+f.run.ID+"/logs?step=build&tail="+map[bool]string{false: "false", true: "true"}[tail], nil)
		reply := httptest.NewRecorder()
		req.Header.Set("Authorization", "Bearer valid")
		server.Handler().ServeHTTP(reply, req)
		if reply.Code != 200 || !strings.Contains(reply.Body.String(), "held failure tail") {
			t.Fatal(reply.Code, reply.Body.String())
		}
	}

	call, err := f.svc.PrepareRunLogs(liveLogContext(t), f.caller(), apicontract.RunLogsArgs{ID: f.run.ID, Step: "build", Raw: true})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := call(liveLogContext(t))
	if err != nil || raw.Content != "" || !raw.Meta.Follow {
		t.Fatal(raw, err)
	}
}

func TestPlainHeldLogFollowsReleaseWithoutRepeating(t *testing.T) {
	f, pods, caller := heldLogReader(t)
	app, out, diagnostic := fixtureCaller(t, f.svc.Bindings(), caller)
	waits := 0
	app.config.Wait = func(ctx context.Context, _ time.Duration) error {
		waits++
		if waits > 2 {
			t.Error("follow did not finish")
			return context.Canceled
		}
		if !strings.Contains(out.String(), pods.text) {
			t.Error("held output missing before release", out.String())
		}
		if waits == 1 {
			return nil
		}
		captureReleasedHeldLog(ctx, t, f, pods)
		return nil
	}
	code := app.run(t.Context(), []string{"log", f.run.ID, "build", "--follow"})
	if code != 0 || waits != 2 || strings.Count(out.String(), pods.text) != 1 || strings.Count(out.String(), "after release\n") != 1 {
		t.Fatal(code, waits, out.String(), diagnostic.String())
	}
}

func captureReleasedHeldLog(ctx context.Context, t *testing.T, f *heldStatusFixture, pods *heldReadPods) {
	t.Helper()

	entries, err := f.owner.c.logs.Containers(ctx, f.run.ID)
	if err != nil || len(entries) != 1 {
		t.Fatal(entries, err)
	}
	reservation, err := f.owner.c.logs.Reserve(ctx, f.run.ID, entries[0])
	if err != nil {
		t.Fatal(err)
	}
	if err = reservation.Capture(ctx, runlog.CaptureRequest{Source: io.NopCloser(strings.NewReader(pods.text + "after release\n"))}); err != nil {
		t.Fatal(err)
	}
	step := stepmodel.RunStep{Path: entries[0].Step, Name: "build", Status: stepmodel.StepPassed, AttemptCount: 1, Diagnostic: &stepmodel.NativeDiagnostic{Source: "node", WorkflowUID: f.run.Origin.NativeUID()}, Attempts: []stepmodel.StepAttempt{{NodeID: "node", PodName: entries[0].PodName, Status: stepmodel.StepPassed}}}
	if err := f.owner.c.store.SaveProgress(ctx, f.run.ID, stateport.Progress{Steps: []stepmodel.RunStep{step}}); err != nil {
		t.Fatal(err)
	}
	r, err := f.owner.c.store.Run(ctx, f.run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.owner.c.store.Finish(ctx, stateport.Action{}, stateport.RunUpdate{ID: r.ID, Revision: r.Revision, Status: stepmodel.RunPassed}); err != nil {
		t.Fatal(err)
	}
}

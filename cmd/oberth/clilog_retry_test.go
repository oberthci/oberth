package main

import (
	"context"
	"encoding/json"
	"fmt"
	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/runlog"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"io"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestQueuedRetryKeepsPriorAttemptLogs(t *testing.T) {
	for _, tail := range []bool{false, true} {
		for _, container := range []string{"main", ""} {
			t.Run(fmt.Sprintf("tail=%t/container=%s", tail, container), func(t *testing.T) {
				reader, run := queuedRetryLogReader(t)
				checkPriorAttemptRead(t, reader, run, apicontract.RunLogsArgs{ID: run.ID, NodeID: "one", Container: container, Tail: new(tail)})
			})
		}
	}
}

func checkPriorAttemptRead(t *testing.T, reader serverLogs, run stateport.Run, q apicontract.RunLogsArgs) {
	t.Helper()
	got, err := reader.Read(t.Context(), run, q)
	if err != nil || got.Content != "first attempt failed\n" {
		t.Fatal(got, err)
	}
	svc := failedMainLogService(t, reader)
	server := liveLogAPI(t, svc.Bindings())
	raw, refused := heldStatusToolReply(t, server, "run_logs", q)
	if refused || !strings.Contains(string(raw), "first attempt failed") {
		t.Fatal(string(raw), refused)
	}
	req := httptest.NewRequest("GET", fmt.Sprintf("/api/runs/%s/logs?node_id=one&container=%s&tail=%t", run.ID, q.Container, *q.Tail), nil)
	req.Header.Set("Authorization", "Bearer valid")
	reply := httptest.NewRecorder()
	server.Handler().ServeHTTP(reply, req)
	if reply.Code != 200 || !strings.Contains(reply.Body.String(), "first attempt failed") {
		t.Fatal(reply.Code, reply.Body.String())
	}
	args, err := json.Marshal(q)
	if err != nil {
		t.Fatal(err)
	}
	app, out, diagnostic := fixture(t, svc.Bindings())
	app.config.Wait = func(context.Context, time.Duration) error {
		t.Error("retained attempt waited")
		return context.Canceled
	}
	if code := app.run(t.Context(), []string{"tool", "run_logs", string(args), "--json"}); code != 0 || !strings.Contains(out.String(), "first attempt failed") {
		t.Fatal(code, out.String(), diagnostic.String())
	}
}

func TestQueuedRetryCurrentAttemptStillRefuses(t *testing.T) {
	reader, run := queuedRetryLogReader(t)
	checkQueuedRetryCurrentAttemptRefusal(t, reader, run)
}

func checkQueuedRetryCurrentAttemptRefusal(t *testing.T, reader serverLogs, run stateport.Run) {
	t.Helper()
	svc := failedMainLogService(t, reader)
	server := liveLogAPI(t, svc.Bindings())
	for _, tail := range []bool{false, true} {
		q := apicontract.RunLogsArgs{ID: run.ID, NodeID: "two", Container: "main", Tail: new(tail)}
		raw, refused := heldStatusToolReply(t, server, "run_logs", q)
		if !refused || !strings.Contains(string(raw), "Step has not started.") {
			t.Fatal(string(raw), refused)
		}
		req := httptest.NewRequest("GET", fmt.Sprintf("/api/runs/%s/logs?node_id=two&container=main&tail=%t", run.ID, tail), nil)
		req.Header.Set("Authorization", "Bearer valid")
		reply := httptest.NewRecorder()
		server.Handler().ServeHTTP(reply, req)
		if reply.Code != 409 {
			t.Fatal(reply.Code, reply.Body.String())
		}
		args, err := json.Marshal(q)
		if err != nil {
			t.Fatal(err)
		}
		app, _, diagnostic := fixture(t, svc.Bindings())
		if code := app.run(t.Context(), []string{"tool", "run_logs", string(args)}); code != 1 || !strings.Contains(diagnostic.String(), "Step has not started.") {
			t.Fatal(code, diagnostic.String())
		}
	}
}

func TestQueuedRetryCLIShowsHistoryBeforeWaiting(t *testing.T) {
	for _, tail := range []bool{false, true} {
		reader, run := queuedRetryLogReader(t)
		checkRetryCLIHistoryBeforeWaiting(t, reader, run, true, tail)
	}
}

func checkRetryCLIHistoryBeforeWaiting(t *testing.T, reader serverLogs, run stateport.Run, named, tail bool) {
	t.Helper()
	app, out, diagnostic := fixture(t, failedMainLogService(t, reader).Bindings())
	waits := 0
	app.config.Wait = func(context.Context, time.Duration) error {
		waits++
		if !strings.Contains(out.String(), "first attempt failed\n") {
			t.Error("history missing before wait", out.String())
		}
		return context.Canceled
	}
	args := retryLogCLIArgs(run.ID, named, tail)
	if code := app.run(t.Context(), args); code != 130 || waits != 1 || strings.Count(out.String(), "first attempt failed\n") != 1 {
		t.Fatal(code, waits, out.String(), diagnostic.String())
	}
}

func retryLogCLIArgs(id string, named, tail bool) []string {
	args := []string{"log", id}
	if named {
		args = append(args, "build")
	}
	if tail {
		args = append(args, "--tail")
	}
	return args
}

func queuedRetryLogReader(t *testing.T) (serverLogs, stateport.Run) {
	t.Helper()
	reader, run, _ := retryLogReader(t, false)
	return reader, run
}

func retryLogReader(t *testing.T, root bool) (serverLogs, stateport.Run, *wf.Workflow) {
	t.Helper()
	document := starterWorkflow()
	name := "native"
	if !root {
		document = strings.Replace(document, "entrypoint: build", "entrypoint: pipeline", 1)
		document = strings.Replace(document, "  templates:\n", "  templates:\n    - name: pipeline\n      dag:\n        tasks: [{name: build, template: build}]\n", 1)
		name += ".build"
	}
	document = strings.Replace(document, "    - name: build\n", "    - name: build\n      retryStrategy: {limit: 2}\n", 1)
	reader, run := realServerLogReaderFor(t, document, strings.Repeat("b", 32))
	w := &wf.Workflow{ObjectMeta: meta.ObjectMeta{Name: "native", Namespace: "ci", UID: "workflow-uid"}, Spec: wf.WorkflowSpec{Templates: []wf.Template{{Name: "build", Container: &core.Container{}}}}, Status: wf.WorkflowStatus{Phase: wf.WorkflowRunning}}
	w.Status.Nodes = wf.Nodes{
		"retry": {ID: "retry", Name: name, Type: wf.NodeTypeRetry, Phase: wf.NodeRunning, Children: []string{"one", "two"}},
		"one":   {ID: "one", Name: name + "(0)", TemplateName: "build", Type: wf.NodeTypePod, Phase: wf.NodeFailed},
		"two":   {ID: "two", Name: name + "(1)", TemplateName: "build", Type: wf.NodeTypePod, Phase: wf.NodePending},
	}
	if root {
		retry := w.Status.Nodes["retry"]
		retry.TemplateName = "build"
		w.Status.Nodes["retry"] = retry
	}
	observation, err := argojob.Project(t.Context(), argojob.Projection{Plan: run.Admission.Plan, Workflow: w})
	if err != nil || len(observation.Steps) != 1 || observation.Steps[0].Status != stepmodel.StepQueued || len(observation.Steps[0].Attempts) != 2 {
		t.Fatalf("native retry projection: %+v %v", observation, err)
	}
	if (observation.Steps[0].Path == "") != root {
		t.Fatal("retry fixture lost its root or DAG scope", observation.Steps[0])
	}
	binding := nativebinding.RunBinding{Workflow: nativebinding.Object{Namespace: w.Namespace, Name: w.Name, UID: string(w.UID)}, RepositoryID: run.RepositoryID, RunID: run.ID, Revision: sourcecontract.Revision{Repository: run.Repo, Commit: *run.CommitSHA}, Ref: run.Ref, Trigger: string(run.Origin.Trigger), Identity: run.Admission.Digest, SpecSHA256: run.Admission.SpecDigest}
	if err = reader.owner.c.store.BindWorkflow(t.Context(), stateport.Action{Actor: run.Origin.Actor}, binding); err != nil {
		t.Fatal(err)
	}
	run, err = reader.owner.c.store.Run(t.Context(), run.ID)
	if err != nil {
		t.Fatal(err)
	}
	saveReaderStep(t, reader, run, observation.Steps[0])
	entry := runlog.ContainerLog{NodeID: "one", Step: observation.Steps[0].Path, PodUID: "old-pod", PodName: "old", Namespace: "ci", Container: "main", Main: true}
	reservation, err := reader.owner.c.logs.Reserve(t.Context(), run.ID, entry)
	if err != nil {
		t.Fatal(err)
	}
	if err = reservation.Capture(t.Context(), runlog.CaptureRequest{Source: io.NopCloser(strings.NewReader("first attempt failed\n"))}); err != nil {
		t.Fatal(err)
	}
	return reader, run, w
}

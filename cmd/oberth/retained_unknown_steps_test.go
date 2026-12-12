package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/runlog"
)

func TestRetainedLogsWithoutStepObservations(t *testing.T) {
	for _, tail := range []bool{false, true} {
		for _, named := range []bool{false, true} {
			for _, waiting := range []bool{false, true} {
				t.Run(fmt.Sprintf("tail=%t/named=%t/waiting=%t", tail, named, waiting), func(t *testing.T) {
					checkRetainedLogsWithoutSteps(t, named, tail, waiting)
				})
			}
		}
	}
}

func checkRetainedLogsWithoutSteps(t *testing.T, named, tail, waiting bool) {
	t.Helper()
	reader, run := realServerLogReaderFor(t, starterWorkflow(), strings.Repeat("c", 32))
	captureReaderContainers(t, reader, run)
	if waiting {
		entry := runlog.ContainerLog{NodeID: "next", Step: run.Admission.Plan.Entries[0].Path, PodUID: "next-pod", PodName: "next", Namespace: "runs", Container: "main", Main: true, State: runlog.Waiting}
		archiveTestOK(t, reader.owner.c.logs.Track(t.Context(), run.ID, []runlog.ContainerLog{entry}))
	}
	q := apicontract.RunLogsArgs{ID: run.ID, Tail: new(tail)}
	if named {
		q.Step = "build"
	}
	got, err := reader.Read(t.Context(), run, q)
	if err != nil || !strings.Contains(got.Content, "main output\n") {
		t.Fatal("retained bytes depend on execution observations", got, err)
	}
	svc := failedMainLogService(t, reader)
	server := liveLogAPI(t, svc.Bindings())
	raw, refused := heldStatusToolReply(t, server, "run_logs", q)
	if refused || !strings.Contains(string(raw), "main output") {
		t.Fatal("MCP hid retained bytes", string(raw), refused)
	}
	req := httptest.NewRequest("GET", fmt.Sprintf("/api/runs/%s/logs?step=%s&tail=%t", run.ID, q.Step, tail), nil)
	req.Header.Set("Authorization", "Bearer valid")
	reply := httptest.NewRecorder()
	server.Handler().ServeHTTP(reply, req)
	if reply.Code != 200 || !strings.Contains(reply.Body.String(), "main output") {
		t.Fatal("HTTP hid retained bytes", reply.Code, reply.Body.String())
	}
	args, err := json.Marshal(q)
	if err != nil {
		t.Fatal(err)
	}
	app, out, diagnostic := fixture(t, svc.Bindings())
	app.config.Wait = func(context.Context, time.Duration) error {
		t.Error("retained tool read waited")
		return context.Canceled
	}
	if code := app.run(t.Context(), []string{"tool", "run_logs", string(args), "--json"}); code != 0 || !strings.Contains(out.String(), "main output") {
		t.Fatal("tool CLI hid retained bytes", code, out.String(), diagnostic.String())
	}
}

package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/api"
	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/runlog"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
)

const missingMainCapturedOutput = failedMainOutput + "opaque-native-SENTINEL is ordinary step output\n"

type missingMainViews struct {
	svc    *service.Service
	server *api.Server
	caller apicontract.Caller
	run    stateport.Run
}

func TestReviewMissingMainRetainsNativeDisclosureBoundary(t *testing.T) {
	t.Parallel()
	for _, admin := range []bool{false, true} {
		t.Run(fmt.Sprint("admin=", admin), func(t *testing.T) {
			reader, run := realServerLogReaderFor(t, starterWorkflow(), "19131913191319131913191319131914")
			projectFailedMain(t, reader, run)
			trackMissingMain(t, reader, run)
			svc := failedMainLogService(t, reader)
			upstream, _, _ := strings.Cut(run.Repo, "/")
			caller := apicontract.Caller{Actor: actor.Actor{Identity: "reader", AuthMethod: "bearer", Admin: admin, Scope: []string{upstream}}, CredentialID: "reader"}
			server := nativeLogHTTPServer(t, svc, caller)
			views := missingMainViews{svc, server, caller, run}
			for _, captured := range []bool{false, true} {
				if captured {
					captureMissingMain(t, reader, run)
				}
				views.check(t, captured)
			}
			caller.Actor.Scope = []string{"foreign"}
			if _, err := svc.PrepareRunLogs(t.Context(), caller, apicontract.RunLogsArgs{ID: run.ID}); err == nil {
				t.Fatal("foreign reader reached retained logs")
			}
		})
	}
}

func captureMissingMain(t *testing.T, reader serverLogs, run stateport.Run) {
	t.Helper()
	entry := runlog.ContainerLog{NodeID: "node", Step: run.Admission.Plan.Entries[0].Path, PodUID: "pod-uid", PodName: "pod", Namespace: "runs", Container: "main", Main: true}
	reservation, err := reader.owner.c.logs.Reserve(t.Context(), run.ID, entry)
	if err != nil {
		t.Fatal(err)
	}
	if err := reservation.Capture(t.Context(), runlog.CaptureRequest{Source: io.NopCloser(strings.NewReader(missingMainCapturedOutput))}); err != nil {
		t.Fatal(err)
	}
}

func trackMissingMain(t *testing.T, reader serverLogs, run stateport.Run) {
	t.Helper()
	entry := runlog.ContainerLog{NodeID: "node", Step: run.Admission.Plan.Entries[0].Path, PodUID: "pod-uid", PodName: "pod", Namespace: "runs", Container: "init"}
	reservation, err := reader.owner.c.logs.Reserve(t.Context(), run.ID, entry)
	if err != nil {
		t.Fatal(err)
	}
	if err := reservation.Capture(t.Context(), runlog.CaptureRequest{Source: io.NopCloser(strings.NewReader(""))}); err != nil {
		t.Fatal(err)
	}
	entry.Container, entry.Main, entry.State = "main", true, runlog.Waiting
	if err := reader.owner.c.logs.Track(t.Context(), run.ID, []runlog.ContainerLog{entry}); err != nil {
		t.Fatal(err)
	}
}

func (v missingMainViews) check(t *testing.T, captured bool) {
	t.Helper()
	for _, query := range []struct {
		args apicontract.RunLogsArgs
		web  string
	}{
		{apicontract.RunLogsArgs{ID: v.run.ID, Step: "build"}, "?step=build"},
		{apicontract.RunLogsArgs{ID: v.run.ID, Step: "build", Tail: new(true)}, "?step=build&tail=true"},
		{apicontract.RunLogsArgs{ID: v.run.ID}, ""},
	} {
		read, err := v.svc.PrepareRunLogs(t.Context(), v.caller, query.args)
		if err != nil {
			t.Fatal(err)
		}
		logs, err := read(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		checkMissingMainResult(t, logs, captured, "service run_logs")
		request := httptest.NewRequest(http.MethodGet, "https://127.0.0.1/api/runs/"+v.run.ID+"/logs"+query.web, nil)
		web := nativeLogRequest(t, v.server, request)
		var webLogs apicontract.LogResult
		if err := json.Unmarshal(web, &webLogs); err != nil {
			t.Fatal(err)
		}
		checkMissingMainResult(t, webLogs, captured, "web")
		checkMissingMainResult(t, v.mcp(t, query.args), captured, "MCP")
	}
	read, err := v.svc.PrepareRunLogs(t.Context(), v.caller, apicontract.RunLogsArgs{Repo: v.run.Repo, SHA: *v.run.CommitSHA, Step: "build"})
	if err != nil {
		t.Fatal(err)
	}
	logs, err := read(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	checkMissingMainResult(t, logs, captured, "service logs")
}

func (v missingMainViews) mcp(t *testing.T, args apicontract.RunLogsArgs) apicontract.LogResult {
	t.Helper()
	frame, err := json.Marshal(modernMCPFrame(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": "run_logs", "arguments": args}}))
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "https://127.0.0.1/mcp", bytes.NewReader(frame))
	var wire apicontract.MCPRequest
	if err := json.Unmarshal(frame, &wire); err != nil {
		t.Fatal(err)
	}
	request.Header = wire.Headers()
	mcp := nativeLogRequest(t, v.server, request)
	payload, failed, _, err := apicontract.ToolPayload(mcp)
	if err != nil || failed {
		t.Fatalf("MCP log read failed: %s %v", mcp, err)
	}
	var logs apicontract.LogResult
	if err := json.Unmarshal(payload, &logs); err != nil {
		t.Fatal(err)
	}
	return logs
}

func checkMissingMainResult(t *testing.T, logs apicontract.LogResult, captured bool, view string) {
	t.Helper()
	if strings.Contains(logs.Meta.Detail, "opaque-native-SENTINEL") {
		t.Errorf("%s: opaque native Detail exposed when main capture is unavailable: %+v", view, logs)
		return
	}
	if captured {
		if logs.Content != missingMainCapturedOutput || len(logs.Containers) != 0 {
			t.Errorf("%s: own step output restricted: %+v", view, logs)
		}
	} else if logs.Meta.Detail != "native detail restricted" || logs.Meta.Reason != "exited with code 123" || logs.Content != "" || len(logs.Containers) != 0 {
		t.Errorf("%s: native fallback diagnosis or main selection lost: %+v", view, logs)
	}
}

func nativeLogHTTPServer(t *testing.T, svc *service.Service, caller apicontract.Caller) *api.Server {
	t.Helper()
	registry, err := api.Builtin(svc.Bindings())
	if err != nil {
		t.Fatal(err)
	}
	server, err := api.New(api.Config{Registry: registry, Auth: fake.NewAuth(caller), Classify: publicerr.Classify, Runtime: fake.NewClock().Runtime(), FailureLog: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.BeginDrain)
	return server
}

func nativeLogRequest(t *testing.T, server *api.Server, request *http.Request) []byte {
	t.Helper()
	request.Header.Set("Authorization", "Bearer valid")
	request.Header.Set("Content-Type", "application/json")
	reply := response{httptest.NewRecorder()}
	server.Handler().ServeHTTP(reply, request)
	if reply.Code != http.StatusOK {
		t.Fatalf("log view failed: %s %s: %d %s", request.Method, request.URL.Path, reply.Code, reply.Body.String())
	}
	return reply.Body.Bytes()
}

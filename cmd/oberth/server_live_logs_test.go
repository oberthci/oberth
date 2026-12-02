package main

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/api"
	apifake "github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/runlog"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

type liveLogPods struct {
	fake.Pods
	text   string
	closed bool
}

func (p *liveLogPods) Logs(_ context.Context, _ string, options core.PodLogOptions) (io.ReadCloser, error) {
	if options.Follow || options.Container != "main" {
		return nil, io.ErrUnexpectedEOF
	}
	p.Opens++
	if p.OnLogs != nil {
		p.OnLogs()
	}
	return &liveLogSource{Reader: strings.NewReader(p.text), closed: &p.closed}, nil
}

type liveLogSource struct {
	*strings.Reader
	closed *bool
}

func (s *liveLogSource) Close() error { *s.closed = true; return nil }

func liveServerLogReader(t *testing.T) (serverLogs, stateport.Run, *liveLogPods, runlog.ContainerLog) {
	t.Helper()
	reader, run, prepared := serverLogFixture(t, starterWorkflow(), strings.Repeat("d", 32))
	workflows := &fake.Workflows{}
	pods := &liveLogPods{text: "vet: original failure\n"}
	pods.ExecFunc = func(context.Context, argojob.ExecRequest) error { t.Fatal("log read executed a command"); return nil }
	reader.owner.native = argojob.New(argojob.Config{Runs: reader.owner.c.store, Workflows: workflows, Pods: pods})
	_, err := reader.owner.native.Create(t.Context(), prepared)
	if err != nil {
		t.Fatal(err)
	}
	w := workflows.Object
	n := wf.NodeStatus{ID: "running", Name: w.Name, Type: wf.NodeTypePod, Phase: wf.NodeRunning, TemplateName: "build"}
	w.Status.Nodes = wf.Nodes{n.ID: n}
	pods.Object = &core.Pod{ObjectMeta: meta.ObjectMeta{Name: "pod", Namespace: w.Namespace, UID: "pod-uid", Labels: map[string]string{"workflows.argoproj.io/workflow": w.Name}, Annotations: map[string]string{"workflows.argoproj.io/node-id": n.ID, "workflows.argoproj.io/node-name": n.Name}, OwnerReferences: []meta.OwnerReference{{APIVersion: "argoproj.io/v1alpha1", Kind: "Workflow", Name: w.Name, UID: w.UID, Controller: new(true)}}}, Spec: core.PodSpec{Containers: []core.Container{{Name: "main"}}}, Status: core.PodStatus{ContainerStatuses: []core.ContainerStatus{{Name: "main", Ready: true, State: core.ContainerState{Running: &core.ContainerStateRunning{}}}}}}
	entry := runlog.ContainerLog{NodeID: n.ID, Step: run.Admission.Plan.Entries[0].Path, PodUID: string(pods.Object.UID), PodName: pods.Object.Name, Namespace: w.Namespace, Container: "main", Main: true, State: runlog.Following}
	saveReaderStep(t, reader, run, stepmodel.RunStep{Path: entry.Step, Name: "build", Status: stepmodel.StepRunning, AttemptCount: 1, Attempts: []stepmodel.StepAttempt{{NodeID: n.ID, PodName: entry.PodName, Status: stepmodel.StepRunning}}})
	if err := reader.owner.c.logs.Track(t.Context(), run.ID, []runlog.ContainerLog{entry}); err != nil {
		t.Fatal(err)
	}
	return reader, run, pods, entry
}

func TestMCPRunLogsReadsHeldOutputBeforeAnyExec(t *testing.T) {
	reader, run, pods, _ := liveServerLogReader(t)
	bindings := apifake.Bindings()
	bindings.RunLogs.Handler = apicontract.HandlerFunc[apicontract.RunLogsArgs, apicontract.LogResult](func(_ context.Context, _ apicontract.Caller, q apicontract.RunLogsArgs) (apicontract.Call[apicontract.LogResult], error) {
		return func(ctx context.Context) (apicontract.LogResult, error) { return reader.Read(ctx, run, q) }, nil
	})
	server := liveLogAPI(t, bindings)
	params, _ := json.Marshal(map[string]any{"name": "run_logs", "arguments": apicontract.RunLogsArgs{ID: run.ID, Step: "build", Pattern: new("original"), Limit: new(1)}})
	params, _ = apicontract.WithClientMetadata(params)
	wire := apicontract.MCPRequest{JSONRPC: "2.0", ID: json.RawMessage(`"held"`), Method: "tools/call", Params: params}
	body, _ := json.Marshal(wire)
	request := httptest.NewRequest("POST", "/mcp", strings.NewReader(string(body)))
	request.Header = wire.Headers()
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer valid")
	reply := httptest.NewRecorder()
	server.Handler().ServeHTTP(reply, request)
	payload, refused, _, err := apicontract.ToolPayloadForID(reply.Body.Bytes(), wire.ID)
	var result apicontract.LogResult
	if err != nil || refused || json.Unmarshal(payload, &result) != nil || result.Content != pods.text || result.Meta.ReturnedLines != 1 || !result.Meta.Follow || !pods.closed {
		t.Fatal("MCP hid the held container failure", reply.Code, reply.Body.String(), err)
	}
	history, err := reader.owner.c.store.AssistHistory(t.Context(), run.ID, 0, 50)
	if err != nil || history.Count != 0 {
		t.Fatal("reading logs created an assist cycle", history, err)
	}
}

func liveLogAPI(t *testing.T, bindings apicontract.Bindings) *api.Server {
	t.Helper()
	registry, err := api.Builtin(bindings)
	if err != nil {
		t.Fatal(err)
	}
	clock := apifake.NewClock()
	server, err := api.New(api.Config{Registry: registry, Auth: apifake.NewAuth(apicontract.Caller{Actor: actor.Actor{Identity: "operator", Admin: true}, CredentialID: "operator"}), Runtime: clock.Runtime(), Classify: publicerr.Classify, Diagnostics: &apifake.Diagnostics{}, FailureLog: slog.New(slog.NewTextHandler(io.Discard, nil)), Streams: &apifake.Streams{}, Enroll: &apifake.Handler[model.InviteRedemption, model.InviteCertificate]{}, Observations: apifake.NewObservations(bindings, clock.Now, clock.Nonce)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.BeginDrain)
	return server
}

func TestLiveLogReadRejectsReplacedPod(t *testing.T) {
	for _, after := range []bool{false, true} {
		t.Run(map[bool]string{false: "before open", true: "after open"}[after], func(t *testing.T) {
			reader, run, pods, _ := liveServerLogReader(t)
			if after {
				pods.OnLogs = func() { pods.Object.UID = "replacement" }
			} else {
				pods.Object.UID = "replacement"
			}
			out, err := reader.Read(t.Context(), run, apicontract.RunLogsArgs{ID: run.ID, Step: "build"})
			if err == nil || out.Content != "" || after && !pods.closed || !after && pods.Opens != 0 {
				t.Fatal("replaced Pod disclosed live bytes", out, err)
			}
		})
	}
}

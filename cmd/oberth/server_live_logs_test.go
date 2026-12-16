package main

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"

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
)

type liveLogPods struct {
	readBytes int64
	fake.Pods
	text      string
	closed    bool
	endFollow bool
	options   core.PodLogOptions
	stream    func(core.PodLogOptions) io.ReadCloser
}

func (p *liveLogPods) Logs(_ context.Context, _ string, options core.PodLogOptions) (io.ReadCloser, error) {
	if options.Container != "main" {
		return nil, io.ErrUnexpectedEOF
	}
	p.Opens++
	p.options = options
	if p.OnLogs != nil {
		p.OnLogs()
	}
	if p.stream != nil {
		return p.stream(options), nil
	}
	if options.Follow && !p.endFollow {
		return &followingLogSource{pods: p}, nil
	}
	text := p.text
	if options.TailLines != nil {
		lines := strings.SplitAfter(strings.TrimSuffix(text, "\n"), "\n")
		start := max(0, len(lines)-int(*options.TailLines))
		text = strings.Join(lines[start:], "")
		if strings.HasSuffix(p.text, "\n") {
			text += "\n"
		}
	}
	if options.LimitBytes != nil && int64(len(text)) > *options.LimitBytes {
		text = text[:*options.LimitBytes]
	}
	return &liveLogSource{Reader: strings.NewReader(text), closed: &p.closed}, nil
}

type liveLogSource struct {
	*strings.Reader
	closed *bool
}

func (s *liveLogSource) Close() error { *s.closed = true; return nil }

func liveServerLogReader(t *testing.T) (serverLogs, stateport.Run, *liveLogPods, runlog.ContainerLog) {
	t.Helper()
	f := newDeliveryFixture(t)
	config, workflow := preparePatchChannel(t, f, io.Discard)
	configurePatchChannels(t, &config, workflow, f.o.c.clock.Now)
	pods := &liveLogPods{Pods: *config.Pods.(*fake.Pods), text: "vet: original failure\n"}
	status := pods.ExecFunc
	pods.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
		if len(q.Command) < 2 || q.Command[1] != "status" {
			t.Fatal("log read executed a user command", q.Command)
		}
		return status(ctx, q)
	}
	pods.Object.Spec.Containers = []core.Container{{Name: "main"}}
	config.Pods = pods
	f.o.native = newTestExecutor(t, config)
	reader := serverLogs{f.o}
	t.Cleanup(func() { f.o.sources.closeRun("") })
	run, err := reader.owner.c.store.Run(t.Context(), "abcdef1234567890abcdef1234567890")
	if err != nil {
		t.Fatal(err)
	}
	pod := pods.Object
	entry := runlog.ContainerLog{NodeID: "node", Step: run.Admission.Plan.Entries[0].Path, PodUID: string(pod.UID), PodName: pod.Name, Namespace: pod.Namespace, Container: "main", Main: true, State: runlog.Following}
	saveReaderStep(t, reader, run, stepmodel.RunStep{Path: entry.Step, Name: "build", Status: stepmodel.StepRunning, AttemptCount: 1, Attempts: []stepmodel.StepAttempt{{NodeID: entry.NodeID, PodName: entry.PodName, Status: stepmodel.StepRunning}}})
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
	assertLivePreview(t, result.Meta)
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
	server, err := api.New(api.Config{Registry: registry, Auth: apifake.NewAuth(apicontract.Caller{Actor: actor.Actor{Identity: "operator", AuthMethod: "cert", Admin: true}, CredentialID: "operator"}), Runtime: clock.Runtime(), Classify: publicerr.Classify, Diagnostics: &apifake.Diagnostics{}, FailureLog: slog.New(slog.NewTextHandler(io.Discard, nil)), Streams: &apifake.Streams{}, Enroll: &apifake.Handler[model.InviteRedemption, model.InviteCertificate]{}, Observations: apifake.NewObservations(bindings, clock.Now, clock.Nonce)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.BeginDrain)
	return server
}

func TestLiveLogReadRejectsReplacedPod(t *testing.T) {
	t.Parallel()
	for _, after := range []bool{false, true} {
		t.Run(map[bool]string{false: "before open", true: "after open"}[after], func(t *testing.T) {
			reader, run, pods, _ := liveServerLogReader(t)
			if after {
				pods.OnLogs = func() { pods.Object.UID = "replacement" }
			} else {
				pods.Object.UID = "replacement"
			}
			out, err := reader.Read(liveLogContext(t), run, apicontract.RunLogsArgs{ID: run.ID, Step: "build"})
			if err != nil || out.Content != "" || !out.Meta.Follow || out.Meta.LivePreview || after && !pods.closed || !after && pods.Opens != 0 {
				t.Fatal("replaced Pod disclosed live bytes", out, err)
			}
		})
	}
}

// Direct adapter tests supply the same scoped reservation as the API boundary.
func liveLogContext(t *testing.T) context.Context {
	t.Helper()
	return apicontract.WithNativeLogReservation(t.Context(), func() (func(), error) { return func() {}, nil })
}

// A source stream keeps its connection while its available bytes grow. ReaderAt
// makes explicit observation polls deterministic without wall-clock windows.
type followingLogSource struct {
	pods   *liveLogPods
	seen   string
	offset int64
}

func (s *followingLogSource) ReadAt(p []byte, offset int64) (int, error) {
	text := s.pods.text
	if offset > int64(len(text)) || offset > 0 && len(s.seen) >= int(offset) && text[:offset] != s.seen[:offset] {
		return 0, io.ErrUnexpectedEOF
	}
	s.seen = text
	if offset == int64(len(text)) {
		return 0, io.ErrNoProgress
	}
	n := copy(p, text[offset:])
	s.pods.readBytes += int64(n)
	return n, nil
}
func (s *followingLogSource) Read(p []byte) (int, error) {
	n, err := s.ReadAt(p, s.offset)
	s.offset += int64(n)
	return n, err
}
func (s *followingLogSource) Close() error { s.pods.closed = true; return nil }

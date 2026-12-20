package api_test

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/api"
	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/logcontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stepmodel"
)

const livePaneID = "23420005234200052342000523420005"

type livePaneState struct {
	mu      sync.Mutex
	kind    string
	sources []*heldLogState
	refresh chan struct{}
}

func (s *livePaneState) snapshot() (string, []*heldLogState) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.kind, slices.Clone(s.sources)
}

func (s *livePaneState) advance(kind string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if kind == "refresh" {
		close(s.refresh)
		s.refresh = make(chan struct{})
		return
	}
	if len(s.sources) > 0 {
		current := s.sources[len(s.sources)-1]
		if kind == "notice-resume" {
			s.kind = "notice-resumed"
			current.advance("/example/held-log/append")
			return
		}
		if kind == "append" {
			current.advance("/example/held-log/append")
			return
		}
		current.advance("/example/held-log/exit")
		if kind == "finish" {
			return
		}
	}
	if kind != "retry" {
		s.kind = kind
		s.sources = nil
	}
	if kind == "notice-empty" {
		s.sources = append(s.sources, &heldLogState{changed: make(chan struct{})})
		return
	}
	n := len(s.sources) + 1
	content := fmt.Sprintf("live attempt %d\n", n)
	if kind == "notice-cpu" {
		content = ""
	}
	s.sources = append(s.sources, &heldLogState{content: content, finished: kind == "finished" || kind == "carried" || noticeFailure(kind), changed: make(chan struct{})})
}

func (s *livePaneState) record() apicontract.RunRecord {
	kind, sources := s.snapshot()
	at := testNow()
	step := livePaneStep(kind, sources)
	run := apicontract.RunRecord{RunSummary: stepmodel.RunSummary{ID: livePaneID, Repo: "origin/team/api", Ref: "refs/heads/main", Status: stepmodel.RunRunning, CreatedAt: at, StartedAt: step.StartedAt, Steps: []stepmodel.RunStep{step}, LogicalStepCounts: stepmodel.LogicalStepCounts{Total: 1, Exact: true, Running: 1}}, RunCause: model.RunCause{AssistRequested: kind != "running" && kind != "unmapped"}}
	switch step.Status {
	case stepmodel.StepHeld:
		run.Held = true
	case stepmodel.StepFailed:
		run.Status = stepmodel.RunFailed
		run.Running, run.Failed = 0, 1
		end := step.StartedAt.Add(760 * time.Second)
		run.Steps[0].FinishedAt, run.FinishedAt = &end, &end
		run.Failure = &stepmodel.FailureRecord{Step: step.Path, Name: step.Name, NodeID: "live-1"}
	case stepmodel.StepPassed:
		run.Status = stepmodel.RunPassed
		run.Running = 0
		run.Passed = 1
		run.Steps[0].FinishedAt = &at
		run.FinishedAt = &at
	case stepmodel.StepQueued:
		run.Status = stepmodel.RunQueued
		run.Running = 0
		run.Queued = 1
	}
	return run
}

func livePaneStep(kind string, sources []*heldLogState) stepmodel.RunStep {
	at := testNow()
	status := stepmodel.StepRunning
	current := sources[len(sources)-1]
	current.mu.Lock()
	finished := current.finished
	current.mu.Unlock()
	switch {
	case strings.HasPrefix(kind, "queued"):
		status = stepmodel.StepQueued
	case noticeFailure(kind):
		status = stepmodel.StepFailed
	case finished:
		status = stepmodel.StepPassed
	case kind == "held" || kind == "notice-held":
		status = stepmodel.StepHeld
	}
	step := stepmodel.RunStep{Path: "x-test", Name: "test", Status: status, StartedAt: &at, AttemptCount: len(sources)}
	if strings.HasPrefix(kind, "notice-") {
		step = logNoticeStep(step, kind)
	}
	if kind == "queued" {
		step.StartedAt = nil
	}
	if kind == "queued" || kind == "unmapped" {
		step.AttemptCount = 0
		return step
	}
	for i := range sources {
		node := fmt.Sprintf("live-%d", i+1)
		step.Attempts = append(step.Attempts, stepmodel.StepAttempt{NodeID: node, PodName: logPanePod, Attempt: i + 1, Status: status})
		logs := []stepmodel.LogSelector{{NodeID: node, PodName: logPanePod, Container: "main"}}
		if kind != "running" {
			logs = logPaneSelectors(node)
		}
		step.Logs = append(step.Logs, logs...)
	}
	return step
}

func noticeFailure(kind string) bool { return kind == "notice-failed" || kind == "notice-cpu" }

func logNoticeStep(step stepmodel.RunStep, kind string) stepmodel.RunStep {
	step.Name = "store-0"
	started := time.Date(2026, 11, 16, 20, 9, 20, 0, time.UTC)
	step.StartedAt = &started
	step.Detail = logNoticeDetail
	if kind == "notice-held" {
		step.DisplayReason = stepmodel.ReasonHeld
	}
	if noticeFailure(kind) {
		step.Status, step.DisplayReason = stepmodel.StepFailed, "exited with code 2"
	}
	if kind == "notice-cpu" {
		step.DisplayReason = "Timed out waiting for CPU"
		step.Detail = logNoticeCause + "\n" + logNoticeDetail
	}
	return step
}

func (s *livePaneState) source(node string) (*heldLogState, error) {
	_, sources := s.snapshot()
	for i, source := range sources {
		if node == fmt.Sprintf("live-%d", i+1) {
			return source, nil
		}
	}
	return nil, publicerr.New(publicerr.NotFound, "no log matches this selector", "Read the step log.", nil)
}

func (s *livePaneState) result(q apicontract.RunLogsArgs) (apicontract.LogResult, error) {
	kind, sources := s.snapshot()
	if kind == "queued-bound" {
		return apicontract.LogResult{Meta: logcontract.Meta{Waiting: true, Reason: "step waiting to start"}}, nil
	}
	if strings.HasPrefix(kind, "queued") || kind == "carried" && q.Step == "" {
		return apicontract.LogResult{}, publicerr.New(publicerr.NotFound, "no log matches this selector", "Read the step log.", nil)
	}
	if q.Container != "" {
		return s.nativeResult(q, kind)
	}
	node := q.NodeID
	if node == "" {
		node = fmt.Sprintf("live-%d", len(sources))
	}
	source, err := s.source(node)
	if err != nil {
		return apicontract.LogResult{}, err
	}
	result := livePaneResult(source, node, true)
	if reason := livePaneNoticeReason(kind); reason != "" {
		result.Meta.Reason = reason
	}
	if q.NodeID == "" && !result.Meta.Follow {
		result.Content = ""
		for i, source := range sources {
			result.Content += livePaneResult(source, fmt.Sprintf("live-%d", i+1), false).Content
		}
	}
	return result, nil
}

func livePaneNoticeReason(kind string) string {
	if kind == "notice-cpu" {
		return "no log: step never ran"
	}
	if noticeFailure(kind) {
		return logNoticeStep(stepmodel.RunStep{}, kind).DisplayReason
	}
	return ""
}

func (s *livePaneState) nativeResult(q apicontract.RunLogsArgs, kind string) (apicontract.LogResult, error) {
	source, err := s.source(q.NodeID)
	if err != nil {
		return apicontract.LogResult{}, err
	}
	if q.Container != "main" {
		if kind == "running" || kind == "unmapped" {
			return apicontract.LogResult{}, publicerr.New(publicerr.NotFound, "no log matches this selector", "Read the step log.", nil)
		}
		return apicontract.LogResult{}, nil
	}
	source.mu.Lock()
	finished := source.finished
	source.mu.Unlock()
	if !finished {
		return apicontract.LogResult{}, publicerr.New(publicerr.Conflict, "step is running", "Read the step log.", nil)
	}
	return livePaneResult(source, q.NodeID, false), nil
}

func livePaneResult(source *heldLogState, node string, follow bool) apicontract.LogResult {
	source.mu.Lock()
	defer source.mu.Unlock()
	follow = follow && !source.finished
	result := apicontract.LogResult{Content: source.content, Meta: logcontract.Meta{Follow: follow}, Containers: []apicontract.Container{{NodeID: node, Container: "main", PodName: logPanePod}}, Usage: &logcontract.Usage{Body: logcontract.StorageBytes{Logical: int64(len(source.content))}}}
	if follow {
		result.Content = ""
		result.Meta.Reason = "step is running"
	}
	return result
}

func liveLogPaneExample(t *testing.T) http.Handler {
	s := &livePaneState{refresh: make(chan struct{})}
	s.advance("running")
	f := setup(t, func(c *api.Config, b *apicontract.Bindings) {
		c.Runtime.Now = testNow
		c.Runtime.Ticker = func(d time.Duration) (<-chan time.Time, func()) { tick := time.NewTicker(d); return tick.C, tick.Stop }
		c.Auth = exampleAuth{Authenticator: c.Auth, token: os.Getenv("OBERTH_UI_TOKEN")}
		b.RunGet.Handler = apicontract.HandlerFunc[apicontract.RunGetArgs, apicontract.RunRecord](func(context.Context, apicontract.Caller, apicontract.RunGetArgs) (apicontract.Call[apicontract.RunRecord], error) {
			return func(context.Context) (apicontract.RunRecord, error) { return s.record(), nil }, nil
		})
		b.RepoList.Handler = &fake.Handler[apicontract.RepoListArgs, apicontract.RepoPage]{Value: apicontract.RepoPage{Repositories: []apicontract.Repository{{Repo: "origin/team/api"}}}}
		b.RunHoldList.Handler = apicontract.HandlerFunc[apicontract.RunHoldListArgs, apicontract.HoldPage](func(context.Context, apicontract.Caller, apicontract.RunHoldListArgs) (apicontract.Call[apicontract.HoldPage], error) {
			return func(context.Context) (apicontract.HoldPage, error) {
				run := s.record()
				if run.Held {
					step := run.Steps[0]
					hold := logPaneHold(livePaneID)
					hold.NodeID = step.Attempts[len(step.Attempts)-1].NodeID
					return apicontract.HoldPage{Holds: []model.LiveHold{hold}}, nil
				}
				return apicontract.HoldPage{Holds: []model.LiveHold{}}, nil
			}, nil
		})
		b.RunLogs.Handler = apicontract.HandlerFunc[apicontract.RunLogsArgs, apicontract.LogResult](func(_ context.Context, _ apicontract.Caller, q apicontract.RunLogsArgs) (apicontract.Call[apicontract.LogResult], error) {
			return func(context.Context) (apicontract.LogResult, error) { return s.result(q) }, nil
		})
		c.Views.ContainerLog.Handler = apicontract.HandlerFunc[apicontract.ContainerArgs, apicontract.LogResult](func(_ context.Context, _ apicontract.Caller, q apicontract.ContainerArgs) (apicontract.Call[apicontract.LogResult], error) {
			return func(context.Context) (apicontract.LogResult, error) {
				return s.result(apicontract.RunLogsArgs{NodeID: q.NodeID, Container: q.Container})
			}, nil
		})
		c.Streams = &fake.Streams{Check: func(ctx context.Context, caller apicontract.Caller, q apicontract.ContainerArgs) (int64, error) {
			source, err := s.source(q.NodeID)
			if err != nil {
				return 0, err
			}
			return source.check(ctx, caller, q)
		}, Open: func(ctx context.Context, caller apicontract.Caller, q apicontract.ContainerArgs) (io.ReadCloser, error) {
			source, err := s.source(q.NodeID)
			if err != nil {
				return nil, err
			}
			return source.open(ctx, caller, q)
		}}
		b.EventsWait.Handler = apicontract.HandlerFunc[apicontract.EventsWaitArgs, apicontract.EventResult](func(context.Context, apicontract.Caller, apicontract.EventsWaitArgs) (apicontract.Call[apicontract.EventResult], error) {
			return func(ctx context.Context) (apicontract.EventResult, error) {
				s.mu.Lock()
				refresh := s.refresh
				s.mu.Unlock()
				select {
				case <-refresh:
					return apicontract.EventResult{EventPage: model.EventPage{Events: []model.AgentEvent{}}, TimedOut: true}, nil
				case <-ctx.Done():
					return apicontract.EventResult{}, ctx.Err()
				}
			}, nil
		})
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/example/log-pane-live/") {
			s.advance(strings.TrimPrefix(r.URL.Path, "/example/log-pane-live/"))
			w.WriteHeader(http.StatusNoContent)
			return
		}
		f.server.Handler().ServeHTTP(w, r)
	})
}

func TestLivePaneQueuedNodeRetainsStartedAt(t *testing.T) {
	s := &livePaneState{}
	s.advance("queued-bound")
	step := s.record().Steps[0]
	if step.StartedAt == nil || len(step.Attempts) != 1 || step.Status != stepmodel.StepQueued {
		t.Fatalf("queued node must have production start time: %+v", step)
	}
	result, err := s.result(apicontract.RunLogsArgs{Step: step.Path, NodeID: step.Attempts[0].NodeID})
	if err != nil || !result.Meta.Waiting || result.Meta.Reason != "step waiting to start" {
		t.Fatalf("queued node must explain its wait: %+v %v", result, err)
	}
}

// Production-shaped scoped detail is deliberately present even on healthy steps.
const logNoticeDetail = `Native timing (observation coverage may be incomplete):
queued fallback from Pod creation: 2026-12-12T23:02:05Z
Pod created: 2026-12-12T23:02:05Z
Pod scheduled: 2026-12-12T23:02:05Z
controller node started: 2026-12-12T23:02:05Z
controller node finished: unknown
container lifecycle started: 2026-12-12T23:02:06Z
container lifecycle finished: unknown
first observed: 2026-12-12T23:02:05Z
last observed: 2026-12-12T23:04:31Z
command started: 2026-12-12T23:02:06Z
command finished: unknown
Some native timing evidence was not retained within the per-run budget.`

const logNoticeCause = `The native deadline expired before any container started.
The scheduler reports insufficient CPU.
Waited 57 min for scheduling.
Pod requested 4 CPU (including the Argo sidecar).
Lower the CPU request in YAML to typical use if appropriate.`

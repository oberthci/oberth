package api_test

import (
	"context"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/api"
	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/logcontract"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func heldLogExample(t *testing.T) http.Handler {
	id := strings.Repeat("d", 32)
	state := &heldLogState{content: "stats.go: invalid format\noberth-hold: command exited 1; held for a fix until 16:39 UTC; an agent can release the hold\n", waiting: true, changed: make(chan struct{})}
	f := setup(t, func(c *api.Config, b *apicontract.Bindings) {
		c.Runtime.Now = testNow
		c.Runtime.Ticker = func(interval time.Duration) (<-chan time.Time, func()) {
			tick := time.NewTicker(interval)
			return tick.C, tick.Stop
		}
		c.Auth = exampleAuth{Authenticator: c.Auth, token: os.Getenv("OBERTH_UI_TOKEN")}
		b.RunGet.Handler = &fake.Handler[apicontract.RunGetArgs, apicontract.RunRecord]{Value: apicontract.RunRecord{RunSummary: stepmodel.RunSummary{ID: id, Repo: "origin/team/web", Ref: "main", Status: stepmodel.RunRunning, CreatedAt: testNow(), Steps: []stepmodel.RunStep{{Path: "[1].vet", Name: "vet", Status: stepmodel.StepHeld, DisplayReason: "held for debugging"}}}}}
		b.RepoList.Handler = &fake.Handler[apicontract.RepoListArgs, apicontract.RepoPage]{Value: apicontract.RepoPage{Repositories: []apicontract.Repository{{Repo: "origin/team/web"}}}}
		b.RunLogs.Handler = apicontract.HandlerFunc[apicontract.RunLogsArgs, apicontract.LogResult](func(_ context.Context, _ apicontract.Caller, q apicontract.RunLogsArgs) (apicontract.Call[apicontract.LogResult], error) {
			return func(ctx context.Context) (apicontract.LogResult, error) {
				result, err := state.snapshot(ctx)
				if result.Content != "" && result.Meta.FollowSkipBytes == 0 {
					if q.Raw {
						result.Content = ""
					} else {
						result.Meta.LivePreview = true
					}
				}
				return result, err
			}, nil
		})
		b.EventsWait.Handler = exampleEventsEverySecond(id)
		c.Streams = &fake.Streams{Check: state.check, Open: state.open}
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/example/held-log/") {
			if !state.advance(r.URL.Path) {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
		f.server.Handler().ServeHTTP(w, r)
	})
}

type heldLogState struct {
	mu                  sync.Mutex
	content, checkpoint string
	sequence, skip      int64
	finished, waiting   bool
	changed             chan struct{}
}

func (s *heldLogState) snapshot(context.Context) (apicontract.LogResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.waiting {
		s.waiting = false
		return apicontract.LogResult{Meta: logcontract.Meta{Waiting: true, Reason: "waiting for log capture"}}, nil
	}
	result := apicontract.LogResult{Content: s.checkpoint, Meta: logcontract.Meta{Follow: !s.finished, FollowSkipBytes: s.skip, Reason: "step is running"}, Containers: []apicontract.Container{{NodeID: "held", Container: "main"}}, Usage: &logcontract.Usage{Index: logcontract.StorageBytes{Logical: 1985}}}
	if s.sequence == 0 {
		result.Content = s.content
	}
	if s.sequence > 0 {
		result.Meta.AssistLines = []int{2, 3}
	}
	if s.finished {
		result.Content = s.checkpoint + "rerun output\n##### Oberth step exited 0\n"
		result.Meta.AssistLines = append(result.Meta.AssistLines, 5)
	}
	return result, nil
}

func (s *heldLogState) check(context.Context, apicontract.Caller, apicontract.ContainerArgs) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sequence, nil
}

func (s *heldLogState) open(ctx context.Context, _ apicontract.Caller, q apicontract.ContainerArgs) (io.ReadCloser, error) {
	s.mu.Lock()
	text, next, done := s.content, s.changed, s.finished
	s.mu.Unlock()
	if !q.Follow {
		return io.NopCloser(strings.NewReader(text)), nil
	}
	reader, writer := io.Pipe()
	go func() {
		defer writer.Close()
		written := 0
		for {
			if _, err := io.WriteString(writer, text[written:]); err != nil {
				return
			}
			written = len(text)
			if done {
				return
			}
			select {
			case <-ctx.Done():
				return
			case <-next:
			}
			s.mu.Lock()
			text, next, done = s.content, s.changed, s.finished
			s.mu.Unlock()
		}
	}()
	return reader, nil
}

func (s *heldLogState) advance(path string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch path {
	case "/example/held-log/append":
		s.content += "repair output\n"
	case "/example/held-log/assist":
		s.skip = int64(len(s.content))
		s.checkpoint = s.content + "##### Oberth assist cycle 1 (operator operator) #####\nresuming step\n"
		s.sequence++
		s.content += "rerun output\n"
	case "/example/held-log/exit":
		s.finished = true
	default:
		return false
	}
	close(s.changed)
	s.changed = make(chan struct{})
	return true
}

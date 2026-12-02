package api_test

import (
	"context"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/oberthci/oberth/internal/api"
	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/logcontract"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func heldLogExample(t *testing.T) http.Handler {
	id := strings.Repeat("d", 32)
	var mu sync.Mutex
	content, changed := "stats.go\noberth-hold: command exited 1; held until …\n", make(chan struct{})
	f := setup(t, func(c *api.Config, b *apicontract.Bindings) {
		c.Runtime.Now = testNow
		c.Auth = exampleAuth{Authenticator: c.Auth, token: os.Getenv("OBERTH_UI_TOKEN")}
		b.RunGet.Handler = &fake.Handler[apicontract.RunGetArgs, apicontract.RunRecord]{Value: apicontract.RunRecord{RunSummary: stepmodel.RunSummary{ID: id, Repo: "origin/team/web", Ref: "main", Status: stepmodel.RunRunning, CreatedAt: testNow(), Steps: []stepmodel.RunStep{{Path: "build", Name: "build", Status: stepmodel.StepRunning, DisplayReason: "held for debugging"}}}}}
		b.RepoList.Handler = &fake.Handler[apicontract.RepoListArgs, apicontract.RepoPage]{Value: apicontract.RepoPage{Repositories: []apicontract.Repository{{Repo: "origin/team/web"}}}}
		b.RunLogs.Handler = &fake.Handler[apicontract.RunLogsArgs, apicontract.LogResult]{Value: apicontract.LogResult{Meta: logcontract.Meta{Follow: true, Reason: "step is running"}, Containers: []apicontract.Container{{NodeID: "held", Container: "main"}}, Usage: &logcontract.Usage{Index: logcontract.StorageBytes{Logical: 1985}}}}
		b.EventsWait.Handler = exampleEventsEverySecond(id)
		c.Streams = &fake.Streams{Open: func(ctx context.Context, _ apicontract.Caller, q apicontract.ContainerArgs) (io.ReadCloser, error) {
			mu.Lock()
			text, next := content, changed
			mu.Unlock()
			if !q.Follow {
				return io.NopCloser(strings.NewReader(text)), nil
			}
			reader, writer := io.Pipe()
			go func() {
				defer func() { _ = writer.Close() }()
				written := 0
				for {
					if _, err := io.WriteString(writer, text[written:]); err != nil {
						return
					}
					written = len(text)
					select {
					case <-ctx.Done():
						return
					case <-next:
					}
					mu.Lock()
					text, next = content, changed
					mu.Unlock()
				}
			}()
			return reader, nil
		}}
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/example/held-log/append" {
			mu.Lock()
			content += "repair output\n"
			close(changed)
			changed = make(chan struct{})
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
			return
		}
		f.server.Handler().ServeHTTP(w, r)
	})
}

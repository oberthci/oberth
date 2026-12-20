package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestBridgeNoProfile(t *testing.T) {
	var calls atomic.Int32
	cfg := BridgeConfig{Base: filepath.Join(t.TempDir(), "absent"), Config: Config{Transport: roundTrip(func(*http.Request) (*http.Response, error) { calls.Add(1); return nil, io.EOF })}}
	var out bytes.Buffer
	err := Bridge(t.Context(), strings.NewReader(""), &out, cfg)
	if err == nil || !strings.Contains(err.Error(), "oberth join <file>") || calls.Load() != 0 || out.Len() != 0 {
		t.Fatalf("missing selection did not refuse before I/O: %v", err)
	}
}

func TestBridgeConcurrentRequests(t *testing.T) {
	entered, ended := make(chan struct{}), make(chan error, 1)
	b := fake.Bindings()
	b.EventsWait.Handler = &fake.Handler[apicontract.EventsWaitArgs, apicontract.EventResult]{Run: func(ctx context.Context) (apicontract.EventResult, error) {
		close(entered)
		<-ctx.Done()
		ended <- ctx.Err()
		return apicontract.EventResult{}, ctx.Err()
	}}
	b.RunGet.Handler = &fake.Handler[apicontract.RunGetArgs, apicontract.RunRecord]{Value: apicontract.RunRecord{RunSummary: stepmodel.RunSummary{ID: "run1", Status: stepmodel.RunFailed}}}
	h := server(t, b)
	p := newBridgePeer(t, bridgeProfile(t, streamingTransport(h)))
	init := p.discover()
	if !bytes.Contains(init, []byte("skill://oberth/")) {
		t.Fatal("server skill pointer missing")
	}
	checkBridgeSkillRule(t, p)
	p.tool(7, "events_wait", map[string]any{"timeout_s": 600}, nil)
	var created struct{ Result apicontract.Task }
	if json.Unmarshal(p.frame(), &created) != nil || created.Result.TaskID == "" {
		t.Fatal("bridge lost Task creation")
	}
	p.send("poll", "tasks/get", map[string]any{"taskId": created.Result.TaskID})
	select {
	case <-entered:
	case <-time.After(bridgeFixtureTimeout):
		t.Fatal("long wait never reached the server")
	}
	p.tool("fast", "run_get", map[string]any{"id": "run1"}, nil)
	if !bytes.Contains(p.frame(), []byte(`"id":"fast"`)) {
		t.Fatal("wait blocked another request")
	}
	p.send(nil, "notifications/cancelled", map[string]any{"requestId": "poll"})
	select {
	case err := <-ended:
		// The server ends an uncancelled wait itself after ten seconds.
		if !errors.Is(err, context.Canceled) {
			t.Fatal("matching HTTP request not cancelled", err)
		}
	case <-time.After(bridgeFixtureTimeout):
		t.Fatal("matching HTTP request not cancelled")
	}
	p.send("fence", "ping", nil)
	if !bytes.Contains(p.frame(), []byte(`"id":"fence"`)) {
		t.Fatal("cancelled request produced a response or cancelled unrelated work")
	}
}

func checkBridgeSkillRule(t *testing.T, p *bridgePeer) {
	t.Helper()
	p.send("skill-list", "skills/list", nil)
	var listed struct {
		Result struct{ Skills []struct{ URI string } }
	}
	if json.Unmarshal(p.frame(), &listed) != nil || len(listed.Result.Skills) != 1 {
		t.Fatal("bridge did not forward skill discovery")
	}
	p.send("skill-read", "resources/read", map[string]string{"uri": listed.Result.Skills[0].URI})
	if !bytes.Contains(p.frame(), []byte("once per code change")) {
		t.Fatal("server CI retry rule changed")
	}
}

func TestBridgeCancelAndLostReply(t *testing.T) {
	var calls atomic.Int32
	h := server(t, fake.Bindings())
	cfg := bridgeProfile(t, roundTrip(func(r *http.Request) (*http.Response, error) {
		req := readBridgeRequest(r)
		if req.Method == "tools/call" {
			if calls.Add(1) > 1 {
				return nil, errors.New("unexpected mutation resend")
			}
			return nil, io.EOF
		}
		return handlerTransport(h).RoundTrip(r)
	}))
	p := newBridgePeer(t, cfg)
	p.discover()
	p.tool("lost", "repo_archive", map[string]any{"repo": "upstream/org/app"}, nil)
	data := p.frame()
	if calls.Load() != 1 || !bytes.Contains(data, []byte("Reply lost; nothing was retried.")) || !bytes.Contains(data, []byte("Read the object's state")) {
		t.Fatalf("lost mutation was retried or unclear: %s (%d)", data, calls.Load())
	}
}

func TestBridgeTaskCreationEmitsNoProgressNotifications(t *testing.T) {
	for _, token := range []any{nil, "progress-one", int64(42)} {
		t.Run(strings.TrimSpace(string(mustJSON(token))), func(t *testing.T) {
			b := fake.Bindings()
			p := newBridgePeer(t, bridgeProfile(t, streamingTransport(server(t, b))))
			p.discover()
			p.tool("wait", "run_wait", map[string]any{"id": "run1", "timeout_s": 600}, token)
			var created struct {
				Method string
				Result struct {
					apicontract.Task
					Kind string `json:"resultType"`
				}
			}
			data := p.frame()
			if json.Unmarshal(data, &created) != nil || created.Method != "" || created.Result.Kind != "task" || created.Result.TaskID == "" {
				t.Fatal("creation was replaced by a notification", string(data))
			}
			p.send("poll", "tasks/get", map[string]any{"taskId": created.Result.TaskID})
			result := p.frame()
			if !bytes.Contains(result, []byte(`"status":"completed"`)) || !bytes.Contains(result, []byte(`"id":"poll"`)) {
				t.Fatal("nested Task result missing", string(result))
			}
		})
	}
}

func mustJSON(v any) []byte { data, _ := json.Marshal(v); return data }

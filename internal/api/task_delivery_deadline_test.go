package api_test

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/api"
	"github.com/oberthci/oberth/internal/apicontract"
)

// A peer that stops reading must not extend a task request's write budget.
func TestTaskSlowReaderKeepsTenSecondDeliveryDeadline(t *testing.T) {
	for _, method := range []string{"tools/call", "tasks/get", "tasks/update", "tasks/cancel"} {
		for _, stuck := range []bool{false, true} {
			name := method + "/ready"
			if stuck {
				name = method + "/dependency"
			}
			t.Run(name, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) { checkTaskSlowReader(t, method, stuck) })
			})
		}
	}
}

func checkTaskSlowReader(t *testing.T, method string, stuck bool) {
	t.Helper()
	release := make(chan struct{})
	work := func(ctx context.Context) (apicontract.Task, error) {
		if stuck {
			<-ctx.Done()
			<-release
			return apicontract.Task{}, ctx.Err()
		}
		<-time.NewTimer(9800 * time.Millisecond).C
		return apicontract.Task{TaskID: "observer", Status: "working"}, nil
	}
	hooks := &taskHooks{
		Create: func(ctx context.Context, _ apicontract.Caller, _ string, _ json.RawMessage) (apicontract.Task, error) {
			return work(ctx)
		},
		Read: func(ctx context.Context, _ apicontract.Caller, _ string, _ bool) (apicontract.Task, error) {
			return work(ctx)
		},
	}
	f := setup(t, func(c *api.Config, _ *apicontract.Bindings) { c.Observations = hooks; c.Runtime.Now = testNow })
	client, server := net.Pipe()
	writeDone := make(chan error, 1)
	listener := &secondListener{pending: make(chan net.Conn, 1), done: make(chan struct{})}
	listener.pending <- &taskDeadlineConn{Conn: server, done: writeDone}
	hs := &http.Server{Handler: f.server.Handler()}
	served := make(chan struct{})
	go func() { defer close(served); _ = hs.Serve(listener) }()
	t.Cleanup(func() { _ = client.Close(); _ = hs.Close(); <-served })
	params := map[string]any{"taskId": "observer"}
	if method == "tools/call" {
		params = map[string]any{"name": "run_wait", "arguments": map[string]any{"id": "12345678"}}
	}
	req := taskWireRequest(method, params, t.Context())
	start := testNow()
	if err := req.Write(client); err != nil {
		close(release)
		t.Fatal(err)
	}
	err := <-writeDone
	elapsed := testNow().Sub(start)
	close(release)
	synctest.Wait()
	if err == nil || elapsed != 10*time.Second {
		t.Fatalf("blocked response write ended at %s: %v", elapsed, err)
	}
}

type taskDeadlineConn struct {
	net.Conn
	done chan error
}

func (c *taskDeadlineConn) Write(data []byte) (int, error) {
	n, err := c.Conn.Write(data)
	select {
	case c.done <- err:
	default:
	}
	return n, err
}

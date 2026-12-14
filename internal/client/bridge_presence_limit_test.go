package client

import (
	"bytes"
	"context"
	"encoding/json"
	"sync/atomic"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestBridgeSessionCapacityAllowsWork(t *testing.T) {
	t.Setenv("OBERTH_AGENT", "fixture-lane")
	b := fake.Bindings()
	claims := make(chan model.IssueLock, 4)
	b.IssueLock.Handler = apicontract.HandlerFunc[apicontract.IssueLockArgs, model.IssueLock](func(_ context.Context, c apicontract.Caller, _ apicontract.IssueLockArgs) (apicontract.Call[model.IssueLock], error) {
		return func(ctx context.Context) (model.IssueLock, error) {
			lock := model.IssueLock{SessionRef: c.LeaseSession, ExpiresAt: fake.NewClock().Now().Add(model.IssueLeaseDuration)}
			stateport.ObserveIssueSession(ctx, &lock)
			claims <- lock
			return lock, nil
		}, nil
	})
	cfg := bridgeProfile(t, handlerTransport(server(t, b)))
	var waits atomic.Int32
	cfg.Config.Wait = func(ctx context.Context, _ time.Duration) error {
		waits.Add(1)
		return ctx.Err()
	}
	peers := make([]*bridgePeer, 16)
	for i := range peers {
		peers[i] = newBridgePeer(t, cfg)
		peers[i].discover()
	}
	// An ordinary CLI call already works without a lifecycle session at capacity.
	c, err := bridgeClient(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if _, refused, err := c.Call(t.Context(), definition(t, "repo_list"), json.RawMessage(`{}`)); err != nil || refused {
		t.Fatal("tool requires a presence slot", refused, err)
	}
	var diagnostics bytes.Buffer
	cfg.Diagnostic = &diagnostics
	overflow := newBridgePeer(t, cfg)
	overflow.discover()
	overflow.tool("read", "repo_list", map[string]any{}, nil)
	assertCapacityToolReply(t, overflow.frame(), `"read"`)
	overflow.tool("claim", "issue_lock", map[string]any{"id": 1}, nil)
	assertCapacityToolReply(t, overflow.frame(), `"claim"`)
	if lock := <-claims; lock.SessionRef == "" || lock.EndedAt == nil || lock.Live(fake.NewClock().Now()) {
		t.Fatal("unregistered bridge claim did not end as an unknown session", lock)
	}
	if waits.Load() != 0 || diagnostics.Len() != 0 {
		t.Fatal("capacity caused waiting or a diagnostic", waits.Load(), diagnostics.String())
	}
	_ = peers[0].input.Close()
	if err := <-peers[0].done; err != nil {
		t.Fatal(err)
	}
	// No clock advance: EOF frees a place for this same bridge's next request.
	overflow.tool("fresh-claim", "issue_lock", map[string]any{"id": 1}, nil)
	assertCapacityToolReply(t, overflow.frame(), `"fresh-claim"`)
	if lock := <-claims; lock.SessionRef == "" || !lock.Live(fake.NewClock().Now()) {
		t.Fatal("EOF did not immediately free a live session place", lock)
	}
	_, _, reads := b.RepoList.Handler.(*fake.Handler[apicontract.RepoListArgs, apicontract.RepoPage]).Observed()
	if reads != 2 || waits.Load() != 0 {
		t.Fatal("tool was retried", reads, waits.Load())
	}
}

func assertCapacityToolReply(t *testing.T, data json.RawMessage, id string) {
	t.Helper()
	_, refused, _, err := apicontract.ToolPayloadForID(data, json.RawMessage(id))
	if err != nil || refused {
		t.Fatalf("tool refused at session capacity: %s (%v)", data, err)
	}
}

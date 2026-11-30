package installer

import (
	"context"
	"encoding/pem"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/secretstore"
)

func exerciseConcurrentSnapshotForward(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	started, release := make(chan struct{}), make(chan struct{})
	var released sync.Once
	finish := func() { released.Do(func() { close(release) }) }
	defer finish()
	var snapshots atomic.Int64
	snapshot := snapshotForwardHandler(t, "probe", &snapshots)
	server := httptest.NewTLSServer(concurrentSnapshotHandler(snapshot, started, release))
	defer server.Close()
	address, dialer, closeForward := snapshotForward(t, server.Listener.Addr().String())
	defer closeForward()
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})
	client, err := dialer.storeClient(secretstore.Connection{URL: address, ServerName: "example.com", CA: ca})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	done := make(chan error, 1)
	go func() {
		var reply struct{ State string }
		_, err := client.JSON(ctx, secretstore.Request{Method: http.MethodGet, Path: "/concurrent"}, &reply)
		if err == nil && reply.State != "ready" {
			err = errors.New("concurrent response was truncated")
		}
		done <- err
	}()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("concurrent request did not start", ctx.Err())
	}
	available, err := client.SnapshotAvailable(ctx, secretstore.SnapshotRequest{Config: secretstore.Config{AuthMount: "kubernetes"}, JWT: []byte("projection")})
	finish()
	if !available || err != nil {
		t.Fatal("concurrent probe did not verify access", available, err)
	}
	if err = <-done; err != nil {
		t.Fatal("probe teardown closed another request on the same client", err)
	}
	if snapshots.Load() != 1 {
		t.Fatal("concurrent review transferred multiple snapshots", snapshots.Load())
	}
}

func concurrentSnapshotHandler(snapshot http.Handler, started chan<- struct{}, release <-chan struct{}) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/concurrent" {
			snapshot.ServeHTTP(w, r)
			return
		}
		_, _ = io.WriteString(w, `{"state":"`)
		w.(http.Flusher).Flush()
		close(started)
		select {
		case <-release:
			_, _ = io.WriteString(w, `ready"}`)
		case <-r.Context().Done():
		}
	})
}

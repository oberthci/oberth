package secretstore_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/secretstore"
	"github.com/oberthci/oberth/internal/secretstore/fake"
)

func TestSnapshotTransferFailuresKeepTheirCause(t *testing.T) {
	t.Parallel()
	for _, scenario := range []struct {
		name, reason string
		deadline     time.Duration
	}{
		{"disconnect", "Store connection lost", 5 * time.Second},
		{"deadline", "Backup deadline expired", 100 * time.Millisecond},
		{"overlimit", "Secret data exceeds its bound or is incomplete.", 5 * time.Second},
		{"stalled", "Store connection lost", 40 * time.Second},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			t.Parallel()
			client, transfers, revokes := snapshotLossServer(t, scenario.name)
			ctx, cancel := context.WithTimeout(t.Context(), scenario.deadline)
			defer cancel()
			var out strings.Builder
			started := time.Now() //nolint:forbidigo // Measure the real HTTP transport's idle bound.
			err := client.Snapshot(ctx, secretstore.SnapshotRequest{Config: config(), JWT: []byte("projection"), Limit: 8}, &out)
			elapsed := time.Since(started) //nolint:forbidigo // Measure elapsed wall time for the stalled network read.
			t.Logf("partial transfer failed after %v", elapsed)
			assertSnapshotFailure(t, err, scenario.reason)
			if out.Len() == 0 || transfers.Load() != 1 || revokes.Load() != 1 {
				t.Fatal("failure did not follow a single partial transfer with revocation", out.Len(), transfers.Load(), revokes.Load())
			}
			if scenario.name == "deadline" && !errors.Is(err, context.DeadlineExceeded) {
				t.Fatal("deadline cause was lost", err)
			}
			if scenario.name == "stalled" && (elapsed < 29*time.Second || elapsed > 35*time.Second || ctx.Err() != nil || errors.Is(err, context.Canceled)) {
				t.Fatal("stalled read did not fail at the 30-second idle bound", elapsed, ctx.Err(), err)
			}
		})
	}
}

func TestSnapshotOpenFailureKeepsTransportCause(t *testing.T) {
	backend := &fake.Store{Initialized: true}
	cause := fmt.Errorf("private-transport: %w", syscall.ECONNRESET)
	client, err := secretstore.New(secretstore.Connection{URL: "https://store.test", Transport: snapshotTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/v1/sys/storage/raft/snapshot" {
			return nil, cause
		}
		return backend.RoundTrip(r)
	})})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	err = client.Snapshot(t.Context(), secretstore.SnapshotRequest{Config: config(), JWT: []byte("projection"), Limit: 8}, io.Discard)
	assertSnapshotFailure(t, err, "Store connection lost")
	if !errors.Is(err, cause) || !backend.Revoked {
		t.Fatal("snapshot open lost its private transport cause or failed to revoke", err)
	}
}

func TestSnapshotIdleCancellationKeepsStoreCause(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		backend := &fake.Store{Initialized: true}
		client, err := secretstore.New(secretstore.Connection{URL: "https://store.test", Transport: snapshotTransport(func(r *http.Request) (*http.Response, error) {
			if r.URL.Path == "/v1/sys/storage/raft/snapshot" {
				return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: canceledSnapshotBody{r.Context()}, Request: r}, nil
			}
			return backend.RoundTrip(r)
		})})
		if err != nil {
			t.Fatal(err)
		}
		defer client.Close()
		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		defer cancel()
		err = client.Snapshot(ctx, secretstore.SnapshotRequest{Config: config(), JWT: []byte("projection"), Limit: 8}, io.Discard)
		assertSnapshotFailure(t, err, "Store connection lost")
		if ctx.Err() != nil || errors.Is(err, context.Canceled) || !backend.Revoked {
			t.Fatal("idle cancellation became an operator interruption", err, ctx.Err())
		}
	})
}

type canceledSnapshotBody struct{ ctx context.Context }

func (b canceledSnapshotBody) Read([]byte) (int, error) {
	<-b.ctx.Done()
	return 0, b.ctx.Err()
}

func (canceledSnapshotBody) Close() error { return nil }

func assertSnapshotFailure(t *testing.T, err error, reason string) {
	t.Helper()
	var refusal *publicerr.Error
	if !errors.As(err, &refusal) || refusal.Reason() != reason {
		t.Fatal("wrong snapshot failure", reason, err)
	}
	if strings.Contains(err.Error(), "private-") || publicerr.CheckMessage(refusal.Remedy(), 120) != nil {
		t.Fatal("unbounded or private snapshot diagnostic", err)
	}
	if reason == "Secret data exceeds its bound or is incomplete." {
		return
	}
	if publicerr.CheckMessage(refusal.Reason(), 40) != nil || refusal.Code() != publicerr.Unavailable || refusal.Remedy() != "Check the store Pod and port-forward, then rerun the backup." {
		t.Fatal("snapshot failure lost its bounded actionable diagnostic", err)
	}
}

func snapshotLossServer(t *testing.T, scenario string) (*secretstore.Client, *atomic.Int32, *atomic.Int32) {
	t.Helper()
	var transfers, revokes atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/auth/kubernetes/login":
			_, _ = io.WriteString(w, `{"auth":{"client_token":"private-session"}}`)
		case "/v1/auth/token/revoke-self":
			revokes.Add(1)
			w.WriteHeader(http.StatusNoContent)
		case "/v1/sys/storage/raft/snapshot":
			transfers.Add(1)
			w.Header().Set("Content-Length", "16")
			_, _ = io.WriteString(w, "part")
			w.(http.Flusher).Flush()
			switch scenario {
			case "stalled", "deadline":
				<-r.Context().Done()
			case "overlimit":
				_, _ = io.WriteString(w, "private-tail")
			case "disconnect":
				// Returning with a short Content-Length closes the connection
				// mid-body rather than completing a valid response.
			default:
				t.Errorf("unknown transfer scenario %q", scenario)
			}
		default:
			t.Error("unexpected store request", r.URL.Path)
		}
	}))
	t.Cleanup(server.Close)
	client, err := secretstore.New(secretstore.Connection{URL: server.URL, Transport: server.Client().Transport})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.Close)
	return client, &transfers, &revokes
}

func TestSnapshotProgressRenewsIdleBudget(t *testing.T) {
	t.Parallel()
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/auth/kubernetes/login":
			_, _ = io.WriteString(w, `{"auth":{"client_token":"private-session"}}`)
		case "/v1/auth/token/revoke-self":
			w.WriteHeader(http.StatusNoContent)
		case "/v1/sys/storage/raft/snapshot":
			for range 4 {
				_, _ = fmt.Fprint(w, "part")
				w.(http.Flusher).Flush()
				select {
				case <-time.After(10 * time.Second):
				case <-r.Context().Done():
					return
				}
			}
		}
	}))
	defer server.Close()
	client, err := secretstore.New(secretstore.Connection{URL: server.URL, Transport: server.Client().Transport})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	var out strings.Builder
	if err := client.Snapshot(ctx, secretstore.SnapshotRequest{Config: config(), JWT: []byte("projection"), Limit: 32}, &out); err != nil || out.String() != strings.Repeat("part", 4) {
		t.Fatal("progressing transfer exhausted the idle budget", out.String(), err)
	}
}

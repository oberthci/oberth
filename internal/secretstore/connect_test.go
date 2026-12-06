package secretstore

import (
	"context"
	"encoding/pem"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/publicerr"
)

func TestConnectRetriesRefusalThenSuccess(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		first, second := net.Pipe()
		defer first.Close()
		defer second.Close()
		attempts := 0
		started := time.Now() //nolint:forbidigo // synctest owns the clock.
		dial := retryConnect(func(context.Context, string, string) (net.Conn, error) {
			attempts++
			if attempts < 3 {
				return nil, &net.OpError{Op: "dial", Err: syscall.ECONNREFUSED}
			}
			return first, nil
		})
		conn, err := dial(t.Context(), "tcp", "store:8200")
		if err != nil || conn != first || attempts != 3 || connectElapsed(started) != 400*time.Millisecond {
			t.Fatal(conn, err, attempts, connectElapsed(started))
		}
	})
}

func TestConnectRefusedForWholeWindow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		attempts := 0
		started := time.Now() //nolint:forbidigo // synctest owns the clock.
		dial := retryConnect(func(context.Context, string, string) (net.Conn, error) {
			attempts++
			return nil, syscall.ECONNREFUSED
		})
		client, err := New(Connection{URL: "https://store.test", Transport: &http.Transport{DialContext: dial}})
		if err != nil {
			t.Fatal(err)
		}
		defer client.Close()
		err = client.Snapshot(t.Context(), SnapshotRequest{Config: Config{AuthMount: "kubernetes"}, JWT: []byte("backup-projection"), Limit: 1024}, io.Discard)
		if errors.Is(err, context.DeadlineExceeded) || err == nil || publicerr.Classify(err).Reason() != "Secret store connection failed." || connectElapsed(started) != 10*time.Second || (attempts < 50 || attempts > 51) {
			t.Fatal(err, attempts, connectElapsed(started))
		}
	})
}

func TestConnectRefusalObeysStoreCheckDeadlines(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// Budgets stay below the ten-second retry window: at exactly ten seconds
		// both deadlines fire at the same instant and either error may win.
		for _, budget := range []time.Duration{5 * time.Second, 9 * time.Second} {
			ctx, cancel := context.WithTimeout(t.Context(), budget)
			attempts := 0
			dial := resolveConnect(func(context.Context, string, string) (net.Conn, error) {
				attempts++
				return nil, syscall.ECONNREFUSED
			}, func(context.Context, string) ([]net.IPAddr, error) {
				return []net.IPAddr{{IP: net.IPv4(127, 0, 0, 1)}}, nil
			})
			started := time.Now() //nolint:forbidigo // synctest owns the clock.
			_, err := dial(ctx, "tcp", "store.test:8200")
			cancel()
			if !errors.Is(err, context.DeadlineExceeded) || connectElapsed(started) != budget || attempts < 2 {
				t.Fatal("store check did not use its caller's retry window", budget, err, connectElapsed(started), attempts)
			}
		}
	})
}

func TestConnectTimeoutAndCancellationAreBounded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, budget := range []time.Duration{time.Second, 10 * time.Second} {
			ctx, cancel := context.WithTimeout(t.Context(), budget)
			attempts := 0
			started := time.Now() //nolint:forbidigo // synctest owns the clock.
			dial := retryConnect(func(ctx context.Context, _, _ string) (net.Conn, error) {
				attempts++
				<-ctx.Done()
				return nil, ctx.Err()
			})
			// An in-flight dial obeys the shorter caller or retry deadline.
			_, err := dial(ctx, "tcp", "store:8200")
			cancel()
			if err == nil || attempts != 1 || connectElapsed(started) > budget {
				t.Fatal(err, attempts)
			}
		}
		started := time.Now() //nolint:forbidigo // synctest owns the clock.
		attempts := 0
		dial := retryConnect(func(context.Context, string, string) (net.Conn, error) {
			attempts++
			return nil, syscall.ETIMEDOUT
		})
		_, err := dial(t.Context(), "tcp", "store:8200")
		if err == nil || (attempts < 50 || attempts > 51) || connectElapsed(started) != 10*time.Second {
			t.Fatal(err, attempts)
		}
	})
}

func TestConnectDoesNotRetryOtherFailures(t *testing.T) {
	for _, failure := range []error{syscall.EACCES, io.EOF, errors.New("connection refused"), &net.DNSError{IsTimeout: true}} {
		attempts := 0
		dial := retryConnect(func(context.Context, string, string) (net.Conn, error) { attempts++; return nil, failure })
		_, err := dial(t.Context(), "tcp", "store:8200")
		if !errors.Is(err, failure) || attempts != 1 {
			t.Fatal(err, attempts)
		}
	}
}

func connectElapsed(start time.Time) time.Duration {
	return time.Since(start) //nolint:forbidigo // Measure the synctest clock.
}

func TestConnectRetryNeverReplaysHTTPFailure(t *testing.T) {
	for _, status := range []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusInternalServerError, http.StatusServiceUnavailable} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			var requests atomic.Int32
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				requests.Add(1)
				w.WriteHeader(status)
			}))
			defer server.Close()
			ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})
			client, err := New(Connection{URL: server.URL, ServerName: "example.com", CA: ca, RetryConnect: true})
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			_, err = client.JSON(t.Context(), Request{Method: "POST", Path: "/auth/kubernetes/login"}, nil)
			if err == nil || requests.Load() != 1 {
				t.Fatal(err, requests.Load())
			}
		})
	}
}

func TestConnectRetryUsesRealTransport(t *testing.T) {
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	address := server.Listener.Addr().String()
	if err := server.Listener.Close(); err != nil {
		t.Fatal(err)
	}
	// New starts against a refused address; then the listener becomes available.
	ready := make(chan error, 1)
	go func() {
		<-time.After(300 * time.Millisecond)
		listener, err := net.Listen("tcp", address)
		if err == nil {
			server.Listener = listener
			server.StartTLS()
		}
		ready <- err
	}()
	// httptest's localhost certificate is constant even before StartTLS.
	template := httptest.NewTLSServer(http.NotFoundHandler())
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: template.Certificate().Raw})
	template.Close()
	client, err := New(Connection{URL: "https://" + address, ServerName: "example.com", CA: ca, RetryConnect: true})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	status, err := client.JSON(t.Context(), Request{Method: "POST", Path: "/auth/kubernetes/login"}, nil)
	if startErr := <-ready; startErr != nil {
		t.Fatal(startErr)
	}
	defer server.Close()
	if err != nil || status != http.StatusNoContent {
		t.Fatal(status, err)
	}
}

package installer

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/secretstore"
)

func exerciseConcurrentSnapshotForward(t *testing.T, reset bool) {
	t.Helper()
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
	connection := secretstore.Connection{URL: address, ServerName: "example.com", CA: ca}
	open := dialer.storeClient
	if reset {
		open = func(c secretstore.Connection) (*secretstore.Client, error) { return resettingSnapshotClient(t, c) }
	}
	client, err := open(connection)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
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

func resettingSnapshotClient(t *testing.T, connection secretstore.Connection) (*secretstore.Client, error) {
	t.Helper()
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(connection.CA) {
		t.Fatal("snapshot test CA is invalid")
	}
	var peers sync.Map
	connection.Transport = &http.Transport{
		TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots, ServerName: connection.ServerName},
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			conn, err := (&net.Dialer{}).DialContext(ctx, network, address)
			if err == nil {
				peers.Store(conn.LocalAddr().String(), conn)
			}
			return conn, err
		},
	}
	connection.BeforeProbeCancel = func(peer net.Addr) {
		// Force the HTTP peer to win teardown while client-go is still copying.
		// The sibling request must survive this probe's TCP reset.
		conn, ok := peers.Load(peer.String())
		if !ok {
			t.Fatal("probe socket missing", peer)
		}
		tcp := conn.(*net.TCPConn)
		if err := tcp.SetLinger(0); err != nil {
			t.Fatal(err)
		}
		if err := tcp.Close(); err != nil {
			t.Fatal(err)
		}
	}
	return secretstore.New(connection)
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

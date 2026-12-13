package client

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
)

func stalledTLSClient(t *testing.T, stalls int32, timeout, responseDelay time.Duration) (*Client, *atomic.Int32, *atomic.Int32) {
	t.Helper()
	cert, key := certificate(t, 1, "listener.test")
	pair, err := tls.X509KeyPair(cert, key)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(cert) {
		t.Fatal("fixture CA")
	}
	listener := &tlsMemoryListener{incoming: make(chan net.Conn), closed: make(chan struct{})}
	calls, requests := &atomic.Int32{}, &atomic.Int32{}
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if responseDelay > 0 {
			timer := time.NewTimer(responseDelay)
			defer timer.Stop()
			select {
			case <-timer.C:
			case <-r.Context().Done():
				return
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"jsonrpc":"2.0","id":1,"result":{"structuredContent":{}}}`)
	}), TLSConfig: &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{pair}}}
	done := make(chan error, 1)
	go func() { done <- server.ServeTLS(listener, "", "") }()
	t.Cleanup(func() { _ = server.Close(); _ = listener.Close(); <-done })
	var peers []net.Conn
	var peersMu sync.Mutex
	remember := func(conn net.Conn) {
		peersMu.Lock()
		defer peersMu.Unlock()
		peers = append(peers, conn)
	}
	transport := &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots, ServerName: "listener.test", Time: fake.NewClock().Now}, TLSHandshakeTimeout: timeout, DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
		if calls.Add(1) <= stalls {
			client, peer := net.Pipe()
			remember(peer)
			return client, nil
		}
		conn, err := listener.dial(ctx, network, address)
		if err == nil {
			remember(conn)
		}
		return conn, err
	}}
	c, err := New(Config{Options: Options{URL: "https://listener.test"}, Transport: transport})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		peersMu.Lock()
		for _, peer := range peers {
			_ = peer.Close()
		}
		peersMu.Unlock()
		c.Close()
	})
	return c, calls, requests
}

func TestReconnectTLSHandshakeTimeoutBeforeHTTP(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, calls, requests := stalledTLSClient(t, 2, time.Second, 0)
		var diagnostic bytes.Buffer
		c.diagnostic = &diagnostic
		_, _, err := c.Call(t.Context(), definition(t, "run_cancel"), json.RawMessage(`{"id":"12345678"}`))
		if err != nil || calls.Load() != 3 || requests.Load() != 1 || diagnostic.String() != reconnectNotice+"\n" {
			t.Fatal("TLS handshake timeout did not reconnect before HTTP", calls.Load(), requests.Load(), err, diagnostic.String())
		}
	})
}

func TestReconnectTLSHandshakeWindowAndCancellation(t *testing.T) {
	for _, stop := range []bool{false, true} {
		t.Run(map[bool]string{false: "bound", true: "cancel"}[stop], func(t *testing.T) { synctest.Test(t, func(t *testing.T) { checkTLSWindow(t, stop) }) })
	}
}
func checkTLSWindow(t *testing.T, stop bool) {
	t.Helper()
	c, _, requests := stalledTLSClient(t, 100, time.Minute, 0)
	cfg := Config{}
	start := cfg.Time()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	want := 75 * time.Second
	if stop {
		want = 2 * time.Second
		time.AfterFunc(want, cancel)
	}
	_, err := c.PutSecret(ctx, apicontract.SecretPutArgs{Secret: "registry/key"}, []byte("fixture"))
	if err == nil || IsOutcomeUnknown(err) || requests.Load() != 0 || cfg.Time().Sub(start) != want {
		t.Fatal("TLS timeout crossed request boundary or budget", requests.Load(), cfg.Time().Sub(start), err)
	}
}

func TestReconnectTLSKeepsConnectedReadDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, _, requests := stalledTLSClient(t, 0, time.Second, 90*time.Second)
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://listener.test", nil)
		if err != nil {
			t.Fatal(err)
		}
		cfg := Config{}
		start := cfg.Time()
		response, err := c.reconnect(req)
		if err != nil || requests.Load() != 1 || cfg.Time().Sub(start) != 90*time.Second {
			t.Fatal("connected read clipped to handshake budget", requests.Load(), err)
		}
		_ = response.Body.Close()
	})
}

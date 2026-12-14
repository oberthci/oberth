package client

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"io"
	"net"
	"net/http"
	"os"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/api/fake"
)

func TestLostTaskReplyUnreadableKeyKeepsHealthyConnection(t *testing.T) {
	for _, mode := range []string{"removed", "permissions"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				checkUnreadableTaskKey(t, mode)
			})
		})
	}
}

func checkUnreadableTaskKey(t *testing.T, mode string) {
	t.Helper()
	c, key, calls, dials := liveTaskKeyClient(t)
	b := bridge{client: c}
	if _, err := b.direct(t.Context(), taskFixtureRequest()); err != nil {
		t.Fatal(err)
	}
	var err error
	if mode == "removed" {
		err = os.Remove(key)
	} else {
		err = os.Chmod(key, 0644)
	}
	if err != nil {
		t.Fatal(err)
	}
	if data, readErr := b.direct(t.Context(), taskFixtureRequest()); readErr != nil || len(data) == 0 {
		t.Fatalf("healthy connection refused after key %s: data=%s err=%v", mode, data, readErr)
	}
	data, err := b.direct(t.Context(), taskFixtureRequest())
	if err == nil || !bytes.Contains([]byte(err.Error()), []byte("Cannot reach the server.")) || len(data) != 0 || calls.Load() != 3 || dials.Load() != 1 {
		t.Fatalf("lost reply repeated or changed error: calls=%d dials=%d data=%s err=%v", calls.Load(), dials.Load(), data, err)
	}
}

func liveTaskKeyClient(t *testing.T) (*Client, string, *atomic.Int32, *atomic.Int32) {
	t.Helper()
	clock := fake.NewClock()
	cert, key := certificate(t, 11, "listener.test")
	pair, err := tls.X509KeyPair(cert, key)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM(cert)
	calls, dials := &atomic.Int32{}, &atomic.Int32{}
	listener := &tlsMemoryListener{incoming: make(chan net.Conn), closed: make(chan struct{})}
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		if len(r.TLS.PeerCertificates) != 1 {
			t.Error("client identity missing")
		}
		if calls.Add(1) == 3 {
			panic(http.ErrAbortHandler)
		}
		taskReply(w)
	}), TLSConfig: &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{pair}, ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: roots, Time: clock.Now}}
	done := make(chan error, 1)
	go func() { done <- server.ServeTLS(listener, "", "") }()
	t.Cleanup(func() { _ = server.Close(); _ = listener.Close(); <-done })
	options := Options{URL: "https://listener.test", CAFile: privateFile(t, "ca.crt", cert), ClientCert: privateFile(t, "client.crt", cert), ClientKey: privateFile(t, "client.key", key)}
	rt, err := transport(options)
	if err != nil {
		t.Fatal(err)
	}
	rt.TLSClientConfig.ServerName, rt.TLSClientConfig.Time = "listener.test", clock.Now
	rt.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		dials.Add(1)
		conn, err := listener.dial(ctx, network, address)
		if err == nil {
			// Close the raw pipe before TLS close-notify can block teardown.
			t.Cleanup(func() { _ = conn.Close() })
		}
		return conn, err
	}
	c, err := New(Config{Options: options, Transport: rt, Now: clock.Now, Wait: func(context.Context, time.Duration) error {
		t.Fatal("unreadable initial identity authorized recovery")
		return nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	return c, options.ClientKey, calls, dials
}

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
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/api/fake"
)

func TestReconnectShortStartupOutageThenLateLostReply(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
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
		var requests atomic.Int32
		server := &http.Server{TLSConfig: &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{pair}}, Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			if requests.Add(1) == 1 {
				time.Sleep(90 * time.Second) //nolint:forbidigo // synctest owns this clock.
				panic(http.ErrAbortHandler)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, emptyResult)
		})}
		done := make(chan error, 1)
		go func() { done <- server.ServeTLS(listener, "", "") }()
		defer func() { _ = server.Close(); _ = listener.Close(); <-done }()
		started := (Config{}).Time()
		native := &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots, ServerName: "listener.test", Time: fake.NewClock().Now}, DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			if (Config{}).Time().Sub(started) < 3*time.Second {
				return nil, refusedConnection()
			}
			return listener.dial(ctx, network, address)
		}}
		c, err := New(Config{Options: Options{URL: "https://listener.test"}, Transport: native})
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		_, refused, err := c.Call(t.Context(), definition(t, "run_wait"), json.RawMessage(`{"id":"12345678","timeout_s":300}`))
		if err != nil || refused || requests.Load() != 2 || c.now().Sub(started) != 93*time.Second+100*time.Millisecond {
			t.Fatal("late read recovery changed", requests.Load(), c.now().Sub(started), refused, err)
		}
	})
}

func TestReconnectClosedForwardEndsAtOneWindow(t *testing.T) {
	for _, name := range []string{"run_wait", "run_cancel"} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				c, attempts, requests := forwardGapClient(t, io.EOF, 10*time.Minute)
				var diagnostic bytes.Buffer
				c.diagnostic = &diagnostic
				started := c.now()
				_, _, err := c.Call(t.Context(), definition(t, name), json.RawMessage(`{"id":"12345678","timeout_s":300}`))
				wantElapsed, wantAttempts, wantNotice := 75*time.Second, int32(75), reconnectNotice+"\n"
				if name == "run_cancel" {
					wantElapsed, wantAttempts, wantNotice = 0, 1, ""
				}
				if err == nil || IsOutcomeUnknown(err) != (name == "run_cancel") || attempts.Load() != wantAttempts || requests.Load() != 0 || c.now().Sub(started) != wantElapsed || diagnostic.String() != wantNotice {
					t.Fatal("closed forward recovery changed", attempts.Load(), requests.Load(), c.now().Sub(started), diagnostic.String(), err)
				}
			})
		})
	}
}

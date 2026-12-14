package client

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/api/fake"
)

func refusedConnection() error {
	return &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED}
}

func TestReconnectUnsentReadsAndChanges(t *testing.T) {
	for _, name := range []string{"repo_list", "run_cancel"} {
		t.Run(name, func(t *testing.T) {
			clock := fake.NewClock()
			var diagnostic bytes.Buffer
			calls := 0
			var bodies []string
			c := testClient(t, roundTrip(func(r *http.Request) (*http.Response, error) {
				calls++
				body, err := io.ReadAll(r.Body)
				if err != nil {
					t.Fatal(err)
				}
				bodies = append(bodies, string(body))
				if calls < 5 {
					return nil, refusedConnection()
				}
				return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"jsonrpc":"2.0","id":1,"result":{"structuredContent":{}}}`))}, nil
			}), func(_ context.Context, d time.Duration) error { clock.Advance(d); return nil })
			c.now = clock.Now
			c.diagnostic = &diagnostic
			_, refused, err := c.Call(t.Context(), definition(t, name), json.RawMessage(`{"id":"12345678"}`))
			if err != nil || refused || calls != 5 || diagnostic.String() != ReconnectNotice+"\n" {
				t.Fatal(calls, refused, err, diagnostic.String())
			}
			for _, body := range bodies {
				if body != bodies[0] {
					t.Fatal("unsent body changed")
				}
			}
		})
	}
}

func TestReconnectRefusalBoundAndNotice(t *testing.T) {
	for _, name := range []string{"repo_list", "run_cancel"} {
		t.Run(name, func(t *testing.T) {
			clock := fake.NewClock()
			start := clock.Now()
			calls := 0
			var diagnostic bytes.Buffer
			c := testClient(t, roundTrip(func(*http.Request) (*http.Response, error) { calls++; return nil, refusedConnection() }), nil)
			c.now = clock.Now
			c.diagnostic = &diagnostic
			c.wait = func(_ context.Context, d time.Duration) error {
				elapsed := clock.Now().Sub(start)
				if elapsed < 2*time.Second && diagnostic.Len() != 0 {
					t.Fatal("early notice")
				}
				if elapsed >= 2*time.Second && diagnostic.String() != ReconnectNotice+"\n" {
					t.Fatal("missing or repeated notice", diagnostic.String())
				}
				clock.Advance(d)
				return nil
			}
			_, _, err := c.Call(t.Context(), definition(t, name), json.RawMessage(`{}`))
			if err == nil || IsOutcomeUnknown(err) || clock.Now().Sub(start) != 75*time.Second || calls != 75 || diagnostic.String() != ReconnectNotice+"\n" {
				t.Fatal("refusal was unbounded, uncertain, or nested", calls, clock.Now().Sub(start), err, diagnostic.String())
			}
		})
	}
}

func TestReconnectRefusesSentMutationAndPermanentErrors(t *testing.T) {
	for _, cause := range []error{io.EOF, &net.OpError{Op: "read", Err: syscall.ECONNRESET}, &net.DNSError{IsNotFound: true}, x509.UnknownAuthorityError{}, syscall.EACCES, &net.OpError{Op: "dial", Err: syscall.EHOSTUNREACH}, &net.OpError{Op: "dial", Err: errors.Join(syscall.ECONNREFUSED, syscall.EACCES)}, errors.Join(refusedConnection(), syscall.ECONNREFUSED)} {
		calls := 0
		c := testClient(t, roundTrip(func(*http.Request) (*http.Response, error) { calls++; return nil, cause }), func(context.Context, time.Duration) error { t.Fatal("permanent or sent failure retried"); return nil })
		_, _, err := c.Call(t.Context(), definition(t, "run_cancel"), json.RawMessage(`{}`))
		if err == nil || calls != 1 {
			t.Fatal(cause, calls, err)
		}
	}
	// An adapter returning a dial-shaped error after acquiring a connection must
	// never turn that error into proof that the mutation was unsent.
	calls := 0
	c := testClient(t, roundTrip(func(r *http.Request) (*http.Response, error) {
		calls++
		httptrace.ContextClientTrace(r.Context()).GotConn(httptrace.GotConnInfo{})
		return nil, refusedConnection()
	}), func(context.Context, time.Duration) error { t.Fatal("connected request replayed"); return nil })
	_, _, err := c.Call(t.Context(), definition(t, "run_cancel"), json.RawMessage(`{}`))
	if err == nil || calls != 1 {
		t.Fatal(calls, err)
	}
}

func TestReconnectCancellationAndMaintenanceBypass(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		calls := 0
		c := testClient(t, roundTrip(func(*http.Request) (*http.Response, error) { calls++; return nil, refusedConnection() }), nil)
		c.now = (Config{}).Time
		c.wait = (Config{}).WaitFor
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		started := c.now()
		go func() { _, _, err := c.Call(ctx, definition(t, "run_cancel"), json.RawMessage(`{}`)); done <- err }()
		synctest.Wait()
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) || IsOutcomeUnknown(err) || calls != 1 || c.now() != started {
			t.Fatal("cancel failed", calls, err)
		}
		c.wait = func(context.Context, time.Duration) error { t.Fatal("maintenance waited"); return nil }
		_, _, err := c.Call(WithoutReconnect(t.Context()), definition(t, "repo_list"), json.RawMessage(`{}`))
		if err == nil || calls != 2 {
			t.Fatal(calls, err)
		}
	})
}

func TestReconnectListenerOpensLate(t *testing.T) {
	clock := fake.NewClock()
	start := clock.Now()
	calls := 0
	listener := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"jsonrpc":"2.0","id":1,"result":{"structuredContent":{}}}`)
	}))
	address := listener.Listener.Addr().String()
	if err := listener.Listener.Close(); err != nil {
		t.Fatal(err)
	}
	cert, key := certificate(t, 1, "listener.test")
	pair, err := tls.X509KeyPair(cert, key)
	if err != nil {
		t.Fatal(err)
	}
	listener.TLS = &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{pair}}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(cert) {
		t.Fatal("fixture CA")
	}
	transport := &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots, ServerName: "listener.test", Time: clock.Now}, DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
		calls++
		return (&net.Dialer{}).DialContext(ctx, network, address)
	}}
	defer transport.CloseIdleConnections()
	opened := false
	wait := func(_ context.Context, d time.Duration) error {
		clock.Advance(d)
		if !opened && clock.Now().Sub(start) >= 52*time.Second {
			listener.Listener, err = net.Listen("tcp", address)
			if err != nil {
				return err
			}
			listener.StartTLS()
			opened = true
		}
		return nil
	}
	defer func() {
		if opened {
			listener.Close()
		}
	}()
	c, err := New(Config{Options: Options{URL: "https://" + address}, Transport: transport, Now: clock.Now, Wait: wait})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_, refused, err := c.Call(t.Context(), definition(t, "run_cancel"), json.RawMessage(`{}`))
	if err != nil || refused || calls != 53 {
		t.Fatal("late listener failed", calls, refused, err)
	}
}

func TestReconnectNativeSentMutationIsNeverRepeated(t *testing.T) {
	var calls atomic.Int32
	listener := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if _, err := io.Copy(io.Discard, r.Body); err != nil {
			t.Error(err)
		}
		hijacker, ok := w.(http.Hijacker)
		if !ok {
			t.Error("missing hijacker")
			return
		}
		conn, _, err := hijacker.Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		_ = conn.Close()
	}))
	defer listener.Close()
	c, err := New(Config{Options: Options{URL: listener.URL}, Transport: listener.Client().Transport})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_, _, err = c.Call(t.Context(), definition(t, "run_cancel"), json.RawMessage(`{"id":"12345678"}`))
	if err == nil || !IsOutcomeUnknown(err) || calls.Load() != 1 {
		t.Fatal("sent mutation replayed or uncertainty lost", calls.Load(), err)
	}
}

func TestReconnectShortParentAndLongConnectedRequest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cfg := Config{}
		c := testClient(t, roundTrip(func(*http.Request) (*http.Response, error) { return nil, refusedConnection() }), nil)
		c.now = cfg.Time
		c.wait = cfg.WaitFor
		ctx, cancel := context.WithTimeout(t.Context(), 1500*time.Millisecond)
		defer cancel()
		start := cfg.Time()
		_, _, err := c.Call(ctx, definition(t, "run_cancel"), json.RawMessage(`{}`))
		if !errors.Is(err, context.DeadlineExceeded) || IsOutcomeUnknown(err) || cfg.Time().Sub(start) != 1500*time.Millisecond {
			t.Fatal("parent deadline renewed", err, cfg.Time().Sub(start))
		}
		c.http.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
			httptrace.ContextClientTrace(r.Context()).GotConn(httptrace.GotConnInfo{})
			timer := time.NewTimer(90 * time.Second)
			defer timer.Stop()
			select {
			case <-timer.C:
				return &http.Response{StatusCode: 200, Body: http.NoBody}, nil
			case <-r.Context().Done():
				return nil, r.Context().Err()
			}
		})
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://listener.invalid", nil)
		if err != nil {
			t.Fatal(err)
		}
		response, err := c.reconnect(req)
		if err != nil {
			t.Fatal("connected request clipped to establishment budget", err)
		}
		_ = response.Body.Close()
	})
}

func TestReconnectDialUsesRemainingWindowOnly(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cfg := Config{}
		start := cfg.Time()
		native := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			deadline, ok := ctx.Deadline()
			if !ok || deadline.Sub(start) != 1500*time.Millisecond {
				t.Fatal("establishment window not applied", deadline, ok)
			}
			<-ctx.Done()
			return nil, ctx.Err()
		}}
		bounded := boundConnect(native).(*http.Transport)
		ctx := context.WithValue(t.Context(), connectBudgetKey{}, 1500*time.Millisecond)
		_, err := bounded.DialContext(ctx, "tcp", "listener.invalid:443")
		if !errors.Is(err, context.DeadlineExceeded) || cfg.Time().Sub(start) != 1500*time.Millisecond {
			t.Fatal(err, cfg.Time().Sub(start))
		}
	})
}

func TestReconnectExhaustionAfterLostReadHasNoSecondWindow(t *testing.T) {
	clock := fake.NewClock()
	start := clock.Now()
	calls := 0
	c := testClient(t, roundTrip(func(*http.Request) (*http.Response, error) {
		calls++
		if calls == 1 {
			return nil, io.EOF
		}
		return nil, refusedConnection()
	}), func(_ context.Context, d time.Duration) error { clock.Advance(d); return nil })
	c.now = clock.Now
	_, _, err := c.Call(t.Context(), definition(t, "repo_list"), json.RawMessage(`{}`))
	if err == nil || clock.Now().Sub(start) != 75*time.Second+100*time.Millisecond || calls != 76 {
		t.Fatal("exhausted refusal entered another retry layer", calls, clock.Now().Sub(start), err)
	}
}

func TestReconnectMaintenanceKeepsLostReadDeadline(t *testing.T) {
	calls := 0
	var original time.Time
	c := testClient(t, roundTrip(func(r *http.Request) (*http.Response, error) {
		calls++
		if calls == 1 {
			original, _ = r.Context().Deadline()
			return nil, io.EOF
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"jsonrpc":"2.0","id":1,"result":{"structuredContent":{}}}`))}, nil
	}), func(ctx context.Context, _ time.Duration) error {
		if got, _ := ctx.Deadline(); got != original {
			t.Fatal("maintenance read deadline renewed", original, got)
		}
		return nil
	})
	_, _, err := c.Call(WithoutReconnect(t.Context()), definition(t, "repo_list"), json.RawMessage(`{}`))
	if err != nil || calls != 2 {
		t.Fatal(calls, err)
	}
}

func TestReconnectEnrollmentUsesSharedWindow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "agent")
		fixture := newEnrollment(t, false, dir)
		base := fixture.config.Transport
		clock := fake.NewClock()
		started := clock.Now()
		fixture.config.Now = clock.Now
		fixture.config.Wait = func(ctx context.Context, d time.Duration) error { clock.Advance(d); return (Config{}).WaitFor(ctx, d) }
		fixture.config.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
			if clock.Now().Sub(started) < 52*time.Second {
				return nil, refusedConnection()
			}
			return base.RoundTrip(r)
		})
		_, err := Join(t.Context(), fixture.config, fixture.invitation, dir)
		if err != nil || *fixture.calls != 1 {
			t.Fatal("enrollment deadline cut the shared refusal window", *fixture.calls, err)
		}
	})
}

func TestReconnectMaintenanceGrantReadNeverWaits(t *testing.T) {
	c := testClient(t, roundTrip(func(*http.Request) (*http.Response, error) { return nil, refusedConnection() }), nil)
	if _, err := c.InstallationDelegations(t.Context()); err == nil {
		t.Fatal("maintenance grant probe accepted refusal")
	}
}

func TestReconnectReadNeverExtendsCallerDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		calls := 0
		cfg := Config{}
		start := cfg.Time()
		c := testClient(t, roundTrip(func(r *http.Request) (*http.Response, error) {
			calls++
			if calls == 1 {
				timer := time.NewTimer(30 * time.Second)
				defer timer.Stop()
				select {
				case <-timer.C:
					return nil, io.EOF
				case <-r.Context().Done():
					return nil, r.Context().Err()
				}
			}
			return nil, refusedConnection()
		}), cfg.WaitFor)
		c.now = cfg.Time
		ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
		defer cancel()
		_, _, err := c.Call(ctx, definition(t, "repo_list"), json.RawMessage(`{}`))
		if !errors.Is(err, context.DeadlineExceeded) || cfg.Time().Sub(start) != 40*time.Second {
			t.Fatal("read recovery renewed the caller deadline", cfg.Time().Sub(start), err)
		}
	})
}

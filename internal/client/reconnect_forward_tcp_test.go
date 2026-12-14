package client

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/api/fake"
)

func closingForward(t *testing.T, target string, reset bool) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	stopped := make(chan struct{})
	var peers sync.WaitGroup
	go func() {
		defer close(stopped)
		accepted := 0
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			accepted++
			peers.Add(1)
			go func(closeHandshake bool) {
				defer peers.Done()
				if closeHandshake {
					if reset {
						_ = conn.(*net.TCPConn).SetLinger(0)
					}
					closeAfterClientHello(conn)
					return
				}
				defer conn.Close()
				upstream, err := net.Dial("tcp", target)
				if err != nil {
					return
				}
				defer upstream.Close()
				copied := make(chan struct{})
				go func() { _, _ = io.Copy(upstream, conn); _ = upstream.Close(); close(copied) }()
				_, _ = io.Copy(conn, upstream)
				_ = conn.Close()
				<-copied
			}(accepted <= 2)
		}
	}()
	t.Cleanup(func() { _ = listener.Close(); <-stopped; peers.Wait() })
	return listener.Addr().String()
}

func TestSSHForwardNativeTCPHandshakeCloses(t *testing.T) {
	for _, reset := range []bool{false, true} {
		t.Run(map[bool]string{false: "EOF", true: "reset"}[reset], func(t *testing.T) {
			checkNativeForward(t, reset)
		})
	}
}

func checkNativeForward(t *testing.T, reset bool) {
	t.Helper()
	var requests atomic.Int32
	target := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, emptyResult)
	}))
	defer target.Close()
	address := closingForward(t, strings.TrimPrefix(target.URL, "https://"), reset)
	native := target.Client().Transport.(*http.Transport).Clone()
	native.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, address)
	}
	clock := fake.NewClock()
	c, err := New(Config{Options: Options{URL: target.URL}, Transport: native, Now: clock.Now, Wait: func(_ context.Context, d time.Duration) error { clock.Advance(d); return nil }})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	failures := make(chan error, 2)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{TLSHandshakeDone: func(_ tls.ConnectionState, err error) {
		if err != nil {
			failures <- err
		}
	}})
	if err := forwardRead(t, c, ctx, "tasks/get"); err != nil || requests.Load() != 1 {
		t.Fatal("native forward did not recover", requests.Load(), err)
	}
	if len(failures) != 2 {
		t.Fatal("unexpected handshake count", len(failures))
	}
	want := io.EOF
	if reset {
		want = syscall.ECONNRESET
	}
	for len(failures) > 0 {
		if err := <-failures; !errors.Is(err, want) {
			t.Fatalf("handshake=%T %v; want %v", err, err, want)
		}
	}
}
